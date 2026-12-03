package main

import (
	"encoding/json"
	"testing"
	"time"
)

// A finished day is cached once, but the cache must not hand a day worked out
// with one set of named places to a caller that passed another. Status used to
// pass no places, so the place page could read a day with its visits unnamed.
func TestDayCacheKeepsZonesApart(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	in, _ := st.NewInserter()
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, loc)
	for _, p := range sampleDay(day) {
		in.Add(p)
	}
	in.Close()
	u, err := st.User(uid)
	if err != nil {
		t.Fatal(err)
	}
	work := Zone{ID: "z-work", Name: "Work", Lat: 52.5450, Lon: 13.3600, RadiusM: 150}

	named := cachedUserDay(st, *u, day, loc, defaultTimeline, []Zone{work})
	bare := cachedUserDay(st, *u, day, loc, defaultTimeline, nil)
	fresh := userDay(st, *u, day, loc, defaultTimeline, nil, nil, time.Now())

	a, _ := json.Marshal(named.Entries)
	b, _ := json.Marshal(bare.Entries)
	f, _ := json.Marshal(fresh.Entries)
	if string(a) == string(b) {
		t.Fatal("the zone does not change this day, so the test proves nothing")
	}
	if string(b) != string(f) {
		t.Fatalf("day without places came from the cache for places:\n got %s\nwant %s", b, f)
	}
}
