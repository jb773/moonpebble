package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func newStore(t *testing.T) *Store {
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestImportGeoJSONVariants(t *testing.T) {
	st := newStore(t)
	doc := `{"type":"FeatureCollection","features":[
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1700000000,"velocity":"3.5","accuracy":12,"battery":0.8}},
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.41,52.51]},"properties":{"time":"2023-11-14T22:14:00Z"}},
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.42,52.52]},"properties":{"tst":1700000100000}},
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.42,52.52]},"properties":{}},
	 {"type":"Feature","geometry":{"type":"LineString","coordinates":[[13.5,52.6,30,1700000200],[13.51,52.61,31,1700000260]]},"properties":{}},
	 {"type":"Feature","geometry":{"type":"LineString","coordinates":[[13.6,52.7],[13.61,52.71]]},"properties":{"coordTimes":["2023-11-14T23:00:00Z","2023-11-14T23:01:00Z"]}},
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1700000000}}
	]}`
	res, err := ImportGeoJSON(st, strings.NewReader(doc), "import:test")
	if err != nil {
		t.Fatal(err)
	}
	// 7 usable fixes, 1 without time, 1 duplicate.
	if res.Points != 7 || res.Seen != 9 {
		t.Fatalf("got %+v", res)
	}
	var got []Point
	st.FullPoints(nil, 0, 2e9, func(p Point) error { got = append(got, p); return nil })
	if got[0].Speed == nil || *got[0].Speed != 3.5 || *got[0].Batt != 80 {
		t.Fatalf("properties not parsed: %+v", got[0])
	}

	// A bare Feature, keys in unusual order.
	res, err = ImportGeoJSON(st, strings.NewReader(`{"properties":{"timestamp":1600000000},"geometry":{"type":"Point","coordinates":[1,2]},"type":"Feature"}`), "x")
	if err != nil || res.Points != 1 {
		t.Fatalf("bare feature: %+v %v", res, err)
	}
	if _, err := ImportGeoJSON(st, strings.NewReader(`[1,2]`), "x"); err == nil {
		t.Fatal("expected error for non-object")
	}
}

// A day with sparse, HA-style reporting: one fix at home overnight, a drive,
// a long stay at work with few fixes, and a drive home.
func sampleDay(day time.Time) []Point {
	at := func(h, m int) int64 { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix() }
	home := [2]float64{52.5200, 13.4050}
	work := [2]float64{52.5450, 13.3600}
	var pts []Point
	add := func(ts int64, ll [2]float64) {
		pts = append(pts, Point{TS: ts, Lat: ll[0], Lon: ll[1], Source: "person.test"})
	}
	add(at(7, 0), home)
	// Drive 08:00-08:20, fix every minute.
	for i := 0; i <= 20; i++ {
		f := float64(i) / 20
		add(at(8, 0)+int64(i*42), [2]float64{home[0] + (work[0]-home[0])*f, home[1] + (work[1]-home[1])*f})
	}
	add(at(10, 0), [2]float64{work[0] + 0.0002, work[1]})
	add(at(13, 0), [2]float64{work[0] - 0.0002, work[1]})
	for i := 0; i <= 20; i++ {
		f := float64(i) / 20
		add(at(17, 0)+int64(i*42), [2]float64{work[0] + (home[0]-work[0])*f, work[1] + (home[1]-work[1])*f})
	}
	return pts
}

func TestTimeline(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	pts := sampleDay(day)
	zones := []Zone{
		{ID: "zone.home", Name: "Home", Lat: 52.5200, Lon: 13.4050, RadiusM: 100},
		{ID: "zone.work", Name: "Office", Lat: 52.5450, Lon: 13.3600, RadiusM: 150},
	}
	seed := &Point{TS: day.Unix() - 3600, Lat: 52.5201, Lon: 13.4051}
	sum := BuildDay(pts, seed, day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(48*time.Hour).Unix(), defaultTimeline, zones)
	var kinds []string
	for _, e := range sum.Entries {
		k := e.Kind
		if e.Place != "" {
			k += ":" + e.Place
		}
		if e.Mode != "" {
			k += ":" + e.Mode
		}
		kinds = append(kinds, k)
	}
	want := "stay:Home move:cycling stay:Office move:cycling stay:Home" // 4 km in 14 min
	if got := strings.Join(kinds, " "); got != want {
		for _, e := range sum.Entries {
			t.Logf("%s %s-%s %s %.0fm", e.Kind, time.Unix(e.Start, 0).In(loc).Format("15:04"), time.Unix(e.End, 0).In(loc).Format("15:04"), e.Place, e.DistanceM)
		}
		t.Fatalf("timeline = %q, want %q", got, want)
	}
	if sum.Entries[0].Start != day.Unix() {
		t.Errorf("first stay should open at midnight")
	}
	if sum.DistanceM < 8000 || sum.DistanceM > 9000 {
		t.Errorf("distance %.0f m, want ~8.5 km", sum.DistanceM)
	}
}

// fakeHA is a minimal Home Assistant: REST + websocket.
type fakeHA struct {
	mu     sync.Mutex
	posted map[string]map[string]any
	events []string
	send   chan map[string]any
	authed chan struct{}
}

func (f *fakeHA) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"time_zone": "Europe/Berlin"})
	})
	mux.HandleFunc("/api/states", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]map[string]any{
			{"entity_id": "zone.home", "state": "0", "attributes": map[string]any{"latitude": 52.52, "longitude": 13.405, "radius": 100, "friendly_name": "Home"}},
			{"entity_id": "person.test", "state": "home", "attributes": map[string]any{"latitude": 52.52, "longitude": 13.405}, "last_updated": time.Now().UTC().Format(time.RFC3339)},
			{"entity_id": "sensor.other", "state": "1", "attributes": map[string]any{}},
		})
	})
	mux.HandleFunc("/api/states/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.posted[strings.TrimPrefix(r.URL.Path, "/api/states/")] = body
		f.mu.Unlock()
		w.WriteHeader(201)
	})
	mux.HandleFunc("/api/events/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.events = append(f.events, strings.TrimPrefix(r.URL.Path, "/api/events/")+":"+fmt.Sprint(body["place"]))
		f.mu.Unlock()
	})
	mux.HandleFunc("/api/history/period/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("filter_entity_id") != "person.test" {
			t.Errorf("history filter = %q", r.URL.Query().Get("filter_entity_id"))
		}
		end, _ := time.Parse(time.RFC3339, r.URL.Query().Get("end_time"))
		json.NewEncoder(w).Encode([][]map[string]any{{
			{"entity_id": "person.test", "state": "not_home", "attributes": map[string]any{"latitude": 52.6, "longitude": 13.5, "gps_accuracy": 10}, "last_updated": end.Add(-time.Hour).Format(time.RFC3339)},
			{"entity_id": "person.test", "state": "not_home", "attributes": map[string]any{"latitude": 52.61, "longitude": 13.51}, "last_updated": end.Add(-30 * time.Minute).Format(time.RFC3339)},
		}})
	})
	mux.HandleFunc("/api/websocket", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		wr := func(v any) { b, _ := json.Marshal(v); c.Write(ctx, websocket.MessageText, b) }
		wr(map[string]string{"type": "auth_required"})
		_, b, _ := c.Read(ctx)
		if !strings.Contains(string(b), `"tok"`) {
			wr(map[string]string{"type": "auth_invalid"})
			return
		}
		wr(map[string]string{"type": "auth_ok"})
		c.Read(ctx) // subscribe
		close(f.authed)
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-f.send:
				wr(m)
			}
		}
	})
	return mux
}

func stateEvent(entity string, lat, lon float64, ts time.Time) map[string]any {
	return map[string]any{"id": 1, "type": "event", "event": map[string]any{
		"event_type": "state_changed",
		"data": map[string]any{"entity_id": entity, "new_state": map[string]any{
			"entity_id": entity, "state": "not_home", "last_updated": ts.UTC().Format(time.RFC3339Nano),
			"attributes": map[string]any{"latitude": lat, "longitude": lon, "gps_accuracy": 8},
		}},
	}}
}

func TestHomeAssistantIntegration(t *testing.T) {
	f := &fakeHA{posted: map[string]map[string]any{}, send: make(chan map[string]any, 10), authed: make(chan struct{})}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()

	st := newStore(t)
	cfg := &Config{HAURL: srv.URL, HAToken: "tok", PublishSensors: true, Loc: time.UTC, Timeline: defaultTimeline}
	ha := NewHA(cfg, st)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ha.Run(ctx)
	rep := NewReporter(ha, st, cfg, nil)
	ha.OnPoint = func(string) { rep.Kick() }
	go rep.Run(ctx)

	select {
	case <-f.authed:
	case <-time.After(5 * time.Second):
		t.Fatal("never authenticated")
	}
	now := time.Now()
	f.send <- stateEvent("person.test", 52.53, 13.41, now)
	f.send <- stateEvent("sensor.ignored_with_latitude", 1, 1, now)
	f.send <- stateEvent("device_tracker.not_selected", 52.53, 13.41, now)

	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		tl, ok := f.posted["sensor.moonpebble_test_timeline"]
		_, ok2 := f.posted["binary_sensor.moonpebble_test_moving"]
		_, ok3 := f.posted["sensor.moonpebble_people"]
		f.mu.Unlock()
		if ok && ok2 && ok3 {
			attrs := tl["attributes"].(map[string]any)
			for _, k := range []string{"entries", "route", "place", "distance_m", "person"} {
				if _, has := attrs[k]; !has {
					t.Fatalf("timeline sensor lacks %q: %v", k, attrs)
				}
			}
			if attrs["person"] != "person.test" {
				t.Fatalf("person = %v", attrs["person"])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sensor never published")
		}
		time.Sleep(50 * time.Millisecond)
	}
	src, _ := st.Sources()
	if len(src) != 1 || src[0].Source != "person.test" || src[0].Count != 1 {
		t.Fatalf("sources = %+v", src)
	}
	if z := ha.Zones(); len(z) != 1 || z[0].Name != "Home" {
		t.Fatalf("zones = %+v", z)
	}
	if rep.Mode() != "rest" {
		t.Fatalf("entities mode = %s, want rest without a broker", rep.Mode())
	}
	if ha.Location().String() != "Europe/Berlin" {
		t.Fatalf("tz = %s", ha.Location())
	}

	n, err := ha.Backfill(ctx, 3)
	if err != nil || n != 6 {
		t.Fatalf("backfill = %d, %v", n, err)
	}

	// HTTP API smoke test against the same store.
	api := httptest.NewServer(NewServer(cfg, st, ha, nil))
	defer api.Close()
	for _, path := range []string{"/", "/app.js", "/api/config", "/api/sources", "/api/zones",
		"/api/day?date=" + now.Format("2006-01-02") + "&source=person.test",
		"/api/day?date=" + now.Format("2006-01-02") + "&user=1",
		"/api/calendar?month=" + now.Format("2006-01") + "&source=person.test",
		"/api/users", "/api/me", "/api/persons", "/api/sources/unassigned", "/api/formats",
		fmt.Sprintf("/api/points?from=0&to=%d&source=person.test", now.Unix()+10),
		"/api/export.geojson", "/api/imports"} {
		resp, err := http.Get(api.URL + path)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("GET %s: %v %v", path, err, resp.Status)
		}
		resp.Body.Close()
	}
}

func TestPersonStatusAndEvents(t *testing.T) {
	st := newStore(t)
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	for _, p := range sampleDay(day) {
		in.Add(p)
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	u, _ := st.User(1)
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}, {ID: "zone.work", Name: "Office", Lat: 52.545, Lon: 13.36, RadiusM: 150}}
	cfg := &Config{Timeline: defaultTimeline}
	calc := newStatusCalc(st, cfg, func() []Zone { return zones }, nil)

	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	work := calc.compute(*u, loc, at(12, 0))
	if work.Place != "Office" || work.Moving || work.PlaceSince != at(8, 14).Unix() || work.VisitsToday != 2 || work.TripsToday != 1 {
		t.Fatalf("at noon: %+v", work)
	}
	if work.Route == "" || len(work.Timeline) != 3 {
		t.Fatalf("route/timeline missing: %q %d", work.Route, len(work.Timeline))
	}
	driving := calc.compute(*u, loc, at(17, 8))
	if !driving.Moving || driving.Place != "" || driving.Mode != "cycling" {
		t.Fatalf("on the way home: %+v", driving)
	}

	// Events: Office -> moving -> Home.
	f := &fakeHA{posted: map[string]map[string]any{}, send: make(chan map[string]any), authed: make(chan struct{})}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	ha := NewHA(&Config{HAURL: srv.URL, HAToken: "tok", PublishSensors: true, Loc: loc}, st)
	r := NewReporter(ha, st, &Config{PublishSensors: true, Timeline: defaultTimeline}, nil)
	home := calc.compute(*u, loc, at(18, 0))
	for _, ps := range []PersonStatus{work, driving, home} {
		r.events(context.Background(), *u, ps)
	}
	f.mu.Lock()
	got := strings.Join(f.events, " ")
	f.mu.Unlock()
	if got != "moonpebble_departed:Office moonpebble_arrived:Home" {
		t.Fatalf("events = %q", got)
	}
}

func TestPolyline(t *testing.T) {
	// Google's documented example.
	got := encodePolyline([][2]float64{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}})
	if got != "_p~iF~ps|U_ulLnnqC_mqNvxq`@" {
		t.Fatalf("polyline = %s", got)
	}
	var track [][3]float64
	for i := 0; i <= 1000; i++ {
		track = append(track, [3]float64{float64(i), 52 + float64(i)*1e-5, 13})
	}
	if n := len(simplify(track, 15, 400)); n != 2 {
		t.Fatalf("a straight line should simplify to 2 points, got %d", n)
	}
}

func trackAt(start int64, step int64, n int, lat0, lon0, dLat, dLon float64, activity ...string) []Point {
	act := ""
	if len(activity) > 0 {
		act = activity[0]
	}
	out := make([]Point, n)
	for i := range out {
		out[i] = Point{TS: start + int64(i)*step, Lat: lat0 + float64(i)*dLat, Lon: lon0 + float64(i)*dLon, Activity: act}
	}
	return out
}

func TestDetectModes(t *testing.T) {
	cases := []struct {
		name string
		pts  []Point
		want string
	}{
		// ~5 km/h, a fix every 10 s with a little wandering.
		{"walk", wobble(trackAt(0, 10, 120, 52.5, 13.4, 0.00012, 0), 0.00004), "walking"},
		// ~60 km/h in town.
		{"drive", trackAt(0, 10, 120, 52.5, 13.4, 0.0015, 0), "driving"},
		// 150 km/h dead straight: rail.
		{"train", trackAt(0, 10, 200, 52.5, 13.4, 0.0037, 0.0001), "train"},
		// 800 km/h.
		{"flight", trackAt(0, 30, 120, 50, 5, 0.06, 0.02), "flying"},
		// Traffic-speed but the source says bus.
		{"bus hint", trackAt(0, 10, 120, 52.5, 13.4, 0.0009, 0, "IN_BUS"), "bus"},
		// Sparse Home Assistant reporting: 3 fixes over 20 minutes, 15 km.
		{"sparse", []Point{{TS: 0, Lat: 52.5, Lon: 13.4}, {TS: 600, Lat: 52.57, Lon: 13.4}, {TS: 1200, Lat: 52.635, Lon: 13.4}}, "driving"},
	}
	for _, c := range cases {
		segs := DetectSegments(c.pts)
		if got := dominantMode(segs); got != c.want {
			t.Errorf("%s: got %s (%+v), want %s", c.name, got, segs, c.want)
		}
	}
	// Walk to the station, then a train: two segments.
	mixed := append(wobble(trackAt(0, 10, 60, 52.5, 13.4, 0.00012, 0), 0.00004), trackAt(600, 10, 150, 52.5072, 13.4, 0.0037, 0.0001)...)
	segs := DetectSegments(mixed)
	var modes []string
	for _, s := range segs {
		modes = append(modes, s.Mode)
	}
	if got := strings.Join(modes, ","); !strings.HasPrefix(got, "walking") || !strings.HasSuffix(got, "train") {
		t.Errorf("walk then train: %s", got)
	}
}

func wobble(pts []Point, amp float64) []Point {
	for i := range pts {
		pts[i].Lon += amp * float64((i*7)%5-2)
	}
	return pts
}

func TestVisitReviews(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	at := func(h, m int) int64 { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix() }
	build := func(reviews ...VisitReview) DaySummary {
		d := BuildDay(sampleDay(day), nil, day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(48*time.Hour).Unix(), defaultTimeline, nil)
		applyReviews(&d, reviews)
		return d
	}
	shape := func(d DaySummary) string {
		var s []string
		for _, e := range d.Entries {
			s = append(s, e.Kind+"/"+e.Status)
		}
		return strings.Join(s, " ")
	}
	if got := shape(build()); got != "stay/suggested move/ stay/suggested move/ stay/suggested" {
		t.Fatalf("unreviewed: %s", got)
	}
	if got := shape(build(VisitReview{ID: 1, Start: at(8, 10), End: at(17, 0), Status: "confirmed"})); got != "stay/suggested move/ stay/confirmed move/ stay/suggested" {
		t.Fatalf("confirmed: %s", got)
	}
	declined := build(VisitReview{ID: 2, Start: at(8, 14), End: at(17, 0), Status: "declined"})
	if got := shape(declined); got != "stay/suggested move/ stay/suggested" {
		t.Fatalf("declined: %s", got)
	}
	if mv := declined.Entries[1]; mv.Start != at(8, 0) || mv.DistanceM < 8000 {
		t.Fatalf("declined stop should fold into one trip: %+v", mv)
	}
	merged := build(VisitReview{ID: 3, Start: at(8, 14), End: at(23, 59), Status: "merged"})
	if got := shape(merged); got != "stay/suggested move/ stay/confirmed" {
		t.Fatalf("merged: %s", got)
	}
	if merged.DistanceM > 5000 {
		t.Fatalf("merged day should drop the trip home: %.0f m", merged.DistanceM)
	}
}

func TestEditsTripsStats(t *testing.T) {
	st := newStore(t)
	loc := time.UTC
	in, _ := st.NewInserter()
	// Five ordinary days, then two days ~300 km away.
	base := time.Now().UTC().AddDate(0, 0, -10)
	base = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, loc)
	for d := 0; d < 7; d++ {
		day := base.AddDate(0, 0, d)
		for _, p := range sampleDay(day) {
			if d >= 5 {
				p.Lat += 2.7 // ~300 km north
			}
			p.Source = "person.test"
			in.Add(p)
		}
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	st.AddPlace("Home", 52.52, 13.405, 100)
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()
	call := func(method, path string, body any, out any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s %s: %v %s %s", method, path, err, resp.Status, b)
		}
		defer resp.Body.Close()
		if out != nil {
			json.NewDecoder(resp.Body).Decode(out)
		}
	}
	count := func() int64 { s, _ := st.Sources(); return s[0].Count }
	before := count()

	var pts [][4]float64
	call("GET", fmt.Sprintf("/api/points?from=%d&to=%d&user=1&ids=1", base.Unix(), base.AddDate(0, 0, 1).Unix()), nil, &pts)
	var del struct{ Edit, Deleted int64 }
	call("POST", "/api/points/delete", map[string]any{"ids": []int64{int64(pts[3][3]), int64(pts[4][3])}}, &del)
	if del.Deleted != 2 || count() != before-2 {
		t.Fatalf("delete: %+v, count %d", del, count())
	}
	call("PATCH", fmt.Sprintf("/api/points/%d", int64(pts[5][3])), map[string]float64{"lat": 1, "lon": 2}, nil)
	var edits []EditInfo
	call("GET", "/api/edits", nil, &edits)
	if len(edits) != 2 || edits[0].Kind != "move" {
		t.Fatalf("edits: %+v", edits)
	}
	call("POST", fmt.Sprintf("/api/edits/%d/undo", edits[1].ID), nil, nil)
	call("POST", fmt.Sprintf("/api/edits/%d/undo", edits[0].ID), nil, nil)
	if count() != before {
		t.Fatalf("undo should restore points: %d vs %d", count(), before)
	}
	var moved pointRow
	call("GET", fmt.Sprintf("/api/points/%d", int64(pts[5][3])), nil, &moved)
	if moved.Lat == 1 {
		t.Fatal("undo should move the point back")
	}

	var sugg []TripSuggestion
	call("GET", "/api/trips/suggest?user=1", nil, &sugg)
	if len(sugg) != 1 || sugg[0].Days != 2 || sugg[0].FarthestKm < 250 || sugg[0].Route == "" || sugg[0].Stops == nil {
		t.Fatalf("suggestions: %+v", sugg)
	}
	var trip Trip
	call("POST", "/api/trips", Trip{UserID: 1, Name: "North", Start: sugg[0].Start, End: sugg[0].End}, &trip)
	var detail struct {
		Trip   TripSummary `json:"trip"`
		Days   []TripDay   `json:"days"`
		Places []TripPlace `json:"places"`
	}
	call("GET", fmt.Sprintf("/api/trips/%d", trip.ID), nil, &detail)
	if detail.Trip.Days != 2 || len(detail.Days) != 2 || detail.Trip.DistanceM < 10000 || detail.Trip.Route == "" {
		t.Fatalf("trip detail: %+v", detail.Trip)
	}
	call("GET", "/api/trips/suggest?user=1", nil, &sugg)
	if len(sugg) != 0 {
		t.Fatalf("saved trip should not be suggested again: %+v", sugg)
	}

	var stats Stats
	call("GET", fmt.Sprintf("/api/stats?user=1&year=%d", base.Year()), nil, &stats)
	if stats.Totals["days"] < 7 || stats.Totals["distance_m"] < 50000 || len(stats.Modes) == 0 || stats.Totals["trips"] != 1 {
		t.Fatalf("stats totals: %+v modes %+v", stats.Totals, stats.Modes)
	}
	if len(stats.Places) == 0 || stats.Places[0].Name != "Home" || stats.Shares["home"] == 0 {
		t.Fatalf("stats places: %+v shares %+v", stats.Places, stats.Shares)
	}
}

// Someone home since last night is home since last night, not since the midnight the day is cut at.
func TestPersonStatusSinceReachesBackThroughMidnight(t *testing.T) {
	st := newStore(t)
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 2, 0, 0, 0, 0, loc)
	first := day.Add(-3 * time.Hour) // 9 PM the evening before
	in, _ := st.NewInserter()
	for m := 0; m <= 8*60; m += 10 {
		a := 10.0
		in.Add(Point{TS: first.Add(time.Duration(m) * time.Minute).Unix(), Lat: 52.52, Lon: 13.405, Acc: &a, Source: "person.test"})
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	u, _ := st.User(1)
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	calc := newStatusCalc(st, &Config{Timeline: defaultTimeline}, func() []Zone { return zones }, nil)
	got := calc.compute(*u, loc, day.Add(3*time.Hour))
	if got.Place != "Home" || got.PlaceSince != first.Unix() {
		t.Fatalf("place %q since %v, want Home since %v", got.Place, time.Unix(got.PlaceSince, 0).In(loc), first)
	}
}
