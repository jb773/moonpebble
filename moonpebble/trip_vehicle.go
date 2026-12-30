package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"
)

type driveEdit struct {
	Start, End, Vehicle int64
	Role                string
	Manual              bool
}

type driveChoice struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func previewKey(v ...any) string {
	data, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *Server) handleTripVehicle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	var in struct {
		Vehicle int64  `json:"vehicle"`
		Role    string `json:"role"`
		Replace bool   `json:"replace"`
		Preview string `json:"preview"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	t, err := s.st.Trip(id)
	u := s.userParam(r)
	if err != nil || u == nil || t.UserID != u.ID {
		httpErr(w, 404, fmt.Errorf("trip not found for this person"))
		return
	}
	gen := historyGen.Load()
	loc := s.locNow()
	window := s.tripWindow(*t, *u, loc, s.homeTest(*u, loc, time.Unix(t.Start, 0).In(loc).AddDate(-2, 0, 0)))
	cat := s.st.vehicleCat()
	choices := []driveChoice{}
	valid := false
	for _, v := range cat.vehicles {
		if v.Archived || v.Mode != "" && v.Mode != "driving" {
			continue
		}
		choices = append(choices, driveChoice{v.ID, v.DisplayText()})
		if v.ID == in.Vehicle {
			valid = true
		}
	}
	sort.Slice(choices, func(i, j int) bool { return choices[i].ID < choices[j].ID })
	var drives []driveEdit
	names := map[string]bool{}
	manual := 0
	s.tripDays(window, *u, loc, func(_ time.Time, d DaySummary) {
		for _, e := range d.Entries {
			if e.Kind != "move" {
				continue
			}
			for _, sg := range e.Segments {
				if sg.Mode != "driving" || sg.End <= sg.Start {
					continue
				}
				corrected := sg.VehicleFrom == "corrected"
				if corrected {
					manual++
				}
				if v, ok := cat.vehicles[sg.Vehicle]; ok {
					names[v.DisplayText()] = true
				} else if sg.Vehicle == otherVehicleID {
					names["Another vehicle"] = true
				} else {
					names["Unassigned"] = true
				}
				drives = append(drives, driveEdit{sg.Start, sg.End, sg.Vehicle, sg.VehicleRole, corrected})
			}
		}
	})
	key := previewKey(window, drives, choices)
	if in.Preview == "" {
		writeJSON(w, map[string]any{"preview": key, "person": u.Name, "start": window.Start, "end": window.End, "choices": choices, "count": len(drives), "manual": manual, "current": sortedKeys(names)})
		return
	}
	if key != in.Preview || gen != historyGen.Load() {
		httpErr(w, 409, fmt.Errorf("trip or drives changed, review again"))
		return
	}
	if !valid || in.Role != "" && in.Role != "driver" && in.Role != "passenger" {
		httpErr(w, 400, fmt.Errorf("choose a compatible vehicle and seat"))
		return
	}
	tx, err := s.st.db.BeginTx(r.Context(), nil)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	defer tx.Rollback()
	changed := 0
	for _, d := range drives {
		if d.Manual && (!in.Replace || d.Vehicle == in.Vehicle && d.Role == in.Role) {
			continue
		}
		if err = replaceVehicle(tx, u.ID, d.Start, d.End, in.Vehicle, in.Role, false, true); err != nil {
			httpErr(w, 500, err)
			return
		}
		changed++
	}
	if gen != historyGen.Load() {
		httpErr(w, 409, fmt.Errorf("history changed, review again"))
		return
	}
	if err = tx.Commit(); err != nil {
		httpErr(w, 500, err)
		return
	}
	if changed > 0 {
		s.changed()
	}
	writeJSON(w, map[string]int{"changed": changed})
}
