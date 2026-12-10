package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

func TestVehicleRuleMatch(t *testing.T) {
	bt := map[string]any{"connected_paired_devices": []any{"AA:BB:CC:DD:EE:01 (Pixel Buds)", "AA:BB:CC:DD:EE:02 (Toyota Highlander)"}}
	cases := []struct {
		name  string
		r     VehicleRule
		state string
		attrs map[string]any
		want  bool
	}{
		{"wifi equals, any case", VehicleRule{Match: "equals", Value: "direct-highlander"}, "DIRECT-Highlander", nil, true},
		{"wifi other network", VehicleRule{Match: "equals", Value: "DIRECT-Highlander"}, "HomeNet", nil, false},
		{"bluetooth list contains address", VehicleRule{Attribute: "connected_paired_devices", Match: "contains", Value: "ee:02"}, "2", bt, true},
		{"bluetooth list contains name", VehicleRule{Attribute: "connected_paired_devices", Match: "contains", Value: "Highlander"}, "2", bt, true},
		{"bluetooth other device", VehicleRule{Attribute: "connected_paired_devices", Match: "contains", Value: "Corolla"}, "2", bt, false},
		{"regex", VehicleRule{Match: "regex", Value: `^direct-.*lander$`}, "DIRECT-Highlander", nil, true},
		{"binary on", VehicleRule{Match: "on"}, "on", nil, true},
		{"binary off", VehicleRule{Match: "on"}, "off", nil, false},
		{"unavailable never matches", VehicleRule{Match: "on"}, "unavailable", nil, false},
		{"list attribute on = not empty", VehicleRule{Attribute: "connected_paired_devices", Match: "on"}, "2", bt, true},
		{"helper select", VehicleRule{Match: "equals", Value: "Highlander"}, "Highlander", nil, true},
	}
	for _, c := range cases {
		if got, _ := c.r.match(c.state, c.attrs); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestPresenceBridgesFlapsAndPads(t *testing.T) {
	r := VehicleRule{VehicleID: 1, UserID: 7, Entity: "sensor.p_wifi_connection", Match: "equals", Value: "CAR", LagS: i64(60), GraceS: i64(30), Enabled: true}
	sigs := []vSignal{
		{TS: 900, State: "Home"},
		{TS: 1000, State: "CAR"},
		{TS: 1500, State: "<not connected>"}, // a call: back after 60 s
		{TS: 1560, State: "CAR"},
		{TS: 3000, State: "Home"},
		{TS: 5000, State: "CAR"}, // still connected when the period ends
	}
	got := presenceFor([]VehicleRule{r}, 0, 6000, func(string) []vSignal { return sigs })
	if len(got) != 2 {
		t.Fatalf("want 2 stretches, got %+v", got)
	}
	a, b := got[0], got[1]
	if a.Start != 1000 || a.End != 3000 || a.PadStart != 940 || a.PadEnd != 3030 || a.Open {
		t.Errorf("first stretch: %+v", a)
	}
	if b.Start != 5000 || !b.Open || b.End != 6000 || b.PadEnd != 6000 {
		t.Errorf("open stretch: %+v", b)
	}
	if a.Value != "CAR" || a.UserID != 7 {
		t.Errorf("value/user: %+v", a)
	}
}

// slowDrive is a drive through town traffic: ~16 km/h with stops, the speed of a bike.
func slowDrive(start int64) []Point {
	pts := trackAt(start, 10, 150, 52.5, 13.4, 0.0004, 0.0001)
	for i := range pts {
		pts[i].Source = "person.ana"
	}
	return pts
}

func dayWith(t *testing.T, pts []Point, v Vehicle, pres []Presence) DaySummary {
	t.Helper()
	cat := &vehicleCatalog{vehicles: map[int64]Vehicle{v.ID: v}, byUser: map[int64][]VehicleRule{}}
	dv := &dayVehicles{cat: cat, pres: pres}
	if pres == nil {
		dv = nil
	}
	start := pts[0].TS - 3600
	return BuildDayWith(pts, nil, start, start+86400, pts[len(pts)-1].TS+3600, defaultTimeline, nil, dv)
}

func firstMove(d DaySummary) *Entry {
	for i := range d.Entries {
		if d.Entries[i].Kind == "move" {
			return &d.Entries[i]
		}
	}
	return nil
}

func TestVehicleSetsAndLabelsTheMode(t *testing.T) {
	pts := slowDrive(1_700_000_000)
	t0, t1 := pts[0].TS, pts[len(pts)-1].TS
	car := Vehicle{ID: 3, Name: "Highlander", Kind: "suv", Mode: "driving", Influence: "set", Make: "Toyota", Model: "Highlander", Year: 2021, Display: "{year} {make} {model}"}
	pres := []Presence{{VehicleID: 3, UserID: 1, Start: t0 + 40, End: t1, PadStart: t0 - 50, PadEnd: t1 + 60, Strong: true, Role: "driver"}}

	plain := firstMove(dayWith(t, pts, car, nil))
	if plain == nil || plain.Mode == "driving" {
		t.Fatalf("the fixture should read as something other than driving on its own: %+v", plain)
	}

	set := firstMove(dayWith(t, pts, car, pres))
	if set.Mode != "driving" || set.Vehicle == nil || set.Vehicle.ID != 3 || set.Vehicle.Display != "2021 Toyota Highlander" || set.Vehicle.Role != "driver" {
		t.Fatalf("with the car connected: mode %s, vehicle %+v, segments %+v", set.Mode, set.Vehicle, set.Segments)
	}

	// Prefer: the detection leans on it. Town traffic at bike speed with the car connected reads as driving.
	prefer := car
	prefer.Influence = "prefer"
	if e := firstMove(dayWith(t, pts, prefer, pres)); e.Mode != "driving" || e.Vehicle == nil {
		t.Errorf("prefer: mode %s, vehicle %+v", e.Mode, e.Vehicle)
	}
	// But it cannot make a walk a drive when the signal is a plain one.
	walk := wobble(trackAt(1_700_000_000, 10, 120, 52.5, 13.4, 0.00012, 0), 0.00004)
	weak := []Presence{{VehicleID: 3, UserID: 1, Start: walk[0].TS, End: walk[len(walk)-1].TS, PadStart: walk[0].TS, PadEnd: walk[len(walk)-1].TS}}
	if e := firstMove(dayWith(t, walk, prefer, weak)); e == nil || e.Mode != "walking" || e.Vehicle != nil {
		t.Errorf("a walk within Bluetooth range of the car: %+v", e)
	}

	label := car
	label.Influence = "label"
	lab := firstMove(dayWith(t, pts, label, pres))
	if lab.Mode != plain.Mode || lab.Vehicle == nil {
		t.Fatalf("a labelling vehicle changed the mode or did not label: %s vs %s, %+v", lab.Mode, plain.Mode, lab.Vehicle)
	}
}

func TestBikeOnARackIsNotCycling(t *testing.T) {
	// 100 km/h on the motorway with the bike computer still connected.
	pts := trackAt(1_700_000_000, 10, 120, 52.5, 13.4, 0.0025, 0)
	for i := range pts {
		pts[i].Source = "person.ana"
	}
	t0, t1 := pts[0].TS, pts[len(pts)-1].TS
	bike := Vehicle{ID: 5, Name: "Gravel bike", Kind: "bicycle", Mode: "cycling", Influence: "set", MaxKmh: 60}
	pres := []Presence{{VehicleID: 5, UserID: 1, Start: t0, End: t1, PadStart: t0, PadEnd: t1}}
	e := firstMove(dayWith(t, pts, bike, pres))
	if e.Mode == "cycling" || e.Vehicle != nil {
		t.Fatalf("bike on a rack: mode %s, vehicle %+v", e.Mode, e.Vehicle)
	}
	note := ""
	for _, s := range e.Segments {
		if s.VehicleNote != "" {
			note = s.VehicleNote
		}
	}
	if note == "" {
		t.Errorf("no note saying why the bike was ignored: %+v", e.Segments)
	}
}

func TestVehicleStoreLiveStatusAndEntities(t *testing.T) {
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
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }

	cfg := &Config{Timeline: defaultTimeline}
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}, {ID: "zone.work", Name: "Office", Lat: 52.545, Lon: 13.36, RadiusM: 150}}
	calc := newStatusCalc(st, cfg, func() []Zone { return zones }, nil)
	before := calc.compute(*u, loc, at(17, 8))
	if before.Mode != "cycling" || before.InVehicle || before.VehiclesOn {
		t.Fatalf("fixture changed: the drive home should read as cycling without a car: %+v", before)
	}

	id, err := st.SaveVehicle(Vehicle{Name: "Highlander", Kind: "suv", Mode: "driving", Influence: "set", Make: "Toyota", Model: "Highlander",
		Rules: []VehicleRule{{UserID: u.ID, Entity: "sensor.phone_wifi_connection", Match: "equals", Value: "DIRECT-Highlander", Strong: true, Enabled: true, IgnoreZones: []string{}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		h, m  int
		state string
	}{{16, 59, "DIRECT-Highlander"}, {17, 15, "HomeNet"}, {17, 15, "HomeNet"}} {
		st.AddVehicleSignal("sensor.phone_wifi_connection", at(s.h, s.m).Unix(), s.state, map[string]any{"friendly_name": "x"})
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM vehicle_signals`).Scan(&n)
	if n != 2 {
		t.Errorf("a repeated state was stored twice: %d rows", n)
	}

	invalidateHistory()
	calc = newStatusCalc(st, cfg, func() []Zone { return zones }, nil)
	during := calc.compute(*u, loc, at(17, 8))
	if during.Mode != "driving" || !during.InVehicle || during.Vehicle == nil || during.Vehicle.ID != id || during.Vehicle.Value != "DIRECT-Highlander" {
		t.Fatalf("on the way home with the car connected: mode %s, in %v, vehicle %+v", during.Mode, during.InVehicle, during.Vehicle)
	}
	var veh, inV *entityState
	states := personStates(*u, during, "km", 1000, "")
	for i := range states {
		switch states[i].Def.ObjectID {
		case "moonpebble_test_vehicle":
			veh = &states[i]
		case "moonpebble_test_in_vehicle":
			inV = &states[i]
		}
	}
	if veh == nil || veh.State != "Highlander" || veh.Attrs["make"] != "Toyota" || inV == nil || inV.State != "on" {
		t.Fatalf("entities: %+v %+v", veh, inV)
	}
	// The timeline entity's trips say which vehicle.
	found := false
	for _, it := range during.Timeline {
		if it.Kind == "move" && it.Vehicle == "Highlander" {
			found = true
		}
	}
	if !found {
		t.Errorf("timeline items carry no vehicle: %+v", during.Timeline)
	}
	home := calc.compute(*u, loc, at(18, 0))
	if home.InVehicle {
		t.Errorf("still in the car at home after the Wi-Fi changed: %+v", home.Vehicle)
	}

	// Deleting the person takes their rules, and the signals nothing reads any more.
	if _, err := st.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	st.db.QueryRow(`SELECT COUNT(*) FROM vehicle_signals`).Scan(&n)
	if st.vehicleCat().any() || n != 0 {
		t.Errorf("rules or signals left after deleting the person: any=%v signals=%d", st.vehicleCat().any(), n)
	}
}

func TestVehiclesAPI(t *testing.T) {
	st := newStore(t)
	st.CreateUser("Ana", "person.ana", "")
	h := NewServer(&Config{Timeline: defaultTimeline}, st, nil, nil)
	do := func(method, path string, body any) (int, map[string]any) {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	v := map[string]any{"name": "Highlander", "kind": "suv", "mode": "driving", "influence": "set",
		"rules": []any{map[string]any{"user_id": 1, "entity": "sensor.phone_bluetooth_connection", "attribute": "connected_paired_devices", "match": "contains", "value": "Highlander", "enabled": true}}}
	if code, out := do("POST", "/api/vehicles", map[string]any{"name": "", "rules": []any{}}); code != 400 {
		t.Fatalf("nameless vehicle accepted: %d %v", code, out)
	}
	bad := map[string]any{"name": "X", "mode": "driving", "rules": []any{map[string]any{"user_id": 99, "entity": "sensor.a", "match": "equals", "value": "b"}}}
	if code, _ := do("POST", "/api/vehicles", bad); code != 400 {
		t.Fatalf("rule for nobody accepted: %d", code)
	}
	code, out := do("POST", "/api/vehicles", v)
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := int64(out["vehicle"].(map[string]any)["id"].(float64))
	// No mode means it can only label.
	v["mode"], v["influence"] = "", "set"
	code, out = do("PUT", "/api/vehicles/"+strconv.FormatInt(id, 10), v)
	if code != 200 || out["vehicle"].(map[string]any)["influence"] != "label" {
		t.Fatalf("update: %d %v", code, out)
	}
	code, out = do("GET", "/api/vehicles", nil)
	if code != 200 || len(out["vehicles"].([]any)) != 1 || len(out["people"].([]any)) != 1 {
		t.Fatalf("list: %d %v", code, out)
	}
	if code, out = do("POST", "/api/vehicles/test", v); code != 200 {
		t.Fatalf("test run: %d %v", code, out)
	}
	if code, _ = do("DELETE", "/api/vehicles/"+strconv.FormatInt(id, 10), nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ = do("DELETE", "/api/vehicles/"+strconv.FormatInt(id, 10), nil); code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", code)
	}
}
