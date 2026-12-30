package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Point editing, as in Dawarich: drag a point to fix it, delete one, a box
// of them, or a whole trip's worth. Every change is kept in an edit history
// with the old rows, so it can be undone.

type pointRow struct {
	ID       int64    `json:"id"`
	Source   string   `json:"source"`
	TS       int64    `json:"ts"`
	Lat      float64  `json:"lat"`
	Lon      float64  `json:"lon"`
	Alt      *float64 `json:"alt,omitempty"`
	Acc      *float64 `json:"acc,omitempty"`
	Speed    *float64 `json:"speed,omitempty"`
	Batt     *float64 `json:"batt,omitempty"`
	AfterTS  int64    `json:"after_ts,omitempty"`
	Activity string   `json:"activity,omitempty"`
}

type EditInfo struct {
	ID      int64  `json:"id"`
	Created int64  `json:"created"`
	Kind    string `json:"kind"` // delete | move
	Summary string `json:"summary"`
	Count   int    `json:"count"`
}

func (s *Store) pointRows(where string, args ...any) ([]pointRow, error) {
	rows, err := s.db.Query(`SELECT id, source, ts, lat, lon, alt, acc, speed, batt, COALESCE(activity, '') FROM points WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pointRow
	for rows.Next() {
		var p pointRow
		var alt, acc, speed, batt sql.NullFloat64
		if err := rows.Scan(&p.ID, &p.Source, &p.TS, &p.Lat, &p.Lon, &alt, &acc, &speed, &batt, &p.Activity); err != nil {
			return nil, err
		}
		p.Alt, p.Acc, p.Speed, p.Batt = nf(alt), nf(acc), nf(speed), nf(batt)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) recordEdit(tx *sql.Tx, kind, summary string, rows []pointRow) (int64, error) {
	// Keep the first measurement independently of the bounded undo log.
	for _, p := range rows {
		original := p
		original.AfterTS = 0
		data, err := json.Marshal(original)
		if err != nil {
			return 0, err
		}
		if _, err = tx.Exec(`INSERT OR IGNORE INTO original_points(source,ts,current_ts,data) VALUES(?,?,?,?)`, p.Source, p.TS, p.TS, string(data)); err != nil {
			return 0, err
		}
	}
	b, _ := json.Marshal(rows)
	res, err := tx.Exec(`INSERT INTO point_edits (created, kind, summary, count, data) VALUES (?,?,?,?,?)`, time.Now().Unix(), kind, summary, len(rows), string(b))
	if err != nil {
		return 0, err
	}
	// Keep the last 200 edits.
	tx.Exec(`DELETE FROM point_edits WHERE id NOT IN (SELECT id FROM point_edits ORDER BY id DESC LIMIT 200)`)
	return res.LastInsertId()
}

// idChunk is how many ids go into one "id IN (...)": far below SQLite's limit of 32766 variables.
const idChunk = 500

// pointsByID reads the rows with these ids (those that exist), any number of them.
func (s *Store) pointsByID(ids []int64) ([]pointRow, error) {
	var out []pointRow
	seen := make(map[int64]bool, len(ids))
	for i := 0; i < len(ids); i += idChunk {
		part := ids[i:min(i+idChunk, len(ids))]
		args := make([]any, 0, len(part))
		for _, id := range part {
			if !seen[id] {
				seen[id] = true
				args = append(args, id)
			}
		}
		if len(args) == 0 {
			continue
		}
		rows, err := s.pointRows(`id IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// DeletePoints removes rows (already selected) and records them for undo.
func (s *Store) DeletePoints(rows []pointRow, summary string) (int64, error) {
	if len(rows) == 0 {
		return 0, fmt.Errorf("no points selected")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := s.recordEdit(tx, "delete", summary, rows)
	if err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare(`DELETE FROM points WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for _, p := range rows {
		if _, err := stmt.Exec(p.ID); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (s *Store) MovePoint(id int64, lat, lon float64) (int64, error) {
	return s.editPoint(id, &lat, &lon, nil)
}

func (s *Store) editPoint(id int64, lat, lon *float64, ts *int64) (int64, error) {
	rows, err := s.pointRows(`id = ?`, id)
	if err != nil || len(rows) == 0 {
		return 0, fmt.Errorf("no such point")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	p := rows[0]
	if lat != nil {
		p.Lat, p.Lon = *lat, *lon
	}
	if ts != nil {
		p.TS = *ts
	}
	rows[0].AfterTS = p.TS
	eid, err := s.recordEdit(tx, "move", "Edited a point", rows)
	if err != nil {
		return 0, err
	}
	if err := replacePoint(tx, p, rows[0].TS); err != nil {
		return 0, err
	}
	return eid, tx.Commit()
}

func replacePoint(tx *sql.Tx, p pointRow, previous int64) error {
	res, err := tx.Exec(`UPDATE points SET lat=?,lon=?,ts=? WHERE id=? AND source=? AND ts=?
 AND NOT EXISTS(SELECT 1 FROM original_points WHERE source=? AND ts=? AND current_ts<>?)`, p.Lat, p.Lon, p.TS, p.ID, p.Source, previous, p.Source, p.TS, previous)
	if err != nil {
		return fmt.Errorf("cannot edit point at that time: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("point changed or timestamp already in use")
	}
	_, err = tx.Exec(`UPDATE original_points SET current_ts=? WHERE source=? AND current_ts=?`, p.TS, p.Source, previous)
	return err
}

func (s *Store) Edits(limit int) []EditInfo {
	rows, err := s.db.Query(`SELECT id, created, kind, summary, count FROM point_edits ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return []EditInfo{}
	}
	defer rows.Close()
	out := []EditInfo{}
	for rows.Next() {
		var e EditInfo
		rows.Scan(&e.ID, &e.Created, &e.Kind, &e.Summary, &e.Count)
		out = append(out, e)
	}
	return out
}

// UndoEdit restores the rows an edit changed.
func (s *Store) UndoEdit(id int64) error {
	var kind, data string
	if err := s.db.QueryRow(`SELECT kind, data FROM point_edits WHERE id = ?`, id).Scan(&kind, &data); err != nil {
		return fmt.Errorf("no such edit")
	}
	var rows []pointRow
	if err := json.Unmarshal([]byte(data), &rows); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// SQLite hands the id of a deleted newest point to the next one stored (live recording keeps storing), so
	// a row is found by what it is, its source and second, never by its old id alone.
	for _, p := range rows {
		if kind == "move" {
			if p.AfterTS == 0 {
				p.AfterTS = p.TS
			}
			if err := replacePoint(tx, p, p.AfterTS); err != nil {
				return err
			}
			continue
		}
		var have int64
		switch err := tx.QueryRow(`SELECT id FROM points WHERE source = ? AND ts = ?`, p.Source, p.TS).Scan(&have); {
		case err == nil:
			continue // that fix is there already (re-imported meanwhile): nothing to restore
		case err != sql.ErrNoRows:
			return err
		}
		var taken int
		if tx.QueryRow(`SELECT 1 FROM points WHERE id = ?`, p.ID).Scan(&taken) == nil {
			// Its id now belongs to a newer point: restore it under a new id.
			_, err = tx.Exec(`INSERT INTO points (source, ts, lat, lon, alt, acc, speed, batt, activity) VALUES (?,?,?,?,?,?,?,?,?)`,
				p.Source, p.TS, p.Lat, p.Lon, p.Alt, p.Acc, p.Speed, p.Batt, nullStr(p.Activity))
		} else {
			_, err = tx.Exec(`INSERT INTO points (id, source, ts, lat, lon, alt, acc, speed, batt, activity) VALUES (?,?,?,?,?,?,?,?,?,?)`,
				p.ID, p.Source, p.TS, p.Lat, p.Lon, p.Alt, p.Acc, p.Speed, p.Batt, nullStr(p.Activity))
		}
		if err != nil {
			return err // nothing is committed, and the edit record stays for another try
		}
	}
	if _, err := tx.Exec(`DELETE FROM point_edits WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ---- HTTP ----

func (s *Server) handleDeletePoints(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs  []int64 `json:"ids"`
		User int64   `json:"user"`
		From int64   `json:"from"`
		To   int64   `json:"to"`
	}
	if !decodeJSON(w, r, &in, maxJSONBodyLarge) {
		return
	}
	var rows []pointRow
	var err error
	var summary string
	switch {
	case len(in.IDs) > 0:
		rows, err = s.st.pointsByID(in.IDs)
		summary = fmt.Sprintf("Deleted %d %s", len(rows), plural(len(rows), "point", "points"))
	case in.User != 0 && in.To > in.From:
		u, uerr := s.st.User(in.User)
		if uerr != nil {
			httpErr(w, 400, fmt.Errorf("no such person"))
			return
		}
		q, args := sourceFilter(`ts >= ? AND ts <= ?`, []any{in.From, in.To}, u.AllSources())
		rows, err = s.st.pointRows(q, args...)
		summary = fmt.Sprintf("Deleted %s's points %s–%s", u.Name, time.Unix(in.From, 0).In(s.cfg.Loc).Format("Jan 2 15:04"), time.Unix(in.To, 0).In(s.cfg.Loc).Format("15:04"))
	default:
		httpErr(w, 400, fmt.Errorf("give ids, or user with from/to"))
		return
	}
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	id, err := s.st.DeletePoints(rows, summary)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]any{"edit": id, "deleted": len(rows)})
}

func (s *Server) handleMovePoint(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		TS  *int64   `json:"ts"`
		Lat *float64 `json:"lat"`
		Lon *float64 `json:"lon"`
	}
	decodeErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&in)
	invalidCoords := (in.Lat == nil) != (in.Lon == nil) || in.Lat != nil && !validLatLon(*in.Lat, *in.Lon)
	invalidTime := in.TS != nil && (*in.TS <= 0 || *in.TS > 253402300799)
	if err != nil || decodeErr != nil || invalidCoords || invalidTime || in.TS == nil && in.Lat == nil {
		httpErr(w, 400, fmt.Errorf("supply valid lat and lon or a timestamp in seconds"))
		return
	}
	eid, err := s.st.editPoint(id, in.Lat, in.Lon, in.TS)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]int64{"edit": eid})
}

func (s *Server) handlePoint(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	rows, err := s.st.pointRows(`id = ?`, id)
	if err != nil || len(rows) == 0 {
		httpErr(w, 404, fmt.Errorf("no such point"))
		return
	}
	writeJSON(w, rows[0])
}

func (s *Server) handleEdits(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.st.Edits(30))
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	if err := s.st.UndoEdit(id); err != nil {
		if err.Error() == "no such edit" {
			httpErr(w, 404, err)
		} else {
			httpErr(w, 500, err)
		}
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
