package main

import (
	"testing"
	"time"
)

func TestDepartureConfirmation(t *testing.T) {
	st := newStore(t)
	st.CreateUser("Test", "person.test", "")
	u, _ := st.User(1)
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	calc := newStatusCalc(st, &Config{Timeline: defaultTimeline}, func() []Zone { return zones }, nil)
	var events []string
	r := Reporter{prev: map[int64]PersonStatus{}, emit: func(name string, data map[string]any) {
		if data["zone"] != "zone.home" {
			t.Errorf("wrong zone for %s", name)
		}
		events = append(events, name)
	}}
	add := func(p Point) {
		in, _ := st.NewInserter()
		in.Add(p)
		in.Close()
	}
	for i := 0; i < 6; i++ {
		add(noisePoint(i, 0, 8))
	}
	check := func(p Point, wantHome bool) {
		t.Helper()
		ps := calc.compute(*u, time.UTC, time.Unix(p.TS, 0))
		r.events(t.Context(), *u, ps)
		if ps.LastSeen != p.TS || ps.Moving == wantHome {
			t.Fatalf("moving=%v last seen=%d at %d", ps.Moving, ps.LastSeen, p.TS)
		}
		if !wantHome {
			return
		}
		if ps.PlaceSince != noisePoint(0, 0, 8).TS || ps.PlaceZone != "zone.home" || ps.TripsToday != 0 || ps.Mode != "stationary" || len(events) != 0 {
			t.Fatalf("stay interrupted: %+v events=%v", ps.Timeline, events)
		}
		states := map[string]entityState{}
		for _, s := range personStates(*u, ps, "km", 1000, "") {
			states[s.Def.Key] = s
		}
		if states["u1_place"].Attrs["moonpebble_user"] != u.ID {
			t.Fatal("card cannot identify the user's Place sensor")
		}
		if states["u1_place"].State != "Home" || states["u1_moving"].State != "off" || states["u1_timeline"].Attrs["zone"] != "zone.home" || states["u1_place_since"].State != isoTS(ps.PlaceSince) {
			t.Fatal("inconsistent published presence")
		}
	}
	check(noisePoint(5, 0, 8), true)
	zero := 0.0
	for i, offset := range []float64{145, 0, 110, 0, 145, 155} {
		p := noisePoint(6, offset, 65)
		p.TS += int64(i * 60)
		p.Speed = &zero
		if offset == 0 {
			p.Acc = new(8.0)
		}
		add(p)
		check(p, i != 5)
	}
	if len(events) != 1 || events[0] != "moonpebble_departed" {
		t.Fatalf("events %v", events)
	}
}

func TestCredibleDeparture(t *testing.T) {
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	for _, tc := range []struct {
		name             string
		dist, acc, speed float64
		filter           bool
	}{
		{"accurate", 145, 8, 0, true}, {"beyond uncertainty", 300, 65, 0, true}, {"moving", 145, 65, 3, true}, {"filter off", 145, 65, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaultTimeline
			cfg.JumpFilter = tc.filter
			p := noisePoint(3, tc.dist, tc.acc)
			p.Speed = &tc.speed
			pts := []Point{noisePoint(0, 0, 8), noisePoint(1, 0, 8), noisePoint(2, 0, 8), p}
			d := BuildDay(pts, nil, pts[0].TS, p.TS+3600, p.TS, cfg, zones)
			if len(d.Entries) != 2 || d.Entries[1].Kind != "move" {
				t.Fatalf("departure hidden: %+v", d.Entries)
			}
		})
	}
}
