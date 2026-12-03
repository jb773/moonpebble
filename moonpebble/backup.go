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
var backupTables = []string{"users", "user_sources", "places", "imports", "visit_reviews", "mode_overrides", "trips", "zone_groups", "notes", "settings"}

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
	q, args := sourceFilter(`SELECT COALESCE(MIN(ts), 0), COALESCE(MAX(ts), 0) FROM points WHERE 1=1`, nil, sources)
	s.db.QueryRow(q, args...).Scan(&first, &last)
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
	key := dayKey(s.cfg.Loc)
	err := dayWindows(from, to, s.cfg.Loc, 31, func(a, b int64) error {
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
		for _, t := range backupTables {
			n, err := restoreRows(tx, t, bf.Tables[t])
			if err != nil {
				tx.Rollback()
				return res, err
			}
			if t == "places" {
				res.Places = n
			}
		}
		if err := tx.Commit(); err != nil {
			return res, err
		}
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
	for _, u := range users {
		for _, src := range u.AllSources() {
			owned[src] = true
		}
		groups = append(groups, group{dirName(u.Name), u.AllSources()})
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
	var since int64
	if m, e := time.Parse(time.RFC3339, s.st.Setting(exportMarker, "")); e == nil && !full {
		since = m.AddDate(0, 0, -3).Unix()
	}
	key := dayKey(s.cfg.Loc)
	for _, g := range groups {
		first, last := s.st.Bounds(g.sources)
		if first == 0 {
			continue
		}
		from := max(first, since)
		root := filepath.Join(dir, g.name)
		e := dayWindows(from, last+1, s.cfg.Loc, 31, func(a, b int64) error {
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
