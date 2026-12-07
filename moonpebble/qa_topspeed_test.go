package main

import (
	"testing"
	"time"
)

// Real fixes of a drive on a phone that reports every few minutes and delivers positions late: two fixes 70 s
// apart are 5.3 km apart (273 km/h from the positions), and the phone said 27 m/s (97 km/h) at the second.
// The top speed shown must be the one the phone reported, not a speed made of late timestamps.
func TestTopSpeedIsNotMadeOfLateTimestamps(t *testing.T) {
	raw := [][5]float64{ // ts, lat, lon, accuracy, speed m/s
		{1796496222, 35.11282, -80.72253, 36, 0},
		{1796496569, 35.11283, -80.72255, 20, 0},
		{1796497784, 35.103677, -80.710356, 3, 10},
		{1796497854, 35.068467, -80.749679, 3, 27},
		{1796498144, 35.052247, -80.772273, 17, 0},
		{1796498261, 35.052303, -80.772557, 6, 4},
		{1796498504, 35.036208, -80.796375, 27, 0},
		{1796498745, 35.031115, -80.818539, 23, 0},
		{1796498985, 35.023688, -80.843307, 15, 0},
		{1796499055, 35.020401, -80.849455, 3, 0},
		{1796499300, 35.020401, -80.849455, 3, 0},
		{1796499700, 35.020401, -80.849455, 3, 0},
		{1796500200, 35.020401, -80.849455, 3, 0},
	}
	var pts []Point
	for _, r := range raw {
		acc, v := r[3], r[4]
		pts = append(pts, Point{TS: int64(r[0]), Lat: r[1], Lon: r[2], Acc: &acc, Speed: &v})
	}
	est := time.FixedZone("EST", -5*3600)
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, est).Unix()
	sum := BuildDay(pts, nil, day, day+86400, day+86400, defaultTimeline, nil)
	found := false
	for _, e := range sum.Entries {
		if e.Kind != "move" {
			continue
		}
		found = true
		if e.MaxKmh < 90 || e.MaxKmh > 110 {
			t.Errorf("top speed %.1f km/h, want the phone's 97", e.MaxKmh)
		}
		for _, s := range e.Segments {
			if s.MaxKmh > e.MaxKmh {
				t.Errorf("leg top speed %.1f above the journey's %.1f", s.MaxKmh, e.MaxKmh)
			}
		}
	}
	if !found {
		t.Fatal("no journey")
	}
}
