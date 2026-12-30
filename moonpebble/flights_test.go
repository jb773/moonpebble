package main

import (
	"math"
	"testing"
	"time"
)

func TestContinuousFlightWithRepeatedPositions(t *testing.T) {
	// A slow climb, delayed reports at cruise, a turn and a slower descent.
	// The short interval after the first repeat is impossible even after recovery.
	var pts []Point
	for _, sample := range []struct {
		sec int64
		lon float64
	}{
		{100, 1}, {1000, 1}, {4000, 3.6}, {4180, 3.6}, {4210, 4.3},
		{4240, 4.3}, {4270, 4.42}, {4300, 4.5}, {4570, 4.5}, {4600, 5.1},
		{5770, 5.1}, {5800, 7.5}, {6070, 7.5}, {6100, 8}, {6700, 7.7}, {7600, 7.7},
	} {
		pts = append(pts, Point{TS: sample.sec, Lat: 2, Lon: sample.lon})
	}
	d := BuildDay(pts, nil, 1, 9000, 9000, defaultTimeline, nil)
	m := moves(d)
	if len(m) != 1 || m[0].Mode != "flying" || !m[0].Estimated || m[0].Start != 1000 || m[0].End != 6700 || len(m[0].Segments) != 1 {
		t.Fatalf("fragmented flight: %+v", m)
	}
	var want float64
	for i, p := range pts[1:] {
		want += haversine(pts[i].Lat, pts[i].Lon, p.Lat, p.Lon)
	}
	if d.DistanceM != math.Round(want) || m[0].DistanceM != d.DistanceM || m[0].Segments[0].DistanceM != d.DistanceM {
		t.Fatalf("path %.1f, day %.1f, move %+v", want, d.DistanceM, m[0])
	}
}

func TestOvernightFlightCountedOnce(t *testing.T) {
	invalidateHistory()
	defer invalidateHistory()
	st := newStore(t)
	day := time.Date(2025, 5, 5, 0, 0, 0, 0, time.UTC)
	at := func(hour int, lon float64) Point {
		return Point{TS: day.Add(time.Duration(hour) * time.Hour).Unix(), Lat: 2, Lon: lon, Source: "person.air"}
	}
	in, _ := st.NewInserter()
	for _, p := range []Point{at(16, 1), at(18, 1), at(26, 57), at(27, 57)} {
		in.Add(p)
	}
	in.Close()
	id, err := st.CreateUser("Air", "person.air", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := st.User(id)
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir()}, st, nil, nil)
	read := func(offset int) DaySummary {
		return cachedUserDay(st, *u, day.AddDate(0, 0, offset), time.UTC, defaultTimeline, nil)
	}
	b, a := read(1), read(0)
	want := math.Round(haversine(2, 1, 2, 57))
	m := moves(a)
	if len(m) != 1 || m[0].Mode != "flying" || !m[0].Estimated || m[0].Start != at(18, 1).TS || m[0].End != at(26, 57).TS || a.Entries[0].End != m[0].Start {
		t.Fatalf("departure: %+v", a.Entries)
	}
	if b.FlightUntil != m[0].End || len(moves(b)) != 0 || b.Entries[0].Start != b.FlightUntil || a.DistanceM != want || b.DistanceM != 0 {
		t.Fatalf("arrival: %+v", b)
	}
	trip, _, _ := s.summarize(Trip{UserID: id, Start: day.Unix(), End: day.AddDate(0, 0, 2).Unix()}, true)
	if trip.DistanceM != want || trip.Modes["flying"] != want {
		t.Fatalf("trip %.0f modes %v want %.0f", trip.DistanceM, trip.Modes, want)
	}
	stats := s.computeStats(*u, 2025)
	if len(stats.Modes) != 1 || stats.Modes[0].DistanceM != want || stats.Shares["moving"] != 8*3600 || stats.Shares["untracked"] != 16*3600 {
		t.Fatalf("stats: %+v %v", stats.Modes, stats.Shares)
	}
	earlier := buildDayUntil(st, u.AllSources(), day, time.UTC, defaultTimeline, nil, nil, day.Add(25*time.Hour))
	if len(moves(earlier)) != 0 {
		t.Fatal("used future arrival")
	}
}
