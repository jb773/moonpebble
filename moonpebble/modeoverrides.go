package main

import (
	"fmt"
	"net/http"
	"time"
)

// Mode corrections, as Dawarich's editable segment modes: picking a mode for
// a stretch of a journey is stored as a time range per person and applied to
// the detected segments it covers, so it survives re-detection like a visit
// review does.

type ModeOverride struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"user_id"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Mode   string `json:"mode"`
}

func (s *Store) ModeOverrides(userID, from, to int64) []ModeOverride {
	rows, err := s.db.Query(`SELECT id, user_id, start, end, mode FROM mode_overrides WHERE user_id = ? AND end > ? AND start < ? ORDER BY start`, userID, from, to)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ModeOverride
	for rows.Next() {
		var o ModeOverride
		rows.Scan(&o.ID, &o.UserID, &o.Start, &o.End, &o.Mode)
		out = append(out, o)
	}
	return out
}

// SetModeOverride replaces the corrections inside [start, end) with one for
// mode; an empty mode only clears them (back to what detection says).
func (s *Store) SetModeOverride(userID, start, end int64, mode string) error {
	if _, err := s.db.Exec(`DELETE FROM mode_overrides WHERE user_id = ? AND start < ? AND end > ?`, userID, end, start); err != nil {
		return err
	}
	if mode == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO mode_overrides (user_id, start, end, mode, created) VALUES (?,?,?,?,?)`, userID, start, end, mode, time.Now().Unix())
	return err
}

// applyModeOverrides rewrites the modes of the segments a correction covers
// (at least half of the segment) and the journey's dominant mode with them.
func applyModeOverrides(day *DaySummary, overrides []ModeOverride) {
	if len(overrides) == 0 {
		return
	}
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind != "move" {
			continue
		}
		changed := false
		for j := range e.Segments {
			sg := &e.Segments[j]
			d := sg.End - sg.Start
			for _, o := range overrides {
				if d > 0 && overlap(o.Start, o.End, sg.Start, sg.End)*2 >= d || d == 0 && o.Start <= sg.Start && sg.End <= o.End {
					if sg.Mode != o.Mode && sg.VehicleFrom != "corrected" {
						// Corrected to another mode: not the vehicle a signal said either. One the person
						// set by hand stays: a passenger's mode can be corrected and keep the car.
						sg.Vehicle, sg.VehicleRole, sg.VehicleFrom, sg.VehicleSignal = 0, "", "", ""
					}
					sg.Mode, sg.Corrected, changed = o.Mode, true, true
				}
			}
		}
		if changed {
			e.Mode = dominantMode(e.Segments)
			if e.Vehicle != nil && !segmentsHaveVehicle(e.Segments, e.Vehicle.ID) {
				e.Vehicle = nil
			}
		}
	}
}

var editableModes = map[string]bool{
	"stationary": true, "walking": true, "running": true, "cycling": true, "driving": true,
	"bus": true, "train": true, "flying": true, "boat": true, "motorcycle": true, "unknown": true,
}

func (s *Server) handleModeOverride(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User  int64  `json:"user"`
		Start int64  `json:"start"`
		End   int64  `json:"end"`
		Mode  string `json:"mode"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if in.Mode == "auto" {
		in.Mode = ""
	}
	if in.Mode != "" && !editableModes[in.Mode] {
		httpErr(w, 400, fmt.Errorf("unknown mode %q", in.Mode))
		return
	}
	if in.End <= in.Start {
		httpErr(w, 400, fmt.Errorf("end must be after start"))
		return
	}
	if _, err := s.st.User(in.User); err != nil {
		httpErr(w, 400, fmt.Errorf("no such user"))
		return
	}
	if err := s.st.SetModeOverride(in.User, in.Start, in.End, in.Mode); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

func segmentsHaveVehicle(segs []Segment, id int64) bool {
	for _, s := range segs {
		if s.Vehicle == id {
			return true
		}
	}
	return false
}
