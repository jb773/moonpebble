package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// PersonStatus is what Moonpebble tells Home Assistant about one person:
// where they are in Moonpebble's terms (zone, named place or address, not
// just home/away), today's numbers, and a compact timeline + route for the
// dashboard cards.
type PersonStatus struct {
	UserID      int64
	Name        string
	Slug        string
	Person      string // person.* entity, if linked
	Date        string
	LastSeen    int64
	PointsToday int

	DistanceToday float64 // meters
	DistanceMonth float64
	DayStart      int64 // local midnight today and the first of the month: when those two start from 0
	MonthStart    int64
	VisitsToday   int
	TripsToday    int
	MovingTodayS  int64

	Place      string // current place name; "" when moving or unknown
	PlaceKind  string // zone | place | address | unknown
	PlaceZone  string
	PlaceGroup string // Home, Work, … of the place they are at
	PlaceSince int64
	PlaceLat   float64
	PlaceLon   float64
	Address    string // postal address of where they are, once looked up; "" while moving
	Moving     bool
	Mode       string // walking | cycling | driving | flying | stationary | unknown

	// The vehicle they are in right now by its signals (vehicles.go), moving or not. VehiclesOn: any vehicle is set
	// up, so the vehicle entities exist.
	InVehicle  bool
	Vehicle    *LiveVehicle
	VehiclesOn bool
	// Where the newest fix is (for a vehicle's position while they are in it), and the legs of today's journeys
	// that had a vehicle (for the vehicles' distances and where they were left).
	LastLat, LastLon float64
	LastAcc          float64
	VehicleLegs      []vehicleLeg

	Timeline []TimelineItem
	Route    string // Google encoded polyline of today's track
	Week     []WeekDay
}

// WeekDay is one finished (or the current) day in the activity card's chart.
type WeekDay struct {
	Date    string `json:"d"`
	DistM   int64  `json:"m"`
	Visits  int    `json:"v"`
	Trips   int    `json:"t"`
	MovingS int64  `json:"ms"`
}

func summarizeDay(date string, day DaySummary) WeekDay {
	w := WeekDay{Date: date, DistM: int64(day.DistanceM)}
	for _, e := range day.Entries {
		if e.Kind == "stay" {
			w.Visits++
		} else {
			w.Trips++
			w.MovingS += e.End - e.Start
		}
	}
	return w
}

// TimelineItem is a visit or trip, small enough for an entity attribute.
type TimelineItem struct {
	Kind  string  `json:"k"`           // stay | move
	Name  string  `json:"n,omitempty"` // place name (stays)
	Type  string  `json:"t,omitempty"` // zone | place | address | unknown (stays), mode (moves)
	Start int64   `json:"s"`
	End   int64   `json:"e"`
	Dist  float64 `json:"d,omitempty"` // meters (moves)
	Lat   float64 `json:"la,omitempty"`
	Lon   float64 `json:"lo,omitempty"`
	Group string  `json:"g,omitempty"` // the place's group (stays)
	// Vehicle: the vehicle a trip was in, as its display text (moves).
	Vehicle string `json:"v,omitempty"`
	// Seat: driver | passenger in that vehicle, when it is known (moves), so a card can say rode along, not drove.
	Seat string `json:"vs,omitempty"`
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if s == "" {
		return "person"
	}
	return s
}

// userSlug is stable across renames when a person entity is linked.
func userSlug(u User) string {
	if u.Person != "" {
		return slugify(strings.TrimPrefix(u.Person, "person."))
	}
	return slugify(u.Name)
}

type statusCalc struct {
	st    *Store
	cfg   *Config
	zones func() []Zone
	geo   *Geocoder
	mu    sync.Mutex
	past  map[int64]map[string]float64 // user -> date -> distance, for finished days
}

// zonesNow is the zones days are built with, the same ones for everything that reads days.
func (c *statusCalc) zonesNow() []Zone { return mergeZones(c.zones(), c.st) }

func newStatusCalc(st *Store, cfg *Config, zones func() []Zone, geo *Geocoder) *statusCalc {
	return &statusCalc{st: st, cfg: cfg, zones: zones, geo: geo, past: map[int64]map[string]float64{}}
}

// recentWindow: a stop or trip that ended longer ago than this is history,
// not "now".
const recentWindow = 20 * 60

// quietStayS: how long someone is still taken to be at their last stop with no fix since.
const quietStayS = 36 * 3600

func (c *statusCalc) compute(u User, loc *time.Location, now time.Time) PersonStatus {
	now = now.In(loc)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	sources := u.AllSources()
	zones := mergeZones(c.zones(), c.st)
	day := userDay(c.st, u, dayStart, loc, c.cfg.Timeline, zones, c.geo, now)

	ps := PersonStatus{
		UserID: u.ID, Name: u.Name, Slug: userSlug(u), Person: u.Person,
		Date: dayStart.Format("2006-01-02"), PointsToday: day.Points,
		DistanceToday: day.DistanceM, Mode: "unknown", PlaceKind: "unknown",
		DayStart: dayStart.Unix(), MonthStart: time.Date(dayStart.Year(), dayStart.Month(), 1, 0, 0, 0, 0, loc).Unix(),
	}
	if p, _ := c.st.PointBefore(sources, now.Unix()+1); p != nil {
		ps.LastSeen = p.TS
		ps.LastLat, ps.LastLon = p.Lat, p.Lon
		if p.Acc != nil {
			ps.LastAcc = *p.Acc
		}
	}
	ps.VehicleLegs = vehicleLegsOf(u.ID, day)
	for _, e := range day.Entries {
		if e.Kind == "stay" {
			ps.VisitsToday++
		} else {
			ps.TripsToday++
			ps.MovingTodayS += e.End - e.Start
		}
	}
	ps.Timeline = timelineItems(day.Entries)
	ps.Route = encodePolyline(simplify(day.Track, 15, 400))

	if n := len(day.Entries); n > 0 {
		last := day.Entries[n-1]
		switch {
		// A phone lying still reports rarely, so a stop lasts until a fix says otherwise (how long it has
		// been quiet is last_seen's to tell), within reason.
		case last.Kind == "stay" && now.Unix()-last.End < quietStayS:
			ps.Mode = "stationary"
			ps.Place, ps.PlaceKind = placeName(last)
			ps.PlaceZone, ps.PlaceGroup, ps.PlaceSince, ps.PlaceLat, ps.PlaceLon = last.ZoneID, last.Group, last.Start, last.Lat, last.Lon
		case last.Kind == "move" && now.Unix()-ps.LastSeen < recentWindow:
			ps.Moving = true
			ps.Mode = firstNonEmpty(last.Mode, "unknown")
		}
	} else if ps.LastSeen > 0 && now.Unix()-ps.LastSeen < 36*3600 {
		// Nothing today yet but we know where they were overnight.
		if p, _ := c.st.PointBefore(sources, now.Unix()+1); p != nil {
			if z := matchZone(p.Lat, p.Lon, zones); z != nil {
				ps.Place, ps.PlaceKind, ps.PlaceZone, ps.PlaceGroup = z.Name, zoneKind(z.ID), z.ID, z.Group
			}
			ps.PlaceLat, ps.PlaceLon, ps.Mode = p.Lat, p.Lon, "stationary"
		}
	}
	c.followNewest(&ps, day, zones, now.Unix())
	c.liveVehicle(&ps, u, now.Unix())
	// Days are cut at midnight, so a stay that began before today opens at 12:00 AM. Say when it really began.
	if ps.Mode == "stationary" && ps.Place != "" {
		switch {
		case ps.PlaceSince == dayStart.Unix():
			ps.PlaceSince = c.stayBegan(u, loc, zones, dayStart, ps.Place, ps.PlaceZone, ps.PlaceSince)
		case ps.PlaceSince == 0 && len(day.Entries) == 0:
			if began := c.stayBegan(u, loc, zones, dayStart, ps.Place, ps.PlaceZone, dayStart.Unix()); began < dayStart.Unix() {
				ps.PlaceSince = began
			}
		}
	}
	// The street address of where they are, even at a named place ("Home" is
	// 17 Elm Street). Only addresses already looked up are used; a miss is
	// queued and shows on a later report. Nothing while moving: it would be
	// stale at once, and would send a lookup every few seconds.
	if !ps.Moving && (ps.PlaceLat != 0 || ps.PlaceLon != 0) {
		if a, _ := c.geo.Cached(ps.PlaceLat, ps.PlaceLon); a != nil {
			ps.Address = a.Full()
		}
	}
	ps.DistanceMonth = c.monthDistance(u, sources, dayStart, loc, zones) + ps.DistanceToday
	// The last six finished days come from the shared day cache, so this is
	// cheap after the first report.
	for i := 6; i >= 1; i-- {
		d := dayStart.AddDate(0, 0, -i)
		ps.Week = append(ps.Week, summarizeDay(d.Format("2006-01-02"), cachedUserDay(c.st, u, d, loc, c.cfg.Timeline, zones)))
	}
	ps.Week = append(ps.Week, summarizeDay(ps.Date, day))
	return ps
}

// stayBegan follows a stay back through the days before it. A stay that ran through midnight is the last
// entry of one day and the first of the next, at the same place; it began where the chain does. The walk is
// short on purpose: it is a label on a card, and the day cache makes each step cheap.
func (c *statusCalc) stayBegan(u User, loc *time.Location, zones []Zone, dayStart time.Time, place, zoneID string, since int64) int64 {
	edge := dayStart.Unix()
	for i := 1; i <= 30 && since == edge; i++ {
		d := dayStart.AddDate(0, 0, -i)
		prev := cachedUserDay(c.st, u, d, loc, c.cfg.Timeline, zones)
		if len(prev.Entries) == 0 {
			break
		}
		e := prev.Entries[len(prev.Entries)-1]
		if e.Kind != "stay" || e.End != edge {
			break
		}
		if name, _ := placeName(e); !(zoneID != "" && e.ZoneID == zoneID) && name != place {
			break
		}
		since, edge = e.Start, d.Unix()
	}
	return since
}

// followNewest lets the newest fix overrule the timeline where they disagree. The timeline lags: a stop
// is only a stop once someone has been there StayMinSec, so for the first minutes after arriving (and a
// phone sitting still reports rarely) the last entry is still the trip there, or the stop before it.
// Home Assistant meanwhile already says "home". So:
//   - a fix inside a zone or named place they are not already stopped at means they have arrived there;
//   - a fix that has left the stop they were at means they are on the move, or, once it has gone quiet,
//     that they are somewhere the timeline does not know yet.
func (c *statusCalc) followNewest(ps *PersonStatus, day DaySummary, zones []Zone, now int64) {
	n, m := len(day.Track), len(day.Entries)
	if n == 0 || m == 0 {
		return
	}
	last := day.Entries[m-1]
	fix := day.Track[n-1]
	ts, lat, lon := int64(fix[0]), fix[1], fix[2]
	if ts <= last.Start {
		return
	}
	stayed := last.Kind == "stay"
	if stayed && haversine(lat, lon, last.Lat, last.Lon) <= math.Max(c.cfg.Timeline.StayRadiusM, 50) {
		return // still at the stop they were at
	}
	if z := matchZone(lat, lon, zones); z != nil {
		if stayed && last.ZoneID == z.ID {
			return
		}
		// Arrived: since the first of the newest fixes that are inside it.
		since := ts
		for i := n - 2; i >= 0 && int64(day.Track[i][0]) > last.Start; i-- {
			if y := matchZone(day.Track[i][1], day.Track[i][2], zones); y == nil || y.ID != z.ID {
				break
			}
			since = int64(day.Track[i][0])
		}
		ps.Moving, ps.Mode = false, "stationary"
		ps.Place, ps.PlaceKind, ps.PlaceZone, ps.PlaceGroup = z.Name, zoneKind(z.ID), z.ID, z.Group
		ps.PlaceSince, ps.PlaceLat, ps.PlaceLon = since, lat, lon
		return
	}
	if !stayed && now-ts < recentWindow {
		return // on a trip: the timeline has that right
	}
	// Left the stop (or the trip went quiet), and not at any place we know.
	ps.Place, ps.PlaceKind, ps.PlaceZone, ps.PlaceGroup, ps.PlaceSince = "", "unknown", "", "", 0
	ps.PlaceLat, ps.PlaceLon = 0, 0
	if now-ts < recentWindow {
		ps.Moving, ps.Mode = true, "unknown"
		return
	}
	// Gone quiet since: they are wherever that fix is.
	ps.Moving, ps.Mode, ps.PlaceSince, ps.PlaceLat, ps.PlaceLon = false, "stationary", ts, lat, lon
	if a, _ := c.geo.Cached(lat, lon); a != nil {
		ps.Place, ps.PlaceKind = a.Label, "address"
	}
}

func zoneKind(id string) string {
	if strings.HasPrefix(id, "place:") {
		return "place"
	}
	return "zone"
}

func placeName(e Entry) (string, string) {
	switch {
	case e.PlaceCorrected && e.ZoneID == "":
		return e.Place, "place"
	case e.Place != "":
		return e.Place, zoneKind(e.ZoneID)
	case e.Address != nil:
		return e.Address.Label, "address"
	}
	return "Unknown place", "unknown"
}

func timelineItems(entries []Entry) []TimelineItem {
	out := make([]TimelineItem, 0, len(entries))
	for _, e := range entries {
		it := TimelineItem{Kind: e.Kind, Start: e.Start, End: e.End}
		if e.Kind == "stay" {
			it.Name, it.Type = placeName(e)
			it.Lat, it.Lon = round5(e.Lat), round5(e.Lon)
			it.Group = e.Group
		} else {
			it.Type, it.Dist = firstNonEmpty(e.Mode, "unknown"), e.DistanceM
			if e.Vehicle != nil {
				it.Vehicle, it.Seat = e.Vehicle.Display, e.Vehicle.Role
			}
		}
		out = append(out, it)
	}
	// Attributes go to HA's recorder; keep the newest 40 entries.
	if len(out) > 40 {
		out = out[len(out)-40:]
	}
	return out
}

func round5(f float64) float64 { return math.Round(f*1e5) / 1e5 }

// monthDistance sums finished days of this month; those never change, so
// they are computed once and cached.
func (c *statusCalc) monthDistance(u User, sources []string, today time.Time, loc *time.Location, zones []Zone) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	cache := c.past[u.ID]
	if cache == nil {
		cache = map[string]float64{}
		c.past[u.ID] = cache
	}
	total := 0.0
	gen := historyGen.Load() // a change to history makes the old sums stale
	for d := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc); d.Before(today); d = d.AddDate(0, 0, 1) {
		key := fmt.Sprintf("%s|%d", d.Format("2006-01-02"), gen)
		v, ok := cache[key]
		if !ok {
			v = cachedUserDay(c.st, u, d, loc, c.cfg.Timeline, zones).DistanceM
			cache[key] = v
		}
		total += v
	}
	return total
}

// forget drops cached past days, e.g. after an import changed history.
func (c *statusCalc) forget() {
	c.mu.Lock()
	c.past = map[int64]map[string]float64{}
	c.mu.Unlock()
}

func BuildDayDistance(st *Store, sources []string, day time.Time, loc *time.Location, cfg TimelineConfig) float64 {
	return buildDayFor(st, sources, day, loc, cfg, nil, nil).DistanceM
}

// ---- route compression ----

// simplify thins a [ts,lat,lon] track with Douglas-Peucker (tolerance in
// meters) and caps it at max points.
func simplify(track [][3]float64, tolM float64, max int) [][2]float64 {
	thin := simplifyTrack(track, tolM, max)
	out := make([][2]float64, len(thin))
	for i, p := range thin {
		out[i] = [2]float64{p[1], p[2]}
	}
	return out
}

func simplifyTrack(track [][3]float64, tolM float64, max int) [][3]float64 {
	pts := make([][2]float64, len(track))
	for i, p := range track {
		pts[i] = [2]float64{p[1], p[2]}
	}
	if len(pts) <= 2 {
		return append([][3]float64(nil), track...)
	}
	for tol := tolM; ; tol *= 1.6 {
		keep := make([]bool, len(pts))
		keep[0], keep[len(pts)-1] = true, true
		dp(pts, 0, len(pts)-1, tol, keep)
		var out [][3]float64
		for i, k := range keep {
			if k {
				out = append(out, track[i])
			}
		}
		if len(out) <= max {
			return out
		}
	}
}

func dp(pts [][2]float64, a, b int, tol float64, keep []bool) {
	if b <= a+1 {
		return
	}
	idx, best := -1, 0.0
	for i := a + 1; i < b; i++ {
		if d := segDist(pts[i], pts[a], pts[b]); d > best {
			idx, best = i, d
		}
	}
	if best > tol {
		keep[idx] = true
		dp(pts, a, idx, tol, keep)
		dp(pts, idx, b, tol, keep)
	}
}

// segDist: meters from p to segment ab, on a local flat projection.
func segDist(p, a, b [2]float64) float64 {
	k := math.Cos(p[0] * math.Pi / 180)
	px, py := p[1]*k*111320, p[0]*111320
	ax, ay := a[1]*k*111320, a[0]*111320
	bx, by := b[1]*k*111320, b[0]*111320
	dx, dy := bx-ax, by-ay
	if dx == 0 && dy == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

// encodePolyline is Google's polyline format, precision 5.
func encodePolyline(pts [][2]float64) string {
	var sb strings.Builder
	var plat, plon int64
	enc := func(v int64) {
		v <<= 1
		if v < 0 {
			v = ^v
		}
		for v >= 0x20 {
			sb.WriteByte(byte((0x20 | (v & 0x1f)) + 63))
			v >>= 5
		}
		sb.WriteByte(byte(v + 63))
	}
	for _, p := range pts {
		lat, lon := int64(math.Round(p[0]*1e5)), int64(math.Round(p[1]*1e5))
		enc(lat - plat)
		enc(lon - plon)
		plat, plon = lat, lon
	}
	return sb.String()
}

// liveVehicle fills in the vehicle the person is in now. A rule's ignore zones mute it while they are stopped
// there (the car's hotspot reaching the kitchen).
func (c *statusCalc) liveVehicle(ps *PersonStatus, u User, now int64) {
	ps.VehiclesOn = len(c.st.vehicleCat().vehicles) > 0
	p := c.st.LivePresence(u.ID, now)
	if p == nil {
		return
	}
	if !ps.Moving && ps.PlaceZone != "" && slices.Contains(p.IgnoreZones, ps.PlaceZone) {
		return
	}
	// Moving on foot while the signal lingers is not a drive.
	moving := ps.Moving && ps.Mode != "walking" && ps.Mode != "running"
	if !c.st.vehicleInUse(p, moving, now) {
		return
	}
	ps.Vehicle = c.st.liveVehicle(p)
	ps.InVehicle = ps.Vehicle != nil
}
