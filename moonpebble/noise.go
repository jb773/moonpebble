package main

import "sort"

// Jitter at a place. Sitting at home, a phone still reports now and then a fix a few dozen metres off, with
// a worse accuracy than usual. Home Assistant calls all of those "home" (a fix is in a zone when its distance
// minus its accuracy is inside the radius), so nothing looks wrong there; plotted one by one they are a
// scatter of dots around the house.
//
// The same rule applies here, with the accuracy kept honest. During a stay (steady fixes in one zone) a fix
// that is in the zone by that test, but is vague (worse than the rest of the visit, and the middle of the
// visit is inside its own accuracy circle) says nothing about where you were: it is moved to the middle, so
// the map shows one spot and the timeline one unbroken stay. An accurate fix is real even at the edge of the
// zone and is kept as it is. A short spike just outside the zone, with the place on both sides, that is poor
// enough for its accuracy to explain it is hidden. Far-away fixes are left to the stray-point filter, and
// walking about a large zone is not a stay (the fixes are not steady) and is left alone.
// Nothing is deleted; the edit tool still shows every point as it was, and Settings → Data processing →
// GPS noise filtering switches this off with the stray-point filter.

const (
	jitterMinRun    = 5        // fixes in a visit before there is a "usual" to compare with
	jitterMinSlack  = 25.0     // metres: never call a fix this close to the middle of a visit noise
	jitterSteady    = 0.8      // share of a visit's fixes that must sit close together, or it was a walk, not a stay
	jitterSpikeMax  = 3        // most fixes in a row outside the place that can still be a spike
	jitterSpikeSpan = 3 * 3600 // seconds: the fixes either side of a spike are no further apart than this
)

func medianOf(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// zoneOf is the most specific zone a fix is in, the way Home Assistant decides: distance minus accuracy
// inside the radius. -1 when it is in none.
func zoneOf(p Point, zones []Zone) int {
	best, bestRadius, bestDist := -1, 0.0, 0.0
	var acc float64
	if p.Acc != nil {
		acc = *p.Acc
	}
	for i, z := range zones {
		if z.RadiusM <= 0 || z.Passive {
			continue
		}
		reach := (z.RadiusM + acc) / 111000 // degrees of latitude, roughly: a cheap way to skip far zones
		if d := p.Lat - z.Lat; d > reach || -d > reach {
			continue
		}
		// Home Assistant's rule (zone/__init__.py): the zone is not "separated" from the fix's accuracy circle,
		// and of those the smallest wins, the closer centre breaking a tie.
		d := haversine(p.Lat, p.Lon, z.Lat, z.Lon)
		if d-acc < z.RadiusM && (best < 0 || z.RadiusM < bestRadius || (z.RadiusM == bestRadius && d < bestDist)) {
			best, bestRadius, bestDist = i, z.RadiusM, d
		}
	}
	return best
}

// hideZoneJitter returns the fixes without the jitter. Fixes must be in time order.
func hideZoneJitter(pts []Point, zones []Zone) []Point {
	out, _ := zoneJitter(pts, zones)
	return out
}

// holdDeparture tests one fix beyond an established stay. A coarse, slow
// reading whose uncertainty reaches the zone is provisional. Rebuilding
// with a second outside fix restores the original departure and its time.
func holdDeparture(run []Point, p Point, rest []Point, lat, lon float64, cfg TimelineConfig, zones []Zone) bool {
	if !cfg.JumpFilter || p.Acc == nil || *p.Acc <= 30 || (p.Speed != nil && *p.Speed >= 1) {
		return false
	}
	if len(run) < cfg.MinPoints || p.TS-run[0].TS < stayMinFor(cfg, run) {
		return false
	}
	z := matchZone(lat, lon, zones)
	if z == nil || haversine(z.Lat, z.Lon, p.Lat, p.Lon) > z.RadiusM+*p.Acc {
		return false
	}
	if other := matchZone(p.Lat, p.Lon, zones); other != nil && other != z {
		return false
	}
	return len(rest) == 0 || haversine(lat, lon, rest[0].Lat, rest[0].Lon) <= cfg.StayRadiusM
}

// zoneJitter is hideZoneJitter that also says, for each fix it returns, the name of the place that held it
// ("" for most): a fix during a stay that Home Assistant counts as at the place only because its accuracy
// reaches it, either because it was moved to the middle of the visit, or because its position is outside
// the zone's circle. The map draws those differently, since they never meant leaving.
func zoneJitter(pts []Point, zones []Zone) ([]Point, []string) {
	n := len(pts)
	if n < jitterMinRun+2 || len(zones) == 0 {
		return pts, nil
	}
	zi := make([]int, n)
	for i, p := range pts {
		zi[i] = zoneOf(p, zones)
	}

	drop := make([]bool, n)
	snap := make([][2]float64, n) // where a fix in a visit is moved to: the middle of the visit
	snapped := make([]bool, n)
	heldBy := make([]int, n) // the zone that holds the fix, or -1
	for i := range heldBy {
		heldBy[i] = -1
	}
	hid := 0
	for i := 0; i < n; {
		if zi[i] < 0 {
			i++
			continue
		}
		// A visit: fixes in one place. A few fixes just outside it, with the place on both sides, do not end it.
		z := zi[i]
		members := []int{i}
		last := i
		for k := i + 1; k < n; k++ {
			if zi[k] == z {
				members = append(members, k)
				last = k
				continue
			}
			if zi[k] >= 0 {
				break
			}
			m := k
			for m < n && zi[m] < 0 && m-last <= jitterSpikeMax {
				m++
			}
			if m < n && zi[m] == z && pts[m].TS-pts[last].TS <= jitterSpikeSpan {
				k = m - 1 // the next pass of the loop takes the fix that is back in the place
				continue
			}
			break
		}
		next := last + 1

		if len(members) >= jitterMinRun {
			var lats, lons, accs []float64
			for _, k := range members {
				lats, lons = append(lats, pts[k].Lat), append(lons, pts[k].Lon)
				if pts[k].Acc != nil {
					accs = append(accs, *pts[k].Acc)
				}
			}
			lat, lon := medianOf(lats), medianOf(lons)
			if len(accs) >= 3 {
				usual := medianOf(accs)
				slack := max(jitterMinSlack, 3*usual)
				near := 0
				for _, k := range members {
					if haversine(lat, lon, pts[k].Lat, pts[k].Lon) <= slack {
						near++
					}
				}
				// Only a stay has a "usual". A walk around a big zone does not, and nothing in it is hidden.
				if float64(near) >= jitterSteady*float64(len(members)) {
					for k := i; k <= last; k++ {
						p := pts[k]
						if p.Acc == nil {
							continue
						}
						d := haversine(lat, lon, p.Lat, p.Lon)
						switch {
						case zi[k] == z:
							// Inside the place, as Home Assistant sees it, and too vague to say you left the
							// middle of the visit: poor accuracy, and the middle is inside the fix's own circle.
							// The fix is moved there, so it is one stay, not a scatter. An accurate fix, even at
							// the edge of the zone, is real and stays where it is.
							if d > 0 && *p.Acc > 1.5*usual && d <= *p.Acc {
								snap[k], snapped[k] = [2]float64{lat, lon}, true
								heldBy[k] = z
								hid++
							} else if zn := zones[z]; haversine(zn.Lat, zn.Lon, p.Lat, p.Lon) > zn.RadiusM {
								heldBy[k] = z // outside the circle, in the place only by its accuracy: kept, but marked
								hid++
							}
						default:
							// Just outside it: poor, and near enough for its accuracy to explain.
							zn := zones[z]
							if *p.Acc > max(30, 2*usual) && haversine(zn.Lat, zn.Lon, p.Lat, p.Lon)-2**p.Acc < zn.RadiusM {
								drop[k] = true
								hid++
							}
						}
					}
				}
			}
		}
		i = next
	}

	if hid == 0 {
		return pts, nil
	}
	out := make([]Point, 0, n)
	held := make([]string, 0, n)
	for i, p := range pts {
		if drop[i] {
			continue
		}
		if snapped[i] {
			p.Lat, p.Lon = snap[i][0], snap[i][1]
		}
		out = append(out, p)
		name := ""
		if heldBy[i] >= 0 {
			name = zones[heldBy[i]].Name
			if name == "" {
				name = zones[heldBy[i]].ID
			}
		}
		held = append(held, name)
	}
	return out, held
}
