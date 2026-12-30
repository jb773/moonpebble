package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHomeWindowExcludesErrands(t *testing.T) {
	home := func(e Entry) bool { return e.Place == "Home" }
	first := DaySummary{Entries: []Entry{
		{Kind: "move", Start: 1, End: 10, DistanceM: 30},
		{Kind: "stay", Place: "Home", Start: 10, End: 20},
		{Kind: "move", Start: 20, End: 40, DistanceM: 100},
	}, Track: [][3]float64{{5, 1, 1}, {20, 2, 2}, {40, 3, 3}}}
	last := DaySummary{Entries: []Entry{
		{Kind: "move", Start: 60, End: 80, DistanceM: 90},
		{Kind: "stay", Place: "Home", Start: 80, End: 90},
		{Kind: "move", Start: 90, End: 100, DistanceM: 50},
	}}
	tr := homeWindow(Trip{Start: 1, End: 101}, first, last, home)
	a, b := tripSlice(first, tr), tripSlice(last, tr)
	if tr.Start != 20 || tr.End != 80 || len(a.Entries) != 1 || len(b.Entries) != 1 || a.DistanceM+b.DistanceM != 190 || len(a.Track) < 2 || a.Track[0][0] != 20 {
		t.Fatal(tr, a, b)
	}
	if x := homeWindow(Trip{Start: 25, End: 101}, first, DaySummary{}, home); x.Start != 25 || x.End != 101 {
		t.Fatal(x)
	}
}

func TestTripVehiclePartialReplacement(t *testing.T) {
	st := newStore(t)
	if err := st.SetVehicleOverride(1, 10, 90, -1, "passenger", false); err != nil {
		t.Fatal(err)
	}
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = replaceVehicle(tx, 1, 30, 50, 2, "driver", false, true); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d := DaySummary{Entries: []Entry{{Kind: "move", Segments: []Segment{{Mode: "driving", Start: 10, End: 90, DistanceM: 80}}}}}
	applyVehicleOverrides(&d, st.vehicleCat(), st.VehicleOverrides(1, 0, 100))
	sg := d.Entries[0].Segments
	if len(sg) != 3 || sg[0].Vehicle != -1 || sg[1].Vehicle != 2 || sg[1].DistanceM != 20 || sg[2].Vehicle != -1 {
		t.Fatal(sg)
	}
}

func seedCorrections(t *testing.T, st *Store) (int64, time.Time) {
	t.Helper()
	uid, err := st.CreateUser("Sam", "person.test", "#336699")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2025, 5, 4, 0, 0, 0, 0, time.UTC)
	in, err := st.NewInserter()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		for _, pt := range sampleDay(start.AddDate(0, 0, i)) {
			if err := in.Add(pt); err != nil {
				t.Fatal(err)
			}
		}
	}
	in.Close()
	for _, p := range []struct {
		name     string
		lat, lon float64
	}{{"Home", 52.52, 13.405}, {"Bakery", 52.545, 13.36}, {"Cafe", 52.5453, 13.36}} {
		if _, err = st.AddPlace(p.name, p.lat, p.lon, 25); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.SaveVehicle(Vehicle{Name: "Blue car", Kind: "car", Mode: "driving", Influence: "set"}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec(`INSERT INTO trips(user_id,name,start,end,notes,created) VALUES(?,?,?,?,?,?)`, uid, "May break", start.Unix(), start.AddDate(0, 0, 3).Unix(), "", 1); err != nil {
		t.Fatal(err)
	}
	if err = st.SetModeOverride(uid, start.Unix(), start.AddDate(0, 0, 3).Unix(), "driving"); err != nil {
		t.Fatal(err)
	}
	return uid, start
}

func TestCorrectionFlows(t *testing.T) {
	st := newStore(t)
	uid, start := seedCorrections(t, st)
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, nil, nil)
	handler := s.handler()
	post := func(path string, body map[string]any, status int) map[string]any {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", fmt.Sprintf("/api/%s?user=%d", path, uid), bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const drives = "trips/1/vehicle"
	p := post(drives, map[string]any{}, 200)
	if p["count"].(float64) < 1 {
		t.Fatal(p)
	}
	save := map[string]any{"preview": p["preview"], "vehicle": 1, "role": "driver"}
	bad := map[string]any{"preview": p["preview"], "vehicle": 99, "role": "driver"}
	post(drives, bad, 400)
	post(drives, save, 200)
	post(drives, save, 409)
	now := post(drives, map[string]any{}, 200)
	if now["manual"] != now["count"] {
		t.Fatal(now)
	}
	save["preview"], save["role"] = now["preview"], "passenger"
	if res := post(drives, save, 200); res["changed"] != float64(0) {
		t.Fatal(res)
	}
	save["replace"] = true
	if res := post(drives, save, 200); res["changed"] != now["count"] {
		t.Fatal(res)
	}
	u, _ := st.User(uid)
	day := func() DaySummary { return cachedUserDay(st, *u, start, time.UTC, defaultTimeline, s.allZones()) }
	var at int64
	for _, e := range day().Entries {
		if e.Place == "Bakery" {
			at = e.Start
		}
	}
	if at == 0 {
		t.Fatal("missing bakery stay")
	}
	const visits = "visits/place"
	preview := post(visits, map[string]any{"start": at, "radius": 75}, 200)
	matches := preview["matches"].([]any)
	if len(matches) != 2 {
		t.Fatal(preview)
	}
	m := matches[0].(map[string]any)
	ref := map[string]any{"start": m["start"], "end": m["end"], "key": m["key"]}
	result := post(visits, map[string]any{"start": at, "radius": 75, "preview": preview["preview"], "target": "place:3", "include": []any{ref}}, 200)
	if result["changed"] != float64(2) {
		t.Fatal(result)
	}
	check := func(want string) {
		t.Helper()
		for _, e := range day().Entries {
			if e.Start == at && e.Place == want {
				return
			}
		}
		t.Fatalf("visit missing: %s", want)
	}
	check("Cafe")
	undo := post(visits, map[string]any{"start": at}, 200)
	post(visits, map[string]any{"start": at, "preview": undo["preview"], "undo": true}, 200)
	check("Bakery")
	search := func() []PlaceHit {
		t.Helper()
		r := httptest.NewRequest("GET", fmt.Sprintf("/api/places/search?user=%d&q=lunch", uid), nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var hits []PlaceHit
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &hits) != nil {
			t.Fatalf("search: %d %s", w.Code, w.Body.String())
		}
		return hits
	}
	if hits := search(); len(hits) != 0 {
		t.Fatal(hits)
	}
	one := post(visits, map[string]any{"start": at}, 200)
	post(visits, map[string]any{"start": at, "preview": one["preview"], "label": "Lunch counter"}, 200)
	check("Lunch counter")
	// Opening a manually named visit directly must work before stats are cached.
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/api/place?user=%d&place=Lunch+counter", uid), nil))
	var detail PlaceDetail
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &detail) != nil || detail.Visits != 1 {
		t.Fatalf("manual place stats: %d %s", w.Code, w.Body.String())
	}
	if hits := search(); len(hits) != 1 || hits[0].Name != "Lunch counter" || hits[0].Kind != "p" {
		t.Fatal(hits)
	}
	post(visits, map[string]any{"start": at, "preview": one["preview"], "label": "Stale"}, 409)
	if _, err := st.DeletePlace(3); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM visit_places").Scan(&n); err != nil || n != 1 {
		t.Fatal(err, n)
	}
	post(visits, map[string]any{"start": at, "radius": 9}, 400)
	if _, err := st.DeleteUser(uid); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow("SELECT count(*) FROM visit_places").Scan(&n); err != nil || n != 0 {
		t.Fatal(err, n)
	}
}

func TestNearbyScopeAndMidnight(t *testing.T) {
	s := newStore(t)
	base := Entry{Kind: "stay", Start: 100, End: 200, ZoneID: "place:1", Lat: 52, Lon: 13}
	nearby := base
	nearby.Start, nearby.End, nearby.Lat = 300, 400, 52.0002
	v := visitSearch{}
	distance := haversine(base.Lat, base.Lon, nearby.Lat, nearby.Lon)
	if !v.eligible(base, nearby, base.ZoneID, distance) || v.eligible(base, nearby, base.ZoneID, distance-1) {
		t.Fatal("radius must include boundary only")
	}
	nearby.ZoneID = "place:2"
	if v.eligible(base, nearby, base.ZoneID, 75) {
		t.Fatal("different place within circle")
	}
	nearby.ZoneID, nearby.PlaceCorrected = base.ZoneID, true
	if v.eligible(base, nearby, base.ZoneID, 75) {
		t.Fatal("manual correction included")
	}
	if _, err := s.db.Exec(`INSERT INTO visit_places(user_id,start,end,target,label) VALUES(1,80000,91000,'place:2','')`); err != nil {
		t.Fatal(err)
	}
	for _, span := range [][2]int64{{80000, 86400}, {86400, 91000}} {
		d := DaySummary{Entries: []Entry{{Kind: "stay", Start: span[0], End: span[1]}}}
		zones := []Zone{{ID: "place:2", Name: "New name"}}
		s.applyVisitPlaces(&d, 2, span[0], span[1], zones)
		if d.Entries[0].PlaceCorrected {
			t.Fatal("other person changed")
		}
		s.applyVisitPlaces(&d, 1, span[0], span[1], zones)
		if d.Entries[0].Place != "New name" || d.Entries[0].Status != "confirmed" {
			t.Fatal("overnight correction lost")
		}
	}
}

// A morning round trip, an overnight trip and a final evening round trip.
// The middle pair of drives are the only ones that belong to the trip.
func TestOvernightTripExcludesSameDayErrands(t *testing.T) {
	st := newStore(t)
	uid, err := st.CreateUser("Sam", "person.test", "#336699")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2025, 6, 5, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 2)
	if _, err = st.AddPlace("Home", 52.52, 13.405, 80); err != nil {
		t.Fatal(err)
	}
	in, err := st.NewInserter()
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range []int{6, 8, 14, 36, 42, 44} {
		for j := 0; j <= 20; j++ {
			f := float64(j) / 20
			if i%2 == 1 {
				f = 1 - f
			}
			p := Point{Source: "person.test", TS: start.Unix() + int64(h*3600+j*42), Lat: 52.52 + f*0.025, Lon: 13.405 - f*0.045}
			if err := in.Add(p); err != nil {
				t.Fatal(err)
			}
			if j == 0 || j == 20 {
				if j == 0 {
					p.TS -= 1200
				} else {
					p.TS += 1200
				}
				if err := in.Add(p); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	in.Close()
	if err = st.SetModeOverride(uid, start.Unix(), end.Unix(), "driving"); err != nil {
		t.Fatal(err)
	}
	id, err := st.SaveVehicle(Vehicle{Name: "Blue car", Kind: "car", Mode: "driving", Influence: "set"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec(`INSERT INTO trips(user_id,name,start,end,notes,created) VALUES(?,?,?,?,?,?)`, uid, "Overnight", start.Unix(), end.Unix(), "", 1); err != nil {
		t.Fatal(err)
	}
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, nil, nil)
	trip, err := st.Trip(1)
	if err != nil {
		t.Fatal(err)
	}
	sum, days, _ := s.summarize(*trip, true)
	if sum.Start != start.Unix()+14*3600 || sum.End != start.Unix()+36*3600+840 || len(days) != 2 || sum.DistanceM < 7900 || sum.DistanceM > 8500 {
		t.Fatalf("unexpected home boundaries or distance: %+v %+v", sum, days)
	}
	path := fmt.Sprintf("/api/trips/1/vehicle?user=%d", uid)
	call := func(payload string) map[string]any {
		t.Helper()
		req := httptest.NewRequest("POST", path, bytes.NewBufferString(payload))
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var response map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	p := call("{}")
	if p["count"] != float64(2) {
		t.Fatal(p)
	}
	call(fmt.Sprintf(`{"vehicle":%d,"preview":"%s"}`, id, p["preview"]))
	edits := st.VehicleOverrides(uid, start.Unix(), end.Unix())
	if len(edits) != 2 || edits[0].Start != sum.Start || edits[1].End != sum.End {
		t.Fatal(edits)
	}
}

func TestUnvisitedManualPlaceStats(t *testing.T) {
	st := newStore(t)
	uid, _ := seedCorrections(t, st)
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, nil, nil)
	u, err := st.User(uid)
	if err != nil {
		t.Fatal(err)
	}
	before := s.computeStats(*u, 2025)
	if _, err := st.AddPlace("Unvisited park", 43, -72, 50); err != nil {
		t.Fatal(err)
	}
	s.changed()
	after := s.computeStats(*u, 2025)
	if before.Totals["places"] != after.Totals["places"] || before.Totals["visits"] != after.Totals["visits"] {
		t.Fatal("saving a place added a visit")
	}
	for _, p := range after.OtherPlaces {
		if p.Name == "Unvisited park" && p.Visits == 0 && p.DurationS == 0 {
			return
		}
	}
	t.Fatal(after.OtherPlaces)
}

func TestSharedCorrectionNames(t *testing.T) {
	st := newStore(t)
	first, _ := seedCorrections(t, st)
	second, err := st.CreateUser("Alex", "person.second", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, nil, nil)
	handler := srv.handler()
	check := func(path, query, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/api/%s?user=%d%s", path, second, query), nil))
		if w.Code != 200 || string(bytes.TrimSpace(w.Body.Bytes())) != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	check("visits/place-names", "", "[]")
	_, err = st.db.Exec(`INSERT INTO visit_places(user_id,start,end,target,label) VALUES
        (?,1,10,'','Lunch counter'),(?,11,20,'','Lunch counter'),(?,21,30,'place:1','')`, first, first, first)
	if err != nil {
		t.Fatal(err)
	}
	check("visits/place-names", "", `["Lunch counter"]`)
	check("places/search", "&q=lunch", "[]")
	d := DaySummary{Entries: []Entry{{Kind: "stay", Start: 1, End: 10, Place: "Original"}}}
	st.applyVisitPlaces(&d, second, 0, 30, srv.allZones())
	if d.Entries[0].Place != "Original" {
		t.Fatal("correction crossed profiles")
	}
	if _, err := st.DeleteUser(first); err != nil {
		t.Fatal(err)
	}
	check("visits/place-names", "", "[]")
}
