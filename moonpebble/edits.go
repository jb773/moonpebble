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
	b, _ := json.Marshal(rows)
	res, err := tx.Exec(`INSERT INTO point_edits (created, kind, summary, count, data) VALUES (?,?,?,?,?)`, time.Now().Unix(), kind, summary, len(rows), string(b))
	if err != nil {
		return 0, err
	}
	// Keep the last 200 edits.
	tx.Exec(`DELETE FROM point_edits WHERE id NOT IN (SELECT id FROM point_edits ORDER BY id DESC LIMIT 200)`)
	return res.LastInsertId()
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
	stmt, _ := tx.Prepare(`DELETE FROM points WHERE id = ?`)
	for _, p := range rows {
		stmt.Exec(p.ID)
	}
	stmt.Close()
	return id, tx.Commit()
}

func (s *Store) MovePoint(id int64, lat, lon float64) (int64, error) {
	rows, err := s.pointRows(`id = ?`, id)
	if err != nil || len(rows) == 0 {
		return 0, fmt.Errorf("no such point")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	eid, err := s.recordEdit(tx, "move", "Moved a point", rows)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE points SET lat = ?, lon = ? WHERE id = ?`, lat, lon, id); err != nil {
		return 0, err
	}
	return eid, tx.Commit()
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
	for _, p := range rows {
		if kind == "move" {
			tx.Exec(`UPDATE points SET lat = ?, lon = ? WHERE id = ?`, p.Lat, p.Lon, p.ID)
			continue
		}
		tx.Exec(`INSERT OR IGNORE INTO points (id, source, ts, lat, lon, alt, acc, speed, batt, activity) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			p.ID, p.Source, p.TS, p.Lat, p.Lon, p.Alt, p.Acc, p.Speed, p.Batt, nullStr(p.Activity))
	}
	tx.Exec(`DELETE FROM point_edits WHERE id = ?`, id)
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
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		httpErr(w, 400, err)
		return
	}
	var rows []pointRow
	var err error
	var summary string
	switch {
	case len(in.IDs) > 0:
		ph := strings.Repeat(",?", len(in.IDs))[1:]
		args := make([]any, len(in.IDs))
		for i, id := range in.IDs {
			args[i] = id
		}
		rows, err = s.st.pointRows(`id IN (`+ph+`)`, args...)
		summary = fmt.Sprintf("Deleted %d %s", len(in.IDs), plural(len(in.IDs), "point", "points"))
	case in.User != 0 && in.To > in.From:
		u, uerr := s.st.User(in.User)
		if uerr != nil {
			httpErr(w, 400, uerr)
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
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	}
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil || in.Lat < -90 || in.Lat > 90 || in.Lon < -180 || in.Lon > 180 {
		httpErr(w, 400, fmt.Errorf("lat and lon required"))
		return
	}
	eid, err := s.st.MovePoint(id, in.Lat, in.Lon)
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
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	if err := s.st.UndoEdit(id); err != nil {
		httpErr(w, 400, err)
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
