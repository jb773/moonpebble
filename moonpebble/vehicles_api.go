package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The vehicles API: setting vehicles up (admins), the entities and values that can mean one, and a dry run of
// a vehicle's rules over the last days. See vehicles.go for what the rules do.

const vehicleHistoryDays = 10 // as much as Home Assistant's recorder keeps by default

// syncVehicles reloads the vehicles and tells Home Assistant's listener which entities to watch.
func (s *Server) syncVehicles() {
	s.st.ensureVehicleSlugs()
	c := s.st.reloadVehicles()
	s.ha.SetWatched(c.watched)
}

// onVehicleSignal stores a state of an entity a rule reads. A live one is also logged for the Sensors page and
// refreshes Home Assistant's entities at once: the car connecting is often the first sign of a departure.
func (s *Server) onVehicleSignal(st haState, live bool) {
	ts := st.LastUpdated.Unix()
	if st.LastUpdated.IsZero() {
		ts = time.Now().Unix()
	}
	added, err := s.st.AddVehicleSignal(st.EntityID, ts, st.State, st.Attributes)
	if err != nil {
		log.Printf("vehicles: store %s: %v", st.EntityID, err)
		return
	}
	if !added || !live {
		return
	}
	cat := s.st.vehicleCat()
	logged := map[int64]bool{}
	for uid, rules := range cat.byUser {
		for _, r := range rules {
			if r.Entity != st.EntityID || logged[uid] {
				continue
			}
			logged[uid] = true
			person := ""
			if u, err := s.st.User(uid); err == nil {
				person = firstNonEmpty(u.Person, u.Name)
			}
			ok, val := r.match(st.State, st.Attributes)
			attrs := map[string]any{"vehicle": cat.vehicles[r.VehicleID].Name, "matches": ok}
			if val != "" {
				attrs["value"] = val
			}
			if r.Attribute != "" {
				attrs["attribute"] = r.Attribute
			}
			s.st.AddSensorEvent(SensorEvent{TS: ts, Person: person, Entity: st.EntityID, Kind: sensorVehicle, Text: st.State, Attrs: attrs})
		}
	}
	if s.rep != nil {
		s.rep.Kick()
	}
}

// pullVehicleHistory reads the recorded states of these entities from Home Assistant, so a vehicle set up
// today also tags the days the recorder still has.
func (s *Server) pullVehicleHistory(entities []string, days int) {
	if s.ha == nil || len(entities) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	end := time.Now()
	start := end.AddDate(0, 0, -days)
	n := 0
	for _, e := range entities {
		hist, err := s.ha.History(ctx, e, start, end)
		if err != nil {
			log.Printf("vehicles: history of %s: %v", e, err)
			continue
		}
		for _, st := range hist {
			if ok, _ := s.st.AddVehicleSignal(e, st.LastUpdated.Unix(), st.State, st.Attributes); ok {
				n++
			}
		}
	}
	log.Printf("vehicles: %d past states read for %s", n, strings.Join(entities, ", "))
	s.changed()
}

// ---------------------------------------------------------------- list, save, delete

type vehicleOut struct {
	Vehicle
	DisplayText string   `json:"display_text"`
	Now         []string `json:"now"` // who is in it right now, by the signals
}

type vehiclePerson struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Person string `json:"person"`
	Phone  string `json:"phone"`
}

type vehicleZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) handleVehicles(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.Vehicles()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	users, _ := s.st.Users()
	now := time.Now().Unix()
	inside := map[int64][]string{}
	people := []vehiclePerson{}
	for _, u := range users {
		people = append(people, vehiclePerson{ID: u.ID, Name: u.Name, Person: u.Person, Phone: s.ha.PhoneOf(u.Person)})
		if p := s.st.LivePresence(u.ID, now); p != nil {
			inside[p.VehicleID] = append(inside[p.VehicleID], u.Name)
		}
	}
	out := make([]vehicleOut, 0, len(list))
	for _, v := range list {
		out = append(out, vehicleOut{Vehicle: v, DisplayText: v.DisplayText(), Now: append([]string{}, inside[v.ID]...)})
	}
	zones := []vehicleZone{}
	for _, z := range s.allZones() {
		zones = append(zones, vehicleZone{ID: z.ID, Name: z.Name})
	}
	writeJSON(w, map[string]any{
		"vehicles": out, "people": people, "zones": zones, "modes": allModes,
		"ha": s.ha != nil, "admin": s.viewer(r).IsAdmin, "history_days": vehicleHistoryDays,
	})
}

// readVehicle decodes, tidies and checks a vehicle sent by the page.
func (s *Server) readVehicle(w http.ResponseWriter, r *http.Request) (Vehicle, error) {
	var v Vehicle
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return v, fmt.Errorf("bad request: %v", err)
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return v, fmt.Errorf("bad request: %v", err)
	}
	// The Home Assistant device and its events are on unless the page says otherwise.
	var opts struct {
		Device  *bool `json:"ha_device"`
		Events  *bool `json:"ha_events"`
		Confirm *int  `json:"confirm_s"`
	}
	json.Unmarshal(body, &opts)
	v.HADevice, v.HAEvents = opts.Device == nil || *opts.Device, opts.Events == nil || *opts.Events
	if opts.Confirm == nil {
		v.ConfirmS = vehicleConfirmDefault
	}
	v.normalize()
	return v, v.validate(func(id int64) bool { _, err := s.st.User(id); return err == nil })
}

func (s *Server) handleSaveVehicle(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	v, err := s.readVehicle(w, r)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	v.ID = 0
	if idS := r.PathValue("id"); idS != "" {
		if v.ID, err = strconv.ParseInt(idS, 10, 64); err != nil {
			httpErr(w, 400, fmt.Errorf("bad vehicle id"))
			return
		}
	}
	before := map[string]bool{}
	for _, e := range s.st.vehicleCat().watched {
		before[e] = true
	}
	id, err := s.st.SaveVehicle(v)
	if err != nil {
		if v.ID != 0 && errors.Is(err, sql.ErrNoRows) {
			httpErr(w, 404, fmt.Errorf("no such vehicle"))
			return
		}
		httpErr(w, 500, err)
		return
	}
	s.syncVehicles()
	var fresh []string
	for _, e := range s.st.vehicleCat().watched {
		if !before[e] {
			fresh = append(fresh, e)
		}
	}
	s.changed()
	if s.ha == nil {
		fresh = nil // nothing to read them from
	}
	if len(fresh) > 0 {
		go s.pullVehicleHistory(fresh, vehicleHistoryDays)
	}
	saved, err := s.st.Vehicle(id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	writeJSON(w, map[string]any{"vehicle": vehicleOut{Vehicle: *saved, DisplayText: saved.DisplayText(), Now: []string{}}, "reading_history": append([]string{}, fresh...)})
}

func (s *Server) handleDeleteVehicle(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpErr(w, 400, fmt.Errorf("bad vehicle id"))
		return
	}
	found, err := s.st.DeleteVehicle(id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	if !found {
		httpErr(w, 404, fmt.Errorf("no such vehicle"))
		return
	}
	s.syncVehicles()
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- entities and values

type signalAttr struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type signalEntity struct {
	Entity string       `json:"entity"`
	Name   string       `json:"name"`
	State  string       `json:"state"`
	Kind   string       `json:"kind"`  // what it probably is, for the page
	Phone  bool         `json:"phone"` // on the person's own phone
	Likely bool         `json:"likely"`
	Attrs  []signalAttr `json:"attrs"`
}

// signalKind guesses what an entity is from its id, "" when it does not look like a vehicle signal at all.
func signalKind(id string) string {
	switch {
	case strings.HasSuffix(id, "_bluetooth_connection"):
		return "Bluetooth"
	case strings.HasSuffix(id, "_wifi_connection") || strings.HasSuffix(id, "_ssid"):
		return "Wi-Fi network"
	case strings.HasSuffix(id, "_wifi_bssid") || strings.HasSuffix(id, "_bssid"):
		return "Wi-Fi access point"
	case strings.Contains(id, "android_auto"):
		return "Android Auto"
	case strings.Contains(id, "carplay"):
		return "CarPlay"
	case strings.HasSuffix(id, "_car_name"):
		return "Car name"
	case strings.HasPrefix(id, "input_boolean.") || strings.HasPrefix(id, "input_select.") || strings.HasPrefix(id, "input_text."):
		return "Helper"
	case strings.HasSuffix(id, "_connection_type"):
		return "Connection type"
	}
	return ""
}

func (s *Server) handleVehicleEntities(w http.ResponseWriter, r *http.Request) {
	if s.ha == nil {
		httpErr(w, 409, fmt.Errorf("Home Assistant is not connected"))
		return
	}
	q := r.URL.Query()
	all := q.Get("all") == "1"
	phone := ""
	if uid, err := strconv.ParseInt(q.Get("user"), 10, 64); err == nil {
		if u, err := s.st.User(uid); err == nil {
			phone = strings.TrimPrefix(s.ha.PhoneOf(u.Person), "device_tracker.")
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	states, err := s.ha.States(ctx)
	if err != nil {
		httpErr(w, 502, err)
		return
	}
	out := []signalEntity{}
	for _, st := range states {
		id := st.EntityID
		kind := signalKind(id)
		onPhone := phone != "" && (strings.HasPrefix(id, "sensor."+phone+"_") || strings.HasPrefix(id, "binary_sensor."+phone+"_"))
		if !all && kind == "" {
			continue
		}
		name, _ := st.Attributes["friendly_name"].(string)
		e := signalEntity{Entity: id, Name: name, State: truncate(st.State, 120), Kind: kind, Phone: onPhone, Likely: kind != "", Attrs: []signalAttr{}}
		keys := make([]string, 0, len(st.Attributes))
		for k := range st.Attributes {
			if !skipSignalAttrs[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, isMap := st.Attributes[k].(map[string]any); isMap {
				continue
			}
			vals := signalValues(st.Attributes[k])
			if len(vals) > 30 {
				vals = vals[:30]
			}
			for i := range vals {
				vals[i] = truncate(vals[i], 120)
			}
			e.Attrs = append(e.Attrs, signalAttr{Name: k, Values: vals})
		}
		out = append(out, e)
	}
	rank := func(e signalEntity) int {
		switch {
		case e.Phone && e.Likely:
			return 0
		case e.Likely:
			return 1
		case e.Phone:
			return 2
		}
		return 3
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := rank(out[i]), rank(out[j]); a != b {
			return a < b
		}
		return out[i].Entity < out[j].Entity
	})
	if len(out) > 3000 {
		out = out[:3000]
	}
	writeJSON(w, map[string]any{"entities": out, "phone": phone})
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// entitySignals is an entity's states over [from, to): Home Assistant's recorder merged with what is stored.
func (s *Server) entitySignals(ctx context.Context, entity string, from, to int64) []vSignal {
	byTS := map[int64]vSignal{}
	for _, g := range s.st.vehicleSignals(entity, from, to) {
		byTS[g.TS] = g
	}
	if s.ha != nil {
		if hist, err := s.ha.History(ctx, entity, time.Unix(from, 0), time.Unix(to, 0)); err == nil {
			for _, st := range hist {
				ts := st.LastUpdated.Unix()
				attrs := map[string]any{}
				for k, v := range st.Attributes {
					if !skipSignalAttrs[k] {
						attrs[k] = v
					}
				}
				byTS[ts] = vSignal{TS: ts, State: st.State, Attrs: attrs}
			}
		}
	}
	out := make([]vSignal, 0, len(byTS))
	for _, g := range byTS {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// userMoves is when the person was on the move over [from, to), from their timeline.
func (s *Server) userMoves(u User, from, to int64) [][2]int64 {
	loc := s.locNow()
	zones := s.allZones()
	var out [][2]int64
	now := time.Now()
	for d := time.Unix(from, 0).In(loc); d.Unix() < to; d = d.AddDate(0, 0, 1) {
		day0 := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
		var day DaySummary
		if day0.AddDate(0, 0, 1).After(now) {
			day = userDay(s.st, u, day0, loc, s.cfg.Timeline, zones, nil, now)
		} else {
			day = cachedUserDay(s.st, u, day0, loc, s.cfg.Timeline, zones)
		}
		for _, e := range day.Entries {
			if e.Kind == "move" {
				out = append(out, [2]int64{e.Start, e.End})
			}
		}
	}
	return out
}

type signalValue struct {
	Value   string `json:"value"`
	HeldS   int64  `json:"held_s"`
	MovingS int64  `json:"moving_s"`
	Last    int64  `json:"last"`
}

// handleVehicleValues lists what an entity (or one of its attributes) has said over the last days, how long
// each value held, and how much of that the person was on the move: the value that means "in the car" is the
// one that held while moving.
func (s *Server) handleVehicleValues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	entity, attr := q.Get("entity"), q.Get("attribute")
	if entity == "" {
		httpErr(w, 400, fmt.Errorf("entity is required"))
		return
	}
	days, _ := strconv.Atoi(q.Get("days"))
	if days <= 0 || days > 30 {
		days = vehicleHistoryDays
	}
	to := time.Now().Unix()
	from := to - int64(days)*86400
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sigs := s.entitySignals(ctx, entity, from, to)
	var moves [][2]int64
	if uid, err := strconv.ParseInt(q.Get("user"), 10, 64); err == nil {
		if u, err := s.st.User(uid); err == nil {
			moves = s.userMoves(*u, from, to)
		}
	}
	vals := map[string]*signalValue{}
	var now []string
	for i, g := range sigs {
		start, end := max(g.TS, from), to
		if i+1 < len(sigs) {
			end = sigs[i+1].TS
		}
		if end <= start || g.State == "unavailable" || g.State == "unknown" {
			continue
		}
		list := []string{g.State}
		if attr != "" {
			list = signalValues(g.Attrs[attr])
		}
		var moving int64
		for _, m := range moves {
			moving += overlap(m[0], m[1], start, end)
		}
		for _, v := range list {
			if strings.TrimSpace(v) == "" {
				continue
			}
			sv := vals[v]
			if sv == nil {
				sv = &signalValue{Value: v}
				vals[v] = sv
			}
			sv.HeldS += end - start
			sv.MovingS += moving
			sv.Last = max(sv.Last, end)
		}
		if i == len(sigs)-1 {
			now = list
		}
	}
	out := make([]signalValue, 0, len(vals))
	for _, v := range vals {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MovingS != out[j].MovingS {
			return out[i].MovingS > out[j].MovingS
		}
		return out[i].HeldS > out[j].HeldS
	})
	if len(out) > 50 {
		out = out[:50]
	}
	writeJSON(w, map[string]any{"values": out, "now": now, "days": days, "changes": len(sigs)})
}

// ---------------------------------------------------------------- dry run

type testJourney struct {
	User       string  `json:"user"`
	Start      int64   `json:"start"`
	End        int64   `json:"end"`
	DistanceM  float64 `json:"distance_m"`
	ModeBefore string  `json:"mode_before"`
	ModeAfter  string  `json:"mode_after"`
	VehicleS   int64   `json:"vehicle_s"` // how much of it was in this vehicle
	Note       string  `json:"note,omitempty"`
}

type testInterval struct {
	User    string `json:"user"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
	Open    bool   `json:"open"`
	Value   string `json:"value"`
	Entity  string `json:"entity"`
	Journey bool   `json:"journey"` // overlapped a journey
}

// handleVehicleTest runs a vehicle's rules, as the page has them (saved or not), over the last days: when they
// say each person was in it, and what that would do to their journeys. The journeys are today's results with
// the vehicle laid over them, so the mode detection's own lean toward a vehicle is not part of it.
func (s *Server) handleVehicleTest(w http.ResponseWriter, r *http.Request) {
	v, err := s.readVehicle(w, r)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 30 {
		days = vehicleHistoryDays
	}
	vid := v.ID
	if vid == 0 {
		vid = -1 // not saved yet
	}
	v.ID = vid
	var rules []VehicleRule
	for _, rl := range v.Rules {
		if rl.Enabled {
			rl.VehicleID = vid
			rules = append(rules, rl)
		}
	}
	to := time.Now().Unix()
	from := to - int64(days)*86400
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	sigCache := map[string][]vSignal{}
	pres := presenceFor(rules, from, to+1, func(e string) []vSignal {
		if g, ok := sigCache[e]; ok {
			return g
		}
		g := s.entitySignals(ctx, e, from-86400, to+1)
		sigCache[e] = g
		return g
	})
	cat := s.st.vehicleCat()
	tmp := &vehicleCatalog{vehicles: map[int64]Vehicle{}, byUser: cat.byUser}
	for id, x := range cat.vehicles {
		tmp.vehicles[id] = x
	}
	tmp.vehicles[vid] = v

	loc, zones, now := s.locNow(), s.allZones(), time.Now()
	journeys := []testJourney{}
	intervals := []testInterval{}
	byUser := map[int64][]Presence{}
	for _, p := range pres {
		byUser[p.UserID] = append(byUser[p.UserID], p)
	}
	for uid, ps := range byUser {
		u, err := s.st.User(uid)
		if err != nil {
			continue
		}
		dv := &dayVehicles{cat: tmp, pres: ps}
		var moves [][2]int64
		for d := time.Unix(from, 0).In(loc); d.Unix() <= to; d = d.AddDate(0, 0, 1) {
			day0 := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
			var day DaySummary
			if day0.AddDate(0, 0, 1).After(now) {
				day = userDay(s.st, *u, day0, loc, s.cfg.Timeline, zones, nil, now)
			} else {
				day = cachedUserDay(s.st, *u, day0, loc, s.cfg.Timeline, zones)
			}
			for _, e := range day.Entries {
				if e.Kind != "move" || e.End < from {
					continue
				}
				moves = append(moves, [2]int64{e.Start, e.End})
				c := e
				c.Segments = make([]Segment, len(e.Segments))
				copy(c.Segments, e.Segments)
				for i := range c.Segments {
					if c.Segments[i].Vehicle == vid {
						c.Segments[i].Vehicle, c.Segments[i].VehicleRole = 0, ""
					}
				}
				cs := []Entry{c}
				dv.apply(cs)
				var inV int64
				note := ""
				for _, sg := range cs[0].Segments {
					if sg.Vehicle == vid {
						inV += sg.End - sg.Start
					}
					if sg.VehicleNote != "" {
						note = sg.VehicleNote
					}
				}
				if inV == 0 && note == "" {
					continue
				}
				journeys = append(journeys, testJourney{User: u.Name, Start: e.Start, End: e.End, DistanceM: e.DistanceM,
					ModeBefore: e.Mode, ModeAfter: cs[0].Mode, VehicleS: inV, Note: note})
			}
		}
		for _, p := range ps {
			in := false
			for _, m := range moves {
				if overlap(m[0], m[1], p.Start, p.End) > 0 {
					in = true
					break
				}
			}
			intervals = append(intervals, testInterval{User: u.Name, Start: p.Start, End: p.End, Open: p.Open, Value: p.Value, Entity: p.Entity, Journey: in})
		}
	}
	sort.Slice(journeys, func(i, j int) bool { return journeys[i].Start > journeys[j].Start })
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].Start > intervals[j].Start })
	if len(intervals) > 300 {
		intervals = intervals[:300]
	}
	changed := 0
	for _, j := range journeys {
		if j.ModeBefore != j.ModeAfter {
			changed++
		}
	}
	writeJSON(w, map[string]any{"from": from, "to": to, "days": days, "journeys": journeys, "intervals": intervals, "changed": changed})
}
