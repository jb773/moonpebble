package main

import "math"

// Speeds from positions. Some imports write the last known position again a few seconds later: P1 at 10:00:00,
// P1 again at 10:00:24, P2 at 10:00:27. The phone was at P1 at 10:00:00 and at P2 at 10:00:27; the second P1
// is the same fix written again, not a second visit to P1. Measured from it, the 800 m to P2 take 3 seconds
// instead of 27 and a drive at 100 km/h reads as 1,000 km/h. So every speed here is measured from the first of
// a run of identical positions, and a peak has to be held for a while to count.

// sameSpotM is how close two fixes must be to be the same position written again (the import thinning uses
// the same radius for a still period).
const sameSpotM = repeatRadiusM

// repeatMaxS is the longest a run of identical positions inside a journey can last and still be one fix written
// again. A longer run is a real wait (traffic, a level crossing), and its last fix is when the wait ended.
const repeatMaxS = 60

// peakWindowS is the shortest stretch a peak speed is measured over.
const peakWindowS = 30

func sameSpot(a, b Point) bool { return haversine(a.Lat, a.Lon, b.Lat, b.Lon) <= sameSpotM }

// recoverDepartures compacts the day's private working slice. A cached
// position can be stamped when the phone reconnects. Only discard repeats
// if the next fix is unreachable and an earlier copy makes it reachable.
// Keys isolate suspect legs in the compacted track. True means repaired,
// false means a long jump still has no credible departure.
func recoverDepartures(pts []Point) ([]Point, map[int]bool) {
	var recovered map[int]bool
	out := pts[:0]
	for _, next := range pts {
		last := len(out) - 1
		if last >= 0 && impossible(out[last], next) {
			for i := last - 1; i >= 0; i-- {
				if out[last].Source != next.Source || out[i].Source != next.Source || !sameSpot(out[i], out[last]) {
					break
				}
				if impossible(out[i], next) {
					continue
				}
				out = out[:i+1]
				break
			}
			repaired := len(out) <= last
			if repaired || haversine(out[last].Lat, out[last].Lon, next.Lat, next.Lon) >= minFlightM {
				if recovered == nil {
					recovered = make(map[int]bool)
				}
				recovered[len(out)-1] = repaired
			}
		}
		out = append(out, next)
	}
	return out, recovered
}

// speedTrack is a journey's fixes as speeds should be read from them: a position written again shortly after
// is dropped, and the journey begins at start (the moment the stop before it ended), not at the stop's last
// fix. The leading run (the stop's own repeats) and the trailing run (arriving and sitting still) keep only
// their first fix whatever their length. pts must be in time order; the slice is never modified.
func speedTrack(pts []Point, start int64) []Point {
	if len(pts) == 0 {
		return nil
	}
	out := make([]Point, 0, len(pts))
	for i := 0; i < len(pts); {
		j := i
		for j+1 < len(pts) && sameSpot(pts[i], pts[j+1]) {
			j++
		}
		out = append(out, pts[i])
		// A long wait in the middle keeps the fix that ends it, so the wait shows as a stop.
		if j > i && i > 0 && j < len(pts)-1 && pts[j].TS-pts[i].TS > repeatMaxS {
			out = append(out, pts[j])
		}
		i = j + 1
	}
	if start > 0 && len(out) > 1 && start < out[1].TS {
		out[0].TS = start
	}
	return out
}

// collapseRepeats drops the copies of a position written again within repeatMaxS of the first, keeping the
// first. Used where the fixes come with no notion of where a journey starts (DetectSegments' input is
// already a speedTrack, this is for tests and other callers).
func collapseRepeats(pts []Point) []Point { return speedTrack(pts, 0) }

// windowSpeeds are the speeds (km/h) over consecutive stretches of at least peakWindowS seconds. A stretch with
// no fixes in it (a tunnel, no service) counts too: the ground covered over its whole length is the least the
// speed can have been.
func windowSpeeds(pts []Point) []float64 {
	var out []float64
	if len(pts) < 2 {
		return out
	}
	winD, winStart := 0.0, pts[0].TS
	for k := 0; k+1 < len(pts); k++ {
		winD += haversine(pts[k].Lat, pts[k].Lon, pts[k+1].Lat, pts[k+1].Lon)
		if dt := pts[k+1].TS - winStart; dt >= peakWindowS {
			out = append(out, winD/float64(dt)*3.6)
			winD, winStart = 0, pts[k+1].TS
		}
	}
	return out
}

// peakKmh is the top speed of a journey, read from positions: the best speed held over two stretches of at
// least 30 s in a row, so one wrong fix (it makes the way there and the way back look fast, but each only
// once) does not set the record. With a single stretch, that one.
func peakKmh(pts []Point) float64 {
	ws := windowSpeeds(pts)
	switch len(ws) {
	case 0:
		return 0
	case 1:
		return ws[0]
	}
	best := 0.0
	for i := 1; i < len(ws); i++ {
		best = math.Max(best, math.Min(ws[i-1], ws[i]))
	}
	return best
}

// stepSpeedsKmh is the speed of each step of a track (len(pts)-1 values, km/h), the way the map should colour a
// route: a step from a position that was written again is measured from the first time the phone was there
// (within repeatMaxS), and a zero-length step (the copy itself) has the speed of the step that follows it.
func stepSpeedsKmh(pts []Point) []float64 {
	n := len(pts)
	if n < 2 {
		return nil
	}
	out := make([]float64, n-1)
	anchor := 0 // the first fix of the run of identical positions ending at i
	for i := 1; i < n; i++ {
		if sameSpot(pts[i-1], pts[i]) {
			out[i-1] = -1 // filled from the next step below
			continue
		}
		from := pts[i-1].TS
		if a := pts[anchor]; pts[i-1].TS-a.TS <= repeatMaxS {
			from = a.TS
		}
		dt := float64(pts[i].TS - from)
		if dt < 1 {
			dt = 1
		}
		out[i-1] = haversine(pts[i-1].Lat, pts[i-1].Lon, pts[i].Lat, pts[i].Lon) / dt * 3.6
		anchor = i
	}
	for i := n - 2; i >= 0; i-- {
		if out[i] < 0 {
			if i+1 < n-1 && out[i+1] >= 0 {
				out[i] = out[i+1]
			} else {
				out[i] = 0
			}
		}
	}
	return out
}

// sustainedReportedKmh is the highest speed the phone itself reported at two fixes in a row (0 when it reports
// none). Speeds worked out from positions are left to peakKmh.
func sustainedReportedKmh(rows []mrow) float64 {
	best, prev := 0.0, -1.0
	for _, r := range rows {
		if r.velocity == nil || !r.speedValid {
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
