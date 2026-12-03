package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestZoneAtKnownPlaces(t *testing.T) {
	for _, c := range []struct {
		name     string
		lat, lon float64
		want     string
	}{
		{"Vilnius", 54.68, 25.29, "Europe/Vilnius"},
		{"New York", 40.64, -73.78, "America/New_York"},
		{"Charlotte", 35.02, -80.84, "America/New_York"},
		{"Chicago", 41.88, -87.63, "America/Chicago"},
		{"Phoenix, no daylight saving", 33.45, -112.07, "America/Phoenix"},
		{"Honolulu", 21.3, -157.86, "Pacific/Honolulu"},
		{"Amsterdam", 52.37, 4.9, "Europe/Amsterdam"},
		{"Berlin", 52.52, 13.405, "Europe/Berlin"},
		{"Kolkata, half an hour", 22.57, 88.36, "Asia/Kolkata"},
		{"Kathmandu, a quarter past", 27.7, 85.3, "Asia/Kathmandu"},
		{"Sydney", -33.87, 151.2, "Australia/Sydney"},
		{"Tokyo", 35.68, 139.69, "Asia/Tokyo"},
		{"Auckland", -36.85, 174.76, "Pacific/Auckland"},
		{"Reykjavik", 64.13, -21.9, "Atlantic/Reykjavik"},
		{"mid-Atlantic", 30, -40, "Etc/GMT+3"},
		{"antimeridian west", 10, -179.99, "Etc/GMT+12"},
		{"antimeridian east", 10, 179.99, "Etc/GMT-12"},
	} {
		if got := zoneAt(c.lat, c.lon); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Edges of the world do not fall off the grid.
	for _, p := range [][2]float64{{90, 0}, {-90, 0}, {0, 180}, {0, -180}, {89.99, 179.99}} {
		if zoneAt(p[0], p[1]) == "" {
			t.Errorf("no zone at %v", p)
		}
	}
	if zoneAt(95, 0) != "" || zoneAt(0, 200) != "" {
		t.Error("an impossible place has no zone")
	}
	// Every zone the grid names is one the time zone database knows.
	tzOnce.Do(func() { tzG = loadTZGrid() })
	for _, n := range tzG.names {
		if n != "" && zoneLocation(n) == nil {
			t.Errorf("the time zone database does not know %q", n)
		}
	}
}

func TestStopsAndTripsKnowTheirTimeZone(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	jfk := [2]float64{40.6413, -73.7781}
	ams := [2]float64{52.3105, 4.7683}
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, loc)
	at := func(h int, p [2]float64) Point {
		return Point{TS: day.Add(time.Duration(h) * time.Hour).Unix(), Lat: p[0], Lon: p[1]}
	}
	ds := daysOf(t, []Point{at(16, jfk), at(17, jfk), at(18, jfk), at(32, ams), at(33, ams)}, loc, day, 2)
	var zones []string
	for _, d := range ds {
		for _, e := range d.Entries {
			zones = append(zones, e.Kind+":"+e.TZ+">"+e.TZEnd)
		}
	}
	// Day 1: at JFK (the day's own zone, so nothing to say). Day 2: still there, then the flight lands
	// in Amsterdam, then Amsterdam.
	want := []string{"stay:>", "stay:>", "move:>Europe/Amsterdam", "stay:Europe/Amsterdam>"}
	if len(zones) != len(want) {
		t.Fatalf("entries: %v", zones)
	}
	for i := range want {
		if zones[i] != want[i] {
			t.Fatalf("entries: %v, want %v", zones, want)
		}
	}
}

func TestDayAPICarriesTheZoneAndTzEndpointWorks(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	day := time.Date(2026, 7, 4, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	for i := 0; i < 20; i++ { // a long stay in Vilnius, a day's worth of New York evening
		in.Add(Point{TS: day.Add(time.Duration(i)*time.Minute*5 + time.Hour).Unix(), Lat: 54.6758, Lon: 25.2889, Source: "person.sam"})
	}
	in.Close()
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	var d DaySummary
	json.Unmarshal(get(t, srv.URL+"/api/day?date=2026-07-04&tz=America/New_York&user="+itoa(uid)), &d)
	if len(d.Entries) == 0 || d.Entries[0].TZ != "Europe/Vilnius" {
		t.Fatalf("entries: %+v", d.Entries)
	}
	var z struct {
		TZ string `json:"tz"`
	}
	json.Unmarshal(get(t, srv.URL+"/api/tz?lat=35.02&lon=-80.84"), &z)
	if z.TZ != "America/New_York" {
		t.Fatalf("tz: %+v", z)
	}
	var many struct {
		TZ []string `json:"tz"`
	}
	resp, err := http.Post(srv.URL+"/api/tz", "application/json", strings.NewReader(`{"cells":[[35.02,-80.84],[54.68,25.28],[0,0]]}`))
	if err != nil {
		t.Fatal(err)
	}
	json.NewDecoder(resp.Body).Decode(&many)
	resp.Body.Close()
	if len(many.TZ) != 3 || many.TZ[0] != "America/New_York" || many.TZ[1] != "Europe/Vilnius" {
		t.Fatalf("batch: %+v", many)
	}
}

func itoa(n int64) string { return fmt.Sprint(n) }
