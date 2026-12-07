package main

import "math"

// The last pass over a journey's segments, so that what the timeline, the trip page and Stats add up per mode
// is the journey's distance (every metre in exactly one segment), a stretch is not called a flight for a hop
// across town, and one drive is one leg, not ten "Driving" legs in a row.

// minFlightM is the shortest a flight can be. Shorter than this, a very fast stretch is a position that jumped
// (the phone woke up somewhere else), not a plane.
const minFlightM = 50_000.0

// stopGapS is the shortest gap between two legs that reads as a stop (the timeline shows "stop · 4m" from
// this long). Legs of one mode closer than this are one leg.
const stopGapS = 240

// sliverS is how long a stretch in another mode, between two legs of the same mode, can be and still be part
// of them: a car waiting at a light, the phone thinking the car was a bike for a minute.
const sliverS = 120

// groundMode is the likeliest mode, other than flying, for a stretch known by its average speed; "unknown" for
// one faster than anything on the ground (a jump of the position).
func groundMode(avgKmh float64) string {
	if avgKmh > 250 {
		return "unknown"
	}
	w := mwindow{p50: avgKmh, p95: avgKmh * 1.15, sparse: true, hints: map[string]float64{}}
	best, bestV := "", math.Inf(-1)
	for m, v := range emissions(w) {
		if m == "stationary" || m == "flying" || (modeCapKmh[m] > 0 && avgKmh > modeCapKmh[m]) {
			continue
		}
		if v > bestV || v == bestV && m < best {
			best, bestV = m, v
		}
	}
	if best == "" {
		return "unknown"
	}
	return best
}

// finishSegments makes a journey's segments add up and reads them the way a person would. track is the
// journey's speed track (speedTrack), start and end its times.
func finishSegments(track []Point, segs []Segment, start, end int64) []Segment {
	if len(track) < 2 {
		return segs
	}
	if len(segs) == 0 {
		// Nothing could be read from the fixes: still a journey, with its distance.
		d := 0.0
		for k := 0; k+1 < len(track); k++ {
			d += haversine(track[k].Lat, track[k].Lon, track[k+1].Lat, track[k+1].Lon)
		}
		a, b := track[0].TS, track[len(track)-1].TS
		if d <= 0 || b <= a {
			return segs
		}
		avg := d / float64(b-a) * 3.6
		m := groundMode(avg)
		if avg > 250 && d >= minFlightM && !modeDisabled("flying") {
			m = "flying"
		}
		return []Segment{{Mode: m, Start: a, End: b, DistanceM: math.Round(d), AvgKmh: math.Round(avg*10) / 10, MaxKmh: math.Round(avg*10) / 10}}
	}
	segs = append([]Segment(nil), segs...)

	// Every step of the track belongs to one segment: the one it overlaps most, else the nearest in time. Steps
	// across the edge of two segments, or in a gap between them, used to belong to none, and their distance
	// went missing from the totals per mode.
	dist := make([]float64, len(segs))
	for k := 0; k+1 < len(track); k++ {
		a, b := track[k], track[k+1]
		step := haversine(a.Lat, a.Lon, b.Lat, b.Lon)
		if step == 0 {
			continue
		}
		best, bestOv, bestGap := 0, int64(-1), int64(math.MaxInt64)
		for i, s := range segs {
			ov := overlap(a.TS, b.TS, s.Start, s.End)
			gap := int64(0)
			if s.End < a.TS {
				gap = a.TS - s.End
			} else if s.Start > b.TS {
				gap = s.Start - b.TS
			}
			if ov > bestOv || ov == bestOv && ov == 0 && gap < bestGap {
				best, bestOv, bestGap = i, ov, gap
			}
		}
		dist[best] += step
	}
	for i := range segs {
		segs[i].DistanceM = dist[i]
	}

	// A flight across town is not one.
	for i := range segs {
		s := &segs[i]
		if s.Mode == "flying" && s.DistanceM < minFlightM {
			s.Mode = groundMode(kmh(s.DistanceM, s.End-s.Start))
		}
	}

	moving := func(m string) bool { return m != "stationary" }
	// "Stationary" while covering real ground is a stretch the windows misread: it takes the mode around it.
	// A real wait keeps its name, and the little its fixes wandered goes to the leg next to it.
	for i := range segs {
		s := &segs[i]
		if s.Mode != "stationary" || s.DistanceM == 0 {
			continue
		}
		var prev, next *Segment
		for j := i - 1; j >= 0; j-- {
			if moving(segs[j].Mode) {
				prev = &segs[j]
				break
			}
		}
		for j := i + 1; j < len(segs); j++ {
			if moving(segs[j].Mode) {
				next = &segs[j]
				break
			}
		}
		if avg := kmh(s.DistanceM, s.End-s.Start); s.DistanceM >= 200 && avg > modeCapKmh["stationary"] {
			s.Mode = modeAround(prev, next, avg)
			continue
		}
		switch {
		case prev != nil:
			prev.DistanceM += s.DistanceM
			s.DistanceM = 0
		case next != nil:
			next.DistanceM += s.DistanceM
			s.DistanceM = 0
		}
	}

	// Steps that belonged to no segment are now counted, and a segment can come out faster than its mode can go
	// (walking at 28 km/h): it gets the mode around it, or the one its speed fits.
	for i := range segs {
		s := &segs[i]
		if !moving(s.Mode) || s.Corrected || s.DistanceM < 200 {
			continue
		}
		if avg := kmh(s.DistanceM, s.End-s.Start); !fitsMode(s.Mode, avg) {
			var prev, next *Segment
			if i > 0 && moving(segs[i-1].Mode) {
				prev = &segs[i-1]
			}
			if i+1 < len(segs) && moving(segs[i+1].Mode) {
				next = &segs[i+1]
			}
			s.Mode = modeAround(prev, next, avg)
		}
	}

	// Short stretches in other modes between two legs of one mode, with no stop around them, are part of them:
	// drive, a minute "stationary" at a light, half a minute "cycling" pulling away, drive.
	for i := 0; i < len(segs); i++ {
		m := segs[i].Mode
		if !moving(m) {
			continue
		}
		j := i + 1
		for j < len(segs) && segs[j].Mode != m {
			s := segs[j]
			long := int64(sliverS)
			if s.Mode == "stationary" {
				long = stopGapS
			}
			if s.Corrected || s.End-s.Start >= long || s.Start-segs[j-1].End >= stopGapS || !fitsMode(m, kmh(s.DistanceM, s.End-s.Start)) {
				break
			}
			j++
		}
		if j > i+1 && j < len(segs) && segs[j].Mode == m && segs[j].Start-segs[j-1].End < stopGapS && segs[j-1].End-segs[i+1].Start < stopGapS {
			for k := i + 1; k < j; k++ {
				segs[k].Mode = m
			}
		}
	}
	// Legs of one mode with no stop between them are one leg.
	out := segs[:1]
	for _, s := range segs[1:] {
		p := &out[len(out)-1]
		if p.Mode == s.Mode && s.Start-p.End < stopGapS {
			p.DistanceM += s.DistanceM
			p.End = max(p.End, s.End)
			p.MaxKmh = math.Max(p.MaxKmh, s.MaxKmh)
			continue
		}
		out = append(out, s)
	}
	for i := range out {
		s := &out[i]
		s.DistanceM = math.Round(s.DistanceM)
		if s.Mode == "stationary" {
			s.MaxKmh = math.Min(s.MaxKmh, math.Max(kmh(s.DistanceM, s.End-s.Start), modeCapKmh["stationary"]))
		}
		s.AvgKmh = math.Round(kmh(s.DistanceM, s.End-s.Start)*10) / 10
		s.MaxKmh = math.Round(math.Max(s.MaxKmh, s.AvgKmh)*10) / 10
	}
	return out
}

// modeAround is the mode for a stretch at avg km/h between prev and next (either may be nil): theirs when they
// agree (or there is only one) and it can go that fast, else the ground mode its speed fits.
func modeAround(prev, next *Segment, avg float64) string {
	switch {
	case prev != nil && next != nil && prev.Mode == next.Mode && fitsMode(prev.Mode, avg):
		return prev.Mode
	case prev != nil && next == nil && fitsMode(prev.Mode, avg):
		return prev.Mode
	case next != nil && prev == nil && fitsMode(next.Mode, avg):
		return next.Mode
	}
	return groundMode(avg)
}

func kmh(m float64, sec int64) float64 {
	if sec <= 0 {
		return 0
	}
	return m / float64(sec) * 3.6
}

// fitsMode: a stretch at this average speed could have been done in mode m.
func fitsMode(m string, avgKmh float64) bool {
	c := modeCapKmh[m]
	return c == 0 || avgKmh <= c
}
