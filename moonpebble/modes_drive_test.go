package main

import "testing"

// A real drive (Home Assistant, Android companion app; positions moved elsewhere): parked, a 9-minute silence
// that ends on the highway at 27 m/s, a 10-minute stop, then out of a lot and back onto a main road. The phone
// reports whole m/s and often 0 or 1 while driving. It was labeled cycling: the silence was bridged at its
// 21 km/h average, the fastest fixes at the end fell after the last window, and after the stop the slow
// pull-out read as a bike.
func realDriveWithStop() []Point {
	rows := [][5]float64{
		{0, 35.6130707, 19.2776692, 15, 0},
		{543, 35.5864616, 19.2656166, 3, 27},
		{785, 35.5616111, 19.2270309, 48, 0},
		{863, 35.5614447, 19.2256788, 3, 1},
		{955, 35.5616181, 19.2258122, 20, 0},
		{1201, 35.5616538, 19.2257848, 23, 0},
		{1437, 35.5615920, 19.2258159, 24, 0},
		{1461, 35.5612137, 19.2262912, 3, 0},
		{1489, 35.5619576, 19.2272677, 3, 1},
		{1516, 35.5628346, 19.2284633, 3, 6},
		{1543, 35.5630803, 19.2298162, 3, 0},
		{1570, 35.5611546, 19.2300533, 3, 0},
		{1631, 35.5568343, 19.2301765, 3, 14},
		{1681, 35.5543976, 19.2266619, 3, 11},
		{1727, 35.5533355, 19.2260509, 3, 4},
	}
	var pts []Point
	for _, r := range rows {
		acc, v := r[3], r[4]
		pts = append(pts, Point{TS: 1_796_000_000 + int64(r[0]), Lat: r[1], Lon: r[2], Acc: &acc, Speed: &v})
	}
	return pts
}

func TestRealDriveIsNotCycling(t *testing.T) {
	segs := DetectSegments(realDriveWithStop())
	for _, s := range segs {
		if s.Mode != "driving" && s.Mode != "stationary" {
			t.Errorf("segment %s: %+v", s.Mode, s)
		}
	}
	if m := dominantMode(segs); m != "driving" {
		t.Errorf("dominant mode %s: %+v", m, segs)
	}
}

func TestBikeHintKeepsCyclingNextToADrive(t *testing.T) {
	pts := realDriveWithStop()
	for i := 7; i < len(pts); i++ { // the phone said it was on a bike after the stop
		pts[i].Activity = "ON_BICYCLE"
	}
	rows := prepRows(pts)
	segs := vehicleContinuity(rows, []Segment{
		{Mode: "driving", Start: pts[0].TS, End: pts[2].TS, DistanceM: 7600},
		{Mode: "stationary", Start: pts[3].TS, End: pts[6].TS},
		{Mode: "cycling", Start: pts[7].TS, End: pts[14].TS, DistanceM: 1700},
	}, nil)
	if segs[len(segs)-1].Mode != "cycling" {
		t.Errorf("hinted bike ride relabeled: %+v", segs)
	}
	// Without the hint it is the car.
	segs = vehicleContinuity(prepRows(realDriveWithStop()), []Segment{
		{Mode: "driving", Start: pts[0].TS, End: pts[2].TS, DistanceM: 7600},
		{Mode: "stationary", Start: pts[3].TS, End: pts[6].TS},
		{Mode: "cycling", Start: pts[7].TS, End: pts[14].TS, DistanceM: 1700},
	}, nil)
	if segs[len(segs)-1].Mode != "driving" {
		t.Errorf("cycling after a stop in a drive kept: %+v", segs)
	}
	// A ride longer than the drive next to it is left alone (drove to the trailhead, rode from there).
	segs = vehicleContinuity(nil, []Segment{
		{Mode: "driving", Start: 0, End: 300, DistanceM: 2000},
		{Mode: "cycling", Start: 300, End: 3000, DistanceM: 15000},
	}, nil)
	if segs[1].Mode != "cycling" {
		t.Errorf("long ride relabeled: %+v", segs)
	}
}

func TestStaleLowReportedSpeedIsIgnored(t *testing.T) {
	// 121 m in 28 s is 15.6 km/h; a reported 1 m/s is stale. 124 m in 78 s with 1 m/s reported is believable.
	one := 1.0
	acc := 3.0
	r := mrow{hasPrev: true, dt: 28, dist: 121, velocity: &one, acc: &acc}
	resolveSpeed(&r, nil)
	if kmh := r.speed * 3.6; kmh < 15 || kmh > 16 {
		t.Errorf("stale 1 m/s kept: %.1f km/h", kmh)
	}
	r = mrow{hasPrev: true, dt: 78, dist: 124, velocity: &one, acc: &acc}
	resolveSpeed(&r, nil)
	if r.speed != 1 {
		t.Errorf("plausible reported speed replaced: %.2f m/s", r.speed)
	}
}

func TestLastWindowReachesLastFix(t *testing.T) {
	var rows []mrow
	for i := 0; i < 20; i++ {
		rows = append(rows, mrow{ts: int64(i * 27), speed: float64(i), speedValid: true, hasPrev: i > 0, dt: 27})
	}
	ws := chainWindows(rows)
	if last := ws[len(ws)-1]; last.end <= rows[len(rows)-1].ts {
		t.Errorf("last window ends %d, before the last fix at %d", last.end, rows[len(rows)-1].ts)
	}
}
