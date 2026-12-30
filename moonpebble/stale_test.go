package main

import (
	"slices"
	"testing"
	"time"
)

func TestCachedFixOnReconnect(t *testing.T) {
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	origin := Point{TS: day.Unix() + 3600, Lat: 1, Lon: 1}
	duplicate := origin
	duplicate.TS += 8 * 3600
	arrival := Point{TS: duplicate.TS + 600, Lat: 1, Lon: 58}
	second := arrival
	second.TS += 1200
	d := daysOf(t, []Point{origin, duplicate, arrival, second}, time.UTC, day, 1)[0]
	legs := moves(d)
	if len(legs) != 1 || legs[0].Mode != "flying" || !legs[0].Estimated ||
		legs[0].Start != origin.TS || legs[0].End != arrival.TS || d.DistanceM != legs[0].DistanceM {
		t.Fatalf("unexpected reconstructed journey: %+v", legs)
	}
}

func TestRetrospectiveFlight(t *testing.T) {
	for _, gap := range []int64{240, 300, 600, 1200} {
		// A short approach, a single departure fix, reconnects, then landing.
		pts := []Point{{TS: 100, Lat: 1, Lon: 0.99}, {TS: 1000, Lat: 1, Lon: 1},
			{TS: 30400 - gap - 30, Lat: 1, Lon: 1}, {TS: 30400 - gap, Lat: 1, Lon: 1.000001},
			{TS: 30400, Lat: 1, Lon: 60}, {TS: 31600, Lat: 1, Lon: 60}}
		before := slices.Clone(pts)
		day := BuildDay(pts, nil, 1, 40000, 40000, defaultTimeline, nil)
		if !slices.Equal(pts, before) || day.Points != len(pts) || len(day.Track) != 4 {
			t.Fatalf("gap %d: raw or derived points incorrect", gap)
		}
		legs := moves(day)
		if len(legs) != 2 {
			t.Fatalf("gap %d: got %d moves", gap, len(legs))
		}
		f := legs[1]
		if f.Start != 1000 || f.End != 30400 || !f.Estimated || f.TimeUncertain || f.Mode != "flying" || f.AvgKmh < 790 || f.MaxKmh > 820 || len(f.Segments) != 1 || f.Segments[0].Mode != "flying" {
			t.Fatalf("gap %d: %+v", gap, f)
		}
	}
}

func TestUnresolvedJumpHasNoSpeed(t *testing.T) {
	pts := []Point{{TS: 100, Lat: 1, Lon: 1}, {TS: 700, Lat: 1, Lon: 60}, {TS: 1900, Lat: 1, Lon: 60}}
	legs := moves(BuildDay(pts, nil, 1, 4000, 4000, defaultTimeline, nil))
	if len(legs) != 1 {
		t.Fatalf("got %d moves", len(legs))
	}
	f := legs[0]
	if !f.TimeUncertain || f.Estimated || f.Mode != "unknown" || f.AvgKmh != 0 || f.MaxKmh != 0 || f.DistanceM < 6000000 || len(f.Segments) != 1 || f.Segments[0].MaxKmh != 0 || f.Segments[0].Mode != "unknown" {
		t.Fatalf("%+v", f)
	}
}

func TestRecoveryPreservesCredibleWait(t *testing.T) {
	pts := []Point{{TS: 100, Lat: 1, Lon: 1}, {TS: 10000, Lat: 1, Lon: 1}, {TS: 39400, Lat: 1, Lon: 60}}
	track, flags := recoverDepartures(slices.Clone(pts))
	if !slices.Equal(track, pts) || len(flags) != 0 {
		t.Fatal("credible departure changed")
	}
	pts[1].TS = 39000
	pts[1].Source = "different device"
	track, flags = recoverDepartures(slices.Clone(pts))
	if !slices.Equal(track, pts) || flags[1] {
		t.Fatal("combined devices")
	}
}
