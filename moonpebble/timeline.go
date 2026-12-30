package main

import (
	"math"
	"sort"
	"strings"
)

// Timeline: turn a day of raw fixes into stays and moves.
//
// Home Assistant reports positions on change, not on a clock, so a phone
// sitting at home for ten hours yields one fix, not 600. The detector
// therefore treats a long silence followed by a fix far away as "stayed
// until just before that fix", which is what actually happened.

type TimelineConfig struct {
	StayRadiusM   float64 // cluster radius
	StayMinSec    int64   // minimum dwell to count as a stay
	MaxAccuracyM  float64 // fixes worse than this are ignored
	MergeGapSec   int64   // merge two stays at the same place if the gap is shorter
	SilenceGapSec int64   // a gap longer than this before a far fix extends the stay
	MinPoints     int     // a stay needs at least this many fixes (1 = no minimum)
	JumpFilter    bool    // drop fixes that imply an impossible speed
}

var defaultTimeline = TimelineConfig{
	StayRadiusM:   100,
	StayMinSec:    10 * 60,
	MaxAccuracyM:  250,
	MergeGapSec:   15 * 60,
	SilenceGapSec: 5 * 60,
	MinPoints:     1,
	JumpFilter:    true,
}

// maxPlausibleMS is about Mach 1; a position that far from the last one in so
// little time is a GPS glitch, not a journey.
const maxPlausibleMS = 340.0

type Zone struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	RadiusM float64 `json:"radius"`
	Icon    string  `json:"icon,omitempty"`
	Passive bool    `json:"passive,omitempty"` // HA zones only: for automations, never a device's zone
	Origin  string  `json:"origin,omitempty"`  // places only: user, google, swarm
	Group   string  `json:"group,omitempty"`   // Home, Work, …: places that count together
}

func (z Zone) inGroup(g string) bool { return z.Group != "" && strings.EqualFold(z.Group, g) }

type Entry struct {
	Kind      string    `json:"kind"` // "stay" | "move"
	Start     int64     `json:"start"`
	End       int64     `json:"end"`
	Lat       float64   `json:"lat,omitempty"`
	Lon       float64   `json:"lon,omitempty"`
	Place     string    `json:"place,omitempty"`
	ZoneID    string    `json:"zone,omitempty"`
	Group     string    `json:"group,omitempty"`
	Note      string    `json:"note,omitempty"` // the person's note on this visit
	NoteID    int64     `json:"note_id,omitempty"`
	PlaceNote string    `json:"place_note,omitempty"` // a note on the place itself
	TZ        string    `json:"tz,omitempty"`         // the time zone it happened in, when that is not the day's own
	TZEnd     string    `json:"tz_end,omitempty"`     // a trip that ends in another zone than it began in
	Icon      string    `json:"icon,omitempty"`
	DistanceM float64   `json:"distance_m,omitempty"`
	AvgKmh    float64   `json:"avg_kmh,omitempty"`
	MaxKmh    float64   `json:"max_kmh,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	Points    int       `json:"points"`
	Segments  []Segment `json:"segments,omitempty"`
	Status    string    `json:"status,omitempty"` // stays: confirmed | suggested
	ReviewID  int64     `json:"review_id,omitempty"`
	Address   *Address  `json:"address,omitempty"`
	// Carried: a stay known only from the last fix before the day (nothing that day confirms it). On a day
	// with no fixes at all (DaySummary.NoData) it is where the person was last seen, not a visit.
	Carried bool `json:"carried,omitempty"`
	// Vehicle: the vehicle a journey spent most of its moving time in (vehicles.go).
	Vehicle *EntryVehicle `json:"vehicle,omitempty"`
	FromIdx int           `json:"-"`
	ToIdx   int           `json:"-"`

	Estimated     bool `json:"estimated,omitempty"`
	TimeUncertain bool `json:"time_uncertain,omitempty"`

	PlaceCorrected bool `json:"place_corrected,omitempty"`
	originalZone   string
}

type DaySummary struct {
	FlightUntil     int64 `json:"flight_until,omitempty"` // continuation only, counted on departure day
	awaitingArrival bool

	DayNote   string        `json:"day_note,omitempty"` // the person's note on the day
	DayNoteID int64         `json:"day_note_id,omitempty"`
	Pending   int           `json:"geocoding_pending"`
	Geocoding *GeoStatus    `json:"geocoding,omitempty"` // how address lookup is going, when stops are waiting for one
	Reviews   []VisitReview `json:"reviews,omitempty"`
	Entries   []Entry       `json:"entries"`
	DistanceM float64       `json:"distance_m"`
	Points    int           `json:"points"`
	NoData    bool          `json:"no_data,omitempty"` // no fixes recorded this day; any stay is carried over from before it
	Track     [][3]float64  `json:"track"`             // [ts, lat, lon]
}

func haversine(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	φ1, φ2 := lat1*math.Pi/180, lat2*math.Pi/180
	dφ := φ2 - φ1
	dλ := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dφ/2)*math.Sin(dφ/2) + math.Cos(φ1)*math.Cos(φ2)*math.Sin(dλ/2)*math.Sin(dλ/2)
	return 2 * R * math.Asin(math.Min(1, math.Sqrt(a)))
}

// BuildDay computes the timeline for points already sorted by time and
// clipped to [dayStart, dayEnd). seed, if non-nil, is the last fix before
// the day and is pinned to dayStart so the day opens where you were.
func BuildDay(pts []Point, seed *Point, dayStart, dayEnd, now int64, cfg TimelineConfig, zones []Zone) DaySummary {
	return BuildDayWith(pts, seed, dayStart, dayEnd, now, cfg, zones, nil)
}

// BuildDayWith is BuildDay knowing which vehicles the person was in (nil: none set up).
func BuildDayWith(pts []Point, seed *Point, dayStart, dayEnd, now int64, cfg TimelineConfig, zones []Zone, dv *dayVehicles) DaySummary {
	return buildTimeline(pts, seed, nil, dayStart, dayEnd, now, cfg, zones, dv)
}

func buildTimeline(pts []Point, seed, after *Point, dayStart, dayEnd, now int64, cfg TimelineConfig, zones []Zone, dv *dayVehicles) DaySummary {
	spans := dv.spans()
	var sum DaySummary
	clean := make([]Point, 0, len(pts)+1)
	if seed != nil {
		clean = append(clean, *seed)
	}
	for _, p := range pts {
		if p.Acc != nil && *p.Acc > cfg.MaxAccuracyM {
			continue
		}
		clean = append(clean, p)
	}
	if cfg.JumpFilter {
		clean = dropGlitches(clean) // stray points (glitch.go)
	}
	// Judge the gap with the real timestamps, after rejecting stray fixes.
	// Only ordinary stays and ground journeys need a seed at midnight.
	if seed != nil && len(clean) > 0 && clean[0].TS == seed.TS {
		if len(clean) > 1 && overnightFlight(clean[0], clean[1]) {
			sum.FlightUntil = clean[1].TS
			clean = clean[1:]
			seed = nil
		} else {
			clean[0].TS = dayStart
		}
	}
	if cfg.JumpFilter {
		clean = hideZoneJitter(clean, zones) // still at a place, as Home Assistant sees it (noise.go)
	}
	clean, recovered := recoverDepartures(clean)
	sum.Entries = []Entry{}
	sum.Track = make([][3]float64, 0, len(clean))
	for _, p := range clean {
		sum.Track = append(sum.Track, [3]float64{float64(p.TS), p.Lat, p.Lon})
	}
	sum.Points = len(pts)
	sum.NoData = len(pts) == 0
	seedKept := seed != nil && len(clean) > 0 && clean[0].TS == dayStart && clean[0].Lat == seed.Lat && clean[0].Lon == seed.Lon
	if len(clean) == 0 {
		return sum
	}
	// The day ends at dayEnd, or now if today.
	horizon := dayEnd
	if now < horizon {
		horizon = now
	}
	last := clean[len(clean)-1]
	hasLast := last.TS >= dayStart && !(seedKept && len(clean) == 1)
	sum.awaitingArrival = hasLast && after == nil && now-last.TS < maxFlightGap
	outbound := hasLast && after != nil && overnightFlight(last, *after)
	if outbound {
		horizon = last.TS
	}
	flights := continuousFlights(clean, recovered)

	// 1. Stay-point detection with a running centroid.
	type stay struct {
		i, j       int // inclusive index range
		lat, lon   float64
		start, end int64
	}
	var stays []stay
	n := len(clean)
	for i := 0; i < n; {
		if flights[i] == -1 {
			i++
			continue
		}
		clat, clon := clean[i].Lat, clean[i].Lon
		j := i
		for j+1 < n {
			next := &clean[j+1]
			if haversine(clat, clon, next.Lat, next.Lon) > cfg.StayRadiusM {
				if !holdDeparture(clean[i:j+1], *next, clean[j+2:], clat, clon, cfg, zones) {
					break
				}
				// Keep the timestamp and raw store intact. Live status also reads Track.
				next.Lat, next.Lon = clat, clon
				sum.Track[j+1][1], sum.Track[j+1][2] = clat, clon
			}
			j++
			k := float64(j - i + 1)
			clat += (clean[j].Lat - clat) / k
			clon += (clean[j].Lon - clon) / k
		}
		start, end := clean[i].TS, clean[j].TS
		// Silence extension: we stayed until shortly before the next fix, or, when that fix is far away,
		// until early enough to have travelled there (a flight does not take two minutes).
		if j+1 < n {
			next := clean[j+1]
			d := haversine(clat, clon, next.Lat, next.Lon)
			need := travelSeconds(d)
			gap := next.TS - end
			// Keep the observed window when a recovered flight already fits it.
			flightWindow := flights[j] > j || recovered[j] && d >= minFlightM && kmh(d, gap) >= 450
			if gap > cfg.SilenceGapSec && !flightWindow {
				ahead := min64(gap/10, 120)
				if d >= 1000 {
					// Far enough that the drive takes more than the usual lead: a first fix 2 km out, after five
					// quiet minutes, is two minutes of driving, not the 30 seconds that would make it 240 km/h.
					ahead = max(ahead, need)
				}
				end = next.TS - min64(ahead, gap)
			} else if gap < need && !flightWindow {
				// Too little time to get there from the last fix. When that fix is the stay's position written
				// again (an import repeats the last fix it had), the person was last seen at the first of those
				// copies and left in time to make the trip: a 1 km walk after a quiet quarter of an hour is not
				// a 9-second flight.
				first := j
				for first > i && sameSpot(clean[first-1], clean[j]) {
					first--
				}
				if span := next.TS - clean[first].TS; span > gap {
					ahead := min64(max(min64(span/10, 120), need), span)
					end = max(next.TS-ahead, start)
				}
			}
		} else {
			end = horizon
		}
		if end-start >= stayMinFor(cfg, clean[i:j+1]) && j-i+1 >= cfg.MinPoints {
			stays = append(stays, stay{i, j, clat, clon, start, end})
			i = j + 1
		} else {
			i++
		}
	}

	// 2. Merge stays at the same spot separated by a short blip.
	merged := stays[:0]
	for _, s := range stays {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			if s.start-last.end <= cfg.MergeGapSec && haversine(last.lat, last.lon, s.lat, s.lon) <= cfg.StayRadiusM*1.5 {
				last.j, last.end = s.j, s.end
				continue
			}
		}
		merged = append(merged, s)
	}
	stays = merged

	// 3. Emit stays and the moves between them.
	emitMove := func(from, to int, start, end int64) {
		if to < from || end <= start {
			return
		}
		// Speeds and modes come from the fixes as they should be read for speed (speed.go): no position
		// written twice, and the journey starts when the stop before it ended, not at the stop's last fix.
		track := speedTrack(clean[from:to+1], start)
		d := 0.0
		for k := 0; k+1 < len(track); k++ {
			d += haversine(track[k].Lat, track[k].Lon, track[k+1].Lat, track[k+1].Lon)
		}
		if d < cfg.StayRadiusM/2 && to-from < 2 {
			return
		}
		sum.DistanceM += d
		if len(track) == 2 && end > start && end <= track[1].TS {
			// Two fixes with nothing between them, hours apart: the mode comes from how long the trip must
			// have taken, not from the whole silence (a drive over a quiet morning is not a slow walk).
			track[1].TS = end
		}
		// The top speed is the best held over two stretches from the positions, or what the phone itself
		// reported (at two fixes in a row, or alone on a sparse track). Fixes that arrive late make two
		// positions far apart look like a few seconds' drive (5 km in 70 s is "273 km/h"), where the phone
		// said 97 km/h at that fix.
		maxKmh := math.Max(peakKmh(track), sustainedReportedKmh(prepRows(track)))
		segs := finishSegments(track, DetectSegmentsWith(track, spans), start, end)
		avgKmh := math.Round(d/math.Max(1, float64(end-start))*36) / 10
		maxKmh = math.Max(maxKmh, avgKmh) // the peak is never below the average
		for i := range segs {
			// A leg's top speed is read the same way as the journey's, so it is never above it.
			segs[i].MaxKmh = math.Round(math.Min(segs[i].MaxKmh, math.Max(maxKmh, segs[i].AvgKmh))*10) / 10
		}
		uncertain := d >= glitchMinDist && d > glitchMaxSpeed*float64(end-start)
		if uncertain {
			// Keep the displacement, but don't publish a fabricated speed or mode.
			avgKmh, maxKmh = 0, 0
			segs = []Segment{{Mode: "unknown", Start: start, End: end, DistanceM: math.Round(d)}}
		}
		sum.Entries = append(sum.Entries, Entry{
			Kind: "move", Start: start, End: end, DistanceM: math.Round(d), Segments: segs,
			Estimated: !uncertain && (recovered[from] || start != clean[from].TS), TimeUncertain: uncertain,
			Mode: dominantMode(segs), Points: to - from + 1, FromIdx: from, ToIdx: to,
			AvgKmh: avgKmh, MaxKmh: math.Round(maxKmh*10) / 10,
		})
	}
	// Isolate a recovered crossing even if its origin was a single fix
	// during a short transfer. Keep the approach and onward legs separate.
	addMove := func(from, to int, start, end int64) {
		for k := from; len(recovered) > 0 && k < to; k++ {
			stop := flights[k]
			if _, split := recovered[k]; !split && stop <= k {
				continue
			}
			if k > from {
				emitMove(from, k, start, clean[k].TS)
				start = clean[k].TS
			}
			if stop > k && stop <= to {
				sum.addFlight(k, stop)
				k = stop - 1
			} else {
				emitMove(k, k+1, start, clean[k+1].TS)
			}
			from, start = k+1, clean[k+1].TS
		}
		emitMove(from, to, start, end)
	}
	cursor := 0
	cursorTS := clean[0].TS
	for idx, s := range stays {
		if s.i > cursor {
			addMove(max(cursor-1, 0), s.i, cursorTS, s.start)
		} else if s.i == cursor && idx > 0 && cursor > 0 &&
			haversine(clean[cursor-1].Lat, clean[cursor-1].Lon, clean[s.i].Lat, clean[s.i].Lon) > cfg.StayRadiusM*1.5 {
			// Two stays with no fix between them, in different places: the phone said nothing while the person
			// got from one to the other (it was off, or in a plane). That is still a trip, with its distance.
			addMove(cursor-1, s.i, cursorTS, s.start)
		}
		e := Entry{Kind: "stay", Start: s.start, End: s.end, Lat: round6(s.lat), Lon: round6(s.lon),
			Points: s.j - s.i + 1, FromIdx: s.i, ToIdx: s.j, Carried: seedKept && s.i == 0 && s.j == 0}
		if z := matchZone(s.lat, s.lon, zones); z != nil {
			e.Place, e.ZoneID, e.Icon, e.Group = z.Name, z.ID, z.Icon, z.Group
		}
		sum.Entries = append(sum.Entries, e)
		cursor = s.j + 1
		cursorTS = s.end
	}
	if cursor < n {
		addMove(max(cursor-1, 0), n-1, cursorTS, clean[n-1].TS)
	}
	if outbound {
		sum.Track = append(sum.Track, [3]float64{float64(after.TS), after.Lat, after.Lon})
		sum.addFlight(n-1, n)
	}
	sum.DistanceM = math.Round(sum.DistanceM)
	sameVehicleAcrossStops(sum.Entries, clean, spans)
	dv.apply(sum.Entries)
	return sum
}

// The car stays where it was parked: a fast "cycling" leg that starts or ends at a short stop beside a drive is
// the same car (a drive to the shop and the drive back), unless the phone said it was on a bike. Slow rides
// are left alone; the modes' own scoring decides those. One hop only: a ride never spreads from drive to drive.
const (
	vehicleStopMaxSec = 90 * 60
	vehicleFastKmh    = 18.0
)

func sameVehicleAcrossStops(entries []Entry, clean []Point, spans []vSpan) {
	was := make([]string, len(entries))
	for i, e := range entries {
		was[i] = e.Mode
	}
	for k := range entries {
		e := &entries[k]
		if e.Kind != "move" {
			continue
		}
		drive := false
		for _, dir := range []int{-1, 1} {
			a, b := k+dir, k+2*dir
			if b < 0 || b >= len(entries) {
				continue
			}
			if entries[a].Kind == "stay" && entries[a].End-entries[a].Start <= vehicleStopMaxSec && entries[b].Kind == "move" && was[b] == "driving" {
				drive = true
			}
		}
		if !drive || e.FromIdx < 0 || e.ToIdx >= len(clean) || e.ToIdx < e.FromIdx {
			continue
		}
		rows := make([]mrow, 0, e.ToIdx-e.FromIdx+1)
		for _, p := range clean[e.FromIdx : e.ToIdx+1] {
			rows = append(rows, mrow{ts: p.TS, hint: hintOf(p.Activity)})
		}
		changed := false
		for i := range e.Segments {
			s := &e.Segments[i]
			// Nor when a vehicle the user set up says otherwise for this leg: their bike stays their bike.
			if s.Mode == "cycling" && s.AvgKmh >= vehicleFastKmh && !bikeHinted(rows, s.Start, s.End) && !spanOther(spans, s.Start, s.End, "driving") && !modeDisabled("driving") {
				s.Mode, s.Corrected, changed = "driving", false, true
			}
		}
		if changed {
			e.Segments = joinSameMode(e.Segments)
			e.Mode = dominantMode(e.Segments)
		}
	}
}

// joinSameMode merges neighbouring segments of one mode.
func joinSameMode(segs []Segment) []Segment {
	if len(segs) == 0 {
		return segs
	}
	out := []Segment{segs[0]}
	for _, s := range segs[1:] {
		p := &out[len(out)-1]
		if p.Mode == s.Mode && p.Vehicle == s.Vehicle && sameVehicleSeat(*p, s) && s.Start <= p.End {
			p.DistanceM += s.DistanceM
			p.End = max(p.End, s.End)
			p.MaxKmh = math.Max(p.MaxKmh, s.MaxKmh)
			if dur := float64(p.End - p.Start); dur > 0 {
				p.AvgKmh = math.Round(p.DistanceM/dur*36) / 10
			}
			if p.VehicleNote == "" {
				p.VehicleNote = s.VehicleNote
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// A phone that reports every few minutes (Home Assistant only says something when the position changes) gives a
// 10-minute stop two or three fixes. A stop seen by at least two fixes that are minutes apart, and five minutes
// long, is a real stop (a red light never produces two reports that far apart), so the minimum drops to this.
const (
	sparseStaySec = 4 * 60 // the shortest stop shown when it is seen only by a few, sparse fixes
	sparseFixSec  = 90     // "sparse": on average at least this long between the fixes of the stop
)

// stayMinFor is the least dwell a cluster of fixes needs to count as a stay.
func stayMinFor(cfg TimelineConfig, fixes []Point) int64 {
	min := cfg.StayMinSec
	if n := int64(len(fixes)); n >= 2 && min > sparseStaySec && (fixes[n-1].TS-fixes[0].TS)/(n-1) >= sparseFixSec {
		min = sparseStaySec
	}
	return min
}

// travelSeconds is the least time it takes to get from one place to another this far away, at the speed
// that kind of distance is travelled: a walk or a drive for the short ones, a flight for the long ones.
func travelSeconds(distM float64) int64 {
	v := 20.0 // m/s, a drive
	switch {
	case distM >= 800_000:
		v = 220 // about 800 km/h
	case distM >= 100_000:
		v = 30
	}
	return int64(distM / v)
}

func matchZone(lat, lon float64, zones []Zone) *Zone {
	var best *Zone
	bestD := math.MaxFloat64
	for i := range zones {
		z := &zones[i]
		if z.Passive {
			continue // Home Assistant never puts a device in a passive zone; it is for automations
		}
		d := haversine(lat, lon, z.Lat, z.Lon)
		if d <= math.Max(z.RadiusM, 50)+25 && d < bestD {
			best, bestD = z, d
		}
	}
	return best
}

func guessMode(distM float64, sec int64, maxKmh float64) string {
	if sec <= 0 {
		return ""
	}
	kmh := distM / float64(sec) * 3.6
	switch {
	case maxKmh > 250 && kmh > 150:
		return "flying"
	case maxKmh > 40 && kmh >= 10:
		return "driving" // a slow average with real top speed is city traffic
	case kmh < 7:
		return "walking"
	case kmh < 25:
		return "cycling"
	case kmh < 200:
		return "driving"
	default:
		return "flying"
	}
}

func round6(f float64) float64 { return math.Round(f*1e6) / 1e6 }

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// sortZones keeps output stable.
func sortZones(z []Zone) { sort.Slice(z, func(i, j int) bool { return z[i].Name < z[j].Name }) }
