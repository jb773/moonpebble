package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func putJSON(t *testing.T, url string, body any) (int, []byte) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("PUT", url, bytes.NewReader(b))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	return res.StatusCode, buf.Bytes()
}

func TestProcessingSettings(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC}
	s := newServer(cfg, st, nil, nil)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	var got processingReply
	if err := json.Unmarshal(get(t, srv.URL+"/api/settings/processing"), &got); err != nil {
		t.Fatal(err)
	}
	if got.Values.VisitRadiusM != 100 || got.Values.VisitMinMinutes != 10 || got.Values.VisitMinPoints != 1 {
		t.Fatalf("defaults: %+v", got.Values)
	}

	p := got.Values
	p.VisitRadiusM, p.VisitMinMinutes, p.VisitMinPoints = 150, 20, 3
	p.DisabledModes = []string{"driving"}
	code, body := putJSON(t, srv.URL+"/api/settings/processing", p)
	if code != 200 {
		t.Fatalf("put: %d %s", code, body)
	}
	if cfg.Timeline.StayRadiusM != 150 || cfg.Timeline.StayMinSec != 1200 || cfg.Timeline.MinPoints != 3 || !modeDisabled("driving") {
		t.Fatalf("not applied: %+v", cfg.Timeline)
	}
	// It survives a restart: a new server over the same store reads it back.
	cfg2 := &Config{Timeline: defaultTimeline, Loc: time.UTC}
	s2 := newServer(cfg2, st, nil, nil)
	s2.loadProcessing()
	if cfg2.Timeline.StayRadiusM != 150 {
		t.Fatalf("not reloaded: %+v", cfg2.Timeline)
	}

	p.VisitRadiusM = 5000
	if code, _ := putJSON(t, srv.URL+"/api/settings/processing", p); code != 400 {
		t.Fatalf("out-of-range radius accepted: %d", code)
	}
	p.VisitRadiusM, p.DisabledModes = 150, []string{"teleporting"}
	if code, _ := putJSON(t, srv.URL+"/api/settings/processing", p); code != 400 {
		t.Fatalf("unknown mode accepted: %d", code)
	}

	if code, _ := putJSON(t, srv.URL+"/api/settings/processing", map[string]bool{"reset": true}); code != 200 {
		t.Fatal("reset failed")
	}
	if cfg.Timeline.StayRadiusM != 100 || modeDisabled("driving") {
		t.Fatalf("not reset: %+v", cfg.Timeline)
	}
	// An accuracy filter that is off lets everything through.
	p = s.cfg.processingDefaults()
	p.AccuracyFilter = false
	s.applyProcessing(p)
	if cfg.Timeline.MaxAccuracyM < 1e9 {
		t.Fatal("accuracy filter still on")
	}
}

func TestJumpFilterAndMinPoints(t *testing.T) {
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) int64 { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix() }
	home := [2]float64{52.52, 13.405}
	pts := []Point{
		{TS: at(8, 0), Lat: home[0], Lon: home[1]},
		{TS: at(8, 5), Lat: home[0], Lon: home[1]},
		{TS: at(8, 6), Lat: -33.9, Lon: 151.2}, // a glitch on the other side of the world
		{TS: at(8, 20), Lat: home[0], Lon: home[1]},
	}
	end := day.Add(24 * time.Hour).Unix()
	cfg := defaultTimeline
	d := BuildDay(pts, nil, day.Unix(), end, end, cfg, nil)
	if len(d.Track) != 3 || d.DistanceM > 100 {
		t.Fatalf("glitch not dropped: %d fixes, %v m", len(d.Track), d.DistanceM)
	}
	cfg.JumpFilter = false
	if d := BuildDay(pts, nil, day.Unix(), end, end, cfg, nil); len(d.Track) != 4 {
		t.Fatalf("filter off should keep it: %d", len(d.Track))
	}

	// A stay of two fixes is a visit by default, not when three are required.
	cfg = defaultTimeline
	if d := BuildDay(pts[:2], nil, day.Unix(), end, end, cfg, nil); len(d.Entries) == 0 {
		t.Fatal("no visit with default settings")
	}
	cfg.MinPoints = 3
	if d := BuildDay(pts[:2], nil, day.Unix(), end, end, cfg, nil); len(d.Entries) != 0 {
		t.Fatalf("visit despite needing three points: %+v", d.Entries)
	}
}

func TestDisabledModesAreNotGuessed(t *testing.T) {
	var pts []Point
	t0 := int64(1_700_000_000)
	for i := 0; i < 40; i++ { // ~70 km/h in a straight line
		pts = append(pts, Point{TS: t0 + int64(i*15), Lat: 52.0, Lon: 13.0 + float64(i)*0.0033})
	}
	setDisabledModes(nil)
	if segs := DetectSegments(pts); len(segs) == 0 || segs[0].Mode != "driving" {
		t.Fatalf("expected driving, got %+v", segs)
	}
	setDisabledModes([]string{"driving"})
	defer setDisabledModes(nil)
	for _, s := range DetectSegments(pts) {
		if s.Mode == "driving" {
			t.Fatalf("driving was disabled but guessed: %+v", s)
		}
	}
}

func TestIgnoredZones(t *testing.T) {
	st := newStore(t)
	h := &HA{st: st, ignored: map[string]bool{}, zones: []Zone{
		{ID: "zone.home", Name: "Home", Lat: 1, Lon: 1, RadiusM: 100},
		{ID: "zone.home_expanded", Name: "Home Expanded", Lat: 1, Lon: 1, RadiusM: 600},
	}}
	if len(h.Zones()) != 2 {
		t.Fatal("zones missing")
	}
	if err := h.SetIgnoredZones([]string{"zone.home_expanded"}); err != nil {
		t.Fatal(err)
	}
	zs := h.Zones()
	if len(zs) != 1 || zs[0].ID != "zone.home" {
		t.Fatalf("ignored zone still there: %+v", zs)
	}
	if len(h.AllZones()) != 2 {
		t.Fatal("the settings list must still show ignored zones")
	}
	// It is remembered.
	h2 := NewHA(&Config{HAURL: "http://x", HAToken: "t", Loc: time.UTC}, st)
	if ig := h2.IgnoredZones(); len(ig) != 1 || ig[0] != "zone.home_expanded" {
		t.Fatalf("not reloaded: %v", ig)
	}
}
