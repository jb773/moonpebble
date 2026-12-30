package main

import "testing"

func TestRideAlongMigration(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.SaveVehicle(Vehicle{Name: "Car", People: []VehiclePerson{{UserID: 1, Role: "drives"}}})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the schema before GPS preferences, keeping the old seat preference.
	_, err = st.db.Exec("ALTER TABLE vehicles DROP COLUMN no_ride_along; ALTER TABLE vehicle_people DROP COLUMN ride_along")
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	st, err = OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, err := st.Vehicle(id)
	if err != nil {
		t.Fatal(err)
	}
	if !v.allowsRideAlong(1) || !v.allowsRideAlong(2) || len(v.People) != 1 || v.People[0].RideAlong != nil || v.People[0].Role != "drives" {
		t.Fatalf("unexpected defaults after upgrade: %+v", v)
	}
}

func TestRideAlong(t *testing.T) {
	f := newPhase2Fixture(t)
	driver, err := f.st.CreateUser("Driver", "person.driver", "")
	if err != nil {
		t.Fatal(err)
	}
	in, _ := f.st.NewInserter()
	for _, p := range sampleDay(f.day) {
		p.Source = "person.driver"
		p.Lat += 0.00004
		p.TS++
		in.Add(p)
	}
	in.Close()
	d := f.homeDrive(t)
	correct := func(id, vehicle int64, role string) {
		t.Helper()
		if err := f.st.SetVehicleOverride(id, d.Start-2, d.End+2, vehicle, role, false); err != nil {
			t.Fatal(err)
		}
	}
	correct(driver, f.car, "driver")
	if err := f.st.SetModeOverride(f.u.ID, d.Start, d.End, "driving"); err != nil {
		t.Fatal(err)
	}
	got := f.homeDrive(t)
	if got.Vehicle == nil || got.Vehicle.ID != f.car || got.Vehicle.Role != "passenger" || got.Segments[0].VehicleFrom != "ride_along" {
		t.Fatalf("expected shared car: %+v", got.Segments)
	}
	rows := mileageRowsOfDay(f.build(), f.st.vehicleCat(), mileageFilter{Seat: "passenger"}, nil)
	if len(rows) != 1 || !rows[0].RideAlong {
		t.Fatalf("missing ride in mileage: %+v", rows)
	}
	v, err := f.st.Vehicle(f.car)
	if err != nil {
		t.Fatal(err)
	}
	// The same two tracks must respect each vehicle's default and explicit
	// exceptions, even for a rider with no usual seat.
	on, off := true, false
	for _, tc := range []struct {
		disabled bool
		override *bool
		want     bool
	}{
		{true, nil, false}, {true, &on, true}, {false, &off, false}, {false, nil, true},
	} {
		v.NoRideAlong = tc.disabled
		v.People = []VehiclePerson{{UserID: f.u.ID, RideAlong: tc.override}, {UserID: driver, RideAlong: &off}}
		v.normalize()
		if _, err = f.st.SaveVehicle(*v); err != nil {
			t.Fatal(err)
		}
		if got := f.homeDrive(t); (got.Vehicle != nil) != tc.want {
			t.Fatalf("disabled %t, override %v: got %+v", tc.disabled, tc.override, got.Vehicle)
		}
	}
	v.NoSeatGuess = true
	if _, err = f.st.SaveVehicle(*v); err != nil {
		t.Fatal(err)
	}
	if got := f.homeDrive(t); got.Vehicle == nil || got.Vehicle.Role != "" {
		t.Fatal("ignored disabled seat guesses")
	}
	v.SeatRules = []SeatRule{{UserID: f.u.ID, Company: "with", WithUser: driver, Signal: "any", Seat: "passenger"}}
	if _, err = f.st.SaveVehicle(*v); err != nil {
		t.Fatal(err)
	}
	if got := f.homeDrive(t); got.Segments[0].VehicleSeatWhy != "rule:1" {
		t.Fatalf("ride rule missed: %+v", got.Segments)
	}
	correct(f.u.ID, 0, "")
	if got := f.homeDrive(t); got.Vehicle != nil {
		t.Fatal("ignored explicit no vehicle")
	}
}

func TestRideAlongSignalAndConflictingCars(t *testing.T) {
	f := newPhase2Fixture(t)
	d := f.homeDrive(t)
	if err := f.st.SetModeOverride(f.u.ID, d.Start, d.End, "driving"); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"a", "b"} {
		person := "person." + name
		id, err := f.st.CreateUser(person, person, "")
		if err != nil {
			t.Fatal(err)
		}
		in, _ := f.st.NewInserter()
		for _, p := range sampleDay(f.day) {
			p.Source = person
			in.Add(p)
		}
		in.Close()
		entity := "sensor.car_" + name
		car, err := f.st.SaveVehicle(Vehicle{Name: entity, Kind: "car", Mode: "driving", Influence: "set",
			Rules: []VehicleRule{{UserID: id, Entity: entity, Match: "equals", Value: "connected", Strong: true, Enabled: true}}})
		if err != nil {
			t.Fatal(err)
		}
		f.st.AddVehicleSignal(entity, d.Start-60, "connected", nil)
		f.st.AddVehicleSignal(entity, d.End+60, "off", nil)
		got := f.homeDrive(t)
		if i == 0 && (got.Vehicle == nil || got.Vehicle.Role != "passenger") {
			t.Fatalf("strong connection: %+v", got.Segments)
		}
		if i == 1 {
			if got.Vehicle != nil {
				t.Fatal("chose between competing vehicles")
			}
			// Excluding the competing car for this rider leaves a single eligible car.
			v, err := f.st.Vehicle(car)
			if err != nil {
				t.Fatal(err)
			}
			off := false
			v.People = []VehiclePerson{{UserID: f.u.ID, Role: "either", RideAlong: &off}}
			if _, err := f.st.SaveVehicle(*v); err != nil {
				t.Fatal(err)
			}
			if got := f.homeDrive(t); got.Vehicle == nil || got.Vehicle.Name != "sensor.car_a" {
				t.Fatalf("wrong eligible car: %+v", got.Vehicle)
			}
		}
	}
}

func TestSparseDrive(t *testing.T) {
	// Synthetic drive at 20 m/s. One phone samples every 30 seconds,
	// the other only occasionally, with a long silence in the middle.
	a := Segment{Start: 1000, End: 3400, DistanceM: 48000}
	b := Segment{Start: 800, End: 3410, DistanceM: 44500}
	fix := func(sec, lag int) [3]float64 {
		return [3]float64{float64(1000 + sec + lag), 10 + float64(sec)*20/111195, 20}
	}
	var dense, sparse [][3]float64
	for sec := 0; sec <= 2400; sec += 30 {
		dense = append(dense, fix(sec, 0))
	}
	for i, sec := range []int{60, 220, 450, 680, 880, 1050, 1810, 2140, 2360} {
		sparse = append(sparse, fix(sec, []int{0, 12, -14, 1, 17, 10, -3, 18, 0}[i]))
	}
	if !sameDrive(a, b, dense, sparse) || !sameDrive(b, a, sparse, dense) {
		t.Fatal("missed irregular shared drive")
	}
	if !sameDrive(a, a, dense, sparse) {
		t.Fatal("missed sparse ride with aligned boundaries")
	}
	for _, tc := range []struct {
		name   string
		change func(int, *[3]float64)
	}{
		{"following car", func(i int, p *[3]float64) { p[0] += 12 }},
		{"parallel road", func(i int, p *[3]float64) { p[2] += 0.0007 }},
		{"detour", func(i int, p *[3]float64) {
			if i >= 2 && i <= 5 {
				p[2] += 0.01
			}
		}},
	} {
		other := append([][3]float64{}, sparse...)
		for i := range other {
			tc.change(i, &other[i])
		}
		if sameDrive(a, b, dense, other) {
			t.Error(tc.name)
		}
	}
	if sameDrive(a, b, sparse, sparse) {
		t.Error("two sparse tracks")
	}
	ends := append([][3]float64{}, sparse[:3]...)
	for i := 0; i < 10; i++ {
		ends = append(ends, fix(2200+i, 0))
	}
	if sameDrive(a, b, dense, ends) {
		t.Error("burst at destination")
	}
	b.Start = 400
	if sameDrive(a, b, dense, sparse) {
		t.Error("start too far apart")
	}
}

func TestSameDrive(t *testing.T) {
	leg := Segment{Start: 1000, End: 1600, DistanceM: 6000}
	var track [][3]float64
	for i := 0; i <= 20; i++ {
		track = append(track, [3]float64{1000 + float64(i)*30, 50 + float64(i)*0.0027, 10})
	}
	for _, tc := range []struct {
		name          string
		shift, offset float64
		want          bool
	}{
		{"close", 1, 0.00005, true}, {"following later", 10, 0, false}, {"parallel street", 0, 0.0008, false},
	} {
		other := append([][3]float64{}, track...)
		for i := range other {
			other[i][0] += tc.shift
			other[i][2] += tc.offset
		}
		if sameDrive(leg, leg, track, other) != tc.want {
			t.Error(tc.name)
		}
	}
	if sameDrive(leg, leg, track, append(track[:2:2], track[19:]...)) {
		t.Error("sparse fixes")
	}
	short := leg
	short.End = 1140
	if sameDrive(short, short, track, track) {
		t.Error("brief overlap")
	}
}
