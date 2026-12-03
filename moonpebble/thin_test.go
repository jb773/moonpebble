package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A track as a 30-second tracker writes it: the same position over and over while still.
func trackJSON(pts [][3]float64) string {
	var b strings.Builder
	b.WriteString(`{"type":"FeatureCollection","features":[`)
	for i, p := range pts {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"type":"Feature","geometry":{"type":"Point","coordinates":[%.7f,%.7f]},"properties":{"timestamp":%d}}`, p[2], p[1], int64(p[0]))
	}
	b.WriteString("]}")
	return b.String()
}

func TestRepeatedPositionsAreSkipped(t *testing.T) {
	t0 := 1_700_000_000.0
	var pts [][3]float64
	at := func(i int, lat, lon float64) { pts = append(pts, [3]float64{t0 + float64(i*30), lat, lon}) }
	for i := 0; i < 20; i++ { // 10 minutes still at home
		at(i, 52.5200, 13.4050)
	}
	at(20, 52.5210, 13.4050) // leaves
	at(21, 52.5220, 13.4050)
	for i := 22; i < 40; i++ { // still again, at the office
		at(i, 52.5400, 13.3600)
	}
	at(40, 52.5400+0.00003, 13.3600) // about 3 m away: that is movement, not a repeat

	file := writeTemp(t, "day.geojson", trackJSON(pts))
	st := newStore(t)
	res, err := ImportFileWith(st, file, "day.geojson", "import:thin", ImportOptions{Thin: true})
	if err != nil {
		t.Fatal(err)
	}
	// home: first + last, two moves, office: first + last of the still run, then the 3 m step.
	// (the office run's last is kept when the 3 m step ends it)
	var kept []int64
	st.Points([]string{"import:thin"}, 0, 1<<40, func(p Point) { kept = append(kept, p.TS) })
	if len(kept) != 7 {
		t.Fatalf("kept %d points %v, want 7 (home first/last, 2 moves, office first/last, the 3 m step)", len(kept), kept)
	}
	if res.Points != 7 || res.Repeats != int64(len(pts)-7) {
		t.Fatalf("result: %+v", res)
	}
	// The visit still starts and ends at the right moments.
	first, last := int64(t0), int64(t0)+19*30
	if kept[0] != first || kept[1] != last {
		t.Fatalf("home period should keep its first and last: %v", kept)
	}

	// Switched off, nothing is dropped.
	all, _ := ImportFileWith(newStore(t), file, "day.geojson", "import:raw", ImportOptions{Thin: false})
	if all.Points != int64(len(pts)) || all.Repeats != 0 {
		t.Fatalf("unthinned: %+v", all)
	}
}

// The timeline of a thinned day matches the day as the tracker wrote it.
func TestThinnedDayGivesTheSameVisits(t *testing.T) {
	loc, _ := time.LoadLocation("UTC")
	day := time.Date(2026, 3, 2, 0, 0, 0, 0, loc)
	var pts [][3]float64
	ts := float64(day.Unix())
	for i := 0; i < 2880; i++ {
		sec := float64(i * 30)
		lat, lon := 52.5200, 13.4050 // home
		switch {
		case sec >= 8*3600 && sec < 8*3600+20*60: // drive to the office
			f := (sec - 8*3600) / (20 * 60)
			lat, lon = 52.5200+0.0250*f, 13.4050-0.0450*f
		case sec >= 8*3600+20*60 && sec < 17*3600:
			lat, lon = 52.5450, 13.3600
		case sec >= 17*3600 && sec < 17*3600+20*60: // and back
			f := (sec - 17*3600) / (20 * 60)
			lat, lon = 52.5450-0.0250*f, 13.3600+0.0450*f
		}
		pts = append(pts, [3]float64{ts + sec, lat, lon})
	}
	file := writeTemp(t, "full.geojson", trackJSON(pts))
	build := func(thin bool) DaySummary {
		st := newStore(t)
		ImportFileWith(st, file, "full.geojson", "import:x", ImportOptions{Thin: thin})
		return BuildDay(loadAll(st), nil, day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(24*time.Hour).Unix(), defaultTimeline, nil)
	}
	raw, thin := build(false), build(true)
	if len(thin.Track) >= len(raw.Track)/4 {
		t.Fatalf("thinning kept %d of %d points", len(thin.Track), len(raw.Track))
	}
	shape := func(d DaySummary) string {
		var s []string
		for _, e := range d.Entries {
			s = append(s, fmt.Sprintf("%s %d-%d", e.Kind, e.Start/60, e.End/60))
		}
		return strings.Join(s, " | ")
	}
	if shape(raw) != shape(thin) {
		t.Fatalf("visits differ\n raw:  %s\n thin: %s", shape(raw), shape(thin))
	}
	if d := raw.DistanceM - thin.DistanceM; d > 50 || d < -50 {
		t.Fatalf("distance differs: %v vs %v", raw.DistanceM, thin.DistanceM)
	}
}

func loadAll(st *Store) []Point {
	var out []Point
	st.Points([]string{"import:x"}, 0, 1<<40, func(p Point) { out = append(out, p) })
	return out
}
