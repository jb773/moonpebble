package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Point is one location fix. Optional fields use NaN-free pointers only at
// the edges (import / HA); the DB stores NULLs.
type Point struct {
	TS       int64   // unix seconds, UTC
	Lat      float64 //
	Lon      float64 //
	Alt      *float64
	Acc      *float64 // horizontal accuracy, meters
	Speed    *float64 // m/s
	Batt     *float64 // percent
	Source   string   // "person.ana", "import:foo.geojson", ...
	Activity string   // activity hint from the source (IN_BUS, walking, ...)
	ID       int64
}

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS points (
  id     INTEGER PRIMARY KEY,
  source TEXT    NOT NULL,
  ts     INTEGER NOT NULL,
  lat    REAL    NOT NULL,
  lon    REAL    NOT NULL,
  alt    REAL,
  acc    REAL,
  speed  REAL,
  batt   REAL,
  UNIQUE (source, ts)
);
CREATE INDEX IF NOT EXISTS points_ts ON points (ts);
CREATE TABLE IF NOT EXISTS places (
  id      INTEGER PRIMARY KEY,
  name    TEXT    NOT NULL,
  lat     REAL    NOT NULL,
  lon     REAL    NOT NULL,
  radius  REAL    NOT NULL DEFAULT 75
);
CREATE TABLE IF NOT EXISTS imports (
  id       INTEGER PRIMARY KEY,
  name     TEXT    NOT NULL,
  source   TEXT    NOT NULL,
  created  INTEGER NOT NULL,
  points   INTEGER NOT NULL,
  skipped  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  id          INTEGER PRIMARY KEY,
  name        TEXT    NOT NULL,
  person      TEXT    UNIQUE,
  ha_user_id  TEXT,
  color       TEXT    NOT NULL DEFAULT '#6366f1',
  created     INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS user_sources (
  user_id  INTEGER NOT NULL,
  source   TEXT    NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS geocache (
  key      TEXT    PRIMARY KEY,
  data     TEXT    NOT NULL,
  fetched  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS visit_reviews (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER NOT NULL,
  start    INTEGER NOT NULL,
  end      INTEGER NOT NULL,
  status   TEXT    NOT NULL,
  created  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS visit_reviews_user ON visit_reviews (user_id, start);
CREATE TABLE IF NOT EXISTS mode_overrides (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER NOT NULL,
  start    INTEGER NOT NULL,
  end      INTEGER NOT NULL,
  mode     TEXT    NOT NULL,
  created  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS mode_overrides_user ON mode_overrides (user_id, start);
CREATE TABLE IF NOT EXISTS point_edits (
  id       INTEGER PRIMARY KEY,
  created  INTEGER NOT NULL,
  kind     TEXT    NOT NULL,
  summary  TEXT    NOT NULL,
  count    INTEGER NOT NULL,
  data     TEXT    NOT NULL
);
CREATE TABLE IF NOT EXISTS trips (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER NOT NULL,
  name     TEXT    NOT NULL,
  start    INTEGER NOT NULL,
  end      INTEGER NOT NULL,
  notes    TEXT    NOT NULL DEFAULT '',
  created  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS notes (
  id       INTEGER PRIMARY KEY,
  kind     TEXT    NOT NULL,
  user_id  INTEGER NOT NULL DEFAULT 0,
  ref      TEXT    NOT NULL DEFAULT '',
  start    INTEGER NOT NULL DEFAULT 0,
  end      INTEGER NOT NULL DEFAULT 0,
  label    TEXT    NOT NULL DEFAULT '',
  body     TEXT    NOT NULL,
  created  INTEGER NOT NULL,
  updated  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS notes_user ON notes (user_id, kind, start);
CREATE TABLE IF NOT EXISTS zone_groups (
  zone_id  TEXT PRIMARY KEY,
  grp      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
  key    TEXT PRIMARY KEY,
  value  TEXT NOT NULL
);
`

// Columns added after 0.2; ALTERs fail harmlessly once applied.
var migrations = []string{
	`ALTER TABLE imports ADD COLUMN format TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE imports ADD COLUMN places INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE places ADD COLUMN origin TEXT NOT NULL DEFAULT 'user'`,
	`ALTER TABLE places ADD COLUMN grp TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE imports ADD COLUMN batch TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE points ADD COLUMN activity TEXT`,
}

func OpenStore(dir string) (*Store, error) {
	path := filepath.Join(dir, "moonpebble.db")
	// Small page cache, WAL so the HA writer never blocks map reads.
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=cache_size(-4000)&_pragma=temp_store(FILE)", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite is single-writer; one connection keeps memory flat and avoids
	// SQLITE_BUSY churn. Reads are fast enough that this is not a bottleneck
	// for a single-household app.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	for _, m := range migrations {
		db.Exec(m)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Inserter batches inserts inside one transaction. Duplicates (same source
// and timestamp) are skipped silently.
type Inserter struct {
	tx       *sql.Tx
	stmt     *sql.Stmt
	s        *Store
	pending  int
	Inserted int64
	Seen     int64
}

func (s *Store) NewInserter() (*Inserter, error) {
	in := &Inserter{s: s}
	return in, in.begin()
}

func (in *Inserter) begin() error {
	tx, err := in.s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO points (source, ts, lat, lon, alt, acc, speed, batt, activity) VALUES (?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	in.tx, in.stmt, in.pending = tx, stmt, 0
	return nil
}

func (in *Inserter) Add(p Point) error {
	in.Seen++
	res, err := in.stmt.Exec(p.Source, p.TS, p.Lat, p.Lon, p.Alt, p.Acc, p.Speed, p.Batt, nullStr(p.Activity))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		in.Inserted += n
	}
	in.pending++
	if in.pending >= 5000 {
		if err := in.commit(); err != nil {
			return err
		}
		return in.begin()
	}
	return nil
}

func (in *Inserter) commit() error {
	in.stmt.Close()
	return in.tx.Commit()
}

func (in *Inserter) Close() error { return in.commit() }

func (in *Inserter) Abort() {
	in.stmt.Close()
	in.tx.Rollback()
}

func (s *Store) InsertOne(p Point) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO points (source, ts, lat, lon, alt, acc, speed, batt, activity) VALUES (?,?,?,?,?,?,?,?,?)`,
		p.Source, p.TS, p.Lat, p.Lon, p.Alt, p.Acc, p.Speed, p.Batt, nullStr(p.Activity))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// sourceFilter adds "AND source IN (...)" for a non-nil list. A nil list
// means every source; an empty non-nil list matches nothing.
func sourceFilter(q string, args []any, sources []string) (string, []any) {
	if sources == nil {
		return q, args
	}
	if len(sources) == 0 {
		return q + ` AND 0`, args
	}
	q += ` AND source IN (?` + strings.Repeat(",?", len(sources)-1) + `)`
	for _, src := range sources {
		args = append(args, src)
	}
	return q, args
}

// Points returns fixes for the given sources (nil = all) in [from, to),
// ascending by time. For a person's sources the same fix recorded twice
// (an import over live data, the same file imported twice) is returned once:
// see dupFilter.
func (s *Store) Points(sources []string, from, to int64, fn func(Point)) error {
	return s.pointsOpt(sources, from, to, true, fn, nil)
}

// PointsRaw is Points without hiding stray points, for the edit tool.
func (s *Store) PointsRaw(sources []string, from, to int64, fn func(Point)) error {
	return s.pointsOpt(sources, from, to, false, fn, nil)
}

// pointsOpt reads a person's points. With glitch set, stray points (see glitch.go) are left out, if
// the filter is on; onStray, if given, is told about each one and the filter is used whatever its switch says.
// The filter only works on one person's points, so a read of everyone's is never filtered.
func (s *Store) pointsOpt(sources []string, from, to int64, glitch bool, fn func(Point), onStray func(p, near Point)) error {
	q, args := sourceFilter(`SELECT id, source, ts, lat, lon, alt, acc, speed, COALESCE(activity, '') FROM points WHERE ts >= ? AND ts < ?`, []any{from, to}, sources)
	// Live recording first, so when two copies tie it is the one that stays.
	q += ` ORDER BY ts, (source LIKE 'import:%')`
	var dup *dupFilter
	if sources != nil && len(sources) > 1 {
		dup = &dupFilter{}
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := fn
	var gf *strayFilter
	if glitch && sources != nil && (glitchOn.Load() || onStray != nil) {
		gf = newStrayFilter(fn, onStray)
		out = gf.push
	}
	for rows.Next() {
		var p Point
		var alt, acc, speed sql.NullFloat64
		if err := rows.Scan(&p.ID, &p.Source, &p.TS, &p.Lat, &p.Lon, &alt, &acc, &speed, &p.Activity); err != nil {
			return err
		}
		p.Alt, p.Acc, p.Speed = nf(alt), nf(acc), nf(speed)
		if dup != nil && dup.drop(p) {
			continue
		}
		out(p)
	}
	if gf != nil {
		gf.flush()
	}
	return rows.Err()
}

// FullPoints is Points with every column, used by export.
func (s *Store) FullPoints(sources []string, from, to int64, fn func(Point) error) error {
	q, args := sourceFilter(`SELECT source, ts, lat, lon, alt, acc, speed, batt FROM points WHERE ts >= ? AND ts < ?`, []any{from, to}, sources)
	q += ` ORDER BY ts`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p Point
		var alt, acc, speed, batt sql.NullFloat64
		if err := rows.Scan(&p.Source, &p.TS, &p.Lat, &p.Lon, &alt, &acc, &speed, &batt); err != nil {
			return err
		}
		p.Alt, p.Acc, p.Speed, p.Batt = nf(alt), nf(acc), nf(speed), nf(batt)
		if err := fn(p); err != nil {
			return err
		}
	}
	return rows.Err()
}

func nf(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// PointBefore returns the last fix before ts for a source, if any.
func (s *Store) PointBefore(sources []string, ts int64) (*Point, error) {
	q, args := sourceFilter(`SELECT source, ts, lat, lon FROM points WHERE ts < ?`, []any{ts}, sources)
	q += ` ORDER BY ts DESC LIMIT 1`
	var p Point
	err := s.db.QueryRow(q, args...).Scan(&p.Source, &p.TS, &p.Lat, &p.Lon)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

type SourceInfo struct {
	Source string `json:"source"`
	Count  int64  `json:"count"`
	First  int64  `json:"first"`
	Last   int64  `json:"last"`
}

func (s *Store) Sources() ([]SourceInfo, error) {
	rows, err := s.db.Query(`SELECT source, COUNT(*), MIN(ts), MAX(ts) FROM points GROUP BY source ORDER BY MAX(ts) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceInfo{}
	for rows.Next() {
		var si SourceInfo
		if err := rows.Scan(&si.Source, &si.Count, &si.First, &si.Last); err != nil {
			return nil, err
		}
		out = append(out, si)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSource(source string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM points WHERE source = ?`, source)
	if err != nil {
		return 0, err
	}
	s.db.Exec(`DELETE FROM imports WHERE source = ?`, source)
	s.db.Exec(`DELETE FROM user_sources WHERE source = ?`, source)
	return res.RowsAffected()
}

// DayCounts returns number of points per local calendar day in [from, to).
func (s *Store) DayCounts(sources []string, from, to int64, loc *time.Location) (map[string]int, error) {
	out := map[string]int{}
	// Bucket in Go rather than SQL so DST / arbitrary zones are correct.
	err := s.Points(sources, from, to, func(p Point) {
		out[time.Unix(p.TS, 0).In(loc).Format("2006-01-02")]++
	})
	return out, err
}

type ImportInfo struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Created int64  `json:"created"`
	Points  int64  `json:"points"`
	Skipped int64  `json:"skipped"`
	Format  string `json:"format"`
	Places  int64  `json:"places"`
	Batch   string `json:"batch"` // files that were chosen, dropped or found together share one
	First   int64  `json:"first"` // time of the source's earliest and latest points; 0 when none are left
	Last    int64  `json:"last"`
}

func (s *Store) RecordImport(ii ImportInfo) error {
	_, err := s.db.Exec(`INSERT INTO imports (name, source, created, points, skipped, format, places, batch) VALUES (?,?,?,?,?,?,?,?)`,
		ii.Name, ii.Source, ii.Created, ii.Points, ii.Skipped, ii.Format, ii.Places, ii.Batch)
	return err
}

func (s *Store) Imports() ([]ImportInfo, error) {
	rows, err := s.db.Query(`SELECT id, name, source, created, points, skipped, format, places, batch,
		COALESCE((SELECT MIN(ts) FROM points WHERE source = imports.source), 0),
		COALESCE((SELECT MAX(ts) FROM points WHERE source = imports.source), 0)
		FROM imports ORDER BY id DESC LIMIT 50000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportInfo{}
	for rows.Next() {
		var ii ImportInfo
		if err := rows.Scan(&ii.ID, &ii.Name, &ii.Source, &ii.Created, &ii.Points, &ii.Skipped, &ii.Format, &ii.Places, &ii.Batch, &ii.First, &ii.Last); err != nil {
			return nil, err
		}
		out = append(out, ii)
	}
	return out, rows.Err()
}

// Places are names the user gives to spots on the timeline. They are
// matched like HA zones, so naming a stop once names it everywhere.
func (s *Store) Places() ([]Zone, error) {
	rows, err := s.db.Query(`SELECT id, name, lat, lon, radius, origin, grp FROM places ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Zone{}
	for rows.Next() {
		var id int64
		var z Zone
		if err := rows.Scan(&id, &z.Name, &z.Lat, &z.Lon, &z.RadiusM, &z.Origin, &z.Group); err != nil {
			return nil, err
		}
		z.ID = fmt.Sprintf("place:%d", id)
		out = append(out, z)
	}
	return out, rows.Err()
}

func (s *Store) AddPlace(name string, lat, lon, radius float64) (int64, error) {
	return s.AddPlaceFrom(name, lat, lon, radius, "user")
}

// AddPlaceFrom records where a name came from ("user", "google", "swarm"...).
func (s *Store) AddPlaceFrom(name string, lat, lon, radius float64, origin string) (int64, error) {
	return s.AddPlaceIn(name, lat, lon, radius, origin, "")
}

// AddPlaceIn is AddPlaceFrom into a group (Home, Work, …).
func (s *Store) AddPlaceIn(name string, lat, lon, radius float64, origin, group string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO places (name, lat, lon, radius, origin, grp) VALUES (?,?,?,?,?,?)`, name, lat, lon, radius, origin, group)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Groups let several places count as one kind of place ("at work") while each
// keeps its own name and its own visits. Home Assistant's zones can be grouped
// too, from here.
func (s *Store) ZoneGroups() map[string]string {
	out := map[string]string{}
	rows, err := s.db.Query(`SELECT zone_id, grp FROM zone_groups`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, g string
		rows.Scan(&id, &g)
		out[id] = g
	}
	return out
}

func (s *Store) SetZoneGroup(zoneID, group string) error {
	if group == "" {
		_, err := s.db.Exec(`DELETE FROM zone_groups WHERE zone_id = ?`, zoneID)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO zone_groups (zone_id, grp) VALUES (?, ?) ON CONFLICT(zone_id) DO UPDATE SET grp = excluded.grp`, zoneID, group)
	return err
}

// GroupNames is every group in use, spelled the way it was first written.
func (s *Store) GroupNames() []string {
	seen := map[string]string{}
	out := []string{}
	add := func(g string) {
		k := strings.ToLower(g)
		if g != "" && seen[k] == "" {
			seen[k] = g
			out = append(out, g)
		}
	}
	if rows, err := s.db.Query(`SELECT grp FROM places WHERE grp <> '' ORDER BY id`); err == nil {
		for rows.Next() {
			var g string
			rows.Scan(&g)
			add(g)
		}
		rows.Close()
	}
	for _, g := range s.ZoneGroups() {
		add(g)
	}
	return out
}

// CleanGroup trims a typed group name and reuses the spelling of one that already exists.
func (s *Store) CleanGroup(g string) string {
	g = strings.Join(strings.Fields(g), " ")
	if len(g) > 40 {
		g = strings.TrimSpace(g[:40])
	}
	for _, have := range s.GroupNames() {
		if strings.EqualFold(have, g) {
			return have
		}
	}
	return g
}

func (s *Store) RenamePlace(id int64, name string) error {
	_, err := s.db.Exec(`UPDATE places SET name = ? WHERE id = ?`, name, id)
	return err
}

// UpdatePlace changes a place's name, radius and/or group; an empty name or a nil radius or group is left as it is.
func (s *Store) UpdatePlace(id int64, name string, radius *float64, group *string) error {
	if group != nil {
		if _, err := s.db.Exec(`UPDATE places SET grp = ? WHERE id = ?`, *group, id); err != nil {
			return err
		}
	}
	if name != "" {
		if _, err := s.db.Exec(`UPDATE places SET name = ? WHERE id = ?`, name, id); err != nil {
			return err
		}
	}
	if radius != nil {
		if _, err := s.db.Exec(`UPDATE places SET radius = ? WHERE id = ?`, *radius, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeletePlace(id int64) error {
	_, err := s.db.Exec(`DELETE FROM places WHERE id = ?`, id)
	return err
}

// PlaceNear reports whether any named place lies within meters of a point.
func (s *Store) PlaceNear(lat, lon, meters float64) bool {
	d := meters / 111320
	rows, err := s.db.Query(`SELECT lat, lon FROM places WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`,
		lat-d, lat+d, lon-d*3, lon+d*3)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var a, b float64
		rows.Scan(&a, &b)
		if haversine(lat, lon, a, b) <= meters {
			return true
		}
	}
	return false
}

func (s *Store) Setting(key, def string) string {
	var v string
	if s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v) != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
