package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Who is driving, by the user's own rules, and brief connections.

func seatCat(v Vehicle, usually map[int64]string) *vehicleCatalog {
	v.ID = 7
	return &vehicleCatalog{vehicles: map[int64]Vehicle{7: v}, people: map[int64]map[int64]string{7: usually}}
}

func TestSeatRulesDecideInOrder(t *testing.T) {
	ana, ben, gran := seatPerson{user: 1}, seatPerson{user: 2}, seatPerson{user: 3}
	strong := func(p seatPerson) seatPerson { p.strong = true; return p }
	at := func(c *vehicleCatalog, self seatPerson, others ...seatPerson) (string, string) {
		return c.settleSeatAt(7, self, others, seatCtx{})
	}

	// A car only Ana drives: she is the driver, everyone else rides, alone or not.
	only := seatCat(Vehicle{SeatRules: []SeatRule{
		{UserID: 1, Company: "any", Signal: "any", Seat: "driver"},
		{UserID: 0, Company: "any", Signal: "any", Seat: "passenger"},
	}}, nil)
	for _, c := range []struct {
		self   seatPerson
		others []seatPerson
		want   string
		why    string
	}{
		{ana, nil, "driver", "rule:1"},
		{ben, nil, "passenger", "rule:2"},
		{ben, []seatPerson{ana}, "passenger", "rule:2"},
		{ana, []seatPerson{strong(ben)}, "driver", "rule:1"}, // her rule beats the other's strong signal: the user said so
	} {
		if got, why := at(only, c.self, c.others...); got != c.want || why != c.why {
			t.Errorf("only Ana drives: %+v with %v: %q (%s), want %q (%s)", c.self, c.others, got, why, c.want, c.why)
		}
	}

	// Driven by someone Moonpebble does not know: nobody it tracks is the driver, whatever the signals say.
	gone := seatCat(Vehicle{SeatRules: []SeatRule{{Seat: "passenger"}}}, map[int64]string{1: "drives"})
	if got, _ := at(gone, strong(ana)); got != "passenger" {
		t.Errorf("driven by someone untracked: %q", got)
	}

	// "When alone, Ana drives; with Ben along, leave it to the signals."
	alone := seatCat(Vehicle{SeatRules: []SeatRule{{UserID: 1, Company: "alone", Seat: "driver"}}}, nil)
	if got, why := at(alone, ana); got != "driver" || why != "rule:1" {
		t.Errorf("alone: %q %s", got, why)
	}
	if got, why := at(alone, ana, ben); got != "" || why != "unsure" {
		t.Errorf("together falls through to the guesses, which have nothing: %q %s", got, why)
	}
	if got, why := at(alone, strong(ana), ben); got != "driver" || why != "strong" {
		t.Errorf("together, strong signal: %q %s", got, why)
	}

	// Company: with / without a named person, and together.
	withGran := seatCat(Vehicle{SeatRules: []SeatRule{
		{UserID: 1, Company: "with", WithUser: 3, Seat: "driver"},
		{UserID: 2, Company: "without", WithUser: 3, Seat: "passenger"},
		{UserID: 2, Company: "together", Seat: "unknown"},
	}}, nil)
	if got, _ := at(withGran, ana, gran); got != "driver" {
		t.Errorf("with Gran along: %q", got)
	}
	if got, _ := at(withGran, ana); got != "" {
		t.Errorf("without Gran, no rule: %q", got)
	}
	if got, why := at(withGran, ben, ana); got != "passenger" || why != "rule:2" {
		t.Errorf("Ben without Gran: %q %s", got, why)
	}
	if got, why := at(withGran, ben, ana, gran); got != "" || why != "rule:3" {
		t.Errorf("Ben with Gran: 'not known' stops here, never reaching a guess: %q %s", got, why)
	}

	// The signal condition.
	sig := seatCat(Vehicle{SeatRules: []SeatRule{
		{Signal: "strong", Seat: "driver"},
		{Signal: "weak", Seat: "passenger"},
	}}, nil)
	if got, _ := at(sig, strong(ana), ben); got != "driver" {
		t.Errorf("strong: %q", got)
	}
	if got, _ := at(sig, ben, strong(ana)); got != "passenger" {
		t.Errorf("weak: %q", got)
	}

	// With the guesses off, what the rules leave open stays open, even where a strong signal would decide.
	off := seatCat(Vehicle{NoSeatGuess: true, SeatRules: []SeatRule{{UserID: 9, Seat: "driver"}}}, map[int64]string{1: "drives"})
	if got, why := at(off, strong(ana)); got != "" || why != "off" {
		t.Errorf("guesses off: %q %s", got, why)
	}
	// And on, they are what they were.
	on := seatCat(Vehicle{SeatRules: []SeatRule{{UserID: 9, Seat: "driver"}}}, map[int64]string{1: "drives"})
	if got, why := at(on, ana); got != "driver" || why != "alone" {
		t.Errorf("guesses on, alone and usually drives: %q %s", got, why)
	}
}

func TestSeatRuleDaysAndHours(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	ts := func(s string) seatCtx { // local
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return seatCtx{at: tm.Unix(), loc: loc}
	}
	self := seatPerson{user: 1}
	// 2026-06-01 is a Monday, 06-06 a Saturday.
	morning := SeatRule{Days: []int{1, 2, 3, 4, 5}, FromMin: 7 * 60, ToMin: 9 * 60, Seat: "driver"}
	morning.normalize()
	for _, c := range []struct {
		at   string
		want bool
	}{
		{"2026-06-01 07:00", true}, {"2026-06-01 08:59", true}, {"2026-06-01 09:00", false}, {"2026-06-01 06:59", false},
		{"2026-06-06 08:00", false}, // a Saturday
	} {
		if got := morning.matches(self, nil, ts(c.at)); got != c.want {
			t.Errorf("weekday mornings at %s: %v", c.at, got)
		}
	}
	// Over midnight: Friday 22:00 to 02:00 covers early Saturday, and not early Friday.
	night := SeatRule{Days: []int{5}, FromMin: 22 * 60, ToMin: 2 * 60, Seat: "passenger"}
	night.normalize()
	for _, c := range []struct {
		at   string
		want bool
	}{
		{"2026-06-05 23:00", true}, {"2026-06-06 01:00", true}, {"2026-06-06 02:00", false}, {"2026-06-05 01:00", false}, {"2026-06-06 23:00", false},
	} {
		if got := night.matches(self, nil, ts(c.at)); got != c.want {
			t.Errorf("Friday night at %s: %v", c.at, got)
		}
	}
	// A time condition cannot be met when nobody says when.
	if morning.matches(self, nil, seatCtx{}) {
		t.Error("a rule about the morning matched with no time")
	}
	// No condition at all fits without one.
	if !(SeatRule{Seat: "driver"}).matches(self, nil, seatCtx{}) {
		t.Error("a rule with no conditions should match")
	}
	// Seven days is every day, and the same two times is all day.
	all := SeatRule{Days: []int{0, 1, 2, 3, 4, 5, 6}, FromMin: 300, ToMin: 300}
	all.normalize()
	if len(all.Days) != 0 || all.FromMin != 0 || all.ToMin != 0 {
		t.Errorf("not tidied: %+v", all)
	}
}

func TestSeatRulesOnTheTimeline(t *testing.T) {
	pts := slowDrive(1_700_000_000)
	t0, t1 := pts[0].TS, pts[len(pts)-1].TS
	car := Vehicle{ID: 3, Name: "Highlander", Mode: "driving", Influence: "set"}
	mine := Presence{VehicleID: 3, UserID: 1, Start: t0, End: t1, PadStart: t0 - 50, PadEnd: t1 + 60}
	build := func(v Vehicle, people map[int64]string) *Entry {
		cat := &vehicleCatalog{vehicles: map[int64]Vehicle{3: v}, byUser: map[int64][]VehicleRule{}, people: map[int64]map[int64]string{3: people}}
		dv := &dayVehicles{cat: cat, pres: []Presence{mine}, self: 1}
		return firstMove(BuildDayWith(pts, nil, t0-3600, t0-3600+86400, t1+3600, defaultTimeline, nil, dv))
	}
	car.SeatRules = []SeatRule{{UserID: 1, Seat: "passenger"}}
	e := build(car, map[int64]string{1: "drives"})
	if e == nil || e.Vehicle == nil || e.Vehicle.Role != "passenger" {
		t.Fatalf("the rule says passenger: %+v", e)
	}
	why := ""
	for _, sg := range e.Segments {
		if sg.Vehicle == 3 {
			why = sg.VehicleSeatWhy
		}
	}
	if why != "rule:1" {
		t.Errorf("the leg should say which rule: %q", why)
	}
	// The seat set on the signal still comes before the rules.
	mine.Role = "driver"
	if e = build(car, nil); e.Vehicle.Role != "driver" {
		t.Errorf("the signal's own seat is first: %q", e.Vehicle.Role)
	}
	mine.Role = ""
	// No rule fits: the built-in guess, and its reason.
	car.SeatRules = []SeatRule{{UserID: 2, Seat: "driver"}}
	e = build(car, map[int64]string{1: "drives"})
	if e.Vehicle.Role != "driver" {
		t.Fatalf("usually drives: %q", e.Vehicle.Role)
	}
	for _, sg := range e.Segments {
		if sg.Vehicle == 3 && sg.VehicleSeatWhy != "alone" {
			t.Errorf("reason %q", sg.VehicleSeatWhy)
		}
	}
}

func TestSeatRulesAreStoredCheckedAndCleanedUp(t *testing.T) {
	st := newStore(t)
	st.CreateUser("Ana", "person.ana", "")
	st.CreateUser("Ben", "person.ben", "")
	exists := func(id int64) bool { _, err := st.User(id); return err == nil }

	v := Vehicle{Name: "Highlander", Mode: "driving", Influence: "set", HADevice: true, HAEvents: true, ConfirmS: 90, NoSeatGuess: true, UsualFirst: true,
		SeatRules: []SeatRule{
			{UserID: 1, Company: "with", WithUser: 2, Signal: "strong", Days: []int{6, 1, 1}, FromMin: 480, ToMin: 540, Seat: "driver"},
			{Seat: "passenger"},
		}}
	v.normalize()
	if err := v.validate(exists); err != nil {
		t.Fatal(err)
	}
	id, err := st.SaveVehicle(v)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := st.Vehicle(id)
	if len(got.SeatRules) != 2 || !got.NoSeatGuess || got.ConfirmS != 90 || !got.UsualFirst {
		t.Fatalf("after saving: %+v", got)
	}
	r := got.SeatRules[0]
	if r.UserID != 1 || r.Company != "with" || r.WithUser != 2 || r.Signal != "strong" || len(r.Days) != 2 || r.Days[0] != 1 || r.Days[1] != 6 || r.FromMin != 480 || r.ToMin != 540 || r.Seat != "driver" {
		t.Errorf("rule 1: %+v", r)
	}
	if got.SeatRules[1].Seat != "passenger" || got.SeatRules[1].UserID != 0 {
		t.Errorf("rule 2 (anyone): %+v", got.SeatRules[1])
	}
	if cat := st.vehicleCat(); len(cat.vehicles[id].SeatRules) != 2 {
		t.Errorf("the catalog was not refreshed: %+v", cat.vehicles[id])
	}

	// A mistake is refused, with a message that says which rule.
	for name, mut := range map[string]func(*Vehicle){
		"unknown company": func(v *Vehicle) { v.SeatRules[1].Company = "sometimes" },
		"unknown seat":    func(v *Vehicle) { v.SeatRules[1].Seat = "backseat" },
		"nobody there":    func(v *Vehicle) { v.SeatRules[1].UserID = 99 },
		"with nobody":     func(v *Vehicle) { v.SeatRules[1].Company, v.SeatRules[1].WithUser = "with", 0 },
		"bad hour":        func(v *Vehicle) { v.SeatRules[1].FromMin = 2000 },
	} {
		bad := *got
		bad.SeatRules = append([]SeatRule{}, got.SeatRules...)
		mut(&bad)
		bad.normalize()
		if err := bad.validate(exists); err == nil || !strings.Contains(err.Error(), "seat rule 2") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A person who is deleted takes the rules about them, and the rules that need them, with them.
	if _, err := st.DeleteUser(2); err != nil {
		t.Fatal(err)
	}
	got, _ = st.Vehicle(id)
	if len(got.SeatRules) != 1 || got.SeatRules[0].Seat != "passenger" {
		t.Errorf("after deleting Ben: %+v", got.SeatRules)
	}
	st.DeleteVehicle(id)
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM vehicle_seat_rules`).Scan(&n)
	if n != 0 {
		t.Errorf("%d rules left behind", n)
	}
}

func TestBriefConnectionIsNotAUse(t *testing.T) {
	st := newStore(t)
	st.CreateUser("Ana", "person.ana", "")
	mk := func(name string, confirm int) *Presence {
		id, err := st.SaveVehicle(Vehicle{Name: name, Mode: "driving", Influence: "set", ConfirmS: confirm})
		if err != nil {
			t.Fatal(err)
		}
		return &Presence{VehicleID: id, UserID: 1, Start: 1000}
	}
	const now = 1000 + 60
	// The default: a minute of sitting still is nothing, moving is a drive, and three minutes is a stay.
	p := mk("Default", vehicleConfirmDefault)
	if st.vehicleInUse(p, false, now) {
		t.Error("a minute in the driveway counted")
	}
	if !st.vehicleInUse(p, true, now) {
		t.Error("moving did not count")
	}
	if !st.vehicleInUse(p, false, now+3600) {
		t.Error("once counted, a stop at a red light must not undo it")
	}
	q := mk("Waiting", vehicleConfirmDefault)
	if !st.vehicleInUse(q, false, 1000+vehicleConfirmDefault) {
		t.Error("connected for the whole wait and still not counted")
	}
	// Only moving: never by sitting.
	m := mk("Moving only", -1)
	if st.vehicleInUse(m, false, 1000+86400) {
		t.Error("sitting in a vehicle that needs movement")
	}
	if !st.vehicleInUse(m, true, 1000+86400) {
		t.Error("moving in a vehicle that needs movement")
	}
	// At once: as it always was.
	if !st.vehicleInUse(mk("Immediate", 0), false, 1001) {
		t.Error("at once")
	}
	// A new connection is judged afresh.
	again := *p
	again.Start = 9000
	if st.vehicleInUse(&again, false, 9010) {
		t.Error("a later connection inherited the earlier one's standing")
	}
}

func TestBriefConnectionOnTheLiveStatus(t *testing.T) {
	f := newPhase2Fixture(t)
	v, _ := f.st.Vehicle(f.car)
	v.ConfirmS = vehicleConfirmDefault
	f.st.SaveVehicle(*v)
	cat := f.st.vehicleCat()
	if cat.vehicles[f.car].ConfirmS != vehicleConfirmDefault {
		t.Fatalf("the catalog: %+v", cat.vehicles[f.car])
	}
	// The status of a person is built from live presence; the rule is the same one, so it is enough that it is
	// asked with what the status knows: not moving, a minute in.
	p := &Presence{VehicleID: f.car, UserID: f.u.ID, Start: 5000}
	if f.st.vehicleInUse(p, false, 5060) {
		t.Error("a minute still")
	}
}

func TestSeatRulesSurviveBackup(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	f := newPhase2Fixture(t)
	f.st.CreateUser("Ben", "person.ben", "")
	v, _ := f.st.Vehicle(f.car)
	v.ConfirmS, v.NoSeatGuess = -1, true
	v.SeatRules = []SeatRule{{UserID: 2, Company: "with", WithUser: f.u.ID, Seat: "passenger"}, {Seat: "unknown", Days: []int{0, 6}}}
	if _, err := f.st.SaveVehicle(*v); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}, f.st, nil, nil))
	defer srv.Close()
	b := get(t, srv.URL+"/api/backup.zip")

	st2 := newStore(t)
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
	if car == nil || len(car.SeatRules) != 2 || car.ConfirmS != -1 || !car.NoSeatGuess {
		t.Fatalf("after restore: %+v", car)
	}
	if r := car.SeatRules[0]; r.UserID != 2 || r.WithUser != f.u.ID || r.Seat != "passenger" || r.Company != "with" {
		t.Errorf("rule 1 after restore: %+v", r)
	}
	if r := car.SeatRules[1]; r.UserID != 0 || r.Seat != "unknown" || len(r.Days) != 2 {
		t.Errorf("rule 2 after restore: %+v", r)
	}
}

// A car two people share, where it is almost always Ana at the wheel when they ride together: she usually drives it,
// and whoever is in it alone drives. A strong connection (Android Auto, CarPlay) says otherwise, unless the vehicle
// puts the usual driver first.
func TestSharedCarAnaUsuallyDrives(t *testing.T) {
	ana, ben := seatPerson{user: 1}, seatPerson{user: 2}
	strong := func(p seatPerson) seatPerson { p.strong = true; return p }
	mk := func(usualFirst bool) *vehicleCatalog {
		return seatCat(Vehicle{UsualFirst: usualFirst, SeatRules: []SeatRule{{Company: "alone", Seat: "driver"}}}, map[int64]string{1: "drives"})
	}
	seat := func(c *vehicleCatalog, self seatPerson, others ...seatPerson) string {
		s, _ := c.settleSeatAt(7, self, others, seatCtx{})
		return s
	}
	for _, usualFirst := range []bool{false, true} {
		c := mk(usualFirst)
		if got := seat(c, ben); got != "driver" {
			t.Errorf("usualFirst=%v: Ben alone drives: %q", usualFirst, got)
		}
		if got := seat(c, ana, ben); got != "driver" {
			t.Errorf("usualFirst=%v: together, nothing else: Ana drives: %q", usualFirst, got)
		}
		if got := seat(c, ben, ana); got != "passenger" {
			t.Errorf("usualFirst=%v: together, nothing else: Ben rides: %q", usualFirst, got)
		}
		if got := seat(c, strong(ana), strong(ben)); got != "driver" {
			t.Errorf("usualFirst=%v: both on the strong connection: Ana: %q", usualFirst, got)
		}
	}
	// Only Ben on Android Auto: he is driving, unless the usual driver comes first.
	if got := seat(mk(false), strong(ben), ana); got != "driver" {
		t.Errorf("strong first: Ben on Android Auto drives: %q", got)
	}
	if got := seat(mk(false), ana, strong(ben)); got != "passenger" {
		t.Errorf("strong first: so Ana rides: %q", got)
	}
	if got, why := mk(true).settleSeatAt(7, strong(ben), []seatPerson{ana}, seatCtx{}); got != "passenger" || why != "usually" {
		t.Errorf("usual first: Ana still drives, Ben's phone notwithstanding: %q (%s)", got, why)
	}
	// Usual first still falls back to the strong connection when nobody usually drives it.
	none := seatCat(Vehicle{UsualFirst: true}, nil)
	if got, why := none.settleSeatAt(7, strong(ben), []seatPerson{ana}, seatCtx{}); got != "driver" || why != "strong" {
		t.Errorf("usual first, nobody usual: %q (%s)", got, why)
	}
}
