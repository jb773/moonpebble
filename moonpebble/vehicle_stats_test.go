package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Phase 2c: stats per vehicle and the mileage log.

// twoVehicleStats: the morning drive in the Highlander as its driver, the drive home in a rental as a passenger.
func twoVehicleFixture(t *testing.T) (*phase2Fixture, Entry, Entry) {
	t.Helper()
	f := newPhase2Fixture(t)
	d := f.build()
	var moves []Entry
	for _, e := range d.Entries {
		if e.Kind == "move" {
			moves = append(moves, e)
		}
	}
	if len(moves) != 2 {
		t.Fatalf("the fixture should have two journeys: %d", len(moves))
	}
	f.st.SetVehicleOverride(f.u.ID, moves[0].Start, moves[0].End, f.car, "driver", false)
	f.st.SetVehicleOverride(f.u.ID, moves[1].Start, moves[1].End, otherVehicleID, "passenger", false)
	invalidateHistory()
	return f, moves[0], moves[1]
}

func TestStatsPerVehicle(t *testing.T) {
	f, _, _ := twoVehicleFixture(t)
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: f.loc}, f.st, nil, nil))
	defer srv.Close()
	var st Stats
	if err := json.Unmarshal(get(t, fmt.Sprintf("%s/api/stats?user=%d&year=2026", srv.URL, f.u.ID)), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Vehicles) != 2 {
		t.Fatalf("vehicles: %+v", st.Vehicles)
	}
	car, other := st.Vehicles[0], st.Vehicles[1]
	if car.ID != f.car || car.Name != "Highlander" || !other.Other || other.ID != otherVehicleID || other.Display != "Other vehicles" {
		t.Fatalf("rows: %+v / %+v (the Other row comes last)", car, other)
	}
	// The totals are the sum of the legs of the days, per vehicle and per seat.
	var wantCar, wantOther float64
	var secCar int64
	for _, e := range f.build().Entries {
		for _, sg := range e.Segments {
			switch sg.Vehicle {
			case f.car:
				wantCar += sg.DistanceM
				secCar += sg.End - sg.Start
			case otherVehicleID:
				wantOther += sg.DistanceM
			}
		}
	}
	if wantCar == 0 || math.Abs(car.DistanceM-wantCar) > 0.5 || math.Abs(other.DistanceM-wantOther) > 0.5 || car.DurationS != secCar {
		t.Errorf("distance %.1f / %.1f, wanted %.1f / %.1f; duration %d / %d", car.DistanceM, other.DistanceM, wantCar, wantOther, car.DurationS, secCar)
	}
	if car.Journeys != 1 || other.Journeys != 1 {
		t.Errorf("journeys %d / %d", car.Journeys, other.Journeys)
	}
	if s := car.Seats["driver"]; s.Journeys != 1 || math.Abs(s.DistanceM-car.DistanceM) > 0.5 || len(car.Seats) != 1 {
		t.Errorf("seats of the Highlander: %+v", car.Seats)
	}
	if s := other.Seats["passenger"]; s.Journeys != 1 || len(other.Seats) != 1 {
		t.Errorf("seats of the other vehicles: %+v", other.Seats)
	}
	var sum float64
	for _, v := range st.Vehicles {
		var seats float64
		for _, s := range v.Seats {
			seats += s.DistanceM
		}
		if math.Abs(seats-v.DistanceM) > 0.5 {
			t.Errorf("%s: seats add up to %.1f, the vehicle has %.1f", v.Name, seats, v.DistanceM)
		}
		sum += v.DistanceM
	}
	if sum > st.Totals["distance_m"]+1 {
		t.Errorf("vehicles went %.0f m of the person's %.0f m", sum, st.Totals["distance_m"])
	}

	// The long lists carry them; the summary the page draws first does not.
	var summary, details Stats
	json.Unmarshal(get(t, fmt.Sprintf("%s/api/stats?user=%d&year=2026&view=summary", srv.URL, f.u.ID)), &summary)
	json.Unmarshal(get(t, fmt.Sprintf("%s/api/stats?user=%d&year=2026&view=details", srv.URL, f.u.ID)), &details)
	if len(summary.Vehicles) != 0 || len(details.Vehicles) != 2 {
		t.Errorf("views: summary %d, details %d vehicles", len(summary.Vehicles), len(details.Vehicles))
	}
	// A year with nothing says an empty list, not null.
	var none Stats
	raw := get(t, fmt.Sprintf("%s/api/stats?user=%d&year=2019", srv.URL, f.u.ID))
	json.Unmarshal(raw, &none)
	if !strings.Contains(string(raw), `"vehicles":[]`) {
		t.Errorf("an empty year: %s", raw)
	}
}

func TestStatsDeletedVehicleIsOther(t *testing.T) {
	f, _, _ := twoVehicleFixture(t)
	f.st.DeleteVehicle(f.car) // its corrections become "another vehicle"
	invalidateHistory()
	statsCache = newSWR[Stats](30*time.Second, 200)
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: f.loc}, f.st, nil, nil))
	defer srv.Close()
	var st Stats
	json.Unmarshal(get(t, fmt.Sprintf("%s/api/stats?user=%d&year=2026", srv.URL, f.u.ID)), &st)
	if len(st.Vehicles) != 1 || !st.Vehicles[0].Other || st.Vehicles[0].Journeys != 2 {
		t.Fatalf("both journeys in other vehicles now: %+v", st.Vehicles)
	}
}

func readCSV(t *testing.T, b []byte) [][]string {
	t.Helper()
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatalf("not CSV: %v\n%s", err, b)
	}
	return rows
}

func TestMileageDetails(t *testing.T) {
	f, drive, _ := twoVehicleFixture(t)
	srv := NewServer(&Config{Timeline: defaultTimeline, Loc: f.loc}, f.st, nil, nil)
	path := fmt.Sprintf("/api/mileage?user=%d&vehicle=%d", f.u.ID, f.car)
	for _, tc := range []struct {
		query         string
		status, count int
	}{
		{"", 400, 0}, {"&year=bad", 400, 0}, {"&year=2025", 200, 0},
		{"&year=2026&seat=passenger", 200, 0}, {"&year=2026", 200, 1},
	} {
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, httptest.NewRequest("GET", path+tc.query, nil))
		if res.Code != tc.status {
			t.Fatalf("%s: %d", tc.query, res.Code)
		}
		if res.Code != 200 {
			continue
		}
		var rows []mileageRow
		if err := json.Unmarshal(res.Body.Bytes(), &rows); err != nil || rows == nil || len(rows) != tc.count {
			t.Fatalf("%s: %s", tc.query, res.Body)
		}
		if len(rows) > 0 && (rows[0].Seat != "driver" || rows[0].DistanceM <= 0 || rows[0].Start < drive.Start || rows[0].End > drive.End) {
			t.Fatalf("driver leg: %+v", rows[0])
		}
	}
}

func TestMileageCSV(t *testing.T) {
	f, drive1, drive2 := twoVehicleFixture(t)
	f.st.AddPlace("Café, Mitte", 52.52, 13.405, 120) // a comma in a place name
	f.st.AddPlace("Office", 52.545, 13.36, 150)
	invalidateHistory()
	cfg := &Config{Timeline: defaultTimeline, Loc: f.loc}
	srv := httptest.NewServer(NewServer(cfg, f.st, nil, nil))
	defer srv.Close()
	url := fmt.Sprintf("%s/api/export/mileage.csv?user=%d", srv.URL, f.u.ID)

	raw := get(t, url)
	rows := readCSV(t, raw)
	want := []string{"date", "start", "end", "from", "to", "distance_km", "duration_min", "vehicle", "person", "seat", "mode", "purpose"}
	if strings.Join(rows[0], ",") != strings.Join(want, ",") {
		t.Fatalf("header: %v", rows[0])
	}
	if len(rows) != 3 {
		t.Fatalf("one row per journey: %v", rows)
	}
	r1, r2 := rows[1], rows[2]
	if r1[0] != "2026-06-01" || r1[7] != "Highlander" || r1[8] != "Test" || r1[9] != "driver" || r1[10] != "driving" || r1[11] != "" {
		t.Errorf("morning row: %v", r1)
	}
	if r2[7] != "Another vehicle" || r2[9] != "passenger" {
		t.Errorf("evening row: %v", r2)
	}
	if r1[3] != "Café, Mitte" || r1[4] != "Office" || r2[3] != "Office" || r2[4] != "Café, Mitte" {
		t.Errorf("places (the comma must survive): %v / %v", r1[3:5], r2[3:5])
	}
	if !strings.Contains(string(raw), `"Café, Mitte"`) {
		t.Errorf("a place with a comma is quoted: %s", raw)
	}
	if km := parseFloat(r1[5]); math.Abs(km*1000-drive1.DistanceM) > 10 {
		t.Errorf("distance %s km for %.0f m", r1[5], drive1.DistanceM)
	}
	if min := parseFloat(r2[6]); math.Abs(min-float64(drive2.End-drive2.Start)/60) > 1 {
		t.Errorf("duration %s min", r2[6])
	}
	if r1[1] != time.Unix(drive1.Start, 0).In(f.loc).Format("15:04") {
		t.Errorf("start %s", r1[1])
	}

	// Filters: the driver's journeys (a business mileage claim), one vehicle, the others.
	if rows := readCSV(t, get(t, url+"&seat=driver")); len(rows) != 2 || rows[1][7] != "Highlander" {
		t.Errorf("seat=driver: %v", rows)
	}
	if rows := readCSV(t, get(t, url+"&seat=passenger")); len(rows) != 2 || rows[1][7] != "Another vehicle" {
		t.Errorf("seat=passenger: %v", rows)
	}
	if rows := readCSV(t, get(t, fmt.Sprintf("%s&vehicle=%d", url, f.car))); len(rows) != 2 || rows[1][7] != "Highlander" {
		t.Errorf("vehicle=id: %v", rows)
	}
	if rows := readCSV(t, get(t, url+"&vehicle=other")); len(rows) != 2 || rows[1][7] != "Another vehicle" {
		t.Errorf("vehicle=other: %v", rows)
	}
	if rows := readCSV(t, get(t, fmt.Sprintf("%s&vehicle=%d&seat=passenger", url, f.car))); len(rows) != 1 {
		t.Errorf("the Highlander as a passenger: %v", rows)
	}
	// Dates narrow it.
	if rows := readCSV(t, get(t, url+"&from=2026-06-02")); len(rows) != 1 {
		t.Errorf("from after the day: %v", rows)
	}
	if rows := readCSV(t, get(t, url+"&from=2026-06-01&to=2026-06-01")); len(rows) != 3 {
		t.Errorf("the day itself: %v", rows)
	}
	for _, bad := range []string{"&seat=captain", "&vehicle=banana", "&from=yesterday"} {
		res := httptest.NewRecorder()
		NewServer(cfg, f.st, nil, nil).ServeHTTP(res, httptest.NewRequest("GET", url[len(srv.URL):]+bad, nil))
		if res.Code != 400 {
			t.Errorf("%s: %d", bad, res.Code)
		}
	}
	res := httptest.NewRecorder()
	NewServer(cfg, f.st, nil, nil).ServeHTTP(res, httptest.NewRequest("GET", "/api/export/mileage.csv", nil))
	if res.Code != 400 {
		t.Errorf("without a person: %d", res.Code)
	}

	// In miles: both columns, the person's unit first.
	mi := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: f.loc, DistanceUnit: "mi"}, f.st, nil, nil))
	defer mi.Close()
	rows = readCSV(t, get(t, fmt.Sprintf("%s/api/export/mileage.csv?user=%d", mi.URL, f.u.ID)))
	if rows[0][5] != "distance_mi" || rows[0][6] != "distance_km" {
		t.Fatalf("miles header: %v", rows[0])
	}
	if m, k := parseFloat(rows[1][5]), parseFloat(rows[1][6]); math.Abs(m*1.609344-k) > 0.02 || m >= k {
		t.Errorf("%v mi is not %v km", m, k)
	}
}

func parseFloat(s string) float64 {
	var f float64
	fmt.Sscanf(s, "%f", &f)
	return f
}

func TestMileageSplitsAJourneyThatSwitchedVehicle(t *testing.T) {
	cat := &vehicleCatalog{vehicles: map[int64]Vehicle{3: {ID: 3, Name: "Highlander", Display: "{year} {model}", Model: "Highlander", Year: 2021}, 5: {ID: 5, Name: "Gravel bike"}}}
	day := DaySummary{Entries: []Entry{
		{Kind: "stay", Start: 0, End: 1000, Place: "Home"},
		{Kind: "move", Start: 1000, End: 4000, DistanceM: 15_000, Segments: []Segment{
			{Mode: "walking", Start: 1000, End: 1200, DistanceM: 200},
			{Mode: "driving", Start: 1200, End: 2400, DistanceM: 9_000, Vehicle: 3, VehicleRole: "driver"},
			{Mode: "driving", Start: 2400, End: 2700, DistanceM: 1_000, Vehicle: 3, VehicleRole: "driver"}, // the same stretch, two legs
			{Mode: "walking", Start: 2700, End: 2800, DistanceM: 100},
			{Mode: "cycling", Start: 2800, End: 4000, DistanceM: 4_700, Vehicle: 5, VehicleRole: "driver"},
		}},
		{Kind: "stay", Start: 4000, End: 9000, Place: "", Lat: 1, Lon: 2},
		{Kind: "move", Start: 9000, End: 9600, DistanceM: 3_000, Segments: []Segment{{Mode: "walking", Start: 9000, End: 9600, DistanceM: 3_000}}},
	}}
	rows := mileageRowsOfDay(day, cat, mileageFilter{}, func(lat, lon float64) string { return "Elm Street 5, Springfield" })
	if len(rows) != 2 {
		t.Fatalf("a journey that switched vehicles is two rows, a walk is none: %+v", rows)
	}
	a, b := rows[0], rows[1]
	if a.Vehicle != "2021 Highlander" || a.DistanceM != 10_000 || a.Start != 1200 || a.End != 2700 || a.From != "Home" || a.To != "" || a.Mode != "driving" {
		t.Errorf("first stretch: %+v", a)
	}
	if b.Vehicle != "Gravel bike" || b.DistanceM != 4_700 || b.From != "" || b.To != "Elm Street 5, Springfield" || b.Mode != "cycling" {
		t.Errorf("second stretch (the stop has no place, so its address): %+v", b)
	}
	// A filter keeps one of them.
	if got := mileageRowsOfDay(day, cat, mileageFilter{One: true, Vehicle: 5}, nil); len(got) != 1 || got[0].VehicleID != 5 {
		t.Errorf("vehicle filter: %+v", got)
	}
	// Written out: one row each, with the unit the person uses.
	var buf bytes.Buffer
	writeMileageCSV(csv.NewWriter(&buf), rows, "Ana", "km", time.UTC)
	out := readCSV(t, buf.Bytes())
	if len(out) != 3 || out[1][5] != "10.00" || out[2][5] != "4.70" || out[1][8] != "Ana" {
		t.Errorf("csv: %v", out)
	}
	// Text a spreadsheet would run as a formula is defused.
	writeMileageCSV(csv.NewWriter(&buf), []mileageRow{{From: "=HYPERLINK(\"x\")", Vehicle: "-1", Start: 0, End: 60}}, "+Ana", "km", time.UTC)
	if s := buf.String(); strings.Contains(s, ",=HYPER") || strings.Contains(s, ",+Ana") {
		t.Errorf("formula not defused: %s", s)
	}
}
