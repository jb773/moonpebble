package main

import (
	"testing"
	"time"
)

// A phone at home reports a spot 100 m away with 49 m of doubt for three minutes, then comes back.
// Home Assistant never left the zone, and neither should the timeline: one stay, no trip.
func TestWobbleWithDoubtIsNotATrip(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, loc)
	acc := func(v float64) *float64 { return &v }
	var pts []Point
	add := func(minute int, lat, lon, a float64) {
		pts = append(pts, Point{TS: day.Add(time.Duration(minute) * time.Minute).Unix(), Lat: lat, Lon: lon, Acc: acc(a)})
	}
	for m := 0; m < 120; m += 1 {
		add(m, 52.52000, 13.40500, 11)
	}
	for m := 120; m < 126; m += 1 { // the wobble
		add(m, 52.52040, 13.40650, 49)
	}
	for m := 126; m < 240; m += 1 {
		add(m, 52.52005, 13.40502, 4)
	}
	d := BuildDay(pts, nil, day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(5*time.Hour).Unix(), defaultTimeline, nil)
	stays, moves := 0, 0
	for _, e := range d.Entries {
		if e.Kind == "stay" {
			stays++
		} else {
			moves++
		}
	}
	if stays != 1 || moves != 0 {
		t.Fatalf("want one stay and no trip, got %d stays, %d moves: %+v", stays, moves, d.Entries)
	}
}
