package main

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// A train with patchy service: the phone reports in bursts of fixes from the same spot, then says nothing for
// minutes, then another burst a few kilometres on. The bursts look like standing still; the jumps between them
// are the train.
func patchyTrain(speedKmh float64) (pts []Point, pathM float64) {
	t, lat := int64(1_700_000_000), 52.0
	mPerDeg := 111320.0
	for c := 0; c < 14; c++ {
		for k := 0; k < 4; k++ {
			pts = append(pts, Point{TS: t + int64(k), Lat: lat, Lon: 13.0})
		}
		gap := int64(236)
		if c%5 == 4 {
			gap = 520 // out of range for long enough to break the chain
		}
		step := speedKmh / 3.6 * float64(gap+3)
		lat += step / mPerDeg
		pathM += step
		t += gap + 3
	}
	return pts, pathM
}

func TestPatchyServiceIsNotStandingStill(t *testing.T) {
	pts, path := patchyTrain(100)
	segs := DetectSegments(pts)
	var covered float64
	for _, s := range segs {
		covered += s.DistanceM
		if s.Mode == "stationary" && s.DistanceM > 1000 {
			t.Errorf("stationary for %.1f km: %+v", s.DistanceM/1000, s)
		}
		if (s.Mode == "walking" || s.Mode == "cycling" || s.Mode == "running") && s.AvgKmh > 25 {
			t.Errorf("%s at %.0f km/h: %+v", s.Mode, s.AvgKmh, s)
		}
	}
	if m := dominantMode(segs); m != "train" && m != "driving" {
		t.Errorf("dominant mode %s: %+v", m, segs)
	}
	if covered < path*0.9 {
		t.Errorf("segments cover %.0f of %.0f m (%s)", covered, path, fmt.Sprint(segs))
	}
	_ = math.Pi
}

func TestEveryModeHasAPlausibleSpeed(t *testing.T) {
	// Whatever the fixes look like, a stretch averaging train speed is never labeled walking or standing still.
	for _, kmh := range []float64{30, 60, 100, 160} {
		pts, _ := patchyTrain(kmh)
		for _, s := range DetectSegments(pts) {
			if s.End-s.Start >= 120 && s.AvgKmh > 25 && (s.Mode == "walking" || s.Mode == "stationary" || s.Mode == "running") {
				t.Errorf("%v km/h: %+v", kmh, s)
			}
		}
	}
}

func TestFixPlausibility(t *testing.T) {
	rows := func(ts ...int64) []mrow {
		var r []mrow
		for _, x := range ts {
			r = append(r, mrow{ts: x, lat: 52 + float64(x)*0.0002, lon: 13})
		}
		return r
	}
	// Walking at 45 km/h for ten minutes is not walking.
	got := fixPlausibility(nil, []Segment{{Mode: "walking", Start: 0, End: 600, DistanceM: 7500, AvgKmh: 45}})
	if got[0].Mode != "driving" {
		t.Errorf("walking at 45 km/h became %s", got[0].Mode)
	}
	// A real walk stays one, and so does a short glitchy stretch.
	got = fixPlausibility(nil, []Segment{{Mode: "walking", Start: 0, End: 600, DistanceM: 800, AvgKmh: 4.8}, {Mode: "walking", Start: 700, End: 730, DistanceM: 400, AvgKmh: 48}})
	if got[0].Mode != "walking" || got[1].Mode != "walking" {
		t.Errorf("walks changed: %+v", got)
	}
	// 4 km covered while the phone said nothing, between two train stretches: more train.
	r := rows(0, 100, 200, 300, 400)
	r[3].lat = r[2].lat + 0.045
	r[4].lat = r[3].lat + 0.001
	segs := []Segment{{Mode: "train", Start: 0, End: 200, DistanceM: 5000, AvgKmh: 90}, {Mode: "train", Start: 300, End: 400, DistanceM: 100, AvgKmh: 3}}
	got = fixPlausibility(r, segs)
	if len(got) != 1 || got[0].Mode != "train" || got[0].DistanceM < 9000 {
		t.Errorf("gap not bridged into the train: %+v", got)
	}
}

func TestDominantModeBeatsTheStopwatchWhenTheSpeedIsImpossible(t *testing.T) {
	// 7 min walking, 3 min driving and 46 min "standing still" that covered 45 km: by time it is walking, but
	// nobody walks 50 km/h, so the ground covered decides.
	segs := []Segment{
		{Mode: "walking", Start: 0, End: 420, DistanceM: 700},
		{Mode: "driving", Start: 420, End: 600, DistanceM: 1100},
		{Mode: "stationary", Start: 600, End: 3360, DistanceM: 45000},
	}
	if got := dominantMode(segs); got != "driving" {
		t.Errorf("got %s", got)
	}
	if got := dominantMode([]Segment{{Mode: "walking", Start: 0, End: 3600, DistanceM: 4000}, {Mode: "driving", Start: 3600, End: 3700, DistanceM: 900}}); got != "walking" {
		t.Errorf("a walk with a short ride became %s", got)
	}
}

// A drive recorded with big holes: the peak speed shown for it can't be lower than its average.
func TestMaxSpeedIsNeverBelowTheAverage(t *testing.T) {
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) int64 { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix() }
	pts := []Point{
		{TS: at(8, 0), Lat: 52.0, Lon: 13.0}, {TS: at(8, 5), Lat: 52.0, Lon: 13.0}, {TS: at(8, 10), Lat: 52.0, Lon: 13.0},
		{TS: at(8, 40), Lat: 52.30, Lon: 13.0}, // 33 km in half an hour with nothing recorded between
		{TS: at(9, 30), Lat: 52.6, Lon: 13.0},  // and again
		{TS: at(9, 35), Lat: 52.6, Lon: 13.0}, {TS: at(9, 40), Lat: 52.6, Lon: 13.0}, {TS: at(9, 45), Lat: 52.6, Lon: 13.0},
	}
	end := day.Add(24 * time.Hour).Unix()
	d := BuildDay(pts, nil, day.Unix(), end, end, defaultTimeline, nil)
	moves := 0
	for _, e := range d.Entries {
		if e.Kind != "move" {
			continue
		}
		moves++
		if e.MaxKmh < e.AvgKmh {
			t.Errorf("max %.1f below average %.1f km/h: %+v", e.MaxKmh, e.AvgKmh, e)
		}
		for _, s := range e.Segments {
			if s.MaxKmh < s.AvgKmh {
				t.Errorf("segment max %.1f below average %.1f", s.MaxKmh, s.AvgKmh)
			}
		}
	}
	if moves == 0 {
		t.Fatalf("no move: %+v", d.Entries)
	}
}

// The phone said "in a vehicle" the whole way; the slow start in town is not a bike ride.
func TestVehicleHintBeatsCycling(t *testing.T) {
	var pts []Point
	for i := 0; i < 80; i++ { // ~22 km/h, then ~60 km/h
		step := 0.00006 * 9
		if i > 30 {
			step = 0.00006 * 25
		}
		lat := 52.0
		if i > 0 {
			lat = pts[i-1].Lat + step
		}
		pts = append(pts, Point{TS: 1_700_000_000 + int64(i)*10, Lat: lat, Lon: 13.0, Activity: "IN_VEHICLE"})
	}
	for _, s := range DetectSegments(pts) {
		if s.Mode == "cycling" || s.Mode == "walking" {
			t.Errorf("%s despite IN_VEHICLE: %+v", s.Mode, s)
		}
	}
}
