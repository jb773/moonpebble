package main

import (
	"testing"
	"time"
)

// Someone who just got back (or just got somewhere) is where their newest fix is, even before the
// timeline has seen them long enough there to call it a stop.
func TestStatusFollowsNewestFix(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, loc)
	at := func(h, m int) int64 { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix() }
	home := [2]float64{35.0201, -80.8366}
	away := [2]float64{35.0470, -80.8100} // ~3.8 km off: a quick, possible hop

	cases := []struct {
		name  string
		pts   [][3]float64 // [ts, lat, lon]
		now   int64
		place string
		move  bool
	}{
		{"back home after a stop elsewhere", [][3]float64{
			{float64(at(11, 0)), away[0], away[1]}, {float64(at(11, 10)), away[0], away[1]}, {float64(at(11, 20)), away[0], away[1]},
			{float64(at(11, 24)), home[0], home[1]},
		}, at(11, 26), "Home", false},
		{"back home after a single fix elsewhere", [][3]float64{
			{float64(at(11, 1)), away[0], away[1]},
			{float64(at(11, 4)), home[0], home[1]},
		}, at(11, 6), "Home", false},
		{"left home, nowhere known yet", [][3]float64{
			{float64(at(11, 4)), away[0], away[1]},
		}, at(11, 6), "", true},
		{"still home", nil, at(11, 6), "Home", false},
		{"still home after an hour without a fix", nil, at(12, 30), "Home", false},
		{"trip that went quiet somewhere unknown", [][3]float64{
			{float64(at(11, 4)), away[0], away[1]},
		}, at(11, 40), "Unknown place", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newStore(t)
			in, _ := st.NewInserter()
			for m := 0; m <= 120; m += 5 { // home 9:00–11:00
				in.Add(Point{TS: at(9, m), Lat: home[0], Lon: home[1], Source: "person.test"})
			}
			for _, p := range c.pts {
				in.Add(Point{TS: int64(p[0]), Lat: p[1], Lon: p[2], Source: "person.test"})
			}
			in.Close()
			st.CreateUser("Test", "person.test", "")
			u, _ := st.User(1)
			zones := []Zone{{ID: "zone.home", Name: "Home", Lat: home[0], Lon: home[1], RadiusM: 100}}
			calc := newStatusCalc(st, &Config{Timeline: defaultTimeline}, func() []Zone { return zones }, nil)
			ps := calc.compute(*u, loc, time.Unix(c.now, 0))
			if ps.Place != c.place || ps.Moving != c.move {
				t.Fatalf("place %q moving %v, want %q %v (%+v)", ps.Place, ps.Moving, c.place, c.move, ps.Timeline)
			}
		})
	}
}
