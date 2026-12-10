package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Vehicles in Home Assistant (docs/design/vehicle-presence-phase-2.md, 2b): a device per vehicle with whether it is
// in use or parked, who has it, where it is or was left and how far it went, and events for automations.
//
// Nothing here is stored as truth. A vehicle's distance and where it was left are read from the people's days (the
// legs that have the vehicle, however they got it: a signal, a fill, or a correction), so changing a rule or a
// correction changes them too.

// vehicleLeg is a stretch of a journey in a vehicle, as a day has it.
type vehicleLeg struct {
	User      int64
	Vehicle   int64
	Start     int64
	End       int64
	DistanceM float64
	Role      string
	Mode      string
	From      string
	Signal    string
	MaxKmh    float64
	Journey   int64 // when the journey the leg belongs to started
}

// vehicleLegsOf is the legs of the person's day that were in a vehicle (stops are not).
func vehicleLegsOf(user int64, day DaySummary) []vehicleLeg {
	var out []vehicleLeg
	for _, e := range day.Entries {
		if e.Kind != "move" {
			continue
		}
		for _, sg := range e.Segments {
			if sg.Vehicle == 0 || sg.Mode == "stationary" {
				continue
			}
			out = append(out, vehicleLeg{User: user, Vehicle: sg.Vehicle, Start: sg.Start, End: sg.End, DistanceM: sg.DistanceM,
				Role: sg.VehicleRole, Mode: sg.Mode, From: sg.VehicleFrom, Signal: sg.VehicleSignal, MaxKmh: sg.MaxKmh, Journey: e.Start})
		}
	}
	return out
}

// mergeVehicleDistance adds up each vehicle's legs once: the legs of everyone who was in it are merged by time, and
// legs that overlap (the same drive, seen from two phones) count once, as the longer one's distance.
func mergeVehicleDistance(legs []vehicleLeg) map[int64]float64 {
	by := map[int64][]vehicleLeg{}
	for _, l := range legs {
		by[l.Vehicle] = append(by[l.Vehicle], l)
	}
	out := map[int64]float64{}
	for id, ls := range by {
		sort.Slice(ls, func(i, j int) bool { return ls[i].Start < ls[j].Start })
		type cluster struct {
			start, end int64
			dist       float64
		}
		var cs []cluster
		for _, l := range ls {
			joined := false
			for i := range cs {
				c := &cs[i]
				short := min(c.end-c.start, l.End-l.Start)
				if o := overlap(c.start, c.end, l.Start, l.End); o > 0 && o*2 >= short || short <= 0 && l.Start >= c.start && l.Start <= c.end {
					c.start, c.end, c.dist = min(c.start, l.Start), max(c.end, l.End), math.Max(c.dist, l.DistanceM)
					joined = true
					break
				}
			}
			if !joined {
				cs = append(cs, cluster{l.Start, l.End, l.DistanceM})
			}
		}
		for _, c := range cs {
			out[id] += c.dist
		}
	}
	return out
}

// ---------------------------------------------------------------- the status of a vehicle

type VehicleOccupant struct {
	UserID int64
	Name   string
	Person string
	Seat   string // driver | passenger | "" (not known)
	Lat    float64
	Lon    float64
	Acc    float64
	Since  int64
}

// VehicleStatus is what Home Assistant is told about one vehicle.
type VehicleStatus struct {
	Vehicle   Vehicle
	Status    string // in_use | parked | unknown
	Occupants []VehicleOccupant
	// The person driving it now, or when nobody is in it the one who drove it last (since: when that journey ended).
	Driver       string
	DriverPerson string
	DriverNow    bool
	DriverSince  int64
	// Where it is: the position of whoever is in it, or where its last journey ended.
	HasPos                        bool
	Lat, Lon                      float64
	Acc                           float64
	PosFrom                       string // live | parked
	Since                         int64  // in use since / parked since
	LastUsed                      int64
	DistToday, DistMonth, DistAll float64 // meters; the vehicle's own, not the sum of its people's
	DayStart, MonthStart          int64
	Zone                          string // the zone it is in, for the tracker's state
}

// liveSeats settles, for everyone in a vehicle right now, which seat they are in: the seat set on the signal, else
// the vehicle's seat rules, else what the others in the same vehicle and who usually drives it say.
func liveSeats(cat *vehicleCatalog, statuses map[int64]PersonStatus, now time.Time, loc *time.Location) map[int64]string {
	in := map[int64][]int64{}
	for uid, ps := range statuses {
		if ps.Vehicle != nil {
			in[ps.Vehicle.ID] = append(in[ps.Vehicle.ID], uid)
		}
	}
	out := map[int64]string{}
	for vid, uids := range in {
		sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
		for _, uid := range uids {
			lv := statuses[uid].Vehicle
			if lv.Role != "" {
				out[uid] = lv.Role
				continue
			}
			var others []seatPerson
			for _, o := range uids {
				if o != uid {
					others = append(others, seatPerson{user: o, strong: statuses[o].Vehicle.Strong})
				}
			}
			out[uid], _ = cat.settleSeatAt(vid, seatPerson{user: uid, strong: lv.Strong}, others, seatCtx{at: now.Unix(), loc: loc})
		}
	}
	return out
}

type legsEntry struct {
	gen  int64
	legs []vehicleLeg
}

type monthEntry struct {
	gen  int64
	dist map[int64]float64
}

type lastEntry struct {
	gen  int64
	date string
	by   map[int64]vehicleLeg
}

type posEntry struct {
	lat, lon, acc float64
	ok            bool
}

// vehicleReport works out the vehicles' states. It keeps what is expensive: the legs of finished days, the
// distance of finished months and the last leg of each vehicle, each with the history generation it came from.
type vehicleReport struct {
	st    *Store
	cfg   *Config
	zones func() []Zone

	mu      sync.Mutex
	dayLegs map[string]legsEntry
	months  map[string]monthEntry
	last    lastEntry
	pos     map[string]posEntry
}

func newVehicleReport(st *Store, cfg *Config, zones func() []Zone) *vehicleReport {
	return &vehicleReport{st: st, cfg: cfg, zones: zones, dayLegs: map[string]legsEntry{}, months: map[string]monthEntry{}, pos: map[string]posEntry{}}
}

// vehicleLookBackDays is how far back a vehicle's last journey is looked for in the days; after that its last known
// position comes from what was kept.
const vehicleLookBackDays = 60

func (vr *vehicleReport) legsOfDay(u User, d time.Time, loc *time.Location, zones []Zone) []vehicleLeg {
	gen := historyGen.Load()
	key := fmt.Sprintf("%d|%s|%s", u.ID, d.Format("2006-01-02"), loc.String())
	vr.mu.Lock()
	if e, ok := vr.dayLegs[key]; ok && e.gen == gen {
		vr.mu.Unlock()
		return e.legs
	}
	vr.mu.Unlock()
	legs := vehicleLegsOf(u.ID, cachedUserDay(vr.st, u, d, loc, vr.cfg.Timeline, zones))
	vr.mu.Lock()
	if len(vr.dayLegs) > 20000 {
		vr.dayLegs = map[string]legsEntry{}
	}
	vr.dayLegs[key] = legsEntry{gen, legs}
	vr.mu.Unlock()
	return legs
}

// earliest is the first moment anything could have put someone in a vehicle: its first signal or correction.
func (vr *vehicleReport) earliest() int64 {
	var a, b *int64
	vr.st.db.QueryRow(`SELECT MIN(ts) FROM vehicle_signals`).Scan(&a)
	vr.st.db.QueryRow(`SELECT MIN(start) FROM vehicle_overrides`).Scan(&b)
	switch {
	case a != nil && b != nil:
		return min(*a, *b)
	case a != nil:
		return *a
	case b != nil:
		return *b
	}
	return 0
}

// finishedMonth is each vehicle's distance over one whole finished month, worked out once per history.
func (vr *vehicleReport) finishedMonth(users []User, first time.Time, loc *time.Location, zones []Zone) map[int64]float64 {
	gen := historyGen.Load()
	key := first.Format("2006-01") + "|" + loc.String()
	vr.mu.Lock()
	if e, ok := vr.months[key]; ok && e.gen == gen {
		vr.mu.Unlock()
		return e.dist
	}
	vr.mu.Unlock()
	var legs []vehicleLeg
	for d := first; d.Month() == first.Month(); d = d.AddDate(0, 0, 1) {
		for _, u := range users {
			legs = append(legs, vr.legsOfDay(u, d, loc, zones)...)
		}
	}
	dist := mergeVehicleDistance(legs)
	vr.mu.Lock()
	vr.months[key] = monthEntry{gen, dist}
	vr.mu.Unlock()
	return dist
}

// lastLegs is the newest leg of each vehicle in the finished days, looking back up to vehicleLookBackDays.
func (vr *vehicleReport) lastLegs(users []User, today time.Time, loc *time.Location, zones []Zone) map[int64]vehicleLeg {
	gen := historyGen.Load()
	date := today.Format("2006-01-02") + "|" + loc.String()
	vr.mu.Lock()
	if vr.last.gen == gen && vr.last.date == date && vr.last.by != nil {
		by := vr.last.by
		vr.mu.Unlock()
		return by
	}
	vr.mu.Unlock()
	by := map[int64]vehicleLeg{}
	if first := vr.earliest(); first > 0 {
		for i := 1; i <= vehicleLookBackDays; i++ {
			d := today.AddDate(0, 0, -i)
			if d.Unix()+86400 < first {
				break
			}
			for _, u := range users {
				for _, l := range vr.legsOfDay(u, d, loc, zones) {
					if cur, ok := by[l.Vehicle]; !ok || betterLast(cur, l) {
						by[l.Vehicle] = l
					}
				}
			}
		}
	}
	vr.mu.Lock()
	vr.last = lastEntry{gen, date, by}
	vr.mu.Unlock()
	return by
}

// keptLast is where a vehicle was last left, as written the last time it changed.
type keptLast struct {
	TS   int64   `json:"ts"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	User int64   `json:"user"`
	Role string  `json:"role,omitempty"`
}

func (vr *vehicleReport) readKept(id int64) (keptLast, bool) {
	var k keptLast
	raw := vr.st.Setting(vehicleLastKey(id), "")
	if raw == "" || json.Unmarshal([]byte(raw), &k) != nil || k.TS == 0 {
		return k, false
	}
	return k, true
}

func (vr *vehicleReport) writeKept(id int64, k keptLast) {
	if old, ok := vr.readKept(id); ok && old == k {
		return
	}
	b, _ := json.Marshal(k)
	vr.st.SetSetting(vehicleLastKey(id), string(b))
}

// where is the position of the person's newest fix at or before ts.
func (vr *vehicleReport) where(u User, ts int64) (posEntry, bool) {
	key := fmt.Sprintf("%d|%d|%d", u.ID, ts, historyGen.Load())
	vr.mu.Lock()
	if e, ok := vr.pos[key]; ok {
		vr.mu.Unlock()
		return e, e.ok
	}
	vr.mu.Unlock()
	e := posEntry{}
	if p, _ := vr.st.PointBefore(u.AllSources(), ts+1); p != nil {
		e = posEntry{lat: p.Lat, lon: p.Lon, ok: true}
		if p.Acc != nil {
			e.acc = *p.Acc
		}
	}
	vr.mu.Lock()
	if len(vr.pos) > 2000 {
		vr.pos = map[string]posEntry{}
	}
	vr.pos[key] = e
	vr.mu.Unlock()
	return e, e.ok
}

// compute works out the state of every vehicle that has a Home Assistant device. statuses is each person's status
// as just computed: it carries who is in which vehicle now, and today's legs.
func (vr *vehicleReport) compute(users []User, statuses map[int64]PersonStatus, loc *time.Location, now time.Time) []VehicleStatus {
	cat := vr.st.vehicleCat()
	var want []Vehicle
	for _, v := range cat.vehicles {
		if !v.Archived && v.HADevice {
			want = append(want, v)
		}
	}
	if len(want) == 0 {
		return nil
	}
	sort.Slice(want, func(i, j int) bool { return want[i].ID < want[j].ID })
	now = now.In(loc)
	zones := mergeZones(vr.zones(), vr.st)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	byUser := map[int64]User{}
	for _, u := range users {
		byUser[u.ID] = u
	}

	// Today's legs come from the statuses; the month's finished days and everything before it from the cache.
	var todayLegs, monthLegs []vehicleLeg
	for _, u := range users {
		todayLegs = append(todayLegs, statuses[u.ID].VehicleLegs...)
		for d := monthStart; d.Before(today); d = d.AddDate(0, 0, 1) {
			monthLegs = append(monthLegs, vr.legsOfDay(u, d, loc, zones)...)
		}
	}
	distToday := mergeVehicleDistance(todayLegs)
	distMonth := mergeVehicleDistance(append(append([]vehicleLeg{}, monthLegs...), todayLegs...))
	distBefore := map[int64]float64{}
	if first := vr.earliest(); first > 0 {
		for m := time.Unix(first, 0).In(loc); ; {
			ms := time.Date(m.Year(), m.Month(), 1, 0, 0, 0, 0, loc)
			if !ms.Before(monthStart) {
				break
			}
			for id, dm := range vr.finishedMonth(users, ms, loc, zones) {
				distBefore[id] += dm
			}
			m = ms.AddDate(0, 1, 0)
		}
	}
	lasts := vr.lastLegs(users, today, loc, zones)
	lasts = copyLegs(lasts)
	for _, l := range todayLegs { // today's are newer than any finished day's
		if cur, ok := lasts[l.Vehicle]; !ok || betterLast(cur, l) {
			lasts[l.Vehicle] = l
		}
	}
	seats := liveSeats(cat, statuses, now, loc)

	out := make([]VehicleStatus, 0, len(want))
	for _, v := range want {
		vs := VehicleStatus{Vehicle: v, Status: "unknown", DayStart: today.Unix(), MonthStart: monthStart.Unix(),
			DistToday: distToday[v.ID], DistMonth: distMonth[v.ID], DistAll: distBefore[v.ID] + distMonth[v.ID]}
		for _, u := range users {
			ps := statuses[u.ID]
			if ps.Vehicle == nil || ps.Vehicle.ID != v.ID {
				continue
			}
			vs.Occupants = append(vs.Occupants, VehicleOccupant{UserID: u.ID, Name: u.Name, Person: u.Person, Seat: seats[u.ID],
				Lat: ps.LastLat, Lon: ps.LastLon, Acc: ps.LastAcc, Since: ps.Vehicle.Since})
		}
		sort.SliceStable(vs.Occupants, func(i, j int) bool { return vs.Occupants[i].Since < vs.Occupants[j].Since })
		last, haveLast := lasts[v.ID]
		kept, haveKept := vr.readKept(v.ID)
		if haveLast {
			// What is kept follows the days: written whenever it changes, read only when the days no longer reach.
			if u, ok := byUser[last.User]; ok {
				if p, ok := vr.where(u, last.End); ok {
					vr.writeKept(v.ID, keptLast{TS: last.End, Lat: round5(p.lat), Lon: round5(p.lon), User: last.User, Role: last.Role})
				}
			}
		}
		switch {
		case len(vs.Occupants) > 0:
			vs.Status = "in_use"
			who := vs.Occupants[0]
			for _, o := range vs.Occupants {
				if o.Seat == "driver" {
					who = o
					break
				}
			}
			for _, o := range vs.Occupants {
				if o.Seat == "driver" || len(vs.Occupants) == 1 && o.Seat != "passenger" {
					vs.Driver, vs.DriverPerson, vs.DriverNow = o.Name, o.Person, true
					break
				}
			}
			vs.Since, vs.LastUsed = who.Since, now.Unix()
			if who.Lat != 0 || who.Lon != 0 {
				vs.HasPos, vs.Lat, vs.Lon, vs.Acc, vs.PosFrom = true, who.Lat, who.Lon, who.Acc, "live"
			} else if haveLast {
				// Nobody in it has a fix: where it was left is the best there is.
				if u, ok := byUser[last.User]; ok {
					if p, ok := vr.where(u, last.End); ok {
						vs.HasPos, vs.Lat, vs.Lon, vs.Acc, vs.PosFrom = true, p.lat, p.lon, p.acc, "parked"
					}
				}
			}
		case haveLast:
			vs.Status, vs.LastUsed, vs.Since = "parked", last.End, last.End
			if u, ok := byUser[last.User]; ok {
				if last.Role != "passenger" { // the one who drove it last; a passenger's leg says nothing about that
					vs.Driver, vs.DriverPerson, vs.DriverSince = u.Name, u.Person, last.End
				}
				if p, ok := vr.where(u, last.End); ok {
					vs.HasPos, vs.Lat, vs.Lon, vs.Acc, vs.PosFrom = true, p.lat, p.lon, p.acc, "parked"
				}
			}
		case haveKept:
			vs.Status, vs.LastUsed, vs.Since = "parked", kept.TS, kept.TS
			vs.HasPos, vs.Lat, vs.Lon, vs.PosFrom = true, kept.Lat, kept.Lon, "parked"
			if u, ok := byUser[kept.User]; ok && kept.Role != "passenger" {
				vs.Driver, vs.DriverPerson, vs.DriverSince = u.Name, u.Person, kept.TS
			}
		}
		if vs.HasPos {
			if z := matchZone(vs.Lat, vs.Lon, zones); z != nil {
				vs.Zone = z.Name
				if z.ID == "zone.home" {
					vs.Zone = "home"
				}
			}
		}
		out = append(out, vs)
	}
	return out
}

// betterLast: l is a better answer to "when was the vehicle last used, and by whom" than cur: it ended later, or
// ended about when cur did (two phones in one drive) and is the driver's.
func betterLast(cur, l vehicleLeg) bool {
	rank := func(x vehicleLeg) int {
		switch x.Role {
		case "driver":
			return 2
		case "passenger":
			return 0
		}
		return 1
	}
	if d := l.End - cur.End; d > 300 || d > 0 && rank(l) >= rank(cur) {
		return true
	}
	return l.End-cur.End > -300 && rank(l) > rank(cur)
}

func copyLegs(m map[int64]vehicleLeg) map[int64]vehicleLeg {
	out := make(map[int64]vehicleLeg, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ---------------------------------------------------------------- entities

func vehicleDevice(v Vehicle) Device {
	return Device{ID: fmt.Sprintf("moonpebble_v%d", v.ID), Name: "Moonpebble " + v.Name}
}

func vehicleEntities(v Vehicle, unit string) map[string]EntityDef {
	dev := vehicleDevice(v)
	obj := "moonpebble_vehicle_" + v.Slug
	key := fmt.Sprintf("v%d_", v.ID)
	mk := func(comp, k, name string) EntityDef {
		o := obj
		if k != "" {
			o += "_" + k
		}
		kk := key + k
		if k == "" {
			kk = key + "tracker"
		}
		return EntityDef{Component: comp, Key: kk, ObjectID: o, Name: name, Device: dev, Precision: -1}
	}
	e := map[string]EntityDef{}
	st := mk("sensor", "status", "Status")
	st.DeviceClass, st.Icon = "enum", "mdi:car-connected"
	st.Options = []string{"in_use", "parked", "unknown"}
	e[st.Key] = st
	dr := mk("sensor", "driver", "Driver")
	dr.Icon = "mdi:steering"
	e[dr.Key] = dr
	tr := mk("device_tracker", "", "Location")
	tr.Icon = "mdi:car-search"
	e[tr.Key] = tr
	dt := mk("sensor", "distance_today", "Distance today")
	dt.DeviceClass, dt.StateClass, dt.Unit, dt.Precision, dt.LastReset = "distance", "total", unit, 1, true
	e[dt.Key] = dt
	dm := mk("sensor", "distance_month", "Distance this month")
	dm.DeviceClass, dm.StateClass, dm.Unit, dm.Precision, dm.LastReset = "distance", "total", unit, 0, true
	e[dm.Key] = dm
	da := mk("sensor", "distance", "Distance")
	da.DeviceClass, da.StateClass, da.Unit, da.Precision = "distance", "total", unit, 0
	e[da.Key] = da
	lu := mk("sensor", "last_used", "Last used")
	lu.DeviceClass, lu.Icon = "timestamp", "mdi:clock-check-outline"
	e[lu.Key] = lu
	return e
}

// vehicleEntityStates builds the entities of one vehicle's device. The tracker is left out while nothing is known
// about where the vehicle is.
func vehicleEntityStates(vs VehicleStatus, unit string, div float64) []entityState {
	v := vs.Vehicle
	defs := vehicleEntities(v, unit)
	k := func(s string) EntityDef { return defs[fmt.Sprintf("v%d_%s", v.ID, s)] }
	base := map[string]any{"vehicle_id": v.ID, "vehicle": v.DisplayText(), "kind": nullIfEmpty(v.Kind), "mode": nullIfEmpty(v.Mode)}
	with := func(extra map[string]any) map[string]any {
		a := copyMap(base)
		for k, x := range extra {
			a[k] = x
		}
		return a
	}
	reset := func(ts int64) map[string]any {
		a := copyMap(base)
		if ts > 0 {
			a["last_reset"] = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
		return a
	}
	occ := make([]map[string]any, 0, len(vs.Occupants))
	seat := map[string]any{}
	for _, o := range vs.Occupants {
		occ = append(occ, map[string]any{"name": o.Name, "person": nullIfEmpty(o.Person), "seat": nullIfEmpty(o.Seat)})
		seat[o.Name] = nullIfEmpty(o.Seat)
	}
	driver := vs.Driver
	if driver == "" {
		driver = "unknown"
	}
	if vs.Driver == "" && vs.Status == "parked" {
		driver = "unknown"
	}
	out := []entityState{
		{k("status"), vs.Status, with(map[string]any{"occupants": occ, "seat": seat, "since": isoOrNil(vs.Since), "position": nullIfEmpty(vs.PosFrom)})},
		{k("driver"), driver, with(map[string]any{"person": nullIfEmpty(vs.DriverPerson), "now": vs.DriverNow, "since": isoOrNil(vs.DriverSince), "occupants": occ, "seat": seat})},
		{k("distance_today"), fmt.Sprintf("%.2f", vs.DistToday/div), reset(vs.DayStart)},
		{k("distance_month"), fmt.Sprintf("%.1f", vs.DistMonth/div), reset(vs.MonthStart)},
		{k("distance"), fmt.Sprintf("%.1f", vs.DistAll/div), with(nil)},
		{k("last_used"), isoTS(vs.LastUsed), with(nil)},
	}
	// Which of the vehicle's entities each is, so a card finds them whatever Home Assistant has named them.
	for i := range out {
		out[i].Attrs["metric"] = strings.TrimPrefix(out[i].Def.Key, fmt.Sprintf("v%d_", v.ID))
	}
	if vs.HasPos {
		acc := vs.Acc
		if acc <= 0 {
			acc = 25
		}
		state := "not_home"
		if vs.Zone != "" {
			state = vs.Zone
		}
		out = append(out, entityState{k("tracker"), state, with(map[string]any{
			"latitude": round5(vs.Lat), "longitude": round5(vs.Lon), "gps_accuracy": math.Round(acc),
			"source_type": "gps", "status": vs.Status, "position": vs.PosFrom, "driver": nullIfEmpty(vs.Driver), "metric": "tracker",
		})})
	}
	return out
}

// publishVehicles gives every vehicle with a device its entities, and takes them from Home Assistant when the
// vehicle is deleted, archived or has the device switched off.
func (r *Reporter) publishVehicles(states []VehicleStatus) {
	unit, div := r.unit()
	now := map[int64]bool{}
	for _, vs := range states {
		now[vs.Vehicle.ID] = true
		list := []EntityDef{}
		for _, es := range vehicleEntityStates(vs, unit, div) {
			if err := r.pub.Publish(es.Def, es.State, es.Attrs); err != nil {
				log.Printf("entities: %s: %v", es.Def.ObjectID, err)
			}
			list = append(list, es.Def)
		}
		r.mu.Lock()
		if r.vseen == nil {
			r.vseen = map[int64][]EntityDef{}
		}
		prev := r.vseen[vs.Vehicle.ID]
		r.vseen[vs.Vehicle.ID] = list
		r.mu.Unlock()
		// The tracker goes when nothing is known about where the vehicle is.
		if up, ok := r.pub.(unpublisher); ok {
			have := map[string]bool{}
			for _, d := range list {
				have[d.Key] = true
			}
			for _, d := range prev {
				if !have[d.Key] {
					up.Unpublish(d)
				}
			}
		}
	}
	up, ok := r.pub.(unpublisher)
	r.mu.Lock()
	var gone []EntityDef
	for id, defs := range r.vseen {
		if !now[id] {
			gone = append(gone, defs...)
			delete(r.vseen, id)
		}
	}
	r.mu.Unlock()
	if ok {
		for _, d := range gone {
			up.Unpublish(d)
		}
	}
}

// unpublisher is a publisher that can take entities back from Home Assistant (MQTT discovery).
type unpublisher interface {
	Unpublish(EntityDef)
}

// ---------------------------------------------------------------- events

// vehicleSeen is what the reporter last knew of the vehicle a person was in.
type vehicleSeen struct {
	vehicle  int64
	since    int64
	seat     string
	signal   string
	value    string
	lat, lon float64
	outSince int64 // when the signal ended, 0 while it holds
}

type vehicleEvent struct {
	Name string
	Data map[string]any
}

// vehicleEventer decides which entered / left events to fire. A person's last live vehicle is kept; entering fires
// at once, leaving only after the signal has stayed gone for the flap window, so a call that drops CarPlay for 30
// seconds fires nothing.
type vehicleEventer struct {
	mu   sync.Mutex
	seen map[int64]*vehicleSeen
}

func newVehicleEventer() *vehicleEventer { return &vehicleEventer{seen: map[int64]*vehicleSeen{}} }

func vehicleEventData(u User, v Vehicle, rec vehicleSeen) map[string]any {
	return map[string]any{
		"person": u.Person, "name": u.Name, "moonpebble_user": u.ID,
		"vehicle_id": v.ID, "vehicle": v.DisplayText(), "kind": nullIfEmpty(v.Kind), "seat": nullIfEmpty(rec.seat),
		"signal": nullIfEmpty(rec.signal), "value": nullIfEmpty(rec.value),
		"latitude": nullIfZero(rec.lat), "longitude": nullIfZero(rec.lon),
	}
}

// step looks at one person's live vehicle. It returns the events to fire, and when to look again (0: no need) so a
// leaving that is still within the flap window is checked once it is over.
func (ve *vehicleEventer) step(u User, ps PersonStatus, seat string, cat *vehicleCatalog, now time.Time) ([]vehicleEvent, time.Duration) {
	ve.mu.Lock()
	defer ve.mu.Unlock()
	rec, known := ve.seen[u.ID]
	cur := ps.Vehicle
	if !known {
		// The first look at a person only learns where they are: being in a vehicle when Moonpebble starts is not
		// entering it.
		rec = &vehicleSeen{}
		ve.seen[u.ID] = rec
		if cur != nil {
			*rec = vehicleSeen{vehicle: cur.ID, since: cur.Since, seat: seat, signal: cur.Entity, value: cur.Value, lat: ps.LastLat, lon: ps.LastLon}
		}
		return nil, 0
	}
	wants := func(id int64) (Vehicle, bool) {
		v, ok := cat.vehicles[id]
		return v, ok && v.HAEvents && !v.Archived
	}
	var evs []vehicleEvent
	var again time.Duration
	left := func(at int64) {
		if v, ok := wants(rec.vehicle); ok {
			d := vehicleEventData(u, v, *rec)
			d["duration_min"] = max(at-rec.since, 0) / 60
			evs = append(evs, vehicleEvent{"moonpebble_vehicle_left", d})
		}
	}
	switch {
	case cur != nil && rec.vehicle == cur.ID:
		rec.outSince = 0 // the connection came back: nothing happened
		rec.seat = seat
		if ps.LastLat != 0 || ps.LastLon != 0 {
			rec.lat, rec.lon = ps.LastLat, ps.LastLon
		}
	case cur != nil:
		if rec.vehicle != 0 {
			left(firstNonZero(rec.outSince, now.Unix())) // straight into another one
		}
		*rec = vehicleSeen{vehicle: cur.ID, since: cur.Since, seat: seat, signal: cur.Entity, value: cur.Value, lat: ps.LastLat, lon: ps.LastLon}
		if v, ok := wants(cur.ID); ok {
			evs = append(evs, vehicleEvent{"moonpebble_vehicle_entered", vehicleEventData(u, v, *rec)})
		}
	case rec.vehicle != 0:
		window := time.Duration(vehicleFlapS) * time.Second
		switch {
		case rec.outSince == 0:
			rec.outSince, again = now.Unix(), window
		case now.Unix()-rec.outSince >= int64(vehicleFlapS):
			left(rec.outSince)
			*rec = vehicleSeen{}
		default:
			again = time.Duration(rec.outSince+int64(vehicleFlapS)-now.Unix()) * time.Second
		}
	}
	return evs, again
}

func firstNonZero(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

// tripEndedEvent is moonpebble_vehicle_trip_ended for the journey that ended at the stop the person has just
// arrived at: the last journey that ended by then, if it was in a vehicle that has events on. nil when there is
// none, or it was already reported (reported: the starts of the journeys reported lately).
func tripEndedEvent(u User, ps PersonStatus, day DaySummary, cat *vehicleCatalog, unit string, div float64, reported []int64) (*vehicleEvent, int64) {
	var idx = -1
	for i, e := range day.Entries {
		if e.Kind == "move" && e.End <= ps.PlaceSince+15*60 && (idx < 0 || e.End >= day.Entries[idx].End) {
			idx = i
		}
	}
	if idx < 0 {
		return nil, 0
	}
	e := day.Entries[idx]
	if slices.Contains(reported, e.Start) || e.Vehicle == nil || e.Vehicle.ID <= 0 {
		return nil, 0
	}
	v, ok := cat.vehicles[e.Vehicle.ID]
	if !ok || !v.HAEvents || v.Archived {
		return nil, 0
	}
	// Which signal said so: the leg of the vehicle that lasted longest.
	var best Segment
	for _, sg := range e.Segments {
		if sg.Vehicle == v.ID && sg.End-sg.Start >= best.End-best.Start {
			best = sg
		}
	}
	signal, value := "", ""
	if best.VehicleSignal != "" {
		signal, value, _ = strings.Cut(best.VehicleSignal, " = ")
	}
	from := ""
	if idx > 0 && day.Entries[idx-1].Kind == "stay" {
		if name, kind := placeName(day.Entries[idx-1]); kind != "unknown" {
			from = name
		}
	}
	speed := e.MaxKmh
	if unit == "mi" {
		speed = e.MaxKmh / 1.609344
	}
	d := vehicleEventData(u, v, vehicleSeen{seat: e.Vehicle.Role, signal: signal, value: value, lat: ps.PlaceLat, lon: ps.PlaceLon})
	d["from_place"], d["to_place"] = nullIfEmpty(from), nullIfEmpty(ps.Place)
	d["distance"], d["distance_m"], d["unit"] = math.Round(e.DistanceM/div*100)/100, int64(e.DistanceM), unit
	d["duration_min"] = (e.End - e.Start) / 60
	d["max_speed"], d["max_speed_unit"] = math.Round(speed*10)/10, unit+"/h"
	d["started"], d["ended"], d["mode"] = isoTS(e.Start), isoTS(e.End), nullIfEmpty(e.Mode)
	return &vehicleEvent{"moonpebble_vehicle_trip_ended", d}, e.Start
}
