package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Phase 2a: corrections, why a journey has its vehicle, and who usually drives.

// phase2Fixture is a person with the sample day (a drive to work, a drive home) and two vehicles set up.
type phase2Fixture struct {
	st      *Store
	u       User
	loc     *time.Location
	day     time.Time
	zones   []Zone
	car, bk int64
}

func newPhase2Fixture(t *testing.T) *phase2Fixture {
	t.Helper()
	st := newStore(t)
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	for _, p := range sampleDay(day) {
		in.Add(p)
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	u, _ := st.User(1)
	car, err := st.SaveVehicle(Vehicle{Name: "Highlander", Kind: "suv", Mode: "driving", Influence: "set", HADevice: true, HAEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	bk, err := st.SaveVehicle(Vehicle{Name: "Gravel bike", Kind: "bicycle", Mode: "cycling", Influence: "set", HADevice: true, HAEvents: true})
	if err != nil {
		t.Fatal(err)
	}
	return &phase2Fixture{st: st, u: *u, loc: loc, day: day, car: car, bk: bk, zones: []Zone{
		{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100},
		{ID: "zone.work", Name: "Office", Lat: 52.545, Lon: 13.36, RadiusM: 150},
	}}
}

func (f *phase2Fixture) build() DaySummary {
	return userDay(f.st, f.u, f.day, f.loc, defaultTimeline, f.zones, nil, f.day.Add(30*time.Hour))
}

// homeDrive is the evening journey home.
func (f *phase2Fixture) homeDrive(t *testing.T) Entry {
	t.Helper()
	var last *Entry
	d := f.build()
	for i := range d.Entries {
		if d.Entries[i].Kind == "move" {
			last = &d.Entries[i]
		}
	}
	if last == nil {
		t.Fatal("no journey in the fixture")
	}
	return *last
}

func TestVehicleCorrectionSetsVehicleAndSeat(t *testing.T) {
	f := newPhase2Fixture(t)
	e := f.homeDrive(t)
	if e.Vehicle != nil {
		t.Fatalf("the fixture has no signals, yet a vehicle: %+v", e.Vehicle)
	}
	before := e.Mode

	if err := f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, f.car, "passenger", false); err != nil {
		t.Fatal(err)
	}
	e = f.homeDrive(t)
	if e.Vehicle == nil || e.Vehicle.ID != f.car || e.Vehicle.Role != "passenger" || e.Vehicle.Mode != "driving" {
		t.Fatalf("corrected to the Highlander as a passenger: %+v", e.Vehicle)
	}
	if e.Mode != "driving" {
		t.Errorf("the Highlander sets the mode, as a detected one would: %s", e.Mode)
	}
	for _, sg := range e.Segments {
		if sg.Mode != "stationary" && (sg.VehicleFrom != "corrected" || sg.Vehicle != f.car || sg.VehicleSignal != "") {
			t.Errorf("leg not marked as corrected: %+v", sg)
		}
	}

	// Recalculating everything (a new history) does not touch it: it is stored, not derived.
	invalidateHistory()
	dayCache.mu.Lock()
	dayCache.m = map[string]cachedDay{}
	dayCache.mu.Unlock()
	if e = f.homeDrive(t); e.Vehicle == nil || e.Vehicle.ID != f.car {
		t.Fatalf("correction lost after recalculating: %+v", e.Vehicle)
	}

	// A mode correction clears a signal's vehicle but never a corrected one: the passenger keeps the car.
	if err := f.st.SetModeOverride(f.u.ID, e.Start, e.End, "bus"); err != nil {
		t.Fatal(err)
	}
	e = f.homeDrive(t)
	if e.Mode != "bus" || e.Vehicle == nil || e.Vehicle.ID != f.car || e.Vehicle.Role != "passenger" {
		t.Fatalf("a mode correction took the corrected vehicle away: mode %s, %+v", e.Mode, e.Vehicle)
	}
	f.st.SetModeOverride(f.u.ID, e.Start, e.End, "")

	// Another vehicle: a vehicle, but not one of theirs.
	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, otherVehicleID, "driver", false)
	if e = f.homeDrive(t); e.Vehicle == nil || e.Vehicle.ID != otherVehicleID || e.Vehicle.Display != "Another vehicle" || e.Vehicle.Role != "driver" {
		t.Fatalf("another vehicle: %+v", e.Vehicle)
	}

	// Not in a vehicle: gone, and the mode is left alone.
	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, 0, "", false)
	e = f.homeDrive(t)
	if e.Vehicle != nil || e.Mode != before {
		t.Fatalf("not in a vehicle: vehicle %+v, mode %s (was %s)", e.Vehicle, e.Mode, before)
	}
	for _, sg := range e.Segments {
		if sg.Mode != "stationary" && (sg.Vehicle != 0 || sg.VehicleFrom != "corrected") {
			t.Errorf("leg after 'not in a vehicle': %+v", sg)
		}
	}

	// Detected: the correction goes, and the signals (none here) are what is left.
	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, 0, "", true)
	if e = f.homeDrive(t); e.Vehicle != nil || e.Mode != before || len(f.st.VehicleOverrides(f.u.ID, 0, 1<<40)) != 0 {
		t.Fatalf("detected again: %+v mode %s", e.Vehicle, e.Mode)
	}
}

func TestVehicleCorrectionBeatsTheSignal(t *testing.T) {
	f := newPhase2Fixture(t)
	// The Highlander's Wi-Fi was joined for the whole afternoon drive; the person was in a rental.
	if _, err := f.st.SaveVehicle(Vehicle{ID: f.car, Name: "Highlander", Kind: "suv", Mode: "driving", Influence: "set", HADevice: true, HAEvents: true,
		Rules: []VehicleRule{{UserID: f.u.ID, Entity: "sensor.phone_wifi_connection", Match: "equals", Value: "DIRECT-Highlander", Strong: true, Enabled: true, IgnoreZones: []string{}}}}); err != nil {
		t.Fatal(err)
	}
	at := func(h, m int) int64 {
		return f.day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix()
	}
	f.st.AddVehicleSignal("sensor.phone_wifi_connection", at(16, 59), "DIRECT-Highlander", nil)
	f.st.AddVehicleSignal("sensor.phone_wifi_connection", at(17, 20), "HomeNet", nil)
	invalidateHistory()

	e := f.homeDrive(t)
	if e.Vehicle == nil || e.Vehicle.ID != f.car {
		t.Fatalf("the signal should give the Highlander: %+v", e.Vehicle)
	}
	var why Segment
	for _, sg := range e.Segments {
		if sg.Vehicle == f.car {
			why = sg
		}
	}
	if why.VehicleFrom != "signal" || why.VehicleSignal != "sensor.phone_wifi_connection = DIRECT-Highlander" {
		t.Errorf("why the leg has its vehicle: %+v", why)
	}

	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, otherVehicleID, "", false)
	if e = f.homeDrive(t); e.Vehicle == nil || e.Vehicle.ID != otherVehicleID {
		t.Fatalf("a correction should beat the signal: %+v", e.Vehicle)
	}
	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, 0, "", true)
	if e = f.homeDrive(t); e.Vehicle == nil || e.Vehicle.ID != f.car {
		t.Fatalf("Detected brings the signal back: %+v", e.Vehicle)
	}
}

func TestVehicleFillSaysWhy(t *testing.T) {
	// A signal that came up a minute into the drive: the first minute is filled in from the same trip.
	pts := trackAt(1_700_000_000, 10, 150, 52.5, 13.4, 0.0012, 0)
	for i := range pts {
		pts[i].Source = "person.ana"
	}
	car := Vehicle{ID: 3, Name: "Highlander", Mode: "driving", Influence: "label"}
	t0, t1 := pts[0].TS, pts[len(pts)-1].TS
	pres := []Presence{{VehicleID: 3, UserID: 1, Start: t0 + 200, End: t1, PadStart: t0 + 200, PadEnd: t1 + 60, Entity: "sensor.p_bt", Value: "Highlander"}}
	e := firstMove(dayWith(t, pts, car, pres))
	if e == nil || e.Vehicle == nil {
		t.Fatalf("no vehicle: %+v", e)
	}
	from := map[string]bool{}
	for _, sg := range e.Segments {
		if sg.Vehicle == 3 {
			from[sg.VehicleFrom] = true
		}
	}
	if !from["signal"] {
		t.Errorf("no leg says its vehicle came from a signal: %+v", e.Segments)
	}
}

func TestSeatFromWhoUsuallyDrives(t *testing.T) {
	cat := &vehicleCatalog{people: map[int64]map[int64]string{7: {1: "drives", 2: "rides"}}}
	ana, ben := seatPerson{user: 1}, seatPerson{user: 2}
	strong := func(p seatPerson) seatPerson { p.strong = true; return p }

	// Alone: who usually drives it is all there is.
	if got := cat.settleSeat(7, ana, nil); got != "driver" {
		t.Errorf("alone, usually drives: %q", got)
	}
	if got := cat.settleSeat(7, ben, nil); got != "passenger" {
		t.Errorf("alone, usually rides: %q", got)
	}
	if got := cat.settleSeat(7, seatPerson{user: 3}, nil); got != "" {
		t.Errorf("alone, either: %q", got)
	}
	// Two in one car: the strong signal is the driver, whatever they usually do.
	if got := cat.settleSeat(7, strong(ben), []seatPerson{ana}); got != "driver" {
		t.Errorf("strong signal beats usually: %q", got)
	}
	if got := cat.settleSeat(7, ana, []seatPerson{strong(ben)}); got != "passenger" {
		t.Errorf("the other's strong signal makes this one the passenger: %q", got)
	}
	// Both strong, or neither: who usually drives.
	if got := cat.settleSeat(7, strong(ana), []seatPerson{strong(ben)}); got != "driver" {
		t.Errorf("tie on strength, usually drives: %q", got)
	}
	if got := cat.settleSeat(7, ben, []seatPerson{ana}); got != "passenger" {
		t.Errorf("tie on strength, the other usually drives: %q", got)
	}
	// Still a tie: unknown.
	tie := &vehicleCatalog{people: map[int64]map[int64]string{}}
	if got := tie.settleSeat(7, ana, []seatPerson{ben}); got != "" {
		t.Errorf("a tie stays unknown: %q", got)
	}
	both := &vehicleCatalog{people: map[int64]map[int64]string{7: {1: "drives", 2: "drives"}}}
	if got := both.settleSeat(7, ana, []seatPerson{ben}); got != "" {
		t.Errorf("two who usually drive stay unknown: %q", got)
	}
}

func TestSeatOnTheTimeline(t *testing.T) {
	pts := slowDrive(1_700_000_000)
	t0, t1 := pts[0].TS, pts[len(pts)-1].TS
	car := Vehicle{ID: 3, Name: "Highlander", Mode: "driving", Influence: "set"}
	cat := &vehicleCatalog{vehicles: map[int64]Vehicle{3: car}, byUser: map[int64][]VehicleRule{}, people: map[int64]map[int64]string{3: {1: "drives", 2: "rides"}}}
	mine := Presence{VehicleID: 3, UserID: 1, Start: t0, End: t1, PadStart: t0 - 50, PadEnd: t1 + 60}
	theirs := Presence{VehicleID: 3, UserID: 2, Start: t0 + 20, End: t1 - 20, PadStart: t0 - 30, PadEnd: t1 + 30}
	build := func(m Presence, others []Presence, c *vehicleCatalog) *Entry {
		dv := &dayVehicles{cat: c, pres: []Presence{m}, self: m.UserID, others: others}
		d := BuildDayWith(pts, nil, t0-3600, t0-3600+86400, t1+3600, defaultTimeline, nil, dv)
		return firstMove(d)
	}
	role := func(e *Entry) string {
		if e == nil || e.Vehicle == nil {
			return "<no vehicle>"
		}
		return e.Vehicle.Role
	}
	if got := role(build(mine, []Presence{theirs}, cat)); got != "driver" {
		t.Errorf("two in one car, usually drives: %q", got)
	}
	ben := theirs
	ben.UserID = 2
	if got := role(build(ben, []Presence{mine}, cat)); got != "passenger" {
		t.Errorf("the other one: %q", got)
	}
	// The rule's own seat comes first.
	ruled := mine
	ruled.Role = "passenger"
	if got := role(build(ruled, []Presence{theirs}, cat)); got != "passenger" {
		t.Errorf("the rule's seat should win: %q", got)
	}
	// Someone whose presence barely touches the drive is not in the car for it.
	late := Presence{VehicleID: 3, UserID: 2, Start: t1 - 10, End: t1, PadStart: t1 - 10, PadEnd: t1}
	cat2 := &vehicleCatalog{vehicles: map[int64]Vehicle{3: car}, byUser: map[int64][]VehicleRule{}, people: map[int64]map[int64]string{}}
	if got := role(build(mine, []Presence{late}, cat2)); got != "" {
		t.Errorf("alone for most of it with nobody who usually drives: %q", got)
	}
	cat2.people[3] = map[int64]string{1: "rides"}
	if got := role(build(mine, []Presence{late}, cat2)); got != "passenger" {
		t.Errorf("alone, usually rides: %q", got)
	}
}

func TestVehicleOverrideAPIAndDelete(t *testing.T) {
	f := newPhase2Fixture(t)
	h := NewServer(&Config{Timeline: defaultTimeline}, f.st, nil, nil)
	do := func(body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/vehicles/override", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	e := f.homeDrive(t)
	base := map[string]any{"user": f.u.ID, "start": e.Start, "end": e.End}
	with := func(kv map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range kv {
			out[k] = v
		}
		return out
	}
	for name, body := range map[string]map[string]any{
		"unknown vehicle": with(map[string]any{"vehicle": 999}),
		"nonsense":        with(map[string]any{"vehicle": "banana"}),
		"bad seat":        with(map[string]any{"vehicle": f.car, "role": "captain"}),
		"nobody":          {"user": 99, "start": e.Start, "end": e.End, "vehicle": 0},
		"backwards range": {"user": f.u.ID, "start": e.End, "end": e.Start, "vehicle": 0},
		"below another":   with(map[string]any{"vehicle": -5}),
	} {
		if code, out := do(body); code != 400 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := do(with(map[string]any{"vehicle": f.car, "role": "driver"})); code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	if got := f.homeDrive(t); got.Vehicle == nil || got.Vehicle.ID != f.car || got.Vehicle.Role != "driver" {
		t.Fatalf("after the request: %+v", got.Vehicle)
	}
	// Deleting the vehicle turns its corrections into "another vehicle": still in one.
	if _, err := f.st.DeleteVehicle(f.car); err != nil {
		t.Fatal(err)
	}
	if got := f.homeDrive(t); got.Vehicle == nil || got.Vehicle.ID != otherVehicleID || got.Vehicle.Role != "driver" {
		t.Fatalf("after deleting the vehicle: %+v", got.Vehicle)
	}
	if code, out := do(with(map[string]any{"vehicle": "auto"})); code != 200 {
		t.Fatalf("auto: %d %v", code, out)
	}
	if got := f.homeDrive(t); got.Vehicle != nil {
		t.Fatalf("auto should clear: %+v", got.Vehicle)
	}
}

func TestVehicleSlugAndOptionsDefaults(t *testing.T) {
	st := newStore(t)
	a, _ := st.SaveVehicle(Vehicle{Name: "Highlander", HADevice: true, HAEvents: false})
	b, _ := st.SaveVehicle(Vehicle{Name: "Highlander!", HADevice: true})
	c, _ := st.SaveVehicle(Vehicle{Name: "???"})
	va, _ := st.Vehicle(a)
	vb, _ := st.Vehicle(b)
	vc, _ := st.Vehicle(c)
	if va.Slug != "highlander" || vb.Slug != "highlander_2" || vc.Slug != "vehicle" {
		t.Fatalf("slugs: %q %q %q", va.Slug, vb.Slug, vc.Slug)
	}
	if !va.HADevice || va.HAEvents {
		t.Errorf("options not stored: %+v", va)
	}
	// Renaming keeps the slug, so the entities keep their names.
	va.Name = "Family car"
	st.SaveVehicle(*va)
	if va, _ = st.Vehicle(a); va.Slug != "highlander" || va.Name != "Family car" {
		t.Errorf("rename changed the slug: %+v", va)
	}
	// A vehicle made before phase 2 gets one.
	st.db.Exec(`UPDATE vehicles SET slug = '' WHERE id = ?`, a)
	st.ensureVehicleSlugs()
	if va, _ = st.Vehicle(a); va.Slug != "family_car" {
		t.Errorf("slug for an old vehicle: %q", va.Slug)
	}

	// Through the API the options are on unless the page says otherwise.
	h := NewServer(&Config{Timeline: defaultTimeline}, st, nil, nil)
	post := func(body string) map[string]any {
		req := httptest.NewRequest("POST", "/api/vehicles", bytes.NewReader([]byte(body)))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out["vehicle"].(map[string]any)
	}
	if v := post(`{"name":"Bike"}`); v["ha_device"] != true || v["ha_events"] != true {
		t.Errorf("defaults: %v", v)
	}
	if v := post(`{"name":"Rental","ha_device":false,"ha_events":false}`); v["ha_device"] != false || v["ha_events"] != false {
		t.Errorf("switched off: %v", v)
	}
}

func TestVehicleBackupKeepsCorrectionsAndWhoUsuallyDrives(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	f := newPhase2Fixture(t)
	f.st.CreateUser("Ben", "person.ben", "")
	v, _ := f.st.Vehicle(f.car)
	enabled := true
	v.NoRideAlong = true
	v.People = []VehiclePerson{{UserID: f.u.ID, Role: "drives"}, {UserID: 2, Role: "rides", RideAlong: &enabled}}
	if _, err := f.st.SaveVehicle(*v); err != nil {
		t.Fatal(err)
	}
	e := f.homeDrive(t)
	f.st.SetVehicleOverride(f.u.ID, e.Start, e.End, f.car, "driver", false)
	f.st.SetVehicleOverride(f.u.ID, e.Start-7200, e.Start-3600, otherVehicleID, "", false)

	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}, f.st, nil, nil))
	defer srv.Close()
	b := get(t, srv.URL+"/api/backup.zip")

	st2 := newStore(t)
	// Someone with the Highlander's id but another vehicle already here must not end up with these.
	s2 := newServer(&Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}, st2, nil, nil)
	zp := filepath.Join(t.TempDir(), "backup.zip")
	os.WriteFile(zp, b, 0o644)
	if _, err := s2.importFile(zp, "backup.zip", "", ""); err != nil {
		t.Fatal(err)
	}
	vs, _ := st2.Vehicles()
	var car *Vehicle
	for i := range vs {
		if vs[i].Name == "Highlander" {
			car = &vs[i]
		}
	}
	if car == nil || car.Slug != "highlander" || len(car.People) != 2 {
		t.Fatalf("vehicles after restore: %+v", vs)
	}
	if !car.NoRideAlong || car.allowsRideAlong(1) || !car.allowsRideAlong(2) {
		t.Fatalf("GPS passenger preferences after restore: %+v", car)
	}
	roles := map[int64]string{}
	for _, p := range car.People {
		roles[p.UserID] = p.Role
	}
	if roles[1] != "drives" || roles[2] != "rides" {
		t.Errorf("who usually drives: %v", roles)
	}
	ov := st2.VehicleOverrides(1, 0, 1<<40)
	if len(ov) != 2 {
		t.Fatalf("corrections after restore: %+v", ov)
	}
	var sawCar, sawOther bool
	for _, o := range ov {
		sawCar = sawCar || o.VehicleID == car.ID && o.Role == "driver"
		sawOther = sawOther || o.VehicleID == otherVehicleID
	}
	if !sawCar || !sawOther {
		t.Errorf("corrections changed: %+v (Highlander is %d)", ov, car.ID)
	}
	// Twice adds nothing.
	if _, err := s2.importFile(zp, "backup.zip", "", ""); err != nil {
		t.Fatal(err)
	}
	if n := len(st2.VehicleOverrides(1, 0, 1<<40)); n != 2 {
		t.Errorf("restoring twice made %d corrections", n)
	}
}
