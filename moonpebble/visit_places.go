package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Visit labels are reusable across profiles. Only return the names, without
// attaching another person's visit, location, or counts to a suggestion.
func (s *Server) handleVisitPlaceNames(w http.ResponseWriter, r *http.Request) {
	rows, err := s.st.db.QueryContext(r.Context(), `SELECT DISTINCT label FROM visit_places
        WHERE target='' AND label<>'' ORDER BY label COLLATE NOCASE, label`)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			httpErr(w, 500, err)
			return
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		httpErr(w, 500, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, names)
}

// Resolve links on read so a saved place can move or change its name.
// The original identity is retained for finding other misclassified visits.
func (st *Store) applyVisitPlaces(d *DaySummary, user, from, to int64, zones []Zone) {
	rows, err := st.db.Query(`SELECT start,end,target,label FROM visit_places WHERE user_id=? AND start<? AND end>?`, user, to, from)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		var target, label string
		if rows.Scan(&a, &b, &target, &label) != nil {
			continue
		}
		z := Zone{Name: label}
		if target != "" {
			for _, candidate := range zones {
				if candidate.ID == target {
					z = candidate
					break
				}
			}
			if z.ID == "" {
				continue
			}
		}
		for i := range d.Entries {
			e := &d.Entries[i]
			if e.Kind != "stay" || e.End <= e.Start || overlap(a, b, e.Start, e.End)*2 < min(e.End-e.Start, b-a) {
				continue
			}
			e.Status = "confirmed"
			e.originalZone, e.PlaceCorrected = e.ZoneID, true
			e.ZoneID, e.Place, e.Group, e.Icon, e.Address = z.ID, z.Name, z.Group, z.Icon, nil
		}
	}
}

type visitRef struct {
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Key   string `json:"key"`
}
type visitMatch struct {
	visitRef
	Name     string  `json:"name"`
	Distance float64 `json:"distance"`
}

type visitSearch struct {
	s     *Server
	u     User
	loc   *time.Location
	zones []Zone
}

func (v visitSearch) day(d time.Time) DaySummary {
	return cachedUserDay(v.s.st, v.u, d, v.loc, v.s.cfg.Timeline, v.zones)
}

func (v visitSearch) identity(e Entry) string {
	zone := e.ZoneID
	if e.PlaceCorrected {
		zone = e.originalZone
	}
	if zone != "" {
		return zone
	}
	if a := v.s.stayAddress(e); a != nil && a.Label != "" {
		return "address:" + a.Label
	}
	return ""
}

// Walk through midnight only when the adjoining stay continues at the
// same location. A day with no observations cannot extend a visit.
func (v visitSearch) whole(e Entry) Entry {
	for _, step := range []int{-1, 1} {
		for {
			edge := e.Start
			if step > 0 {
				edge = e.End
			}
			day := localMidnight(edge, v.loc)
			if day.Unix() != edge {
				break
			}
			if step < 0 {
				day = day.AddDate(0, 0, -1)
			}
			d := v.day(day)
			if d.NoData || len(d.Entries) == 0 {
				break
			}
			n := d.Entries[0]
			if step < 0 {
				n = d.Entries[len(d.Entries)-1]
			}
			if n.Kind != "stay" || n.End <= n.Start || n.PlaceCorrected != e.PlaceCorrected || n.ZoneID != e.ZoneID || n.Place != e.Place || n.ZoneID == "" && haversine(e.Lat, e.Lon, n.Lat, n.Lon) > 75 {
				break
			}
			if step < 0 && n.End == edge {
				e.Start = n.Start
			} else if step > 0 && n.Start == edge {
				e.End = n.End
			} else {
				break
			}
		}
	}
	return e
}

func (v visitSearch) find(start int64) (Entry, bool) {
	d := v.day(localMidnight(start, v.loc))
	for _, e := range d.Entries {
		if !d.NoData && e.Kind == "stay" && e.Start == start && e.End > start {
			return v.whole(e), true
		}
	}
	return Entry{}, false
}

func (v visitSearch) ref(e Entry) visitRef {
	// An ongoing stay grows every second while its editor is open.
	end := e.End
	if end >= time.Now().Unix()-1 {
		end = 0
	}
	return visitRef{e.Start, end, previewKey(v.u.ID, e.Start, end, e.Lat, e.Lon, e.ZoneID, e.Place, e.PlaceCorrected)}
}

func (v visitSearch) eligible(base, e Entry, identity string, radius float64) bool {
	return identity != "" && !e.PlaceCorrected && e.Start != base.Start && haversine(base.Lat, base.Lon, e.Lat, e.Lon) <= radius && v.identity(e) == identity
}

func (s *Server) handleVisitPlace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Start   int64      `json:"start"`
		Radius  float64    `json:"radius"`
		Before  int64      `json:"before"`
		Target  string     `json:"target"`
		Label   string     `json:"label"`
		Undo    bool       `json:"undo"`
		Preview string     `json:"preview"`
		Include []visitRef `json:"include"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	u := s.userParam(r)
	in.Label = strings.TrimSpace(in.Label)
	if u == nil || in.Start <= 0 || in.Radius != 0 && (in.Radius < 10 || in.Radius > 5000) || len([]rune(in.Label)) > 200 {
		httpErr(w, 400, fmt.Errorf("choose a person, visit and valid radius"))
		return
	}
	gen := historyGen.Load()
	v := visitSearch{s, *u, s.loc(r), s.allZones()}
	base, ok := v.find(in.Start)
	if !ok {
		httpErr(w, 409, fmt.Errorf("visit changed, reopen it"))
		return
	}
	identity := ""
	if in.Radius != 0 {
		identity = v.identity(base)
	}
	key := previewKey(v.ref(base), identity, in.Radius, zonesFingerprint(v.zones))
	if in.Preview == "" {
		matches := []visitMatch{}
		var next int64
		if identity != "" {
			first, last := s.st.Bounds(u.AllSources())
			end := localMidnight(last, v.loc).AddDate(0, 0, 1)
			if in.Before > 0 && in.Before < end.Unix() {
				end = localMidnight(in.Before, v.loc)
			}
			from := end.AddDate(0, 0, -60)
			if from.Unix() > first {
				next = from.Unix()
			}
			for _, day := range s.dataDays(*u, from, end, v.loc) {
				if r.Context().Err() != nil {
					return
				}
				for _, e := range v.day(day).Entries {
					if e.Kind != "stay" || e.End <= e.Start || !v.eligible(base, e, identity, in.Radius) {
						continue
					}
					whole := v.whole(e)
					if whole.Start != e.Start || whole.Start == base.Start {
						continue
					}
					name := firstNonEmpty(e.Place, strings.TrimPrefix(identity, "address:"))
					matches = append(matches, visitMatch{v.ref(whole), name, haversine(base.Lat, base.Lon, e.Lat, e.Lon)})
				}
			}
		}
		writeJSON(w, map[string]any{"preview": key, "matches": matches, "before": next, "known": identity != ""})
		return
	}
	if in.Preview != key || in.Undo && len(in.Include) > 0 {
		httpErr(w, 409, fmt.Errorf("visit or places changed, review again"))
		return
	}
	if !in.Undo {
		if in.Target != "" {
			found := false
			for _, z := range v.zones {
				if z.ID == in.Target {
					found = true
					break
				}
			}
			if !found {
				httpErr(w, 409, fmt.Errorf("place no longer available"))
				return
			}
			in.Label = ""
		} else if in.Label == "" {
			httpErr(w, 400, fmt.Errorf("choose or type a place"))
			return
		}
	}
	visits := []Entry{base}
	seen := map[int64]bool{base.Start: true}
	for _, ref := range in.Include {
		e, found := v.find(ref.Start)
		if !found || seen[e.Start] || ref != v.ref(e) || in.Radius == 0 || !v.eligible(base, e, identity, in.Radius) {
			httpErr(w, 409, fmt.Errorf("nearby visits changed, review again"))
			return
		}
		seen[e.Start] = true
		visits = append(visits, e)
	}
	tx, err := s.st.db.BeginTx(r.Context(), nil)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	defer tx.Rollback()
	for _, e := range visits {
		if _, err = tx.Exec(`DELETE FROM visit_places WHERE user_id=? AND start<? AND end>?`, u.ID, e.End, e.Start); err != nil {
			httpErr(w, 500, err)
			return
		}
		if !in.Undo {
			if _, err = tx.Exec(`INSERT INTO visit_places(user_id,start,end,target,label) VALUES(?,?,?,?,?)`, u.ID, e.Start, e.End, in.Target, in.Label); err != nil {
				httpErr(w, 500, err)
				return
			}
		}
	}
	if gen != historyGen.Load() {
		httpErr(w, 409, fmt.Errorf("history changed, review again"))
		return
	}
	if err = tx.Commit(); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]int{"changed": len(visits)})
}
