package main

import (
	"math"
	"sort"
)

// A stretch's average speed that no one could do in the mode it was given: nobody walks at 28 mph.
var modeCapKmh = map[string]float64{"stationary": 6, "walking": 9, "running": 22, "cycling": 42}

// sparseMode is the likeliest moving mode for a stretch known only by its average speed. Modes that are
// too slow for it are not considered.
func sparseMode(avgKmh float64) string {
	w := mwindow{p50: avgKmh, p95: avgKmh * 1.15, sparse: true, hints: map[string]float64{}}
	best, bestV := "", math.Inf(-1)
	for m, v := range emissions(w) {
		if m == "stationary" || (modeCapKmh[m] > 0 && avgKmh > modeCapKmh[m]) {
			continue
		}
		if v > bestV || v == bestV && m < best {
			best, bestV = m, v
		}
	}
	return best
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
		mode := ""
		if before != "" && before == after && before != "stationary" && (modeCapKmh[before] == 0 || avg <= modeCapKmh[before]) {
			mode = before
		} else {
			mode = sparseMode(avg)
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
