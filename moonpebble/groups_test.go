package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPlaceGroups(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	// Two offices that count as one "Work", and a home of its own.
	home, _ := st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "")
	st.UpdatePlace(home, "", nil, ptr("home")) // typed in lower case
	st.AddPlaceIn("Downtown office", 52.5450, 13.3600, 80, "user", "Work")
	st.AddPlaceIn("Lakeview office", 48.1, 11.5, 80, "user", "work") // another spelling of the same group

	if names := st.GroupNames(); len(names) != 2 {
		t.Fatalf("group names: %v", names)
	}
	if got := st.CleanGroup("  WORK "); got != "Work" {
		t.Fatalf("CleanGroup should reuse the existing spelling: %q", got)
	}

	// Days: home, then the office, as in sampleDay.
	in, _ := st.NewInserter()
	for d := 0; d < 3; d++ {
		for _, p := range sampleDay(time.Date(2026, 5, 4+d, 0, 0, 0, 0, loc)) {
			in.Add(p)
		}
	}
	in.Close()

	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	// Zones carry their group.
	var zones []Zone
	json.Unmarshal(get(t, srv.URL+"/api/zones"), &zones)
	var work int
	for _, z := range zones {
		if z.inGroup("work") {
			work++
		}
	}
	if work != 2 {
		t.Fatalf("zones in the Work group: %d of %+v", work, zones)
	}

	// The timeline says which group a visit was in, and the visit keeps its own name.
	var day DaySummary
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/day?date=2026-05-04&user=%d&tz=Europe/Berlin", uid)), &day)
	var sawOffice bool
	for _, e := range day.Entries {
		if e.Place == "Downtown office" {
			sawOffice = true
			if e.Group != "Work" {
				t.Fatalf("visit group %q", e.Group)
			}
		}
	}
	if !sawOffice {
		t.Fatalf("no visit at the office: %+v", day.Entries)
	}

	// Stats: the group adds the offices up, each office stays visible, and home/work shares appear.
	var stats Stats
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/stats?user=%d&year=2026", uid)), &stats)
	var g *StatsGroup
	for i := range stats.Groups {
		if stats.Groups[i].Name == "Work" {
			g = &stats.Groups[i]
		}
	}
	if g == nil || g.Visits < 3 || len(g.Places) < 1 || g.Places[0].Name != "Downtown office" {
		t.Fatalf("work group: %+v", stats.Groups)
	}
	if stats.Shares["work"] == 0 || stats.Shares["home"] == 0 {
		t.Fatalf("shares: %v", stats.Shares)
	}
	var homeGroup *StatsGroup
	for i := range stats.Groups {
		if stats.Groups[i].Name == "home" {
			homeGroup = &stats.Groups[i]
		}
	}
	if homeGroup == nil {
		t.Fatalf("home group missing: %+v", stats.Groups)
	}
}

func TestHomeAssistantZoneGroups(t *testing.T) {
	st := newStore(t)
	ha := []Zone{{ID: "zone.home", Name: "Home", Lat: 1, Lon: 1, RadiusM: 100}, {ID: "zone.office", Name: "Office", Lat: 2, Lon: 2, RadiusM: 100}}
	zs := mergeZones(ha, st)
	if zs[0].Group != "Home" || zs[1].Group != "" {
		t.Fatalf("defaults: %+v", zs)
	}
	st.SetZoneGroup("zone.office", "Work")
	if zs = mergeZones(ha, st); zs[1].Group != "Work" {
		t.Fatalf("grouped: %+v", zs)
	}
	st.SetZoneGroup("zone.office", "")
	if zs = mergeZones(ha, st); zs[1].Group != "" {
		t.Fatalf("removed: %+v", zs)
	}
	if ha[0].Group != "" {
		t.Fatal("the zone list from Home Assistant must not be changed in place")
	}
}

func ptr[T any](v T) *T { return &v }
