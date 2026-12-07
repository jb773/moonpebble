package main

import "testing"

// A short drive to the shop, recorded by a phone that reports every few minutes (8 fixes in 16 minutes): the
// average speeds between fixes are those of a bike (the waiting is in them), but the phone itself said
// 14 m/s at one fix. One good reading of that kind must keep both legs from being called cycling.
func TestSparseDriveWithOneReportedSpeedIsDriving(t *testing.T) {
	raw := [][5]float64{
		{1796513561, 35.02007, -80.83680, 17, 0},
		{1796513608, 35.02127, -80.83764, 13, 0},
		{1796513802, 35.02366, -80.84358, 3, 14},
		{1796514034, 35.02416, -80.84809, 17, 0},
		{1796514337, 35.02366, -80.84790, 49, 0},
		{1796514480, 35.02038, -80.83702, 32, 0},
		{1796514493, 35.02014, -80.83675, 4, 0},
		{1796514500, 35.02009, -80.83678, 11, 0},
	}
	var pts []Point
	for _, r := range raw {
		acc, v := r[3], r[4]
		pts = append(pts, Point{TS: int64(r[0]), Lat: r[1], Lon: r[2], Acc: &acc, Speed: &v})
	}
	segs := DetectSegments(pts)
	if len(segs) == 0 {
		t.Fatal("no segments")
	}
	for _, s := range segs {
		if s.Mode != "driving" {
			t.Errorf("%s segment %d-%d should be driving: %+v", s.Mode, s.Start, s.End, segs)
		}
	}
	top := 0.0
	for _, s := range segs {
		top = max(top, s.MaxKmh)
	}
	if top < 45 {
		t.Errorf("the phone's own 50 km/h reading should be the leg's top speed, got %.1f", top)
	}
}
