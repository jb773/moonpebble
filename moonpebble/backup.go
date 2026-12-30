package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Getting data out. Three shapes, all plain files you can open without
// Moonpebble:
//
//	/api/export.geojson, .gpx   one file for a range (see server.go, tables.go)
//	/api/export/daily.zip       one GeoJSON per local day, YYYY/YYYY-MM-DD.geojson
//	/api/backup.zip             everything: monthly GeoJSON files plus a JSON file
//	                            with people, places, imports, reviews, trips, settings
//
// A backup imports back through the normal import (zip) path; the marker file
// moonpebble-backup.json tells the importer to restore rather than just read points.

const backupMarker = "moonpebble-backup.json"

// Tables carried in a backup, in restore order. Points travel as GeoJSON.
var backupTables = []string{"original_points", "users", "user_sources", "places", "imports", "visit_places", "visit_reviews", "mode_overrides", "trips", "zone_groups", "notes", "settings", "vehicles", "vehicle_rules", "vehicle_signals", "vehicle_overrides", "vehicle_people", "vehicle_seat_rules"}

type backupFile struct {
	Format  string                      `json:"format"` // "moonpebble-backup"
	Version string                      `json:"version"`
	Created int64                       `json:"created"`
	Points  int64                       `json:"points"`
	Tables  map[string][]map[string]any `json:"tables"`
}

// pointFeature is one GeoJSON feature; the importer reads this shape back.
func pointFeature(p Point) []byte {
	props := map[string]any{"timestamp": p.TS, "source": p.Source}
	if p.Alt != nil {
		props["altitude"] = *p.Alt
	}
	if p.Acc != nil {
		props["accuracy"] = *p.Acc
	}
	if p.Speed != nil {
		props["velocity"] = *p.Speed
	}
	if p.Batt != nil {
		props["battery"] = *p.Batt
	}
	if p.Activity != "" {
		props["activity"] = p.Activity
	}
	b, _ := json.Marshal(props)
	return []byte(fmt.Sprintf(`{"type":"Feature","geometry":{"type":"Point","coordinates":[%.7f,%.7f]},"properties":%s}`, p.Lon, p.Lat, b))
}

// groupOpener hands back the writer for one output file (a day, a month).
type groupOpener func(key string) (io.WriteCloser, error)

// streamGroups writes the points of [from, to) as one GeoJSON file per key.
// Points arrive in time order, so each group is contiguous.
func (s *Store) streamGroups(sources []string, from, to int64, keyOf func(int64) string, open groupOpener) (points int64, files int, err error) {
	var cur string
	var w io.WriteCloser
	first := true
	finish := func() error {
		if w == nil {
			return nil
		}
		_, e := io.WriteString(w, "]}")
		if ce := w.Close(); e == nil {
			e = ce
		}
		w = nil
		return e
	}
	err = s.FullPoints(sources, from, to, func(p Point) error {
		if k := keyOf(p.TS); w == nil || k != cur {
			if e := finish(); e != nil {
				return e
			}
			nw, e := open(k)
			if e != nil {
				return e
			}
			if _, e := io.WriteString(nw, `{"type":"FeatureCollection","features":[`); e != nil {
				nw.Close()
				return e
			}
			w, cur, first = nw, k, true
			files++
		}
		if !first {
			if _, e := w.Write([]byte{','}); e != nil {
				return e
			}
		}
		first = false
		points++
		_, e := w.Write(pointFeature(p))
		return e
	})
	if e := finish(); err == nil {
		err = e
	}
	return
}

// Bounds is the time of the first and last stored point (0, 0 when empty).
func (s *Store) Bounds(sources []string) (first, last int64) {
	if sources == nil {
		s.rdb.QueryRow(`SELECT COALESCE(MIN(ts), 0) FROM points`).Scan(&first)
		s.rdb.QueryRow(`SELECT COALESCE(MAX(ts), 0) FROM points`).Scan(&last)
		return
	}
	// One source at a time, MIN and MAX apart: each is then a single step down the (source, ts) index.
	for _, src := range sources {
		var a, b sql.NullInt64
		s.rdb.QueryRow(`SELECT MIN(ts) FROM points WHERE source = ?`, src).Scan(&a)
		s.rdb.QueryRow(`SELECT MAX(ts) FROM points WHERE source = ?`, src).Scan(&b)
		if a.Valid && (first == 0 || a.Int64 < first) {
			first = a.Int64
		}
		if b.Valid && b.Int64 > last {
			last = b.Int64
		}
	}
	return
}

// dayWindows splits [from, to) into runs of whole local days, so a long
// export is many short queries and never holds the database for long.
func dayWindows(from, to int64, loc *time.Location, days int, fn func(a, b int64) error) error {
	t := time.Unix(from, 0).In(loc)
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	for t.Unix() < to {
		next := t.AddDate(0, 0, days)
		if err := fn(max(t.Unix(), from), min(next.Unix(), to)); err != nil {
			return err
		}
		t = next
	}
	return nil
}

func monthWindows(from, to int64, loc *time.Location, fn func(a, b int64) error) error {
	t := time.Unix(from, 0).In(loc)
	t = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	for t.Unix() < to {
		next := t.AddDate(0, 1, 0)
		if err := fn(max(t.Unix(), from), min(next.Unix(), to)); err != nil {
			return err
		}
		t = next
	}
	return nil
}

type zipOpener struct{ zw *zip.Writer }

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func (z zipOpener) open(name string) (io.WriteCloser, error) {
	w, err := z.zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
	return nopCloser{w}, err
}

// ---- daily files ----

func dayKey(loc *time.Location) func(int64) string {
	return func(ts int64) string { return time.Unix(ts, 0).In(loc).Format("2006-01-02") }
}

func dayPath(key string) string { return key[:4] + "/" + key + ".geojson" }

func (s *Server) handleExportDaily(w http.ResponseWriter, r *http.Request) {
	from, to := rangeParams(r)
	sources := s.rangeSources(r)
	if first, _ := s.st.Bounds(sources); first > from {
		from = first
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="moonpebble-daily-files.zip"`)
	zw := zip.NewWriter(w)
	zo := zipOpener{zw}
	loc := s.loc(r) // the zone days are cut in everywhere else (Home Assistant's, or the Settings one)
	key := dayKey(loc)
	err := dayWindows(from, to, loc, 31, func(a, b int64) error {
		_, _, err := s.st.streamGroups(sources, a, b, key, func(k string) (io.WriteCloser, error) { return zo.open(dayPath(k)) })
		return err
	})
	if err != nil {
		log.Printf("export daily: %v", err)
	}
	zw.Close()
}

// ---- full backup ----

func (s *Store) dumpTable(name string) ([]map[string]any, error) {
	rows, err := s.db.Query("SELECT * FROM " + name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				vals[i] = string(b)
			}
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can download a backup"))
		return
	}
	bf := backupFile{Format: "moonpebble-backup", Version: version, Created: time.Now().Unix(), Tables: map[string][]map[string]any{}}
	for _, t := range backupTables {
		rows, err := s.st.dumpTable(t)
		if err != nil {
			httpErr(w, 500, err)
			return
		}
		bf.Tables[t] = rows
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="moonpebble-backup-%s.zip"`, time.Now().In(s.cfg.Loc).Format("2006-01-02")))
	zw := zip.NewWriter(w)
	defer zw.Close()
	zo := zipOpener{zw}

	// The metadata file goes first so a restore sees it before any points.
	// Its point count is filled in from the database up front.
	s.st.db.QueryRow(`SELECT COUNT(*) FROM points`).Scan(&bf.Points)
	mw, err := zo.open(backupMarker)
	if err != nil {
		return
	}
	enc := json.NewEncoder(mw)
	enc.SetIndent("", " ")
	enc.Encode(bf)

	first, last := s.st.Bounds(nil)
	if first == 0 {
		return
	}
	key := func(ts int64) string { return time.Unix(ts, 0).UTC().Format("2006-01") }
	// Months are cut in UTC so the file a point lands in never depends on the time zone setting.
	err = monthWindows(first, last+1, time.UTC, func(a, b int64) error {
		_, _, err := s.st.streamGroups(nil, a, b, key, func(k string) (io.WriteCloser, error) { return zo.open("points/" + k + ".geojson") })
		return err
	})
	if err != nil {
		log.Printf("backup: %v", err)
	}
}

// isBackupZip reports whether a file is a Moonpebble backup.
func isBackupZip(p string) bool {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return false
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == backupMarker {
			return true
		}
	}
	return false
}

var identRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// restoreRows inserts rows without overwriting anything already there. Column
// names come from a file, so only ones the table really has are used.
func restoreRows(tx *sql.Tx, table string, rows []map[string]any) (int64, error) {
	have := map[string]bool{}
	ti, err := tx.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return 0, err
	}
	for ti.Next() {
		var n string
		ti.Scan(&n)
		have[n] = true
	}
	ti.Close()
	var added int64
	for _, row := range rows {
		var cols []string
		var args []any
		for c, v := range row {
			if !identRe.MatchString(c) || !have[c] {
				continue
			}
			cols = append(cols, c)
			args = append(args, v)
		}
		if len(cols) == 0 {
			continue
		}
		q := "INSERT OR IGNORE INTO " + table + " (" + strings.Join(cols, ",") + ") VALUES (?" + strings.Repeat(",?", len(cols)-1) + ")"
		res, err := tx.Exec(q, args...)
		if err != nil {
			return added, fmt.Errorf("%s: %w", table, err)
		}
		n, _ := res.RowsAffected()
		added += n
	}
	return added, nil
}

// restoreBackup reads a backup zip. Points are merged (duplicates skipped);
// people, places and the rest are added where their id is free, so restoring
// into a fresh install is exact and restoring into a used one never
// overwrites anything.
func (s *Server) restoreBackup(zpath string) (ImportResult, error) {
	var res ImportResult
	zr, err := zip.OpenReader(zpath)
	if err != nil {
		return res, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != backupMarker {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return res, err
		}
		var bf backupFile
		err = json.NewDecoder(rc).Decode(&bf)
		rc.Close()
		if err != nil || bf.Format != "moonpebble-backup" {
			return res, fmt.Errorf("not a Moonpebble backup")
		}
		tx, err := s.st.db.Begin()
		if err != nil {
			return res, err
		}
		n, err := restoreTables(tx, bf.Tables)
		if err != nil {
			tx.Rollback()
			return res, err
		}
		res.Places = n
		if err := tx.Commit(); err != nil {
			return res, err
		}
		s.syncVehicles() // the restored vehicles, and the entities their rules read
	}
	in, err := s.st.NewInserter()
	if err != nil {
		return res, err
	}
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "points/") || path.Ext(f.Name) != ".geojson" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			in.Abort()
			return res, err
		}
		err = streamFeatureProps(rc, func(lon, lat float64, props map[string]any) error {
			ts, ok := props["timestamp"].(json.Number)
			if !ok {
				return nil
			}
			t, _ := ts.Int64()
			src, _ := props["source"].(string)
			if t == 0 || src == "" {
				return nil
			}
			p := Point{TS: t, Lat: lat, Lon: lon, Source: src}
			p.Alt, p.Acc, p.Speed, p.Batt = numProp(props, "altitude"), numProp(props, "accuracy"), numProp(props, "velocity"), numProp(props, "battery")
			p.Activity, _ = props["activity"].(string)
			return in.Add(p)
		})
		rc.Close()
		if err != nil {
			in.Abort()
			return res, fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if err := in.Close(); err != nil {
		return res, err
	}
	res.Points, res.Skipped, res.Format = in.Inserted, in.Seen-in.Inserted, "backup"
	return res, nil
}

func numProp(props map[string]any, k string) *float64 {
	n, ok := props[k].(json.Number)
	if !ok {
		return nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil
	}
	return &f
}

// streamFeatureProps walks a FeatureCollection of Points one feature at a
// time, so a month of data never sits in memory whole.
func streamFeatureProps(r io.Reader, fn func(lon, lat float64, props map[string]any) error) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("not a GeoJSON object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		if k, _ := kt.(string); k != "features" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('[') {
			return fmt.Errorf("bad features")
		}
		for dec.More() {
			var f struct {
				Geometry struct {
					Coordinates []float64 `json:"coordinates"`
				} `json:"geometry"`
				Properties map[string]any `json:"properties"`
			}
			if err := dec.Decode(&f); err != nil {
				return err
			}
			if len(f.Geometry.Coordinates) < 2 {
				continue
			}
			if err := fn(f.Geometry.Coordinates[0], f.Geometry.Coordinates[1], f.Properties); err != nil {
				return err
			}
		}
		dec.Token()
	}
	return nil
}

// ---- writing raw files to a folder (the add-on's /share) ----

var dirNameRe = regexp.MustCompile(`[^a-z0-9]+`)

func dirName(s string) string {
	s = strings.Trim(dirNameRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		return "unnamed"
	}
	return s
}

// userDirNames gives every person a folder name of their own: their name in lower case with hyphens, as
// before, unless that is shared with someone else, empty (a name in another script), or one of the
// folders with a meaning of their own; then the person's id is added ("sam-smith-2", "person-3").
func userDirNames(users []User) map[int64]string {
	reserved := map[string]bool{"unassigned": true, "unnamed": true, "imported": true, "failed": true, "export": true}
	count := map[string]int{}
	for _, u := range users {
		count[dirName(u.Name)]++
	}
	out := map[int64]string{}
	for _, u := range users {
		n := dirName(u.Name)
		switch {
		case n == "unnamed":
			n = fmt.Sprintf("person-%d", u.ID)
		case count[n] > 1 || reserved[n]:
			n = fmt.Sprintf("%s-%d", n, u.ID)
		}
		out[u.ID] = n
	}
	return out
}

// fileWriter writes to a temp file and renames it into place on Close, so a
// reader on the share never sees half a day.
type fileWriter struct {
	f     *os.File
	final string
}

func (w *fileWriter) Write(p []byte) (int, error) { return w.f.Write(p) }
func (w *fileWriter) Close() error {
	if err := w.f.Close(); err != nil {
		os.Remove(w.f.Name())
		return err
	}
	return os.Rename(w.f.Name(), w.final)
}

func dirOpener(root string) groupOpener {
	return func(key string) (io.WriteCloser, error) {
		final := filepath.Join(root, filepath.FromSlash(dayPath(key)))
		if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(filepath.Dir(final), ".tmp-*")
		if err != nil {
			return nil, err
		}
		return &fileWriter{f, final}, nil
	}
}

// ExportStatus is what the Exports page shows about the folder copy.
type ExportStatus struct {
	Dir     string `json:"dir"`
	Last    int64  `json:"last"`   // when the last run finished
	Files   int    `json:"files"`  // day files written by it
	Points  int64  `json:"points"` //
	Error   string `json:"error"`
	Running bool   `json:"running"`
}

const exportMarker = "export_through"

// exportToDir writes one GeoJSON file per person per local day under
// ExportDir/<person>/YYYY/YYYY-MM-DD.geojson. A normal run rewrites the last
// few days (late points arrive); full rewrites all history.
func (s *Server) exportToDir(full bool) {
	dir := s.cfg.ExportDir
	if dir == "" || !s.exportMu.TryLock() {
		return
	}
	defer s.exportMu.Unlock()
	s.setExport(func(e *ExportStatus) { e.Running, e.Error = true, "" })
	files, points, err := s.runExport(dir, full)
	s.setExport(func(e *ExportStatus) {
		e.Running, e.Last, e.Files, e.Points = false, time.Now().Unix(), files, points
		if err != nil {
			e.Error = err.Error()
		}
	})
	if err != nil {
		log.Printf("export to %s: %v", dir, err)
	}
}

func (s *Server) runExport(dir string, full bool) (files int, points int64, err error) {
	users, err := s.st.Users()
	if err != nil {
		return
	}
	owned := map[string]bool{}
	type group struct {
		name    string
		sources []string
	}
	var groups []group
	names := userDirNames(users)
	for _, u := range users {
		for _, src := range u.AllSources() {
			owned[src] = true
		}
		groups = append(groups, group{names[u.ID], u.AllSources()})
	}
	if infos, e := s.st.Sources(); e == nil {
		var rest []string
		for _, si := range infos {
			if !owned[si.Source] {
				rest = append(rest, si.Source)
			}
		}
		if len(rest) > 0 {
			groups = append(groups, group{"unassigned", rest})
		}
	}
	now := time.Now()
	loc := s.locNow() // days are cut in the zone the rest of the app uses
	var since int64
	if m, e := time.Parse(time.RFC3339, s.st.Setting(exportMarker, "")); e == nil && !full {
		// From midnight: a day file is always rewritten whole, never with only the part after "since".
		t := m.AddDate(0, 0, -3).In(loc)
		since = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Unix()
	}
	key := dayKey(loc)
	for _, g := range groups {
		first, last := s.st.Bounds(g.sources)
		if first == 0 {
			continue
		}
		from := max(first, since)
		root := filepath.Join(dir, g.name)
		e := dayWindows(from, last+1, loc, 31, func(a, b int64) error {
			p, n, e := s.st.streamGroups(g.sources, a, b, key, dirOpener(root))
			points += p
			files += n
			return e
		})
		if e != nil {
			return files, points, e
		}
	}
	s.st.SetSetting(exportMarker, now.Format(time.RFC3339))
	return
}

func (s *Server) setExport(fn func(*ExportStatus)) {
	s.exportSt.Lock()
	defer s.exportSt.Unlock()
	fn(&s.exportInfo)
}

// exportLoop keeps the folder copy current: shortly after start, then hourly.
func (s *Server) exportLoop(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.exportCh:
			// Just switched on (or the folder changed): start soon.
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(5 * time.Second)
		case <-t.C:
			if s.cfg.ExportDir != "" {
				s.exportToDir(false)
			}
			t.Reset(time.Hour)
		}
	}
}

// exportWake asks the folder copy to look at its setting again.
func (s *Server) exportWake() {
	select {
	case s.exportCh <- struct{}{}:
	default:
	}
}

func (s *Server) handleExportStatus(w http.ResponseWriter, r *http.Request) {
	s.exportSt.Lock()
	e := s.exportInfo
	s.exportSt.Unlock()
	e.Dir = s.cfg.ExportDir
	writeJSON(w, e)
}

func (s *Server) handleExportRun(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can do this"))
		return
	}
	if s.cfg.ExportDir == "" {
		httpErr(w, 400, fmt.Errorf("no export folder is set"))
		return
	}
	go s.exportToDir(r.URL.Query().Get("full") == "1")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]bool{"started": true})
}

// ---- restoring people and places into an install that already has some ----

// restoreTables adds a backup's people, places and everything hanging on them. Ids are matched, never
// trusted: a backup person whose id is taken here by someone else gets a new id, and their decisions,
// trips, notes and sources follow them there; nothing of theirs ever lands on a local person. Someone who
// is here already (the same Home Assistant person, or the same id with the same name) is matched, and rows
// already present are not added twice. It returns how many places were added.
func restoreTables(tx *sql.Tx, tables map[string][]map[string]any) (int64, error) {
	cols := map[string]map[string]bool{}
	for _, t := range backupTables {
		have := map[string]bool{}
		ti, err := tx.Query("SELECT name FROM pragma_table_info(?)", t)
		if err != nil {
			return 0, err
		}
		for ti.Next() {
			var n string
			ti.Scan(&n)
			have[n] = true
		}
		ti.Close()
		cols[t] = have
	}
	insert := func(table string, row map[string]any, keepID bool) (int64, error) {
		var cs []string
		var args []any
		for c, v := range row {
			if !identRe.MatchString(c) || !cols[table][c] || (c == "id" && !keepID) {
				continue
			}
			cs = append(cs, c)
			args = append(args, v)
		}
		if len(cs) == 0 {
			return 0, nil
		}
		res, err := tx.Exec("INSERT OR IGNORE INTO "+table+" ("+strings.Join(cs, ",")+") VALUES (?"+strings.Repeat(",?", len(cs)-1)+")", args...)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", table, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, nil
		}
		return res.LastInsertId()
	}
	idFree := func(table string, id int64) bool {
		var one int
		return tx.QueryRow("SELECT 1 FROM "+table+" WHERE id = ?", id).Scan(&one) != nil
	}

	// People.
	umap := map[int64]int64{}
	for _, row := range tables["users"] {
		oid, ok := rowInt(row["id"])
		if !ok {
			continue
		}
		name, person := rowStr(row["name"]), rowStr(row["person"])
		var lid int64
		if person != "" && tx.QueryRow(`SELECT id FROM users WHERE person = ?`, person).Scan(&lid) == nil {
			umap[oid] = lid // the same Home Assistant person: the same one
			continue
		}
		var lname, lperson string
		if tx.QueryRow(`SELECT name, COALESCE(person, '') FROM users WHERE id = ?`, oid).Scan(&lname, &lperson) == nil {
			if lname == name && lperson == person {
				umap[oid] = oid
				continue
			}
			nid, err := insert("users", row, false) // the id is someone else's here
			if err != nil {
				return 0, err
			}
			if nid != 0 {
				umap[oid] = nid
			}
			continue
		}
		nid, err := insert("users", row, true)
		if err != nil {
			return 0, err
		}
		if nid != 0 {
			umap[oid] = oid
		}
	}
	mapUser := func(row map[string]any) (map[string]any, bool) {
		oid, ok := rowInt(row["user_id"])
		if !ok {
			return nil, false
		}
		if oid == 0 {
			return row, true // not about a person (a place's note)
		}
		nid, ok := umap[oid]
		if !ok {
			return nil, false // a person who was not restored: their rows are not given to anyone else
		}
		out := make(map[string]any, len(row))
		for k, v := range row {
			out[k] = v
		}
		out["user_id"] = nid
		return out, true
	}

	for _, row := range tables["original_points"] {
		if _, err := insert("original_points", row, false); err != nil {
			return 0, err
		}
	}
	// Places.
	pmap := map[int64]int64{}
	var placesAdded int64
	for _, row := range tables["places"] {
		oid, ok := rowInt(row["id"])
		if !ok {
			continue
		}
		name := rowStr(row["name"])
		lat, _ := row["lat"].(float64)
		lon, _ := row["lon"].(float64)
		var lid int64
		if tx.QueryRow(`SELECT id FROM places WHERE name = ? AND abs(lat - ?) < 0.00001 AND abs(lon - ?) < 0.00001 ORDER BY id = ? DESC LIMIT 1`, name, lat, lon, oid).Scan(&lid) == nil {
			pmap[oid] = lid
			continue
		}
		nid, err := insert("places", row, idFree("places", oid))
		if err != nil {
			return 0, err
		}
		if nid != 0 {
			pmap[oid] = nid
			placesAdded++
		}
	}

	// Which sources are whose: a source that already belongs to someone here stays theirs.
	for _, row := range tables["user_sources"] {
		if r, ok := mapUser(row); ok {
			if _, err := insert("user_sources", r, false); err != nil {
				return 0, err
			}
		}
	}

	for _, row := range tables["visit_places"] {
		r, ok := mapUser(row)
		if !ok || r["user_id"] == nil {
			continue
		}
		if target := rowStr(r["target"]); strings.HasPrefix(target, "place:") {
			old, err := strconv.ParseInt(strings.TrimPrefix(target, "place:"), 10, 64)
			mapped, exists := pmap[old]
			if err != nil || !exists {
				continue
			}
			r["target"] = fmt.Sprintf("place:%d", mapped)
		}
		if _, err := insert("visit_places", r, false); err != nil {
			return 0, err
		}
	}
	// Rows about a person: matched by what they say, so restoring twice adds nothing.
	same := map[string]string{
		"visit_reviews":  `SELECT 1 FROM visit_reviews WHERE user_id = ? AND start = ? AND end = ? AND status = ?`,
		"mode_overrides": `SELECT 1 FROM mode_overrides WHERE user_id = ? AND start = ? AND end = ? AND mode = ?`,
		"trips":          `SELECT 1 FROM trips WHERE user_id = ? AND start = ? AND end = ? AND name = ?`,
	}
	fourth := map[string]string{"visit_reviews": "status", "mode_overrides": "mode", "trips": "name"}
	for _, t := range []string{"visit_reviews", "mode_overrides", "trips"} {
		for _, row := range tables[t] {
			r, ok := mapUser(row)
			if !ok || r["user_id"] == nil {
				continue
			}
			var one int
			if tx.QueryRow(same[t], r["user_id"], r["start"], r["end"], r[fourth[t]]).Scan(&one) == nil {
				continue
			}
			id, _ := rowInt(r["id"])
			if _, err := insert(t, r, id > 0 && idFree(t, id)); err != nil {
				return 0, err
			}
		}
	}
	for _, row := range tables["notes"] {
		r, ok := mapUser(row)
		if !ok {
			continue
		}
		ref := rowStr(r["ref"])
		if strings.HasPrefix(ref, "place:") {
			oid, err := strconv.ParseInt(strings.TrimPrefix(ref, "place:"), 10, 64)
			nid, ok := pmap[oid]
			if err != nil || !ok {
				continue // the place it was about is not here
			}
			r["ref"] = fmt.Sprintf("place:%d", nid)
		}
		var one int
		if tx.QueryRow(`SELECT 1 FROM notes WHERE kind = ? AND user_id = ? AND ref = ? AND start = ? AND end = ? AND body = ?`,
			r["kind"], r["user_id"], r["ref"], r["start"], r["end"], r["body"]).Scan(&one) == nil {
			continue
		}
		id, _ := rowInt(r["id"])
		if _, err := insert("notes", r, id > 0 && idFree("notes", id)); err != nil {
			return 0, err
		}
	}
	for _, row := range tables["imports"] {
		var one int
		if tx.QueryRow(`SELECT 1 FROM imports WHERE source = ? AND name = ? AND created = ?`, row["source"], row["name"], row["created"]).Scan(&one) == nil {
			continue
		}
		id, _ := rowInt(row["id"])
		if _, err := insert("imports", row, id > 0 && idFree("imports", id)); err != nil {
			return 0, err
		}
	}
	// Vehicles: one of the same name is the same vehicle. Their rules follow the people and vehicles as restored,
	// and the signals are kept once per entity and time.
	vmap := map[int64]int64{}
	for _, row := range tables["vehicles"] {
		oid, ok := rowInt(row["id"])
		if !ok {
			continue
		}
		var lid int64
		if tx.QueryRow(`SELECT id FROM vehicles WHERE name = ? COLLATE NOCASE ORDER BY id = ? DESC LIMIT 1`, rowStr(row["name"]), oid).Scan(&lid) == nil {
			vmap[oid] = lid
			continue
		}
		fresh := make(map[string]any, len(row))
		for k, v := range row {
			fresh[k] = v
		}
		delete(fresh, "slug") // the entities' names are made here, so two installs' vehicles never collide
		nid, err := insert("vehicles", fresh, idFree("vehicles", oid))
		if err != nil {
			return 0, err
		}
		if nid != 0 {
			vmap[oid] = nid
		}
	}
	for _, row := range tables["vehicle_rules"] {
		r, ok := mapUser(row)
		if !ok {
			continue
		}
		ov, _ := rowInt(r["vehicle_id"])
		nv, ok := vmap[ov]
		if !ok {
			continue
		}
		r["vehicle_id"] = nv
		var one int
		if tx.QueryRow(`SELECT 1 FROM vehicle_rules WHERE vehicle_id = ? AND user_id = ? AND entity = ? AND attribute = ? AND matcher = ? AND value = ?`,
			r["vehicle_id"], r["user_id"], r["entity"], r["attribute"], r["matcher"], r["value"]).Scan(&one) == nil {
			continue
		}
		if _, err := insert("vehicle_rules", r, false); err != nil {
			return 0, err
		}
	}
	for _, row := range tables["vehicle_signals"] {
		if _, err := insert("vehicle_signals", row, false); err != nil {
			return 0, err
		}
	}
	// Corrections of which vehicle a journey was in, and who usually drives what.
	for _, row := range tables["vehicle_overrides"] {
		r, ok := mapUser(row)
		if !ok || r["user_id"] == nil {
			continue
		}
		if ov, _ := rowInt(r["vehicle_id"]); ov > 0 {
			nv, ok := vmap[ov]
			if !ok {
				nv = otherVehicleID // a vehicle that was not restored: another vehicle, as when one is deleted
			}
			r["vehicle_id"] = nv
		}
		var one int
		if tx.QueryRow(`SELECT 1 FROM vehicle_overrides WHERE user_id = ? AND start = ? AND end = ? AND vehicle_id = ? AND role = ?`,
			r["user_id"], r["start"], r["end"], r["vehicle_id"], r["role"]).Scan(&one) == nil {
			continue
		}
		if _, err := insert("vehicle_overrides", r, false); err != nil {
			return 0, err
		}
	}
	for _, row := range tables["vehicle_people"] {
		r, ok := mapUser(row)
		if !ok {
			continue
		}
		ov, _ := rowInt(r["vehicle_id"])
		nv, ok := vmap[ov]
		if !ok {
			continue
		}
		r["vehicle_id"] = nv
		if _, err := insert("vehicle_people", r, false); err != nil {
			return 0, err
		}
	}
	// The seat rules of a vehicle: about people who must have been restored too (anyone, 0, always is).
	for _, row := range tables["vehicle_seat_rules"] {
		r, ok := mapUser(row)
		if !ok {
			continue
		}
		ov, _ := rowInt(r["vehicle_id"])
		nv, ok := vmap[ov]
		if !ok {
			continue
		}
		r["vehicle_id"] = nv
		if w, _ := rowInt(r["with_user"]); w != 0 {
			nw, ok := umap[w]
			if !ok {
				continue
			}
			r["with_user"] = nw
		}
		if _, err := insert("vehicle_seat_rules", r, false); err != nil {
			return 0, err
		}
	}
	for _, row := range tables["zone_groups"] {
		if _, err := insert("zone_groups", row, true); err != nil {
			return 0, err
		}
	}
	for _, row := range tables["settings"] {
		key := rowStr(row["key"])
		if strings.HasPrefix(key, "trip_dismissed_") {
			oid, err := strconv.ParseInt(strings.TrimPrefix(key, "trip_dismissed_"), 10, 64)
			nid, ok := umap[oid]
			if err != nil || !ok {
				continue
			}
			r := map[string]any{"key": fmt.Sprintf("trip_dismissed_%d", nid), "value": row["value"]}
			row = r
		}
		if _, err := insert("settings", row, true); err != nil {
			return 0, err
		}
	}
	return placesAdded, nil
}

func rowInt(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		return int64(x), true
	case int64:
		return x, true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	}
	return 0, false
}

func rowStr(v any) string {
	s, _ := v.(string)
	return s
}
