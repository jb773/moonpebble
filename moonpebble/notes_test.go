package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func putNote(t *testing.T, base string, n map[string]any) (int, map[string]any) {
	b, _ := json.Marshal(n)
	req, _ := http.NewRequest("PUT", base+"/api/notes", bytes.NewReader(b))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestNotesOnVisitsDaysAndPlaces(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	st.AddPlaceIn("Downtown office", 52.5450, 13.3600, 80, "user", "Work")
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	for _, p := range sampleDay(day) {
		p.Source = "person.sam"
		in.Add(p)
	}
	in.Close()
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	dayURL := fmt.Sprintf("%s/api/day?date=2026-05-04&tz=Europe/Berlin&user=%d", srv.URL, uid)
	load := func() DaySummary {
		var d DaySummary
		json.Unmarshal(get(t, dayURL), &d)
		return d
	}
	d := load()
	var office Entry
	for _, e := range d.Entries {
		if e.Kind == "stay" && e.Place == "Downtown office" {
			office = e
		}
	}
	if office.Start == 0 {
		t.Fatalf("no visit at the office: %+v", d.Entries)
	}

	// A note on the visit shows on it.
	code, out := putNote(t, srv.URL, map[string]any{"kind": "visit", "user": uid, "start": office.Start, "end": office.End, "label": "Downtown office", "body": "  Lunch with Anna  "})
	id1 := int64(out["id"].(float64))
	if code != 200 || id1 == 0 {
		t.Fatalf("save: %d %v", code, out)
	}
	if got := load(); !hasNote(got, "Lunch with Anna") {
		t.Fatalf("the note is not on the visit: %+v", got.Entries)
	}
	// The same visit, drawn a few minutes differently later: the note still finds it, and writing again replaces it.
	_, out = putNote(t, srv.URL, map[string]any{"kind": "visit", "user": uid, "start": office.Start + 300, "end": office.End - 300, "body": "Lunch with Anna and Tom"})
	if int64(out["id"].(float64)) != id1 {
		t.Fatalf("writing again should replace the note, not add a second: %v", out)
	}
	if !hasNote(load(), "Lunch with Anna and Tom") {
		t.Fatal("the changed note is not shown")
	}
	// Other people do not see it as theirs.
	other, _ := st.CreateUser("Alex", "person.alex", "#00ff00")
	if n := st.NotesIn(other, 0, 1<<40, "2026-05-04"); len(n) != 0 {
		t.Fatalf("another person has %d notes", len(n))
	}

	// A note on the day, and on the place (it is on every visit there, whoever made it).
	putNote(t, srv.URL, map[string]any{"kind": "day", "user": uid, "ref": "2026-05-04", "body": "Long day"})
	_, pl := putNote(t, srv.URL, map[string]any{"kind": "place", "ref": office.ZoneID, "label": "Downtown office", "body": "Gate code 4471"})
	d = load()
	if d.DayNote != "Long day" {
		t.Fatalf("day note: %q", d.DayNote)
	}
	found := false
	for _, e := range d.Entries {
		if e.ZoneID == office.ZoneID && e.PlaceNote == "Gate code 4471" {
			found = true
		}
	}
	if !found || pl["id"] == nil {
		t.Fatalf("place note: %+v", d.Entries)
	}

	// The list for the Notes page, searchable, with the place note included.
	var list []Note
	json.Unmarshal(get(t, fmt.Sprintf("%s/api/notes?user=%d", srv.URL, uid)), &list)
	if len(list) != 3 {
		t.Fatalf("list: %+v", list)
	}
	json.Unmarshal(get(t, fmt.Sprintf("%s/api/notes?user=%d&q=gate", srv.URL, uid)), &list)
	if len(list) != 1 || list[0].Kind != "place" {
		t.Fatalf("search: %+v", list)
	}

	// An empty note removes it.
	putNote(t, srv.URL, map[string]any{"kind": "visit", "user": uid, "start": office.Start, "end": office.End, "body": "   "})
	if hasNote(load(), "Lunch") {
		t.Fatal("an emptied note is still shown")
	}
	// Mistakes are refused.
	for _, bad := range []map[string]any{
		{"kind": "visit", "user": uid, "body": "x"},
		{"kind": "day", "user": uid, "ref": "yesterday", "body": "x"},
		{"kind": "place", "ref": "'; drop table notes;--", "body": "x"},
		{"kind": "diary", "body": "x"},
	} {
		if code, _ := putNote(t, srv.URL, bad); code != 400 {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func hasNote(d DaySummary, text string) bool {
	for _, e := range d.Entries {
		if e.Note == text {
			return true
		}
	}
	return false
}

func TestNotesTravelInABackup(t *testing.T) {
	loc, _ := time.LoadLocation("UTC")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	st.SaveNote(Note{Kind: "day", User: uid, Ref: "2026-05-04", Body: "Long day"})
	st.SaveNote(Note{Kind: "place", Ref: "zone.home", Body: "Key under the mat"})
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	b := get(t, srv.URL+"/api/backup.zip")

	st2 := newStore(t)
	s2 := newServer(&Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}, st2, nil, nil)
	zp := writeTemp(t, "backup.zip", string(b))
	if _, err := s2.importFile(zp, "backup.zip", "", ""); err != nil {
		t.Fatal(err)
	}
	if n := st2.NotesList(uid, "", 10); len(n) != 2 {
		t.Fatalf("restored notes: %+v", n)
	}
}

func TestRenamingAGroupMergesIt(t *testing.T) {
	loc, _ := time.LoadLocation("UTC")
	st := newStore(t)
	st.AddPlaceIn("Downtown office", 1, 1, 80, "user", "Work")
	st.AddPlaceIn("Lakeview office", 2, 2, 80, "user", "Office")
	st.AddPlaceIn("Cabin", 3, 3, 80, "user", "Home")
	st.SetZoneGroup("zone.hq", "work")
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	post := func(from, to string) int {
		b, _ := json.Marshal(map[string]string{"from": from, "to": to})
		res, err := http.Post(srv.URL+"/api/groups/rename", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if post("Office", "Work") != 200 {
		t.Fatal("rename failed")
	}
	zs, _ := st.Places()
	groups := map[string]int{}
	for _, z := range zs {
		groups[z.Group]++
	}
	if groups["Work"] != 2 || groups["Office"] != 0 || groups["Home"] != 1 {
		t.Fatalf("after merging Office into Work: %v", groups)
	}
	// Taking a group away.
	post("Work", "")
	zs, _ = st.Places()
	for _, z := range zs {
		if z.Name != "Cabin" && z.Group != "" {
			t.Fatalf("still grouped: %+v", z)
		}
	}
	if len(st.ZoneGroups()) != 0 {
		t.Fatalf("the zone is still in a group: %v", st.ZoneGroups())
	}
}
