package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Vehicle corrections (docs/design/vehicle-presence-phase-2.md, 2a). The person says which vehicle a stretch of a
// journey was in, or that it was not in one, as a time range per person, the way a mode correction is stored. They
// are applied after the signals and before the mode corrections, so a correction beats a signal, survives
// recalculating everything, and is undone by picking "Detected" again.

// otherVehicleID is "another vehicle" in a correction and on a leg: a vehicle that is not one of the person's
// (a rental, a friend's car).
const otherVehicleID = -1

type VehicleOverride struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
	VehicleID int64  `json:"vehicle"` // > 0 a vehicle, 0 not in a vehicle, -1 another vehicle
	Precise   bool   `json:"precise,omitempty"`
	Role      string `json:"role"` // "" not sure | driver | passenger
}

func (s *Store) VehicleOverrides(userID, from, to int64) []VehicleOverride {
	rows, err := s.db.Query(`SELECT id, user_id, start, end, vehicle_id, role, precise FROM vehicle_overrides WHERE user_id = ? AND end > ? AND start < ? ORDER BY start, id`, userID, from, to)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []VehicleOverride
	for rows.Next() {
		var o VehicleOverride
		rows.Scan(&o.ID, &o.UserID, &o.Start, &o.End, &o.VehicleID, &o.Role, &o.Precise)
		out = append(out, o)
	}
	return out
}

// SetVehicleOverride replaces the corrections inside [start, end) with one saying vehicleID (and the seat); clear
// only removes them (back to what the signals say).
func (s *Store) SetVehicleOverride(userID, start, end, vehicleID int64, role string, clear bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = replaceVehicle(tx, userID, start, end, vehicleID, role, clear, false); err != nil {
		return err
	}
	return tx.Commit()
}

// Keep both tails when a smaller edit cuts through an existing correction.
func replaceVehicle(tx *sql.Tx, userID, start, end, vehicleID int64, role string, clear, precise bool) error {
	if _, err := tx.Exec(`INSERT INTO vehicle_overrides(user_id,start,end,vehicle_id,role,created,precise)
 SELECT user_id,?,end,vehicle_id,role,created,1 FROM vehicle_overrides WHERE user_id=? AND start<? AND end>?`, end, userID, end, end); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vehicle_overrides SET end=?,precise=1 WHERE user_id=? AND start<? AND end>?`, start, userID, start, start); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM vehicle_overrides WHERE user_id=? AND start>=? AND start<?`, userID, start, end); err != nil {
		return err
	}
	if clear {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO vehicle_overrides(user_id,start,end,vehicle_id,role,created,precise) VALUES(?,?,?,?,?,?,?)`, userID, start, end, vehicleID, role, time.Now().Unix(), precise)
	return err
}

// A trip can cover only part of a leg. Split at exact edit boundaries
// before applying the usual majority rule to each piece.
func splitVehicleLegs(segs []Segment, overrides []VehicleOverride) []Segment {
	for _, o := range overrides {
		if !o.Precise {
			continue
		}
		for _, cut := range []int64{o.Start, o.End} {
			for i, sg := range segs {
				if cut <= sg.Start || cut >= sg.End {
					continue
				}
				left, right := sg, sg
				left.End, right.Start = cut, cut
				left.DistanceM *= float64(cut-sg.Start) / float64(sg.End-sg.Start)
				right.DistanceM -= left.DistanceM
				segs = append(segs, Segment{})
				copy(segs[i+2:], segs[i+1:])
				segs[i], segs[i+1] = left, right
				break
			}
		}
	}
	return segs
}

// applyVehicleOverrides gives each leg a correction covers (at least half of it) the vehicle and seat the person
// said. A vehicle that decides the mode sets it, as a detected one would; "not in a vehicle" takes the vehicle off
// and leaves the mode alone.
func applyVehicleOverrides(day *DaySummary, cat *vehicleCatalog, overrides []VehicleOverride) {
	if len(overrides) == 0 {
		return
	}
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind != "move" {
			continue
		}
		e.Segments = splitVehicleLegs(e.Segments, overrides)
		changed := false
		for j := range e.Segments {
			sg := &e.Segments[j]
			if sg.Mode == "stationary" {
				continue
			}
			d := sg.End - sg.Start
			var hit *VehicleOverride
			for k := range overrides {
				o := &overrides[k]
				if d > 0 && overlap(o.Start, o.End, sg.Start, sg.End)*2 >= d || d == 0 && o.Start <= sg.Start && sg.End <= o.End {
					hit = o // the newest of them wins
				}
			}
			if hit == nil {
				continue
			}
			changed = true
			sg.VehicleFrom, sg.VehicleSignal, sg.VehicleNote, sg.VehicleSeatWhy = "corrected", "", "", ""
			if hit.VehicleID == 0 {
				sg.Vehicle, sg.VehicleRole = 0, ""
				continue
			}
			sg.Vehicle, sg.VehicleRole = hit.VehicleID, hit.Role
			if v, ok := cat.vehicles[hit.VehicleID]; ok && v.Influence == "set" && v.Mode != "" && !modeDisabled(v.Mode) && sg.Mode != v.Mode {
				sg.Mode = v.Mode
			}
		}
		if changed {
			e.Segments = joinSameMode(e.Segments)
			e.Mode = dominantMode(e.Segments)
			e.Vehicle = cat.entryVehicle(e.Segments)
		}
	}
}

// vehicleChoice is what the page may send: a vehicle's id, 0 (not in a vehicle), -1 (another vehicle) or "auto".
func readVehicleChoice(raw json.RawMessage) (id int64, auto bool, err error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "auto" || s == "" {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("vehicle must be a vehicle's id, 0, -1 or \"auto\"")
	}
	if err := json.Unmarshal(raw, &id); err != nil {
		return 0, false, fmt.Errorf("vehicle must be a vehicle's id, 0, -1 or \"auto\"")
	}
	return id, false, nil
}

func (s *Server) handleVehicleOverride(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User    int64           `json:"user"`
		Start   int64           `json:"start"`
		End     int64           `json:"end"`
		Vehicle json.RawMessage `json:"vehicle"`
		Role    string          `json:"role"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if len(in.Vehicle) == 0 {
		in.Vehicle = json.RawMessage(`"auto"`)
	}
	id, auto, err := readVehicleChoice(in.Vehicle)
	if err != nil {
		httpErr(w, 400, err)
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
	switch in.Role {
	case "", "driver", "passenger":
	case "unknown":
		in.Role = ""
	default:
		httpErr(w, 400, fmt.Errorf("seat must be driver, passenger or empty"))
		return
	}
	if id > 0 {
		if v, ok := s.st.vehicleCat().vehicles[id]; !ok || v.Archived {
			httpErr(w, 400, fmt.Errorf("no such vehicle"))
			return
		}
	} else if id < otherVehicleID {
		httpErr(w, 400, fmt.Errorf("vehicle must be a vehicle's id, 0, -1 or \"auto\""))
		return
	}
	if id == 0 {
		in.Role = "" // not in a vehicle: no seat (another vehicle keeps one: a rental still has a driver)
	}
	if err := s.st.SetVehicleOverride(in.User, in.Start, in.End, id, in.Role, auto); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}
