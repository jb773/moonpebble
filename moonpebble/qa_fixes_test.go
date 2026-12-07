package main

// Regression tests for the 2026-12-06 QA findings (API F1-F13, backend H1/H2/M1-M11/L1-L12, rows #3 #13 #22
// #30 #36 #41).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func doReq(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func qaServer(t *testing.T) (*Store, *Server, *httptest.Server, int64) {
	t.Helper()
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	in, _ := st.NewInserter()
	for _, p := range sampleDay(time.Date(2026, 5, 4, 0, 0, 0, 0, loc)) {
		in.Add(p)
	}
	in.Close()
	s := newServer(&Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km", DataDir: t.TempDir()}, st, nil, nil)
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)
	return st, s, srv, uid
}

// F1: a ?user= that is not a number, or nobody, is an error, not everyone's data.
func TestQAUserParamValidated(t *testing.T) {
	_, _, srv, uid := qaServer(t)
	for q, want := range map[string]int{"abc": 400, "1.0": 400, "%201": 400, "999999": 404, "0": 404, fmt.Sprint(uid): 200, "": 200} {
		code, body := doReq(t, "GET", srv.URL+"/api/day?date=2026-05-04&user="+q, "")
		if code != want {
			t.Errorf("user=%q: %d %s, want %d", q, code, body, want)
		}
	}
	if code, _ := doReq(t, "GET", srv.URL+"/api/export.geojson?user=abc", ""); code != 400 {
		t.Errorf("export with user=abc: %d", code)
	}
	if code, _ := doReq(t, "GET", srv.URL+"/api/trips", ""); code != 400 {
		t.Errorf("trips without user: %d", code) // F5
	}
}

// F2/M7: looking a person up does not count points, and still has their sources.
func TestQAUserLookupIsLight(t *testing.T) {
	st := newStore(t)
	id, _ := st.CreateUser("Ana", "person.ana", "")
	st.AssignSource(id, "import:a")
	st.InsertOne(Point{TS: 1780000000, Lat: 1, Lon: 1, Source: "import:a"})
	u, err := st.User(id)
	if err != nil || u.Points != 0 || len(u.AllSources()) != 2 {
		t.Fatalf("User: %+v %v", u, err)
	}
	if v := st.UserForSource("import:a"); v == nil || v.ID != id {
		t.Fatalf("UserForSource(import) = %+v", v)
	}
	if v := st.UserForSource("person.ana"); v == nil || v.ID != id {
		t.Fatalf("UserForSource(person) = %+v", v)
	}
	if us, _ := st.UsersWithCounts(); us[0].Points != 1 {
		t.Fatalf("counts: %+v", us)
	}
}

// F3/H4/#41: the map's points come in a stable order and a long range is thinned before it is held.
func TestQAPointsStableAndBounded(t *testing.T) {
	st, _, srv, uid := qaServer(t)
	// Two sources with fixes at the same seconds.
	for i := 0; i < 50; i++ {
		st.InsertOne(Point{TS: 1777870000 + int64(i), Lat: 52.5, Lon: 13.4 + float64(i)*1e-4, Source: "person.test"})
	}
	url := fmt.Sprintf("%s/api/points?from=0&to=99999999999&user=%d&max=7", srv.URL, uid)
	a, b := get(t, url), get(t, url)
	if !bytes.Equal(a, b) {
		t.Fatal("two loads of the same range differ")
	}
	var rows [][]any
	if err := json.Unmarshal(a, &rows); err != nil || len(rows) == 0 || len(rows) > 9 {
		t.Fatalf("points: %d rows, %v", len(rows), err)
	}
}

// F4: tracks cover the newest days of a long range and say they were cut.
func TestQATracksClampAndTruncation(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st, _, srv, uid := qaServer(t)
	in, _ := st.NewInserter()
	for _, p := range sampleDay(time.Date(2024, 1, 10, 0, 0, 0, 0, loc)) {
		in.Add(p)
	}
	in.Close()
	res, err := http.Get(fmt.Sprintf("%s/api/tracks?user=%d&from=0&to=99999999999&tz=Europe/Berlin", srv.URL, uid))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var lines []TrackLine
	json.NewDecoder(res.Body).Decode(&lines)
	if res.Header.Get("X-Tracks-Truncated") != "1" || len(lines) == 0 {
		t.Fatalf("truncated=%q lines=%d", res.Header.Get("X-Tracks-Truncated"), len(lines))
	}
	for _, l := range lines {
		if l.Start < time.Date(2026, 1, 1, 0, 0, 0, 0, loc).Unix() {
			t.Fatalf("kept an old journey %d instead of the newest days", l.Start)
		}
	}
}

// #3 / L11: saving the same trip twice gives one trip; unknown and malformed ids are 404 and 400.
func TestQATripSaveDedupeAnd404(t *testing.T) {
	st, _, srv, uid := qaServer(t)
	body := fmt.Sprintf(`{"user_id":%d,"name":"Rome","start":1777000000,"end":1777300000}`, uid)
	c1, b1 := doReq(t, "POST", srv.URL+"/api/trips", body)
	c2, b2 := doReq(t, "POST", srv.URL+"/api/trips", body)
	if c1 != 200 || c2 != 200 || len(st.Trips(uid)) != 1 {
		t.Fatalf("double save: %d %s / %d %s, trips=%d", c1, b1, c2, b2, len(st.Trips(uid)))
	}
	var t1, t2 Trip
	json.Unmarshal([]byte(b1), &t1)
	json.Unmarshal([]byte(b2), &t2)
	if t1.ID != t2.ID {
		t.Fatalf("ids %d %d", t1.ID, t2.ID)
	}
	for _, c := range []struct {
		m, path string
		want    int
	}{{"PUT", "/api/trips/999999", 404}, {"DELETE", "/api/trips/999999", 404}, {"DELETE", "/api/trips/abc", 400}, {"GET", "/api/trips/abc", 400}} {
		if code, out := doReq(t, c.m, srv.URL+c.path, body); code != c.want {
			t.Errorf("%s %s: %d %s", c.m, c.path, code, out)
		}
	}
}

// #22: the same file imported twice for one person stores nothing the second time, and says so.
func TestQAReimportMakesNoDuplicates(t *testing.T) {
	st, s, _, uid := qaServer(t)
	doc := `{"type":"FeatureCollection","features":[` +
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[13.40,52.50]},"properties":{"timestamp":1780000000}},` +
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[13.41,52.51]},"properties":{"timestamp":1780000060}},` +
		`{"type":"Feature","geometry":{"type":"Point","coordinates":[13.42,52.52]},"properties":{"timestamp":1780000120}}]}`
	f := filepath.Join(t.TempDir(), "trip.geojson")
	os.WriteFile(f, []byte(doc), 0o644)
	r1, err := s.importFile(f, "trip.geojson", fmt.Sprint(uid), "")
	if err != nil || r1.Points != 3 {
		t.Fatalf("first: %+v %v", r1, err)
	}
	r2, err := s.importFile(f, "trip.geojson", fmt.Sprint(uid), "")
	if err != nil || r2.Points != 0 || r2.Duplicates != 3 || r2.Skipped != 3 {
		t.Fatalf("second: %+v %v", r2, err)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM points WHERE ts >= 1780000000`).Scan(&n)
	if n != 3 {
		t.Fatalf("points stored: %d, want 3", n)
	}
}

// #36: a file without positions fails with a message, and is marked as not worth retrying.
func TestQANoPositionsIsAnError(t *testing.T) {
	_, s, _, uid := qaServer(t)
	f := filepath.Join(t.TempDir(), "bad.gpx")
	os.WriteFile(f, []byte("this is not xml at all"), 0o644)
	_, err := s.importFile(f, "bad.gpx", fmt.Sprint(uid), "")
	if err == nil || !importNoRetry(err) {
		t.Fatalf("err = %v", err)
	}
}

// M5 / #30: a request after a change never gets an answer computed before it; one computation per key.
func TestQASWRNoPreChangeAnswer(t *testing.T) {
	c := newSWR[string](time.Minute, 10)
	data := "old"
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	runs := 0
	compute := func() string {
		runs++
		v := data
		started <- struct{}{}
		<-release
		return v
	}
	go c.get("k", compute)
	<-started
	data = "new"
	invalidateHistory()
	done := make(chan string)
	go func() { v, _ := c.get("k", compute); done <- v }()
	<-started
	close(release)
	if got := <-done; got != "new" {
		t.Fatalf("got %q after the change", got)
	}
	// Many callers at once: one computation.
	c2 := newSWR[int](time.Minute, 10)
	calls := make(chan struct{}, 100)
	slow := func() int { calls <- struct{}{}; time.Sleep(50 * time.Millisecond); return 1 }
	fin := make(chan int)
	for i := 0; i < 8; i++ {
		go func() { v, _ := c2.get("x", slow); fin <- v }()
	}
	for i := 0; i < 8; i++ {
		<-fin
	}
	if len(calls) != 1 {
		t.Fatalf("%d computations for 8 concurrent callers", len(calls))
	}
}

// F6: eviction drops the least recently used entries, not everything.
func TestQASWREvictsOldest(t *testing.T) {
	c := newSWR[int](time.Minute, 10)
	c.get("keep", func() int { return 1 })
	for i := 0; i < 30; i++ {
		c.get("keep", func() int { return 1 }) // used again and again
		c.get(fmt.Sprint(i), func() int { return i })
	}
	if _, ok := c.peek("keep"); !ok {
		t.Fatal("the entry in use was evicted")
	}
}

// F10 / M1 / M6: unknown ids are 404 and flush nothing; deleting a person or place takes what hangs on it.
func TestQAMutationsOnUnknownIDs(t *testing.T) {
	_, _, srv, _ := qaServer(t)
	gen := historyGen.Load()
	for _, c := range []struct {
		m, path, body string
		want          int
	}{
		{"DELETE", "/api/places/999999", "", 404},
		{"PATCH", "/api/places/999999", `{"name":"zz"}`, 404},
		{"DELETE", "/api/places/abc", "", 400},
		{"DELETE", "/api/notes/999999", "", 404},
		{"DELETE", "/api/visits/review/999999", "", 404},
		{"DELETE", "/api/users/999999", "", 404},
		{"DELETE", "/api/users/abc", "", 400},
		{"POST", "/api/edits/abc/undo", "", 400},
		{"POST", "/api/edits/999999/undo", "", 404},
		{"DELETE", "/api/import/job?id=nonexistent1", "", 404},
		{"POST", "/api/visits/review", `{"status":"confirmed","user":1,"start":2,"end":1}`, 400},
		{"PUT", "/api/notes", `{"kind":"day","user":1,"ref":"2026-13-45","body":"x"}`, 400},
		{"PUT", "/api/settings/processing", `[1,2]`, 400},
		{"POST", "/api/places", `{"name":"x","lat":91,"lon":0}`, 400},
		{"POST", "/api/places", `{"name":"x","lat":1,"lon":1,"radius":1e7}`, 400},
		{"GET", "/api/tz?lat=NaN&lon=NaN", "", 400},
		{"POST", "/api/tz", `{"cells":[[1]]}`, 400},
		{"GET", "/api/day?date=2026-05-04&tz=Mars/Phobos", "", 400},
		{"GET", "/api/nonexistent", "", 404},
		{"POST", "/api/nonexistent", "", 404},
		{"GET", "/api/place?user=1&place=" + strings.Repeat("a", 300), "", 400},
		{"GET", "/api/stats?user=1&year=abc", "", 400},
	} {
		code, body := doReq(t, c.m, srv.URL+c.path, c.body)
		if code != c.want {
			t.Errorf("%s %s: %d %s, want %d", c.m, c.path, code, body, c.want)
		}
		if strings.Contains(body, "strconv") || strings.Contains(body, "sql:") || strings.Contains(body, "json: cannot") {
			t.Errorf("%s %s leaks internals: %s", c.m, c.path, body)
		}
	}
	if historyGen.Load() != gen {
		t.Error("a request that changed nothing flushed the caches")
	}
	// Too many parameters.
	q := strings.Repeat("a=1&", 10001)
	if code, _ := doReq(t, "GET", srv.URL+"/api/day?date=2026-05-04&"+q, ""); code != 400 {
		t.Errorf("too many parameters: %d", code)
	}
	// No directory listings, odd names are 404.
	for _, p := range []string{"/vendor/", "/NUL"} {
		if code, _ := doReq(t, "GET", srv.URL+p, ""); code != 404 {
			t.Errorf("GET %s: %d", p, code)
		}
	}
}

func TestQADeleteUserAndPlaceCascade(t *testing.T) {
	st := newStore(t)
	st.CreateUser("Ana", "", "")
	sam, _ := st.CreateUser("Sam", "", "")
	st.db.Exec(`INSERT INTO trips (user_id, name, start, end, created) VALUES (?, 'Sam in Rome', 1, 2, 0)`, sam)
	st.AddReview(VisitReview{UserID: sam, Start: 100, End: 200, Status: "declined"})
	st.SaveNote(Note{Kind: "day", User: sam, Ref: "2026-01-01", Body: "Sam's day"})
	st.SetSetting(fmt.Sprintf("trip_dismissed_%d", sam), `["2026-01-01"]`)
	if ok, err := st.DeleteUser(sam); !ok || err != nil {
		t.Fatal(ok, err)
	}
	kim, _ := st.CreateUser("Kim", "", "")
	if len(st.Trips(kim)) > 0 || len(st.Reviews(kim, 0, 1000)) > 0 || len(st.NotesList(kim, "", 10)) > 0 || st.Setting(fmt.Sprintf("trip_dismissed_%d", kim), "") != "" {
		t.Fatalf("person %d (old id %d) inherited rows", kim, sam)
	}
	p2, _ := st.AddPlace("Old office", 2, 2, 75)
	st.SaveNote(Note{Kind: "place", Ref: fmt.Sprintf("place:%d", p2), Body: "gate code 4471"})
	st.DeletePlace(p2)
	p3, _ := st.AddPlace("Dentist", 3, 3, 75)
	if st.PlaceNotes()[fmt.Sprintf("place:%d", p3)] != "" {
		t.Fatal("the new place shows the deleted place's note")
	}
}

// M1: deleting a source refreshes the cached days, without Home Assistant.
func TestQADeleteSourceInvalidates(t *testing.T) {
	st, _, srv, _ := qaServer(t)
	st.InsertOne(Point{TS: 1780000000, Lat: 1, Lon: 1, Source: "import:x"})
	gen := historyGen.Load()
	if code, body := doReq(t, "DELETE", srv.URL+"/api/sources?source=import:x", ""); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if historyGen.Load() == gen {
		t.Fatal("history caches not refreshed")
	}
	// Live recording is protected (M11).
	if code, _ := doReq(t, "DELETE", srv.URL+"/api/sources?source=person.test", ""); code != 400 {
		t.Fatalf("live source deleted without live=1: %d", code)
	}
	if code, _ := doReq(t, "DELETE", srv.URL+"/api/sources?source=import:nope", ""); code != 404 {
		t.Fatalf("unknown source: %d", code)
	}
}

// F9 / L9: deleting more ids than SQLite can bind works and counts what was found.
func TestQADeleteManyPointIDs(t *testing.T) {
	st, _, srv, _ := qaServer(t)
	var ids []int64
	rows, _ := st.pointRows(`1`)
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	for i := int64(1); i <= 40000; i++ {
		ids = append(ids, -i)
	}
	b, _ := json.Marshal(map[string]any{"ids": ids})
	code, body := doReq(t, "POST", srv.URL+"/api/points/delete", string(b))
	if code != 200 || !strings.Contains(body, fmt.Sprintf(`"deleted":%d`, len(rows))) {
		t.Fatalf("%d %s", code, body)
	}
	var e EditInfo
	if ed := st.Edits(1); len(ed) == 1 {
		e = ed[0]
	}
	if e.Count != len(rows) || !strings.Contains(e.Summary, fmt.Sprint(len(rows))) {
		t.Fatalf("edit record: %+v", e)
	}
}

// H2: undo restores every point even when live recording took a deleted point's id meanwhile.
func TestQAUndoAfterIDReuse(t *testing.T) {
	st := newStore(t)
	base := int64(1_780_000_000)
	for i := 0; i < 5; i++ {
		st.InsertOne(Point{TS: base + int64(i)*60, Lat: 52.5 + float64(i)*0.001, Lon: 13.4, Source: "person.test"})
	}
	rows, _ := st.pointRows(`ts >= ?`, base+3*60)
	eid, err := st.DeletePoints(rows, "x")
	if err != nil {
		t.Fatal(err)
	}
	st.InsertOne(Point{TS: base + 10*60, Lat: 52.6, Lon: 13.5, Source: "person.test"}) // takes a freed id
	if err := st.UndoEdit(eid); err != nil {
		t.Fatal(err)
	}
	var n, edits int
	st.db.QueryRow(`SELECT COUNT(*) FROM points`).Scan(&n)
	st.db.QueryRow(`SELECT COUNT(*) FROM point_edits`).Scan(&edits)
	if n != 6 || edits != 0 {
		t.Fatalf("after undo: %d points (want 6), %d edit records", n, edits)
	}
}

// H1 / M8: an incremental folder export rewrites day files whole.
func TestQAExportKeepsWholeDays(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -3)
	fillDays(t, st, loc, day, 1)
	st.CreateUser("Sam", "person.test", "#ff0000")
	dir := t.TempDir()
	s := newServer(&Config{Timeline: defaultTimeline, Loc: loc, ExportDir: dir}, st, nil, nil)
	s.exportToDir(false)
	f := filepath.Join(dir, "sam", day.Format("2006"), day.Format("2006-01-02")+".geojson")
	full, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SetSetting(exportMarker, day.AddDate(0, 0, 3).Add(12*time.Hour).Format(time.RFC3339))
	s.exportToDir(false)
	after, _ := os.ReadFile(f)
	if a, b := bytes.Count(full, []byte(`"Feature"`)), bytes.Count(after, []byte(`"Feature"`)); b < a {
		t.Fatalf("day file cut from %d to %d points", a, b)
	}
}

// L4: people whose names read the same get folders of their own.
func TestQAUserDirNames(t *testing.T) {
	got := userDirNames([]User{{ID: 1, Name: "Sam Smith"}, {ID: 2, Name: "Sam-Smith"}, {ID: 3, Name: "Анна"}, {ID: 4, Name: "Unassigned"}, {ID: 5, Name: "Ana"}})
	want := map[int64]string{1: "sam-smith-1", 2: "sam-smith-2", 3: "person-3", 4: "unassigned-4", 5: "ana"}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%d: %q, want %q", id, got[id], w)
		}
	}
}

// M9: clearing the Settings time zone takes effect at once.
func TestQATimezoneReset(t *testing.T) {
	os.Unsetenv("TZ")
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC}
	s := newServer(cfg, st, nil, nil)
	p := cfg.processingDefaults()
	p.Timezone = "Asia/Tokyo"
	s.applyProcessing(p)
	p.Timezone = ""
	s.applyProcessing(p)
	if cfg.Loc.String() == "Asia/Tokyo" || cfg.TZ != "" {
		t.Fatalf("still %s (%q)", cfg.Loc, cfg.TZ)
	}
}

// #13: "Automatic" units follow the Settings time zone when Home Assistant does not say.
func TestQAUnitFollowsSettingsZone(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.Local}
	s := newServer(cfg, st, nil, nil)
	p := cfg.processingDefaults()
	p.Timezone = "America/New_York"
	s.applyProcessing(p)
	if u := s.resolveUnit("auto"); u != "mi" {
		t.Fatalf("unit %q for New York", u)
	}
}

// L3: "inf" is not a number.
func TestQANonFiniteRejected(t *testing.T) {
	for _, v := range []any{"inf", "Infinity", "NaN", math.Inf(1)} {
		if _, ok := toFloat(v); ok {
			t.Errorf("toFloat(%v) accepted", v)
		}
	}
	st := newStore(t)
	doc := `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1780000000,"accuracy":"inf"}}]}`
	ImportGeoJSON(st, strings.NewReader(doc), "import:x")
	var acc *float64
	st.db.QueryRow(`SELECT acc FROM points`).Scan(&acc)
	if acc != nil && math.IsInf(*acc, 0) {
		t.Fatal("stored +Inf")
	}
}

// M10: a backup person whose id is taken here by someone else keeps their own rows.
func TestQARestoreRemapsUsers(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	src := newStore(t)
	ana, _ := src.CreateUser("Ana", "person.ana", "")
	src.db.Exec(`INSERT INTO trips (user_id, name, start, end, created) VALUES (?, 'Ana in Rome', 1, 2, 0)`, ana)
	srcSrv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, src, nil, nil))
	defer srcSrv.Close()
	zip := get(t, srcSrv.URL+"/api/backup.zip")

	dst := newStore(t)
	sam, _ := dst.CreateUser("Sam", "person.sam", "") // takes id 1 here
	s := newServer(&Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}, dst, nil, nil)
	zp := filepath.Join(t.TempDir(), "b.zip")
	os.WriteFile(zp, zip, 0o644)
	if _, err := s.importFile(zp, "b.zip", "", ""); err != nil {
		t.Fatal(err)
	}
	if len(dst.Trips(sam)) != 0 {
		t.Fatal("Ana's trip went to Sam")
	}
	u := dst.UserForSource("person.ana")
	if u == nil || u.Name != "Ana" || len(dst.Trips(u.ID)) != 1 {
		t.Fatalf("Ana not restored with her trip: %+v", u)
	}
}
