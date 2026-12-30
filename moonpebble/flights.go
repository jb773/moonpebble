package main

import "math"

const maxFlightGap = 20 * 3600

// Count a crossing on its departure day only when the real fixes on either
// side of midnight already support a flight. Do not extrapolate from midnight.
func overnightFlight(a, b Point) bool {
	if modeDisabled("flying") || a.Source != b.Source || b.TS-a.TS > maxFlightGap {
		return false
	}
	d := haversine(a.Lat, a.Lon, b.Lat, b.Lon)
	return d >= minFlightM && kmh(d, b.TS-a.TS) >= 450 && !impossible(a, b)
}

// continuousFlights finds runs of fast steps interrupted by cached fixes.
// A single implausible interval can reflect delayed reporting. Require a
// plausible overall speed, sustained movement away from the origin and
// multiple fast steps. A slow ground step or a sustained stop ends the run.
// Map departure to landing and mark interior fixes -1 for stay detection.
func continuousFlights(p []Point, recovered map[int]bool) map[int]int {
	if len(recovered) == 0 || modeDisabled("flying") {
		return nil
	}
	var flights map[int]int
	for start := 0; start+1 < len(p); {
		end, fast := start, 0
		total := 0.0
		repaired := false
		for end+1 < len(p) {
			next := end + 1
			// Ignore brief repeats only inside a possible flight, never at its origin.
			for end > start && next < len(p) && sameSpot(p[end], p[next]) && p[next].TS-p[end].TS < 600 {
				next++
			}
			if next == len(p) {
				break
			}
			a, b := p[end], p[next]
			d := haversine(a.Lat, a.Lon, b.Lat, b.Lon)
			v := kmh(d, b.TS-a.TS)
			if a.Source != b.Source || d < 1000 || v < 150 {
				break
			}
			if v >= 450 {
				fast++
			}
			repaired = repaired || recovered[next-1]
			total += d
			end = next
		}
		if repaired && fast >= 2 && total >= minFlightM {
			a, b := p[start], p[end]
			avg := kmh(total, b.TS-a.TS)
			if avg >= 450 && avg <= glitchMaxSpeed*3.6 && haversine(a.Lat, a.Lon, b.Lat, b.Lon) >= total*0.7 {
				if flights == nil {
					flights = make(map[int]int)
				}
				flights[start] = end
				for i := start + 1; i < end; i++ {
					flights[i] = -1
				}
			}
		}
		start = max(end, start+1)
	}
	return flights
}

// Keep the flown path, including turns. The only reliable speed for these
// sparse journeys is the average over the entire observation window.
func (d *DaySummary) addFlight(from, to int) {
	var meters float64
	for i := from; i < to; i++ {
		a, b := d.Track[i], d.Track[i+1]
		meters += haversine(a[1], a[2], b[1], b[2])
	}
	start, end := int64(d.Track[from][0]), int64(d.Track[to][0])
	avg := math.Round(kmh(meters, end-start)*10) / 10
	d.DistanceM += meters
	leg := Segment{Mode: "flying", Start: start, End: end, DistanceM: math.Round(meters), AvgKmh: avg}
	d.Entries = append(d.Entries, Entry{Kind: "move", Mode: leg.Mode, Start: start, End: end, DistanceM: leg.DistanceM, AvgKmh: avg, Estimated: true, Points: to - from + 1, FromIdx: from, ToIdx: to, Segments: []Segment{leg}})
}
