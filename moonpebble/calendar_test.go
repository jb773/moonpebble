package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

// The calendar shades days by movement. A day of walking around the house has the most points
// and the lightest shade; a day of driving somewhere far has the darkest.
func TestCalendarShadesByMovement(t *testing.T) {
	loc := time.UTC
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	in, _ := st.NewInserter()
	at := func(day time.Time, sec int, lat, lon float64) {
		in.Add(Point{TS: day.Unix() + int64(sec), Lat: lat, Lon: lon, Source: "person.sam"})
	}
	home := [2]float64{52.5200, 13.4050}

	// May 1: 2,880 points, all within a few meters of home (a 30-second tracker, someone pottering about).
	d1 := time.Date(2026, 5, 1, 0, 0, 0, 0, loc)
	for i := 0; i < 2880; i++ {
		jitter := float64(i%7) * 0.000008
		at(d1, i*30, home[0]+jitter, home[1]+jitter)
	}
	// May 2: to the office and back, a handful of points.
	d2 := time.Date(2026, 5, 2, 0, 0, 0, 0, loc)
	for _, p := range sampleDay(d2) {
		p.Source = "person.sam"
		in.Add(p)
	}
	// May 3: a drive of about 53 km to somewhere else, and a long stay there. Few points.
	d3 := time.Date(2026, 5, 3, 0, 0, 0, 0, loc)
	for i := 0; i < 15; i++ {
		at(d3, i*60, home[0], home[1])
	}
	for i := 0; i <= 60; i++ {
		f := float64(i) / 60
		at(d3, 900+i*60, home[0]+0.48*f, home[1])
	}
	for i := 0; i < 15; i++ {
		at(d3, 900+3600+i*60, home[0]+0.48, home[1])
	}
	in.Close()

	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	var days map[string]CalDay
	if err := json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/calendar?month=2026-05&user=%d&tz=UTC", uid)), &days); err != nil {
		t.Fatal(err)
	}
	a, b, c := days["2026-05-01"], days["2026-05-02"], days["2026-05-03"]
	if a.Points < 2800 || b.Points > 200 || c.Points > 200 {
		t.Fatalf("points: %d %d %d", a.Points, b.Points, c.Points)
	}
	if !(a.Heat == 1 && b.Heat == 3 && c.Heat == 4) {
		t.Fatalf("heat should follow movement, not points: pottering %+v, office %+v, long drive %+v", a, b, c)
	}
	if _, there := days["2026-05-04"]; there {
		t.Fatal("a day with nothing recorded should not be listed")
	}
	// Several short errands outweigh the same distance in one line.
	errands := CalDay{Points: 100, DistanceM: 3500, Trips: 6}
	oneLine := CalDay{Points: 100, DistanceM: 3500, Trips: 1}
	if errands.heat(true) <= oneLine.heat(true) {
		t.Fatalf("errands %d vs one line %d", errands.heat(true), oneLine.heat(true))
	}
}
