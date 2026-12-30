package main

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// rideFix compares phones at the same instant, interpolating only short gaps.
// Longer gaps stay unknown, even when the other phone has a fix.
func rideFix(track [][3]float64, ts int64) (lat, lon float64, ok bool) {
	t := float64(ts)
	i := sort.Search(len(track), func(i int) bool { return track[i][0] >= t })
	if i == len(track) {
		return
	}
	b := track[i]
	if b[0] == t {
		return b[1], b[2], true
	}
	if i == 0 {
		return
	}
	a := track[i-1]
	if b[0]-a[0] > 65 {
		return
	}
	f := (t - a[0]) / (b[0] - a[0])
	return a[1] + f*(b[1]-a[1]), a[2] + f*(b[2]-a[2]), true
}

func sameDrive(a, b Segment, left, right [][3]float64) bool {
	start, end := max(a.Start, b.Start), min(a.End, b.End)
	if end-start < 180 || (end-start)*5 < max(a.End-a.Start, b.End-b.Start)*4 || min(a.DistanceM, b.DistanceM) < 1000 {
		return false
	}
	skew := max(start-min(a.Start, b.Start), max(a.End, b.End)-end)
	if skew > 120 {
		return skew <= 480 && sparseDrive(a, b, left, right)
	}
	// Count time, not fixes: a burst at one traffic light mustn't decide a trip.
	var samples, close, tight int
	var firstLat, firstLon float64
	var movedTogether bool
	for t := start; t <= end; t += 15 {
		samples++
		x, y, ok := rideFix(left, t)
		if !ok {
			continue
		}
		u, v, ok := rideFix(right, t)
		if !ok {
			continue
		}
		d := haversine(x, y, u, v)
		if d <= 35 {
			if close == 0 {
				firstLat, firstLon = x, y
			}
			if !movedTogether && haversine(firstLat, firstLon, x, y) >= 500 {
				movedTogether = true
			}
			close++
		}
		if d <= 18 {
			tight++
		}
	}
	if movedTogether && close*5 >= samples*4 && tight*2 >= samples {
		return true
	}
	return sparseDrive(a, b, left, right)
}

// One phone may only wake every few minutes. Compare its actual observations
// against the better sampled track, never interpolate across its long silences.
func sparseDrive(a, b Segment, left, right [][3]float64) bool {
	start, end := max(a.Start, b.Start), min(a.End, b.End)
	duration := end - start
	if duration < 600 || min(a.DistanceM, b.DistanceM) < 5000 || min(a.DistanceM, b.DistanceM) < 0.8*max(a.DistanceM, b.DistanceM) {
		return false
	}
	window := func(track [][3]float64) [][3]float64 {
		i := sort.Search(len(track), func(i int) bool { return track[i][0] >= float64(start) })
		j := sort.Search(len(track), func(i int) bool { return track[i][0] > float64(end) })
		return track[i:j]
	}
	sparse, dense := window(left), window(right)
	if len(sparse) > len(dense) {
		sparse, dense = dense, sparse
	}
	if len(sparse) < 7 || int64(len(sparse))*75 > duration || len(dense) < 3*len(sparse) {
		return false
	}

	// A burst of fixes gets one vote per minute. Timing jitter can corroborate
	// the route, but require several near-simultaneous matches far apart too.
	var observed, near, close int
	var exact, spread bool
	var first [3]float64
	last := start
	for len(sparse) > 0 {
		minute := (int64(sparse[0][0]) - start) / 60
		observed++
		var matched, precise bool
		var point [3]float64
		for len(sparse) > 0 && (int64(sparse[0][0])-start)/60 == minute {
			p := sparse[0]
			sparse = sparse[1:]
			// A late GPS report can land hundreds of metres behind at highway
			// speed. A loose match alone can never establish a shared drive.
			for offset := int64(-20); offset <= 20; offset += 5 {
				x, y, ok := rideFix(dense, int64(p[0])+offset)
				if !ok {
					continue
				}
				d := haversine(p[1], p[2], x, y)
				if d <= 125 {
					matched = true
				}
				if offset >= -5 && offset <= 5 && d <= 35 {
					precise = true
					point = p
				}
				if offset == 0 && d <= 18 {
					exact = true
				}
			}
		}
		if !matched {
			continue
		}
		t := start + minute*60
		if (near == 0 && t-start > duration/5) || t-last > duration*2/5 {
			return false
		}
		last = t
		near++
		if precise {
			if close == 0 {
				first = point
			}
			if haversine(first[1], first[2], point[1], point[2]) >= 1000 {
				spread = true
			}
			close++
		}
	}
	return observed >= 7 && near*5 >= observed*4 && close >= 3 && exact && spread && end-last <= duration/5
}

type rideMatch struct {
	entry   *Entry
	leg     *Segment
	vehicle int64
	others  []seatPerson
	driver  bool
}

// Preferences govern the person receiving a GPS match. Their direct signals
// and corrections remain evidence for other riders who allow matching.
func (v Vehicle) allowsRideAlong(user int64) bool {
	if v.Archived {
		return false
	}
	for _, p := range v.People {
		if p.UserID == user && p.RideAlong != nil {
			return *p.RideAlong
		}
	}
	return !v.NoRideAlong
}

// Only direct evidence can anchor a ride. Rebuild just the candidate's day
// without userDay, so inference cannot recurse or propagate to a third car.
func (s *Store) inferRides(day *DaySummary, u User, start time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone, at time.Time) {
	cat := s.vehicleCat()
	if len(cat.vehicles) == 0 || u.ID == 0 || len(day.Track) < 4 {
		return
	}
	var pending []rideMatch
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind != "move" {
			continue
		}
		for j := range e.Segments {
			leg := &e.Segments[j]
			if leg.Mode == "driving" && leg.Vehicle == 0 && leg.VehicleFrom == "" && leg.VehicleNote == "" && leg.DistanceM >= 1000 && leg.End-leg.Start >= 180 {
				pending = append(pending, rideMatch{entry: e, leg: leg})
			}
		}
	}
	if len(pending) == 0 {
		return
	}
	allowed := make(map[int64]bool)
	for id, v := range cat.vehicles {
		if v.allowsRideAlong(u.ID) {
			allowed[id] = true
		}
	}
	if len(allowed) == 0 {
		return
	}
	from, to := start.Unix(), start.AddDate(0, 0, 1).Unix()
	users, _ := s.Users()
	sources := u.AllSources()
	for _, other := range users {
		if other.ID == u.ID || slices.ContainsFunc(other.AllSources(), func(src string) bool { return slices.Contains(sources, src) }) {
			continue
		}
		overrides := s.VehicleOverrides(other.ID, from, to)
		pres := s.presence(cat.byUser[other.ID], from-3600, to+3600)
		// Avoid processing a second timeline for signals outside the drives in question.
		if !slices.ContainsFunc(pending, func(m rideMatch) bool {
			overlaps := func(a, b int64) bool { return overlap(a, b, m.leg.Start, m.leg.End) > 0 }
			return slices.ContainsFunc(overrides, func(o VehicleOverride) bool { return allowed[o.VehicleID] && overlaps(o.Start, o.End) }) ||
				slices.ContainsFunc(pres, func(p Presence) bool { return allowed[p.VehicleID] && overlaps(p.PadStart, p.PadEnd) })
		}) {
			continue
		}
		peer := buildDayUntil(s, other.AllSources(), start, loc, cfg, zones, nil, at)
		applyReviews(&peer, s.Reviews(other.ID, from, to))
		applyVehicleOverrides(&peer, cat, overrides)
		applyModeOverrides(&peer, s.ModeOverrides(other.ID, from, to))
		for _, e := range peer.Entries {
			if e.Kind != "move" {
				continue
			}
			for _, leg := range e.Segments {
				if !allowed[leg.Vehicle] || leg.Mode != "driving" {
					continue
				}
				for i := range pending {
					m := &pending[i]
					if !sameDrive(*m.leg, leg, day.Track, peer.Track) {
						continue
					}
					if m.vehicle != 0 && m.vehicle != leg.Vehicle {
						m.vehicle = -1
						continue
					}
					m.vehicle = leg.Vehicle
					strong := leg.VehicleRole != "passenger" && slices.ContainsFunc(pres, func(p Presence) bool {
						return p.Strong && p.VehicleID == leg.Vehicle && overlap(p.PadStart, p.PadEnd, leg.Start, leg.End)*2 >= leg.End-leg.Start
					})
					m.others = append(m.others, seatPerson{user: other.ID, strong: strong})
					m.driver = m.driver || leg.VehicleRole == "driver"
				}
			}
		}
	}
	for _, m := range pending {
		if m.vehicle <= 0 { // No match or competing cars.
			continue
		}
		leg := m.leg
		seat, why := cat.settleSeatAt(m.vehicle, seatPerson{user: u.ID}, m.others, seatCtx{at: leg.Start, loc: loc})
		// GPS identifies company, never the driver. Keep explicit rules, including
		// "unknown", and respect the vehicle's switch for automatic guesses.
		if why != "off" && !strings.HasPrefix(why, "rule:") && m.driver {
			seat, why = "passenger", "ride_along"
		}
		leg.Vehicle, leg.VehicleFrom, leg.VehicleRole, leg.VehicleSeatWhy = m.vehicle, "ride_along", seat, why
		m.entry.Vehicle = cat.entryVehicle(m.entry.Segments)
	}
}
