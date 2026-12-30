package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func zipNames(t *testing.T, b []byte) map[string]int {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, f := range zr.File {
		out[f.Name] = int(f.UncompressedSize64)
	}
	return out
}

func get(t *testing.T, url string) []byte {
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("%s: %d %s", url, res.StatusCode, b)
	}
	return b
}

func fillDays(t *testing.T, st *Store, loc *time.Location, start time.Time, days int) int {
	in, _ := st.NewInserter()
	n := 0
	for d := 0; d < days; d++ {
		for _, p := range sampleDay(start.AddDate(0, 0, d)) {
			in.Add(p)
			n++
		}
	}
	in.Close()
	return n
}

// A year and more of daily files in one zip: the importer takes it in one go, and
// every day arrives as its own file.
func TestBulkImportManyDailyFiles(t *testing.T) {
	st := newStore(t)
	loc, _ := time.LoadLocation("Europe/Berlin")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	start := time.Date(2023, 6, 1, 0, 0, 0, 0, loc)
	want := 0
	for d := 0; d < 400; d++ {
		day := start.AddDate(0, 0, d)
		w, _ := zw.Create(fmt.Sprintf("%d/%s.geojson", day.Year(), day.Format("2006-01-02")))
		io.WriteString(w, `{"type":"FeatureCollection","features":[`)
		for i, p := range sampleDay(day) {
			if i > 0 {
				io.WriteString(w, ",")
			}
			w.Write(pointFeature(Point{TS: p.TS, Lat: p.Lat, Lon: p.Lon, Source: "ignored"}))
			want++
		}
		io.WriteString(w, "]}")
	}
	zw.Close()
	path := filepath.Join(t.TempDir(), "history.zip")
	os.WriteFile(path, buf.Bytes(), 0o644)

	res, err := ImportFile(st, path, "history.zip", "import:history")
	if err != nil {
		t.Fatal(err)
	}
	if res.Points != int64(want) || res.Files != 400 {
		t.Fatalf("imported %d points from %d files, want %d from %d", res.Points, res.Files, want, 400)
	}
	// Doing it twice adds nothing.
	again, err := ImportFile(st, path, "history.zip", "import:history")
	if err != nil || again.Points != 0 {
		t.Fatalf("second import: %+v %v", again, err)
	}
}

func TestBackupRoundTrip(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	day := time.Date(2026, 5, 31, 0, 0, 0, 0, loc)
	n := fillDays(t, st, loc, day, 3) // spans a month boundary
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlace("Home", 52.52, 13.405, 80)
	st.SetSetting("units", "mi")
	if _, err := st.db.Exec(`INSERT INTO visit_places(user_id,start,end,target,label) VALUES(?,100,200,'place:1','')`, uid); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}, st, nil, nil))
	defer srv.Close()
	b := get(t, srv.URL+"/api/backup.zip")
	names := zipNames(t, b)
	for _, want := range []string{backupMarker, "points/2026-05.geojson", "points/2026-06.geojson"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("backup lacks %s: %v", want, names)
		}
	}

	// Into a fresh install: everything comes back.
	st2 := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}
	s2 := newServer(cfg, st2, nil, nil)
	zp := filepath.Join(t.TempDir(), "backup.zip")
	os.WriteFile(zp, b, 0o644)
	if !isBackupZip(zp) {
		t.Fatal("not recognized as a backup")
	}
	res, err := s2.importFile(zp, "backup.zip", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Points != int64(n) || res.Format != "backup" {
		t.Fatalf("restored %+v, want %d points", res.ImportResult, n)
	}
	us, _ := st2.UsersWithCounts()
	if len(us) != 1 || us[0].Name != "Sam" || us[0].Person != "person.test" || us[0].Color != "#ff0000" {
		t.Fatalf("users: %+v", us)
	}
	if us[0].Points != int64(n) {
		t.Fatalf("restored person has %d points, want %d (source must survive)", us[0].Points, n)
	}
	if pl, _ := st2.Places(); len(pl) != 1 || pl[0].Name != "Home" {
		t.Fatalf("places: %+v", pl)
	}
	if st2.Setting("units", "") != "mi" {
		t.Fatal("setting lost")
	}

	// Restoring over itself changes nothing.
	again, err := s2.importFile(zp, "backup.zip", "", "")
	if err != nil || again.Points != 0 {
		t.Fatalf("second restore: %+v %v", again, err)
	}
	if us, _ := st2.UsersWithCounts(); len(us) != 1 {
		t.Fatalf("restore duplicated people: %+v", us)
	}
	var nLinks int
	if err := st2.db.QueryRow(`SELECT COUNT(*) FROM visit_places WHERE user_id=? AND target='place:1'`, us[0].ID).Scan(&nLinks); err != nil || nLinks != 1 {
		t.Fatalf("restored visit links: %d, %v", nLinks, err)
	}
}

func TestDailyExportAndFolderCopy(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	day := time.Date(2026, 5, 30, 0, 0, 0, 0, loc)
	n := fillDays(t, st, loc, day, 4)
	st.CreateUser("Sam Smith", "person.test", "#ff0000")

	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	names := zipNames(t, get(t, srv.URL+"/api/export/daily.zip"))
	if len(names) != 4 {
		t.Fatalf("daily zip: %v", names)
	}
	if _, ok := names["2026/2026-06-01.geojson"]; !ok {
		t.Fatalf("daily zip names: %v", names)
	}

	// The folder copy writes the same files per person, and a second run is harmless.
	dir := t.TempDir()
	s := newServer(&Config{Timeline: defaultTimeline, Loc: loc, ExportDir: dir}, st, nil, nil)
	s.exportToDir(false)
	if e := s.exportInfo; e.Error != "" || e.Files != 4 || e.Points != int64(n) {
		t.Fatalf("export status: %+v", e)
	}
	f := filepath.Join(dir, "sam-smith", "2026", "2026-05-31.geojson")
	b, err := os.ReadFile(f)
	if err != nil || !strings.HasPrefix(string(b), `{"type":"FeatureCollection"`) || !strings.HasSuffix(string(b), "]}") {
		t.Fatalf("day file: %v %.80s", err, b)
	}
	// What was written reads straight back in.
	res, err := ImportFile(newStore(t), f, "2026-05-31.geojson", "import:x")
	if err != nil || res.Points == 0 {
		t.Fatalf("re-import of an exported day: %+v %v", res, err)
	}
	// No temp files left behind.
	filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if strings.HasPrefix(d.Name(), ".tmp-") {
			t.Errorf("leftover %s", p)
		}
		return nil
	})
	s.exportToDir(false)
	if s.exportInfo.Error != "" {
		t.Fatal(s.exportInfo.Error)
	}
}
