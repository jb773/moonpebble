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
	Origin  string  `json:"origin,omitempty"` // places only: user, google, swarm
	Group   string  `json:"group,omitempty"`  // Home, Work, …: places that count together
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
	FromIdx   int       `json:"-"`
	ToIdx     int       `json:"-"`
}

type DaySummary struct {
	DayNote   string        `json:"day_note,omitempty"` // the person's note on the day
	DayNoteID int64         `json:"day_note_id,omitempty"`
	Pending   int           `json:"geocoding_pending"`
	Geocoding *GeoStatus    `json:"geocoding,omitempty"` // how address lookup is going, when stops are waiting for one
	Reviews   []VisitReview `json:"reviews,omitempty"`
	Entries   []Entry       `json:"entries"`
	DistanceM float64       `json:"distance_m"`
	Points    int           `json:"points"`
	Track     [][3]float64  `json:"track"` // [ts, lat, lon]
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
	clean := make([]Point, 0, len(pts)+1)
	if seed != nil {
		s := *seed
		s.TS = dayStart
		clean = append(clean, s)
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
	sum := DaySummary{Entries: []Entry{}, Track: make([][3]float64, 0, len(clean))}
	for _, p := range clean {
		sum.Track = append(sum.Track, [3]float64{float64(p.TS), p.Lat, p.Lon})
	}
	sum.Points = len(pts)
	if len(clean) == 0 {
		return sum
	}
	// The day ends at dayEnd, or now if today.
	horizon := dayEnd
	if now < horizon {
		horizon = now
	}

	// 1. Stay-point detection with a running centroid.
	type stay struct {
		i, j       int // inclusive index range
		lat, lon   float64
		start, end int64
	}
	var stays []stay
	n := len(clean)
	for i := 0; i < n; {
		clat, clon := clean[i].Lat, clean[i].Lon
		j := i
		for j+1 < n && haversine(clat, clon, clean[j+1].Lat, clean[j+1].Lon) <= cfg.StayRadiusM {
			j++
			k := float64(j - i + 1)
			clat += (clean[j].Lat - clat) / k
			clon += (clean[j].Lon - clon) / k
		}
		start, end := clean[i].TS, clean[j].TS
		// Silence extension: we stayed until shortly before the next fix, or, when that fix is far away,
		// until early enough to have travelled there (a flight does not take two minutes).
		if j+1 < n {
			if gap := clean[j+1].TS - end; gap > cfg.SilenceGapSec {
				ahead := min64(gap/10, 120)
				if d := haversine(clat, clon, clean[j+1].Lat, clean[j+1].Lon); d >= 5000 {
					ahead = min64(max(ahead, travelSeconds(d)), gap)
				}
				end = clean[j+1].TS - ahead
			}
		} else {
			end = horizon
		}
		if end-start >= cfg.StayMinSec && j-i+1 >= cfg.MinPoints {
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
	addMove := func(from, to int, start, end int64) {
		if to < from || end <= start {
			return
		}
		d, maxKmh := 0.0, 0.0
		winD, winStart := 0.0, clean[from].TS
		for k := from; k < to; k++ {
			step := haversine(clean[k].Lat, clean[k].Lon, clean[k+1].Lat, clean[k+1].Lon)
			d += step
			// Peak speed over windows of at least 30 s, so GPS jitter between fixes a second apart does not
			// read as a rocket launch. A window with no fixes in it (a tunnel, no service) counts too: the
			// ground covered over its whole length is the least the peak can have been.
			winD += step
			if dt := clean[k+1].TS - winStart; dt >= 30 {
				maxKmh = math.Max(maxKmh, winD/float64(dt)*3.6)
				winD, winStart = 0, clean[k+1].TS
			}
		}
		if d < cfg.StayRadiusM/2 && to-from < 2 {
			return
		}
		sum.DistanceM += d
		track := clean[from : to+1]
		if len(track) == 2 && start > track[0].TS && end > start && end <= track[1].TS {
			// Two fixes with nothing between them, hours apart: the mode comes from how long the trip must
			// have taken, not from the whole silence (a drive over a quiet morning is not a slow walk).
			track = []Point{track[0], track[1]}
			track[0].TS, track[1].TS = start, end
		}
		segs := DetectSegments(track)
		avgKmh := math.Round(d/math.Max(1, float64(end-start))*36) / 10
		maxKmh = math.Max(maxKmh, avgKmh) // the peak is never below the average
		sum.Entries = append(sum.Entries, Entry{
			Kind: "move", Start: start, End: end, DistanceM: math.Round(d), Segments: segs,
			Mode: dominantMode(segs), Points: to - from + 1, FromIdx: from, ToIdx: to,
			AvgKmh: avgKmh, MaxKmh: math.Round(maxKmh*10) / 10,
		})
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
			Points: s.j - s.i + 1, FromIdx: s.i, ToIdx: s.j}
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
	sum.DistanceM = math.Round(sum.DistanceM)
	return sum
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
