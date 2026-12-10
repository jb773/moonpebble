package main

import (
	"math"
	"sort"
)

// A stretch's average speed that no one could do in the mode it was given: nobody walks at 28 mph.
var modeCapKmh = map[string]float64{"stationary": 6, "walking": 9, "running": 22, "cycling": 42}

// A speed held across two fixes in a row that the mode can't reach: nobody cycles at 28 mph, stop-and-go
// traffic is what a car looks like when it is slow on average. Two fixes in a row keeps one GPS spike from
// condemning a trip.
var modeTopKmh = map[string]float64{"walking": 12, "running": 24, "cycling": 45}

// soleReading is a speed the phone itself reported, on a good fix, after a long silence. Two fixes in a row
// can't happen when the phone reports every few minutes (a short drive is three fixes), and a reading from the
// phone's own motion sensing is not a position spike, so it counts alone.
func soleReading(r mrow) bool {
	return r.fromPhone && r.speedValid && r.dt >= 60 && ptrOr(r.acc, 1e9) <= 30
}

// sustainedMaxKmh is the highest speed two consecutive fixes in [start, end] both reached (or one good
// reading from the phone after a long silence).
func sustainedMaxKmh(rows []mrow, start, end int64) float64 {
	best, prev := 0.0, -1.0
	for _, r := range rows {
		if r.ts < start || r.ts > end || !r.speedValid {
			prev = -1
			continue
		}
		v := r.speed * 3.6
		if prev >= 0 {
			best = math.Max(best, math.Min(prev, v))
		}
		if soleReading(r) {
			best = math.Max(best, v)
		}
		prev = v
	}
	return best
}

// sparseMode is the likeliest moving mode for a stretch known only by its average speed. Modes that are
// too slow for it are not considered.
func sparseMode(avgKmh float64) string { return sparseModeTop(avgKmh, 0) }

// sparseModeTop is sparseMode when a speed actually reached in the stretch is also known: modes that can't
// reach it are not considered either.
func sparseModeTop(avgKmh, topKmh float64) string {
	w := mwindow{p50: avgKmh, p95: math.Max(avgKmh*1.15, topKmh), sparse: true, hints: map[string]float64{}}
	best, bestV := "", math.Inf(-1)
	for m, v := range emissions(w) {
		if m == "stationary" || (modeCapKmh[m] > 0 && avgKmh > modeCapKmh[m]) || (modeTopKmh[m] > 0 && topKmh > modeTopKmh[m]) {
			continue
		}
		if v > bestV || v == bestV && m < best {
			best, bestV = m, v
		}
	}
	return best
}

// vehicleContinuity: within one trip, a stretch called cycling next to a longer drive (with at most a stop
// between them) was the car pulling out of a lot or crawling in traffic: nobody gets a bike out during a
// short stop in the middle of a drive. Walking in between breaks the link (park, walk, ride is possible), and
// so does the phone itself saying the person was on a bike.
func vehicleContinuity(rows []mrow, segs []Segment, spans []vSpan) []Segment {
	if modeDisabled("driving") {
		return segs
	}
	neighbour := func(i, dir int) *Segment {
		for j := i + dir; j >= 0 && j < len(segs); j += dir {
			if segs[j].Mode != "stationary" {
				return &segs[j]
			}
		}
		return nil
	}
	changed := false
	for i := range segs {
		s := &segs[i]
		// A bike the user set up, connected for this stretch, settles it the same way the phone's own word does.
		if s.Mode != "cycling" || bikeHinted(rows, s.Start, s.End) || spanSays(spans, s.Start, s.End, "cycling") {
			continue
		}
		for _, n := range []*Segment{neighbour(i, -1), neighbour(i, 1)} {
			if n != nil && n.Mode == "driving" && n.DistanceM > s.DistanceM {
				s.Mode, changed = "driving", true
				break
			}
		}
	}
	if !changed {
		return segs
	}
	out := segs[:1]
	for _, s := range segs[1:] {
		p := &out[len(out)-1]
		if p.Mode == s.Mode && s.Start <= p.End {
			p.DistanceM += s.DistanceM
			p.End = max(p.End, s.End)
			p.MaxKmh = math.Max(p.MaxKmh, s.MaxKmh)
			if dur := float64(p.End - p.Start); dur > 0 {
				p.AvgKmh = math.Round(p.DistanceM/dur*36) / 10
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// bikeHinted: most of the activity labels the phone gave in [start, end] say cycling.
func bikeHinted(rows []mrow, start, end int64) bool {
	bike, n := 0, 0
	for _, r := range rows {
		if r.ts < start || r.ts > end {
			continue
		}
		if m := normalizeActivity(r.hint); m != "" {
			n++
			if m == "cycling" {
				bike++
			}
		}
	}
	return n > 0 && bike*2 >= n
}

// fixPlausibility is the common-sense pass over the finished segments: one that covered real ground at a
// speed its mode can't reach (walking at 45 km/h, standing still while moving 100 km) gets the mode that
// fits its speed; and ground covered between segments with nothing recorded (a tunnel, no service, the
// phone off) is added as a segment of its own, in the mode of both neighbours if they agree and it fits.
func fixPlausibility(rows []mrow, segs []Segment) []Segment {
	for i := range segs {
		s := &segs[i]
		if c := modeCapKmh[s.Mode]; c > 0 && s.AvgKmh > c && s.End-s.Start >= 120 && s.DistanceM >= 300 {
			if m := sparseMode(s.AvgKmh); m != "" {
				s.Mode, s.Corrected = m, false
			}
		} else if top := modeTopKmh[s.Mode]; top > 0 && s.End-s.Start >= 60 {
			if v := sustainedMaxKmh(rows, s.Start, s.End); v > top {
				if m := sparseMode(v); m != "" && !modeDisabled(m) {
					s.Mode, s.Corrected = m, false
				}
			}
		}
	}
	// Ground covered between two fixes that no segment holds together.
	inSeg := func(a, b int64) bool {
		for _, s := range segs {
			if a >= s.Start && b <= s.End {
				return true
			}
		}
		return false
	}
	var bridges []Segment
	for j := 1; j < len(rows); j++ {
		a, b := rows[j-1], rows[j]
		dt := float64(b.ts - a.ts)
		d := haversine(a.lat, a.lon, b.lat, b.lon)
		if dt < 20 || d < math.Max(500, 2*ptrOr(b.acc, 0)) || inSeg(a.ts, b.ts) {
			continue
		}
		avg := d / dt * 3.6
		var before, after string
		for _, s := range segs {
			if s.End <= a.ts {
				before = s.Mode
			}
			if s.Start >= b.ts && after == "" {
				after = s.Mode
			}
		}
		// A long silence averages in the waiting at either end; the speed the phone reported at the fix
		// that ends it is how fast it was really going (a 9-minute gap that ends at 97 km/h is not a ride).
		top := 0.0
		if b.speedValid {
			top = b.speed * 3.6
		}
		mode := ""
		if before != "" && before == after && before != "stationary" && (modeCapKmh[before] == 0 || avg <= modeCapKmh[before]) &&
			(modeTopKmh[before] == 0 || top <= modeTopKmh[before]) {
			mode = before
		} else {
			mode = sparseModeTop(avg, top)
		}
		if mode == "" || modeDisabled(mode) {
			continue
		}
		bridges = append(bridges, Segment{Mode: mode, Start: a.ts, End: b.ts, DistanceM: math.Round(d), AvgKmh: math.Round(avg*10) / 10, MaxKmh: math.Round(avg*10) / 10})
	}
	if len(bridges) == 0 {
		return segs
	}
	all := append(append([]Segment{}, segs...), bridges...)
	sort.SliceStable(all, func(i, k int) bool { return all[i].Start < all[k].Start })
	// Neighbours of one mode join up.
	out := all[:1]
	for _, s := range all[1:] {
		p := &out[len(out)-1]
		if p.Mode == s.Mode && s.Start <= p.End+tGapResetS*4 {
			p.DistanceM += s.DistanceM
			p.End = max(p.End, s.End)
			p.MaxKmh = math.Max(p.MaxKmh, s.MaxKmh)
			if dur := float64(p.End - p.Start); dur > 0 {
				p.AvgKmh = math.Round(p.DistanceM/dur*36) / 10
			}
			continue
		}
		out = append(out, s)
	}
	return out
}
