package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Entities Moonpebble gives back to Home Assistant.
//
// With the Moonpebble integration installed in Home Assistant (integration.go)
// they are real entities: one device per person plus a Moonpebble hub device,
// unique ids, editable in the UI, a button to pull recorder history.
// Without it they are plain states set over the REST API (no devices, and
// they reappear after an HA restart on the next update).

type Device struct {
	ID   string
	Name string
}

type EntityDef struct {
	Component   string // sensor | binary_sensor | button | device_tracker
	Key         string // stable unique id suffix, e.g. u3_distance_today
	ObjectID    string // moonpebble_ana_distance_today
	Name        string // "Distance today"
	Device      Device
	DeviceClass string
	StateClass  string
	Unit        string
	Icon        string
	Category    string // diagnostic
	Options     []string
	Precision   int  // suggested display precision, -1 = none
	LastReset   bool // a "total" that starts again from 0: the state carries last_reset (see personStates)
}

type Publisher interface {
	Kind() string
	Publish(e EntityDef, state string, attrs map[string]any) error
	Close()
}

// ---------------------------------------------------------------- REST

type restPublisher struct{ ha *HA }

func (p *restPublisher) Kind() string { return "rest" }
func (p *restPublisher) Close()       {}
func (p *restPublisher) Publish(e EntityDef, state string, attrs map[string]any) error {
	if e.Component == "button" {
		return nil // needs the integration
	}
	a := map[string]any{"friendly_name": e.Device.Name + " " + strings.ToLower(e.Name[:1]) + e.Name[1:]}
	for k, v := range attrs {
		a[k] = v
	}
	if e.DeviceClass != "" {
		a["device_class"] = e.DeviceClass
	}
	if e.StateClass != "" {
		a["state_class"] = e.StateClass
	}
	if e.Unit != "" {
		a["unit_of_measurement"] = e.Unit
	}
	if e.Icon != "" {
		a["icon"] = e.Icon
	}
	if e.Options != nil {
		a["options"] = e.Options
	}
	return p.ha.post(context.Background(), "/api/states/"+e.Component+"."+e.ObjectID, map[string]any{"state": state, "attributes": a})
}

// ---------------------------------------------------------------- reporter

// Reporter keeps HA's view of Moonpebble current: every person's status after
// new points (debounced), every 5 minutes for time-based changes, and fires
// moonpebble_arrived / moonpebble_departed events.
type Reporter struct {
	ha         *HA
	st         *Store
	cfg        *Config
	calc       *statusCalc
	geo        *Geocoder
	pub        Publisher
	ip         *integrationPublisher // pub, when it is the integration's (nil in tests with a fake)
	kick       chan struct{}
	mu         sync.Mutex
	prev       map[int64]PersonStatus
	seen       map[int64][]EntityDef
	appPath    string
	lastImport ImportInfo

	// Vehicles (vehicle_report.go): their devices, which entities each was last given, and the events.
	veh      *vehicleReport
	vev      *vehicleEventer
	vseen    map[int64][]EntityDef
	tripSent map[int64][]int64                      // person -> starts of the journeys whose trip_ended event went lately
	emit     func(name string, data map[string]any) // where events go; Home Assistant's event API when nil
}

func NewReporter(ha *HA, st *Store, cfg *Config, geo *Geocoder) *Reporter {
	if ha == nil {
		return nil
	}
	r := &Reporter{
		ha: ha, st: st, cfg: cfg, geo: geo,
		calc: newStatusCalc(st, cfg, ha.Zones, geo),
		kick: make(chan struct{}, 1), prev: map[int64]PersonStatus{}, seen: map[int64][]EntityDef{},
		vev: newVehicleEventer(), vseen: map[int64][]EntityDef{}, tripSent: map[int64][]int64{},
	}
	r.ip = newIntegrationPublisher(&restPublisher{ha: ha}, r.onPress)
	r.pub = r.ip
	return r
}

// integ is the publisher the Home Assistant integration reads from; nil without a reporter.
func (r *Reporter) integ() *integrationPublisher {
	if r == nil {
		return nil
	}
	return r.ip
}

func (r *Reporter) Mode() string {
	if r == nil || r.pub == nil {
		return "off"
	}
	return r.pub.Kind()
}

// Kick asks for a refresh soon (coalesced).
func (r *Reporter) Kick() {
	if r == nil {
		return
	}
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// HistoryChanged is called after imports: finished days may differ now.
func (r *Reporter) HistoryChanged() {
	if r == nil {
		return
	}
	invalidateHistory()
	r.calc.forget()
	r.Kick()
}

func (r *Reporter) Run(ctx context.Context) {
	if r == nil {
		return
	}
	// Wait for HA (zones, time zone, persons) before the first report.
	for i := 0; i < 30 && r.ha.statusIs("connecting"); i++ {
		time.Sleep(time.Second)
	}
	if r.ip != nil {
		go installIntegration(ctx, r.ha, r.ip)
		log.Printf("entities: through the Moonpebble integration (plain REST states until it is installed)")
	}
	defer r.pub.Close()
	var info struct {
		Data struct {
			Slug string `json:"slug"`
		} `json:"data"`
	}
	if r.ha.supervisorGet(ctx, "/addons/self/info", &info) == nil && info.Data.Slug != "" {
		r.appPath = "/" + info.Data.Slug
	}

	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	var lastRun time.Time
	for {
		if wait := 10*time.Second - time.Since(lastRun); wait > 0 && !lastRun.IsZero() {
			// Debounce bursts of points (a phone flushing its queue).
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		lastRun = time.Now()
		r.reportAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-r.kick:
		}
	}
}

func (r *Reporter) onPress(key string) {
	switch key {
	case "backfill":
		go func() {
			n, err := r.ha.Backfill(context.Background(), 10)
			log.Printf("button: recorder backfill: %d points, err=%v", n, err)
			r.HistoryChanged()
		}()
	case "refresh":
		r.Kick()
	}
}

func (r *Reporter) reportAll(ctx context.Context) {
	if !r.cfg.PublishSensors {
		return // switched off in Settings: nothing is updated until it is back on
	}
	users, err := r.st.Users()
	if err != nil {
		return
	}
	loc := r.ha.Location()
	now := time.Now()
	live := map[int64]bool{}
	statuses := map[int64]PersonStatus{}
	for _, u := range users {
		live[u.ID] = true
		ps := r.calc.compute(u, loc, now)
		statuses[u.ID] = ps
		r.publishPerson(u, ps)
		r.events(ctx, u, ps)
	}
	r.reportVehicles(ctx, users, statuses, loc, now)
	r.publishHub(users)
	// People deleted in Moonpebble lose their entities too.
	if mp, ok := r.pub.(unpublisher); ok {
		r.mu.Lock()
		for id, defs := range r.seen {
			if !live[id] {
				for _, d := range defs {
					mp.Unpublish(d)
				}
				delete(r.seen, id)
			}
		}
		r.mu.Unlock()
	}
}

func (r *Reporter) unit() (string, float64) {
	if r.cfg.DistanceUnit == "mi" {
		return "mi", 1609.344
	}
	return "km", 1000
}

func personEntities(u User, slug string, unit string) map[string]EntityDef {
	dev := Device{ID: fmt.Sprintf("moonpebble_u%d", u.ID), Name: "Moonpebble " + u.Name}
	obj := "moonpebble_" + slug + "_"
	key := fmt.Sprintf("u%d_", u.ID)
	mk := func(comp, k, name string) EntityDef {
		return EntityDef{Component: comp, Key: key + k, ObjectID: obj + k, Name: name, Device: dev, Precision: -1}
	}
	e := map[string]EntityDef{}
	// "total" with last_reset at the start of the day / month, not "total_increasing": the newest fix can
	// still turn out to be a stray, or a trailing move a stay, so the number can go down a little, and HA
	// reads any drop of a total_increasing as a meter reset (counting the day twice).
	d := mk("sensor", "distance_today", "Distance today")
	d.DeviceClass, d.StateClass, d.Unit, d.Precision, d.LastReset = "distance", "total", unit, 1, true
	e[d.Key] = d
	m := mk("sensor", "distance_month", "Distance this month")
	m.DeviceClass, m.StateClass, m.Unit, m.Precision, m.LastReset = "distance", "total", unit, 0, true
	e[m.Key] = m
	p := mk("sensor", "place", "Place")
	p.Icon = "mdi:map-marker-radius"
	e[p.Key] = p
	ad := mk("sensor", "address", "Address")
	ad.Icon = "mdi:map-marker-outline"
	e[ad.Key] = ad
	since := mk("sensor", "place_since", "Arrived")
	since.DeviceClass, since.Icon = "timestamp", "mdi:map-marker-check"
	e[since.Key] = since
	mv := mk("binary_sensor", "moving", "Moving")
	mv.DeviceClass = "moving"
	e[mv.Key] = mv
	mode := mk("sensor", "travel_mode", "Travel mode")
	mode.DeviceClass, mode.Icon = "enum", "mdi:transit-transfer"
	mode.Options = []string{"stationary", "walking", "running", "cycling", "driving", "bus", "train", "boat", "motorcycle", "flying", "unknown"}
	e[mode.Key] = mode
	v := mk("sensor", "visits_today", "Visits today")
	v.StateClass, v.Icon = "measurement", "mdi:map-marker-multiple"
	e[v.Key] = v
	t := mk("sensor", "trips_today", "Trips today")
	t.StateClass, t.Icon = "measurement", "mdi:routes"
	e[t.Key] = t
	mt := mk("sensor", "moving_time_today", "Moving time today")
	mt.DeviceClass, mt.StateClass, mt.Unit, mt.Precision = "duration", "measurement", "min", 0
	e[mt.Key] = mt
	ls := mk("sensor", "last_seen", "Last seen")
	ls.DeviceClass, ls.Icon = "timestamp", "mdi:clock-check-outline"
	e[ls.Key] = ls
	veh := mk("sensor", "vehicle", "Vehicle")
	veh.Icon = "mdi:car-connected"
	e[veh.Key] = veh
	inv := mk("binary_sensor", "in_vehicle", "In a vehicle")
	inv.Icon = "mdi:car-seat"
	e[inv.Key] = inv
	tl := mk("sensor", "timeline", "Timeline")
	tl.Icon, tl.Category = "mdi:timeline-clock-outline", "diagnostic"
	e[tl.Key] = tl
	return e
}

// addressState is where they are as a street address, or unknown while they move (no address then).
// A state is at most 255 characters.
func addressState(ps PersonStatus) string {
	a := ps.Address
	if a == "" && ps.PlaceKind == "address" {
		a = ps.Place
	}
	if a == "" {
		return "unknown"
	}
	if r := []rune(a); len(r) > 255 {
		a = string(r[:255])
	}
	return a
}

func isoTS(ts int64) string {
	if ts <= 0 {
		return "unknown"
	}
	return time.Unix(ts, 0).UTC().Format(time.RFC3339)
}

// entityState is one entity's definition with the state and attributes it
// should have right now.
type entityState struct {
	Def   EntityDef
	State string
	Attrs map[string]any
}

// personStates builds every entity of one person. It is shared by the
// publisher and by /api/ha/preview, which shows what Home Assistant sees.
func personStates(u User, ps PersonStatus, unit string, div float64, appPath string) []entityState {
	defs := personEntities(u, ps.Slug, unit)
	k := func(s string) EntityDef { return defs[fmt.Sprintf("u%d_%s", u.ID, s)] }
	common := map[string]any{"person": u.Person, "moonpebble_user": u.ID}
	place := ps.Place
	if place == "" {
		place = map[bool]string{true: "Traveling", false: "Unknown"}[ps.Moving]
	}
	withReset := func(ts int64) map[string]any {
		a := map[string]any{"person": u.Person, "moonpebble_user": u.ID}
		if ts > 0 {
			a["last_reset"] = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
		return a
	}
	var vehicle any
	if ps.Vehicle != nil {
		vehicle = ps.Vehicle.Display
	}
	out := []entityState{
		{k("distance_today"), fmt.Sprintf("%.2f", ps.DistanceToday/div), withReset(ps.DayStart)},
		{k("distance_month"), fmt.Sprintf("%.1f", ps.DistanceMonth/div), withReset(ps.MonthStart)},
		{k("place"), place, map[string]any{
			"kind": ps.PlaceKind, "zone": nullIfEmpty(ps.PlaceZone), "group": nullIfEmpty(ps.PlaceGroup), "since": isoOrNil(ps.PlaceSince),
			"latitude": nullIfZero(ps.PlaceLat), "longitude": nullIfZero(ps.PlaceLon), "person": u.Person,
			"address": nullIfEmpty(ps.Address), "moonpebble_user": u.ID,
		}},
		{k("address"), addressState(ps), map[string]any{"place": place, "latitude": nullIfZero(ps.PlaceLat), "longitude": nullIfZero(ps.PlaceLon), "person": u.Person, "moonpebble_user": u.ID}},
		{k("place_since"), isoTS(ps.PlaceSince), common},
		{k("moving"), map[bool]string{true: "on", false: "off"}[ps.Moving], map[string]any{"mode": ps.Mode, "person": u.Person, "vehicle": vehicle}},
		{k("travel_mode"), ps.Mode, common},
		{k("visits_today"), strconv.Itoa(ps.VisitsToday), common},
		{k("trips_today"), strconv.Itoa(ps.TripsToday), common},
		{k("moving_time_today"), strconv.FormatInt(ps.MovingTodayS/60, 10), common},
		{k("last_seen"), isoTS(ps.LastSeen), common},
		// Everything the dashboard cards need, in one entity.
		{k("timeline"), strconv.Itoa(ps.VisitsToday), map[string]any{
			"person": u.Person, "name": u.Name, "color": u.Color, "moonpebble_user": u.ID, "date": ps.Date,
			"place": place, "place_kind": ps.PlaceKind, "zone": nullIfEmpty(ps.PlaceZone), "place_group": nullIfEmpty(ps.PlaceGroup), "place_since": isoOrNil(ps.PlaceSince),
			"latitude": nullIfZero(ps.PlaceLat), "longitude": nullIfZero(ps.PlaceLon), "address": nullIfEmpty(ps.Address),
			"moving": ps.Moving, "mode": ps.Mode, "last_seen": isoOrNil(ps.LastSeen),
			"distance_m": int64(ps.DistanceToday), "month_m": int64(ps.DistanceMonth), "moving_s": ps.MovingTodayS,
			"trips": ps.TripsToday, "points": ps.PointsToday, "unit": unit, "entries": ps.Timeline, "route": ps.Route,
			"week": ps.Week, "app_path": nullIfEmpty(appPath), "vehicle": vehicle, "in_vehicle": ps.InVehicle,
		}},
	}
	if ps.VehiclesOn {
		out = append(out, vehicleStates(k, u, ps)...)
	}
	return out
}

// vehicleStates are the person's vehicle entities: which vehicle they are in, and whether they are in one.
func vehicleStates(k func(string) EntityDef, u User, ps PersonStatus) []entityState {
	state, attrs := "none", map[string]any{"person": u.Person, "moonpebble_user": u.ID}
	if v := ps.Vehicle; v != nil {
		state = v.Display
		if r := []rune(state); len(r) > 255 {
			state = string(r[:255])
		}
		attrs["vehicle_id"], attrs["name"], attrs["kind"], attrs["mode"] = v.ID, v.Name, nullIfEmpty(v.Kind), nullIfEmpty(v.Mode)
		attrs["make"], attrs["model"], attrs["color"] = nullIfEmpty(v.Make), nullIfEmpty(v.Model), nullIfEmpty(v.Color)
		attrs["year"] = nil
		if v.Year > 0 {
			attrs["year"] = v.Year
		}
		attrs["role"], attrs["since"], attrs["signal"], attrs["value"], attrs["strong"] = nullIfEmpty(v.Role), isoOrNil(v.Since), v.Entity, v.Value, v.Strong
		attrs["moving"] = ps.Moving
	}
	in := map[string]any{"person": u.Person, "moonpebble_user": u.ID, "vehicle": nil}
	if ps.Vehicle != nil {
		in["vehicle"], in["vehicle_id"] = ps.Vehicle.Display, ps.Vehicle.ID
	}
	return []entityState{
		{k("vehicle"), state, attrs},
		{k("in_vehicle"), map[bool]string{true: "on", false: "off"}[ps.InVehicle], in},
	}
}

func (r *Reporter) publishPerson(u User, ps PersonStatus) {
	unit, div := r.unit()
	states := personStates(u, ps, unit, div, r.appPath)
	list := make([]EntityDef, 0, len(states))
	for _, es := range states {
		if err := r.pub.Publish(es.Def, es.State, es.Attrs); err != nil {
			log.Printf("entities: %s: %v", es.Def.ObjectID, err)
		}
		list = append(list, es.Def)
	}
	r.mu.Lock()
	prev := r.seen[u.ID]
	r.seen[u.ID] = list
	r.mu.Unlock()
	// An entity no longer published (the last vehicle deleted) goes from Home Assistant too.
	if mp, ok := r.pub.(unpublisher); ok {
		now := map[string]bool{}
		for _, d := range list {
			now[d.Key] = true
		}
		for _, d := range prev {
			if !now[d.Key] {
				mp.Unpublish(d)
			}
		}
	}
}

// hubStates builds the Moonpebble hub device's diagnostic entities.
func hubStates(st *Store, geo *Geocoder, users []User, appPath string) []entityState {
	dev := Device{ID: "moonpebble", Name: "Moonpebble"}
	ent := func(key, name string) EntityDef {
		return EntityDef{Component: "sensor", Key: key, ObjectID: "moonpebble_" + key, Name: name, Device: dev, Category: "diagnostic", Precision: -1}
	}
	var total int64
	for _, u := range users {
		total += u.Points
	}
	if infos, err := st.Sources(); err == nil {
		total = 0
		for _, si := range infos {
			total += si.Count
		}
	}
	out := []entityState{}
	pts := ent("points", "Points stored")
	pts.StateClass, pts.Icon = "total", "mdi:map-marker-path"
	out = append(out, entityState{pts, strconv.FormatInt(total, 10), map[string]any{"app_path": nullIfEmpty(appPath)}})
	people := ent("people", "People")
	people.Icon = "mdi:account-group"
	names := make([]map[string]any, 0, len(users))
	for _, u := range users {
		names = append(names, map[string]any{"name": u.Name, "person": u.Person, "timeline": "sensor.moonpebble_" + userSlug(u) + "_timeline"})
	}
	out = append(out, entityState{people, strconv.Itoa(len(users)), map[string]any{"people": names, "app_path": nullIfEmpty(appPath)}})
	places, _ := st.Places()
	pl := ent("places", "Named places")
	pl.Icon = "mdi:map-marker-star"
	out = append(out, entityState{pl, strconv.Itoa(len(places)), nil})
	if imps, err := st.Imports(); err == nil && len(imps) > 0 {
		li := ent("last_import", "Last import")
		li.DeviceClass, li.Icon = "timestamp", "mdi:file-import"
		out = append(out, entityState{li, isoTS(imps[0].Created), map[string]any{"file": imps[0].Name, "format": imps[0].Format, "points": imps[0].Points, "places": imps[0].Places}})
	}
	gq := ent("geocoder_queue", "Addresses waiting")
	gq.StateClass, gq.Icon = "measurement", "mdi:map-search"
	out = append(out, entityState{gq, strconv.Itoa(geo.Pending()), map[string]any{"provider": geo.Provider(), "state": geo.Status().State, "error": nullIfEmpty(geo.Status().Error)}})
	return out
}

func (r *Reporter) publishHub(users []User) {
	for _, es := range hubStates(r.st, r.geo, users, r.appPath) {
		r.pub.Publish(es.Def, es.State, es.Attrs)
	}
	dev := Device{ID: "moonpebble", Name: "Moonpebble"}
	{
		b := EntityDef{Component: "button", Key: "backfill", ObjectID: "moonpebble_import_history", Name: "Import recorder history", Device: dev, Icon: "mdi:history", Category: "config", Precision: -1}
		r.pub.Publish(b, "", nil)
		rf := EntityDef{Component: "button", Key: "refresh", ObjectID: "moonpebble_refresh", Name: "Refresh", Device: dev, Icon: "mdi:refresh", Category: "diagnostic", Precision: -1}
		r.pub.Publish(rf, "", nil)
	}
}

// events fires moonpebble_arrived / moonpebble_departed when a person's
// place changes. Arrival is known once a stop has lasted the minimum stay
// (10 minutes by default); "since" carries the real arrival time.
func (r *Reporter) events(ctx context.Context, u User, ps PersonStatus) {
	r.mu.Lock()
	prev, had := r.prev[u.ID]
	r.prev[u.ID] = ps
	r.mu.Unlock()
	if !had || ps.Date != prev.Date && ps.Place == prev.Place {
		return
	}
	// Keyed by name: recomputing a day can nudge a stop's start time, which
	// must not read as leaving and coming back.
	key := func(p PersonStatus) string {
		if p.Place == "" || p.Moving {
			return ""
		}
		return p.Place
	}
	before, after := key(prev), key(ps)
	if before == after {
		return
	}
	base := map[string]any{"person": u.Person, "name": u.Name, "moonpebble_user": u.ID}
	if before != "" {
		ev := copyMap(base)
		ev["place"], ev["kind"], ev["zone"], ev["group"] = prev.Place, prev.PlaceKind, nullIfEmpty(prev.PlaceZone), nullIfEmpty(prev.PlaceGroup)
		ev["arrived"], ev["latitude"], ev["longitude"] = isoTS(prev.PlaceSince), prev.PlaceLat, prev.PlaceLon
		ev["duration_min"] = (time.Now().Unix() - prev.PlaceSince) / 60
		r.fire(ctx, "moonpebble_departed", ev)
	}
	if after != "" {
		ev := copyMap(base)
		ev["place"], ev["kind"], ev["zone"], ev["group"] = ps.Place, ps.PlaceKind, nullIfEmpty(ps.PlaceZone), nullIfEmpty(ps.PlaceGroup)
		ev["arrived"], ev["latitude"], ev["longitude"] = isoTS(ps.PlaceSince), ps.PlaceLat, ps.PlaceLon
		r.fire(ctx, "moonpebble_arrived", ev)
		r.tripEnded(ctx, u, ps)
	}
}

// fire sends an event to Home Assistant.
func (r *Reporter) fire(ctx context.Context, name string, data map[string]any) {
	if r.emit != nil {
		r.emit(name, data)
		return
	}
	r.ha.post(ctx, "/api/events/"+name, data)
}

// tripEnded fires moonpebble_vehicle_trip_ended for the journey that has just ended at the place the person arrived
// at, when it was in a vehicle with events on. Arrival already waits for the minimum stay, so it comes about ten
// minutes after parking.
func (r *Reporter) tripEnded(ctx context.Context, u User, ps PersonStatus) {
	cat := r.st.vehicleCat()
	anyOn := false
	for _, v := range cat.vehicles {
		anyOn = anyOn || v.HAEvents && !v.Archived
	}
	if !anyOn || ps.PlaceSince <= 0 {
		return
	}
	loc := r.ha.Location()
	if loc == nil {
		loc = time.Local
	}
	now := time.Now().In(loc)
	day0, err := time.ParseInLocation("2006-01-02", ps.Date, loc)
	if err != nil {
		day0 = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	}
	unit, div := r.unit()
	zones := r.calc.zonesNow()
	r.mu.Lock()
	last := r.tripSent[u.ID]
	r.mu.Unlock()
	day := userDay(r.st, u, day0, loc, r.cfg.Timeline, zones, r.geo, now)
	ev, start := tripEndedEvent(u, ps, day, cat, unit, div, last)
	if ev == nil && ps.PlaceSince < day0.Unix()+15*60 {
		// Arrived just after midnight: the journey was yesterday's.
		prev := userDay(r.st, u, day0.AddDate(0, 0, -1), loc, r.cfg.Timeline, zones, r.geo, now)
		ev, start = tripEndedEvent(u, ps, prev, cat, unit, div, last)
	}
	if ev == nil {
		return
	}
	r.mu.Lock()
	r.tripSent[u.ID] = append(r.tripSent[u.ID], start)
	if n := len(r.tripSent[u.ID]); n > 20 {
		r.tripSent[u.ID] = r.tripSent[u.ID][n-20:]
	}
	r.mu.Unlock()
	r.fire(ctx, ev.Name, ev.Data)
}

// reportVehicles gives the vehicles their devices and fires the vehicle events.
func (r *Reporter) reportVehicles(ctx context.Context, users []User, statuses map[int64]PersonStatus, loc *time.Location, now time.Time) {
	cat := r.st.vehicleCat()
	seats := liveSeats(cat, statuses, now, loc)
	var recheck time.Duration
	for _, u := range users {
		evs, again := r.vev.step(u, statuses[u.ID], seats[u.ID], cat, now)
		for _, ev := range evs {
			r.fire(ctx, ev.Name, ev.Data)
		}
		if again > 0 && (recheck == 0 || again < recheck) {
			recheck = again
		}
	}
	if recheck > 0 {
		// A signal that has just gone: look again once the flap window is over, whatever else happens by then.
		time.AfterFunc(recheck+time.Second, r.Kick)
	}
	if r.veh == nil {
		r.veh = newVehicleReport(r.st, r.cfg, r.calc.zonesNow)
	}
	r.publishVehicles(r.veh.compute(users, statuses, loc, now))
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+8)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullIfZero(f float64) any {
	if f == 0 {
		return nil
	}
	return round5(f)
}

func isoOrNil(ts int64) any {
	if ts <= 0 {
		return nil
	}
	return isoTS(ts)
}
