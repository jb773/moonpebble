package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// Phase 2b: a device per vehicle in Home Assistant, and its events.

func TestMergeVehicleDistanceCountsADriveOnce(t *testing.T) {
	legs := []vehicleLeg{
		{User: 1, Vehicle: 3, Start: 1000, End: 2000, DistanceM: 10_000},
		{User: 2, Vehicle: 3, Start: 1010, End: 2005, DistanceM: 9_900}, // the same drive, from the other phone
		{User: 1, Vehicle: 3, Start: 5000, End: 5600, DistanceM: 4_000}, // another drive in it later
		{User: 1, Vehicle: 5, Start: 1000, End: 2000, DistanceM: 7_000}, // another vehicle at the same time
	}
	got := mergeVehicleDistance(legs)
	if got[3] != 14_000 || got[5] != 7_000 {
		t.Fatalf("shared drive counted once, other vehicles separately: %v", got)
	}
	// One passenger joining for the last part only: still the same drive.
	got = mergeVehicleDistance([]vehicleLeg{
		{User: 1, Vehicle: 3, Start: 0, End: 1000, DistanceM: 20_000},
		{User: 2, Vehicle: 3, Start: 500, End: 1000, DistanceM: 9_000},
	})
	if got[3] != 20_000 {
		t.Errorf("a passenger who joined halfway: %v", got)
	}
	// Back to back is not overlapping: two drives, two distances.
	got = mergeVehicleDistance([]vehicleLeg{
		{User: 1, Vehicle: 3, Start: 0, End: 1000, DistanceM: 5_000},
		{User: 2, Vehicle: 3, Start: 1000, End: 2000, DistanceM: 6_000},
	})
	if got[3] != 11_000 {
		t.Errorf("one drive after the other: %v", got)
	}
}

// phase2Reporter is a reporter that publishes to a fake and fires events into a list.
type fakePub struct {
	mu     sync.Mutex
	kind   string
	states map[string]string
	attrs  map[string]map[string]any
	gone   []string
}

func (f *fakePub) Kind() string { return f.kind }
func (f *fakePub) Close()       {}
func (f *fakePub) Publish(e EntityDef, state string, attrs map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[e.Component+"."+e.ObjectID] = state
	f.attrs[e.Component+"."+e.ObjectID] = attrs
	return nil
}
func (f *fakePub) Unpublish(e EntityDef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone = append(f.gone, e.Component+"."+e.ObjectID)
	delete(f.states, e.Component+"."+e.ObjectID)
}

type firedEvent struct {
	name string
	data map[string]any
}

func newPhase2Reporter(f *phase2Fixture) (*Reporter, *fakePub, *[]firedEvent) {
	pub := &fakePub{kind: "mqtt", states: map[string]string{}, attrs: map[string]map[string]any{}}
	fired := &[]firedEvent{}
	cfg := &Config{Timeline: defaultTimeline, PublishSensors: true}
	r := &Reporter{st: f.st, cfg: cfg, pub: pub, kick: make(chan struct{}, 1),
		calc: newStatusCalc(f.st, cfg, func() []Zone { return f.zones }, nil),
		prev: map[int64]PersonStatus{}, seen: map[int64][]EntityDef{}, vev: newVehicleEventer(), vseen: map[int64][]EntityDef{}, tripSent: map[int64][]int64{}}
	r.emit = func(name string, data map[string]any) { *fired = append(*fired, firedEvent{name, data}) }
	return r, pub, fired
}

// putInCar corrects both of the sample day's journeys to the vehicle, for the person.
func (f *phase2Fixture) putInCar(t *testing.T, uid, vehicle int64, role string) {
	t.Helper()
	d := f.build()
	for _, e := range d.Entries {
		if e.Kind == "move" {
			if err := f.st.SetVehicleOverride(uid, e.Start, e.End, vehicle, role, false); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestVehicleDeviceEntitiesAndTracker(t *testing.T) {
	f := newPhase2Fixture(t)
	f.putInCar(t, f.u.ID, f.car, "driver")
	invalidateHistory()
	r, pub, _ := newPhase2Reporter(f)
	users, _ := f.st.Users()
	loc := f.loc
	now := f.day.AddDate(0, 0, 40).Add(12 * time.Hour) // the sample day is long over
	vr := newVehicleReport(f.st, r.cfg, func() []Zone { return f.zones })
	got := vr.compute(users, map[int64]PersonStatus{}, loc, now)
	if len(got) != 2 {
		t.Fatalf("a device for each of the two vehicles: %d", len(got))
	}
	var car VehicleStatus
	for _, vs := range got {
		if vs.Vehicle.ID == f.car {
			car = vs
		}
	}
	if car.Status != "parked" || !car.HasPos || car.PosFrom != "parked" {
		t.Fatalf("the Highlander should be parked where the last journey ended: %+v", car)
	}
	if d := haversine(car.Lat, car.Lon, 52.52, 13.405); d > 120 {
		t.Errorf("parked %.0f m from home, where the evening drive ended", d)
	}
	if car.Zone != "home" || car.Driver != "Test" || car.DriverSince == 0 || car.LastUsed != car.DriverSince {
		t.Errorf("zone %q driver %q since %d last used %d", car.Zone, car.Driver, car.DriverSince, car.LastUsed)
	}
	if car.DistAll <= 5_000 || car.DistToday != 0 || car.DistMonth != 0 {
		t.Errorf("distance today %.0f month %.0f all time %.0f", car.DistToday, car.DistMonth, car.DistAll)
	}
	for _, vs := range got {
		if vs.Vehicle.ID == f.bk && (vs.Status != "unknown" || vs.HasPos) {
			t.Errorf("a vehicle never used is unknown: %+v", vs)
		}
	}

	r.publishVehicles(got)
	for _, want := range []string{
		"sensor.moonpebble_vehicle_highlander_status", "sensor.moonpebble_vehicle_highlander_driver",
		"sensor.moonpebble_vehicle_highlander_distance_today", "sensor.moonpebble_vehicle_highlander_distance_month",
		"sensor.moonpebble_vehicle_highlander_distance", "sensor.moonpebble_vehicle_highlander_last_used",
		"device_tracker.moonpebble_vehicle_highlander", "sensor.moonpebble_vehicle_gravel_bike_status",
	} {
		if _, ok := pub.states[want]; !ok {
			t.Errorf("not published: %s (have %v)", want, keysOf(pub.states))
		}
	}
	if _, ok := pub.states["device_tracker.moonpebble_vehicle_gravel_bike"]; ok {
		t.Error("a tracker for a vehicle nobody knows the place of")
	}
	if pub.states["sensor.moonpebble_vehicle_highlander_status"] != "parked" || pub.states["sensor.moonpebble_vehicle_highlander_driver"] != "Test" ||
		pub.states["device_tracker.moonpebble_vehicle_highlander"] != "home" {
		t.Errorf("states: %v", pub.states)
	}
	a := pub.attrs["device_tracker.moonpebble_vehicle_highlander"]
	if a["latitude"] == nil || a["longitude"] == nil || a["gps_accuracy"] == nil || a["source_type"] != "gps" {
		t.Errorf("tracker attributes: %v", a)
	}

	// Entities come off Home Assistant when the vehicle is deleted, archived, or has the device switched off.
	for name, change := range map[string]func(v *Vehicle){
		"archived":       func(v *Vehicle) { v.Archived = true },
		"device off":     func(v *Vehicle) { v.HADevice = false },
		"deleted (here)": nil,
	} {
		r.publishVehicles(got)
		pub.gone = nil
		v, _ := f.st.Vehicle(f.car)
		switch {
		case change != nil:
			change(v)
			f.st.SaveVehicle(*v)
		default:
			f.st.DeleteVehicle(f.car)
		}
		next := vr.compute(users, map[int64]PersonStatus{}, loc, now)
		r.publishVehicles(next)
		gone := strings.Join(pub.gone, " ")
		if !strings.Contains(gone, "device_tracker.moonpebble_vehicle_highlander") || !strings.Contains(gone, "sensor.moonpebble_vehicle_highlander_status") {
			t.Errorf("%s: entities not taken from Home Assistant: %v", name, pub.gone)
		}
		if strings.Contains(gone, "gravel_bike") {
			t.Errorf("%s: another vehicle's entities went too: %v", name, pub.gone)
		}
		// put it back for the next round
		if change != nil {
			v, _ = f.st.Vehicle(f.car)
			v.Archived, v.HADevice = false, true
			f.st.SaveVehicle(*v)
		} else {
			id, _ := f.st.SaveVehicle(Vehicle{Name: "Highlander", Kind: "suv", Mode: "driving", Influence: "set", HADevice: true, HAEvents: true})
			f.car = id
			f.putInCar(t, f.u.ID, id, "driver")
		}
		invalidateHistory()
	}
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestVehicleDistanceIsTheVehiclesNotThePeoples(t *testing.T) {
	f := newPhase2Fixture(t)
	// Ben was in the same drives, from the same track.
	f.st.CreateUser("Ben", "person.ben", "")
	in, _ := f.st.NewInserter()
	for _, p := range sampleDay(f.day) {
		p.Source = "person.ben"
		in.Add(p)
	}
	in.Close()
	f.putInCar(t, 1, f.car, "driver")
	f.putInCar(t, 2, f.car, "passenger")
	invalidateHistory()
	users, _ := f.st.Users()
	vr := newVehicleReport(f.st, &Config{Timeline: defaultTimeline}, func() []Zone { return f.zones })
	now := f.day.AddDate(0, 0, 40).Add(12 * time.Hour)
	one := func(users []User) float64 {
		for _, vs := range vr.compute(users, map[int64]PersonStatus{}, f.loc, now) {
			if vs.Vehicle.ID == f.car {
				return vs.DistAll
			}
		}
		return -1
	}
	alone, both := one(users[:1]), one(users)
	if alone < 5_000 || both != alone {
		t.Fatalf("two people in the same drives count once: alone %.0f, both %.0f", alone, both)
	}
	// In different vehicles at the same time, each vehicle has its own distance.
	f.st.SetVehicleOverride(2, 0, 1<<40, 0, "", true)
	f.putInCar(t, 2, f.bk, "driver")
	invalidateHistory()
	dist := map[int64]float64{}
	for _, vs := range vr.compute(users, map[int64]PersonStatus{}, f.loc, now) {
		dist[vs.Vehicle.ID] = vs.DistAll
	}
	if dist[f.car] != alone || dist[f.bk] < 5_000 {
		t.Fatalf("legs in different vehicles count separately: %v (alone %.0f)", dist, alone)
	}
}

func TestVehicleDistanceTodayAndMonthAndLiveOccupant(t *testing.T) {
	f := newPhase2Fixture(t)
	users, _ := f.st.Users()
	loc := f.loc
	now := time.Date(2026, 12, 9, 15, 0, 0, 0, loc)
	today := time.Date(2026, 12, 9, 0, 0, 0, 0, loc)
	// Two phones saw the same morning drive today; it counts once.
	legs := []vehicleLeg{
		{User: 1, Vehicle: f.car, Start: today.Unix() + 8*3600, End: today.Unix() + 8*3600 + 1200, DistanceM: 6_000, Role: "driver"},
		{User: 2, Vehicle: f.car, Start: today.Unix() + 8*3600 + 30, End: today.Unix() + 8*3600 + 1190, DistanceM: 5_900, Role: "passenger"},
	}
	ps := PersonStatus{UserID: 1, VehicleLegs: legs[:1], Vehicle: &LiveVehicle{ID: f.car, Since: now.Unix() - 600, Role: "driver"}, LastLat: 52.53, LastLon: 13.39, LastAcc: 12}
	st2 := PersonStatus{UserID: 2, VehicleLegs: legs[1:]}
	f.st.CreateUser("Ben", "person.ben", "")
	users, _ = f.st.Users()
	vr := newVehicleReport(f.st, &Config{Timeline: defaultTimeline}, func() []Zone { return f.zones })
	got := vr.compute(users, map[int64]PersonStatus{1: ps, 2: st2}, loc, now)
	var car VehicleStatus
	for _, vs := range got {
		if vs.Vehicle.ID == f.car {
			car = vs
		}
	}
	if car.DistToday != 6_000 || car.DistMonth != 6_000 {
		t.Errorf("today %.0f month %.0f", car.DistToday, car.DistMonth)
	}
	if car.Status != "in_use" || car.Driver != "Test" || !car.DriverNow || car.LastUsed != now.Unix() {
		t.Errorf("in use: %+v", car)
	}
	// While in use it is where the person in it is, not where it was left.
	if !car.HasPos || car.PosFrom != "live" || car.Lat != 52.53 || car.Lon != 13.39 {
		t.Errorf("position while in use: %+v", car)
	}
	// With nobody saying who drives, one person alone in it is taken to be the driver, unless they are a passenger.
	ps.Vehicle.Role = ""
	got = vr.compute(users, map[int64]PersonStatus{1: ps, 2: st2}, loc, now)
	for _, vs := range got {
		if vs.Vehicle.ID == f.car && vs.Driver != "Test" {
			t.Errorf("alone in it with no seat known: driver %q", vs.Driver)
		}
	}
	ps.Vehicle.Role = "passenger"
	got = vr.compute(users, map[int64]PersonStatus{1: ps, 2: st2}, loc, now)
	for _, vs := range got {
		if vs.Vehicle.ID == f.car && (vs.Driver != "" || vs.Status != "in_use") {
			t.Errorf("a passenger is not the driver: %+v", vs)
		}
	}
}

func TestVehicleLeftAcrossMidnightAndDays(t *testing.T) {
	f := newPhase2Fixture(t)
	loc := f.loc
	// A drive from 23:50 to 00:10 two days after the sample day, with long stops either side.
	start := time.Date(2026, 6, 3, 23, 0, 0, 0, loc)
	var pts []Point
	add := func(ts int64, lat, lon float64) {
		pts = append(pts, Point{TS: ts, Lat: lat, Lon: lon, Source: "person.test"})
	}
	for i := 0; i < 50; i++ {
		add(start.Unix()+int64(i)*60, 48.1, 11.5)
	}
	for _, p := range trackAt(start.Unix()+50*60, 10, 120, 48.1, 11.5, 0.00126, 0) {
		add(p.TS, p.Lat, p.Lon)
	}
	endLat := 48.1 + 119*0.00126
	for i := 0; i < 50; i++ {
		add(start.Unix()+70*60+int64(i)*60, endLat, 11.5)
	}
	in, _ := f.st.NewInserter()
	for _, p := range pts {
		in.Add(p)
	}
	in.Close()
	// The Highlander was used on the sample day, then for this drive: across midnight into June 4th.
	f.putInCar(t, f.u.ID, f.car, "driver")
	f.st.SetVehicleOverride(f.u.ID, start.Unix()+49*60, start.Unix()+72*60, f.car, "driver", false)
	invalidateHistory()
	users, _ := f.st.Users()
	vr := newVehicleReport(f.st, &Config{Timeline: defaultTimeline}, func() []Zone { return f.zones })
	now := time.Date(2026, 6, 20, 12, 0, 0, 0, loc)
	var car VehicleStatus
	for _, vs := range vr.compute(users, map[int64]PersonStatus{}, loc, now) {
		if vs.Vehicle.ID == f.car {
			car = vs
		}
	}
	if car.Status != "parked" || !car.HasPos {
		t.Fatalf("parked: %+v", car)
	}
	if d := haversine(car.Lat, car.Lon, endLat, 11.5); d > 300 {
		t.Errorf("it was left %.0f m from where the drive across midnight ended (%.4f,%.4f)", d, car.Lat, car.Lon)
	}
	if car.LastUsed < start.Unix()+60*60 || car.LastUsed > start.Unix()+75*60 {
		t.Errorf("last used at %s, after midnight on the 4th", time.Unix(car.LastUsed, 0).In(loc))
	}
	// The last position is kept, so a vehicle not used for longer than the look-back still has one.
	kept, ok := vr.readKept(f.car)
	if !ok || kept.TS != car.LastUsed {
		t.Fatalf("kept: %+v %v", kept, ok)
	}
	late := now.AddDate(0, 0, 90)
	for _, vs := range newVehicleReport(f.st, &Config{Timeline: defaultTimeline}, func() []Zone { return f.zones }).compute(users, map[int64]PersonStatus{}, loc, late) {
		if vs.Vehicle.ID == f.car {
			if vs.Status != "parked" || !vs.HasPos || haversine(vs.Lat, vs.Lon, endLat, 11.5) > 300 || vs.LastUsed != car.LastUsed {
				t.Errorf("not used for 90 days: %+v", vs)
			}
		}
	}
}

func TestMQTTDeviceTrackerDiscovery(t *testing.T) {
	v := Vehicle{ID: 4, Name: "Highlander", Slug: "highlander"}
	e := vehicleEntities(v, "km")["v4_tracker"]
	cfg := discoveryConfig(e)
	if cfg["source_type"] != "gps" || cfg["json_attributes_topic"] != "moonpebble/v4_tracker/attributes" {
		t.Errorf("tracker discovery: %v", cfg)
	}
	if _, has := cfg["state_topic"]; has {
		t.Errorf("a tracker has no state topic: %v", cfg)
	}
	if cfg["unique_id"] != "moonpebble_v4_tracker" || cfg["default_entity_id"] != "device_tracker.moonpebble_vehicle_highlander" {
		t.Errorf("ids: %v", cfg)
	}
	dev := cfg["device"].(map[string]any)
	if dev["name"] != "Moonpebble Highlander" || dev["via_device"] != "moonpebble" {
		t.Errorf("device: %v", dev)
	}
	// A sensor of the same device still has its state topic.
	if s := discoveryConfig(vehicleEntities(v, "km")["v4_status"]); s["state_topic"] != "moonpebble/v4_status/state" || s["source_type"] != nil {
		t.Errorf("status discovery: %v", s)
	}
	// The distances are totals that start again, like the person's.
	if d := discoveryConfig(vehicleEntities(v, "km")["v4_distance_today"]); d["last_reset_value_template"] == nil || d["state_class"] != "total" {
		t.Errorf("distance today discovery: %v", d)
	}
}

// ---------------------------------------------------------------- events

func TestVehicleEnteredLeftOnceAndDropoutsFireNothing(t *testing.T) {
	cat := &vehicleCatalog{vehicles: map[int64]Vehicle{3: {ID: 3, Name: "Highlander", Kind: "suv", HAEvents: true}}}
	ve := newVehicleEventer()
	u := User{ID: 1, Name: "Ana", Person: "person.ana"}
	t0 := time.Unix(1_800_000_000, 0)
	in := func(since int64) PersonStatus {
		return PersonStatus{Vehicle: &LiveVehicle{ID: 3, Since: since, Entity: "sensor.p_wifi_connection", Value: "DIRECT-Highlander"}, LastLat: 52.5, LastLon: 13.4}
	}
	out := PersonStatus{LastLat: 52.6, LastLon: 13.5}
	names := func(evs []vehicleEvent) string {
		var n []string
		for _, e := range evs {
			n = append(n, strings.TrimPrefix(e.Name, "moonpebble_vehicle_"))
		}
		return strings.Join(n, ",")
	}
	step := func(ps PersonStatus, at time.Time, seat string) ([]vehicleEvent, time.Duration) {
		return ve.step(u, ps, seat, cat, at)
	}

	// Already in it when Moonpebble starts: not entering.
	if evs, _ := step(in(t0.Unix()-300), t0, "driver"); len(evs) != 0 {
		t.Fatalf("first look fired %s", names(evs))
	}
	// A call that drops the connection for 30 seconds: nothing, either way.
	if evs, again := step(out, t0.Add(10*time.Minute), ""); len(evs) != 0 || again <= 0 {
		t.Fatalf("a signal that went: %s, look again in %v", names(evs), again)
	}
	if evs, _ := step(in(t0.Unix()+600+30), t0.Add(10*time.Minute+30*time.Second), "driver"); len(evs) != 0 {
		t.Fatalf("it came back after 30 s and fired %s", names(evs))
	}
	if evs, _ := step(out, t0.Add(20*time.Minute), ""); len(evs) != 0 {
		t.Fatalf("went again: %s", names(evs))
	}
	if evs, _ := step(out, t0.Add(20*time.Minute+90*time.Second), ""); len(evs) != 0 {
		t.Fatalf("not yet two minutes: %s", names(evs))
	}
	evs, _ := step(out, t0.Add(20*time.Minute+130*time.Second), "")
	if names(evs) != "left" {
		t.Fatalf("gone for the flap window: %s", names(evs))
	}
	d := evs[0].Data
	if d["person"] != "person.ana" || d["vehicle_id"] != int64(3) || d["vehicle"] != "Highlander" || d["signal"] != "sensor.p_wifi_connection" ||
		d["value"] != "DIRECT-Highlander" || d["seat"] != "driver" || d["duration_min"] != int64(20+5) {
		t.Errorf("left data: %v", d)
	}
	if evs, _ := step(out, t0.Add(30*time.Minute), ""); len(evs) != 0 {
		t.Fatalf("left twice: %s", names(evs))
	}
	// A new drive: entered once, once more it is in it nothing happens.
	enter := t0.Add(2 * time.Hour)
	evs, _ = step(in(enter.Unix()), enter, "passenger")
	if names(evs) != "entered" || evs[0].Data["seat"] != "passenger" || evs[0].Data["latitude"] != 52.5 {
		t.Fatalf("entering: %s %v", names(evs), evs)
	}
	if evs, _ := step(in(enter.Unix()), enter.Add(5*time.Minute), "passenger"); len(evs) != 0 {
		t.Fatalf("still in it: %s", names(evs))
	}
	// Straight into another vehicle: left the first, entered the second.
	cat.vehicles[5] = Vehicle{ID: 5, Name: "Gravel bike", HAEvents: true}
	other := in(enter.Unix() + 900)
	other.Vehicle.ID = 5
	if evs, _ := step(other, enter.Add(15*time.Minute), ""); names(evs) != "left,entered" {
		t.Fatalf("changing vehicle: %s", names(evs))
	}

	// A vehicle with events off fires nothing, whatever happens.
	cat.vehicles[3] = Vehicle{ID: 3, Name: "Highlander", HAEvents: false}
	quiet := newVehicleEventer()
	quiet.step(u, out, "", cat, t0)
	if evs, _ := quiet.step(u, in(t0.Unix()), "driver", cat, t0.Add(time.Minute)); len(evs) != 0 {
		t.Fatalf("events off, yet %s", names(evs))
	}
	quiet.step(u, out, "", cat, t0.Add(time.Hour))
	if evs, _ := quiet.step(u, out, "", cat, t0.Add(2*time.Hour)); len(evs) != 0 {
		t.Fatalf("events off, yet %s", names(evs))
	}
}

func TestVehicleTripEndedFiresOnceAtArrival(t *testing.T) {
	f := newPhase2Fixture(t)
	f.putInCar(t, f.u.ID, f.car, "driver")
	invalidateHistory()
	day := f.build()
	var drive Entry
	var stay Entry
	for i, e := range day.Entries {
		if e.Kind == "move" {
			drive = e
			if i+1 < len(day.Entries) {
				stay = day.Entries[i+1]
			}
		}
	}
	if stay.Kind != "stay" || stay.Place != "Home" {
		t.Fatalf("fixture: the evening drive should end at home: %+v", day.Entries)
	}
	cat := f.st.vehicleCat()
	ps := PersonStatus{Place: "Home", PlaceKind: "zone", PlaceSince: stay.Start, PlaceLat: stay.Lat, PlaceLon: stay.Lon, Date: "2026-06-01"}
	ev, start := tripEndedEvent(f.u, ps, day, cat, "km", 1000, nil)
	if ev == nil || ev.Name != "moonpebble_vehicle_trip_ended" || start != drive.Start {
		t.Fatalf("trip ended: %+v", ev)
	}
	d := ev.Data
	if d["vehicle"] != "Highlander" || d["to_place"] != "Home" || d["from_place"] != "Office" || d["seat"] != "driver" ||
		d["distance_m"] != int64(drive.DistanceM) || d["unit"] != "km" || d["mode"] != "driving" {
		t.Errorf("data: %v", d)
	}
	if d["duration_min"] != (drive.End-drive.Start)/60 || d["started"] != isoTS(drive.Start) || d["ended"] != isoTS(drive.End) {
		t.Errorf("times: %v", d)
	}
	if km, _ := d["distance"].(float64); km < 1 || km*1000 > drive.DistanceM+10 || km*1000 < drive.DistanceM-10 {
		t.Errorf("distance in the user's unit: %v for %.0f m", d["distance"], drive.DistanceM)
	}
	if mi, _ := tripEndedEvent(f.u, ps, day, cat, "mi", 1609.344, nil); mi.Data["distance"].(float64) >= d["distance"].(float64) || mi.Data["unit"] != "mi" {
		t.Errorf("miles: %v", mi.Data)
	}
	if again, _ := tripEndedEvent(f.u, ps, day, cat, "km", 1000, []int64{start}); again != nil {
		t.Errorf("reported twice")
	}
	// Events off, another vehicle, or no vehicle: nothing.
	off, _ := f.st.Vehicle(f.car)
	off.HAEvents = false
	f.st.SaveVehicle(*off)
	if ev, _ := tripEndedEvent(f.u, ps, day, f.st.vehicleCat(), "km", 1000, nil); ev != nil {
		t.Errorf("events off, yet fired")
	}
	f.st.SetVehicleOverride(f.u.ID, 0, 1<<40, 0, "", true)
	f.st.SetVehicleOverride(f.u.ID, drive.Start, drive.End, otherVehicleID, "", false)
	invalidateHistory()
	if ev, _ := tripEndedEvent(f.u, ps, f.build(), f.st.vehicleCat(), "km", 1000, nil); ev != nil {
		t.Errorf("another vehicle has no events")
	}
}

func TestReporterFiresTripEndedWithArrival(t *testing.T) {
	f := newPhase2Fixture(t)
	f.putInCar(t, f.u.ID, f.car, "driver")
	invalidateHistory()
	r, _, fired := newPhase2Reporter(f)
	day := f.build()
	var stay Entry
	for i, e := range day.Entries {
		if e.Kind == "move" && i+1 < len(day.Entries) {
			stay = day.Entries[i+1]
		}
	}
	at := PersonStatus{Place: "Office", PlaceKind: "zone", PlaceSince: day.Entries[1].Start, Date: "2026-06-01"}
	home := PersonStatus{Place: "Home", PlaceKind: "zone", PlaceSince: stay.Start, PlaceLat: stay.Lat, PlaceLon: stay.Lon, Date: "2026-06-01"}
	ctx := context.Background()
	r.events(ctx, f.u, at) // the first look only learns
	r.events(ctx, f.u, home)
	var kinds []string
	for _, e := range *fired {
		kinds = append(kinds, e.name)
	}
	if strings.Join(kinds, ",") != "moonpebble_departed,moonpebble_arrived,moonpebble_vehicle_trip_ended" {
		t.Fatalf("events: %v", kinds)
	}
	r.events(ctx, f.u, at)   // the morning drive ends at the office...
	r.events(ctx, f.u, home) // ...and arriving home a second time must not repeat the evening's
	r.events(ctx, f.u, at)
	r.events(ctx, f.u, home)
	started := map[any]int{}
	for _, e := range *fired {
		if e.name == "moonpebble_vehicle_trip_ended" {
			started[e.data["started"]]++
		}
	}
	if len(started) != 2 {
		t.Errorf("two journeys, got %v", started)
	}
	for s, n := range started {
		if n != 1 {
			t.Errorf("the journey that started %v fired %d times", s, n)
		}
	}
}
