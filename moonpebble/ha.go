package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// HA talks to Home Assistant: it records positions of tracked entities as
// they change, reads zones to name places, and publishes a few sensors back.
// Inside the add-on it uses the Supervisor proxy and SUPERVISOR_TOKEN; on a
// plain Docker host it uses HA_URL + a long-lived access token.
type HA struct {
	base     string // http(s)://host:8123  or http://supervisor/core
	token    string
	cfg      *Config
	st       *Store
	client   *http.Client
	mu       sync.RWMutex
	zones    []Zone
	tracked  []string // resolved entity ids (for UI / backfill)
	loc      *time.Location
	status   string
	OnPoint  func(source string)        // new live fix stored
	OnZones  func()                     // zones changed
	OnConfig func()                     // something from HA's own configuration changed (its unit system)
	OnSignal func(s haState, live bool) // a state of an entity a vehicle rule reads (vehicles.go); live = just now
	watched  map[string]bool            // those entities, under mu
	wsMu     sync.Mutex
	wsConn   *websocket.Conn
	wsNext   int
	wsWait   map[int]chan json.RawMessage
	persons  []Person
	admins   map[string]bool // HA user id -> is admin; nil = unknown
	ignored  map[string]bool // zone ids the user wants treated as if they did not exist

	// Latest speed and activity the phone reported on its own entities (a person entity carries neither).
	hintMu    sync.Mutex
	devSpeed  map[string]devHint // device_tracker id -> speed
	devAct    map[string]devHint // device base name -> activity sensor state
	personSrc map[string]string  // person entity -> the device tracker it follows (its "source")

	// What the status popover shows.
	unitSys     string // "mi" or "km" as Home Assistant has it, "" until known
	since       int64  // when the current connection came up
	reconnects  int
	received    int64 // live fixes stored since start
	lastPoint   int64
	lastPointBy string
}

const ignoredZonesKey = "ignored_zones"

// IgnoredZones is the set of HA zone ids Moonpebble pretends are not there.
// Positions are still recorded; the zone just never names a place or shapes a
// visit.
func (h *HA) IgnoredZones() []string {
	if h == nil {
		return []string{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []string{}
	for id := range h.ignored {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (h *HA) SetIgnoredZones(ids []string) error {
	m := map[string]bool{}
	for _, id := range ids {
		if strings.HasPrefix(id, "zone.") {
			m[id] = true
		}
	}
	b, _ := json.Marshal(ids)
	if err := h.st.SetSetting(ignoredZonesKey, string(b)); err != nil {
		return err
	}
	h.mu.Lock()
	h.ignored = m
	h.mu.Unlock()
	return nil
}

// UnitSystem is the length unit Home Assistant uses ("mi", "km", or "" if unknown).
func (h *HA) UnitSystem() string {
	if h == nil {
		return ""
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.unitSys
}

// AllZones is every zone HA has, ignored or not (for the settings screen).
func (h *HA) AllZones() []Zone {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.zones
}

func (h *HA) Persons() []Person {
	if h == nil {
		return []Person{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return append([]Person{}, h.persons...)
}

// IsAdmin reports whether an HA user is an administrator. When HA would not
// tell us (token without admin rights), everyone is treated as admin: the
// app lives on the LAN behind HA's own login anyway.
func (h *HA) IsAdmin(haUserID string) bool {
	if h == nil {
		return true
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.admins == nil {
		return true
	}
	return h.admins[haUserID]
}

func NewHA(cfg *Config, st *Store) *HA {
	if cfg.HAURL == "" || cfg.HAToken == "" {
		return nil
	}
	h := &HA{
		base:   strings.TrimRight(cfg.HAURL, "/"),
		token:  cfg.HAToken,
		cfg:    cfg,
		st:     st,
		client: &http.Client{Timeout: 30 * time.Second},
		loc:    cfg.Loc,
		status: "connecting",
		wsWait: map[int]chan json.RawMessage{},
	}
	h.ignored = map[string]bool{}
	var ids []string
	if json.Unmarshal([]byte(st.Setting(ignoredZonesKey, "[]")), &ids) == nil {
		for _, id := range ids {
			h.ignored[id] = true
		}
	}
	return h
}

func (h *HA) Zones() []Zone {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.ignored) == 0 {
		return h.zones
	}
	out := make([]Zone, 0, len(h.zones))
	for _, z := range h.zones {
		if !h.ignored[z.ID] {
			out = append(out, z)
		}
	}
	return out
}

func (h *HA) Status() (string, []string) {
	if h == nil {
		return "disabled", nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.status, append([]string(nil), h.tracked...)
}

func (h *HA) Location() *time.Location {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.loc
}

func (h *HA) setStatus(s string) {
	h.mu.Lock()
	if s == "connected" && h.status != "connected" {
		h.since = time.Now().Unix()
	} else if strings.HasPrefix(s, "disconnected") && h.status == "connected" {
		h.reconnects++
	}
	h.status = s
	h.mu.Unlock()
}

func (h *HA) get(ctx context.Context, path string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "GET", h.base+path, nil)
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("GET %s: %s %s", path, resp.Status, b)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *HA) post(ctx context.Context, path string, body any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", h.base+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %s", path, resp.Status)
	}
	return nil
}

type haState struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastUpdated time.Time      `json:"last_updated"`
}

// refresh reloads zones, timezone and the tracked entity list.
func (h *HA) refresh(ctx context.Context) error {
	var cfg struct {
		TimeZone   string `json:"time_zone"`
		UnitSystem struct {
			Length string `json:"length"`
		} `json:"unit_system"`
	}
	if err := h.get(ctx, "/api/config", &cfg); err == nil {
		if cfg.TimeZone != "" && h.cfg.TZ == "" {
			if loc, err := time.LoadLocation(cfg.TimeZone); err == nil {
				h.mu.Lock()
				h.loc = loc
				h.mu.Unlock()
			}
		}
		// Home Assistant's own choice of units (US customary reports miles).
		u := map[string]string{"mi": "mi", "km": "km"}[cfg.UnitSystem.Length]
		h.mu.Lock()
		changed := u != h.unitSys
		h.unitSys = u
		h.mu.Unlock()
		if changed && h.OnConfig != nil {
			h.OnConfig()
		}
	}
	var states []haState
	if err := h.get(ctx, "/api/states", &states); err != nil {
		return err
	}
	var zones []Zone
	var tracked []string
	var persons []Person
	for _, s := range states {
		if strings.HasPrefix(s.EntityID, "person.") {
			name, _ := s.Attributes["friendly_name"].(string)
			uid, _ := s.Attributes["user_id"].(string)
			pic, _ := s.Attributes["entity_picture"].(string)
			if name == "" {
				name = strings.TrimPrefix(s.EntityID, "person.")
			}
			persons = append(persons, Person{Entity: s.EntityID, Name: name, HAUserID: uid, Picture: pic})
			h.hintMu.Lock()
			h.notePersonSource(s.EntityID, s)
			h.hintMu.Unlock()
		}
		if strings.HasPrefix(s.EntityID, "zone.") {
			lat, ok1 := toFloat(s.Attributes["latitude"])
			lon, ok2 := toFloat(s.Attributes["longitude"])
			if !ok1 || !ok2 {
				continue
			}
			r, _ := toFloat(s.Attributes["radius"])
			name, _ := s.Attributes["friendly_name"].(string)
			icon, _ := s.Attributes["icon"].(string)
			if name == "" {
				name = strings.TrimPrefix(s.EntityID, "zone.")
			}
			passive, _ := s.Attributes["passive"].(bool)
			zones = append(zones, Zone{ID: s.EntityID, Name: name, Lat: lat, Lon: lon, RadiusM: r, Icon: icon, Passive: passive})
		}
		if h.isTracked(s.EntityID) {
			tracked = append(tracked, s.EntityID)
		}
	}
	sortZones(zones)
	h.mu.Lock()
	h.zones, h.tracked, h.persons = zones, tracked, persons
	h.mu.Unlock()
	h.st.SyncPersons(persons)
	return nil
}

func (h *HA) isTracked(id string) bool {
	if len(h.cfg.Entities) > 0 {
		for _, e := range h.cfg.Entities {
			if e == id {
				return true
			}
		}
		// People linked to a user are always recorded.
		return strings.HasPrefix(id, "person.") && h.st.UserForSource(id) != nil
	}
	return strings.HasPrefix(id, "person.")
}

// devHint is a speed or activity reading from the phone and when it arrived.
type devHint struct {
	speed  *float64
	act    string
	ts     int64
	entity string // the activity sensor's entity id
}

const (
	speedHintMaxAgeS = 120 // a speed older than this no longer describes where the fix is
	actHintMaxAgeS   = 900 // activity changes slowly and is only reported on change
)

// activityDevice is the device name an activity sensor belongs to ("sensor.pixel_8_activity" -> "pixel_8"),
// or "" if the entity is not one.
func activityDevice(id string) string {
	n, ok := strings.CutPrefix(id, "sensor.")
	if !ok {
		return ""
	}
	for _, suf := range []string{"_detected_activity", "_activity"} {
		if b, ok := strings.CutSuffix(n, suf); ok && b != "" {
			return b
		}
	}
	return ""
}

// noteHint remembers a speed (from a device_tracker) or an activity (from the companion app's activity
// sensor) so the next person fix can carry it. Reports whether the event was one of those.
func (h *HA) noteHint(id string, s haState) bool {
	now := s.LastUpdated.Unix()
	if s.LastUpdated.IsZero() {
		now = time.Now().Unix()
	}
	var ev *SensorEvent
	defer func() {
		if ev != nil {
			h.logSensor(*ev)
		}
	}()
	h.hintMu.Lock()
	defer h.hintMu.Unlock()
	if dev := activityDevice(id); dev != "" {
		if h.devAct == nil {
			h.devAct = map[string]devHint{}
		}
		a := s.State
		if normalizeActivity(a) == "" {
			a = "" // unknown / unavailable
		}
		h.devAct[dev] = devHint{act: a, ts: now, entity: id}
		ev = &SensorEvent{TS: now, Person: h.personForDevice("", dev), Entity: id, Kind: sensorActivity, Text: s.State, Attrs: s.Attributes}
		return true
	}
	if strings.HasPrefix(id, "device_tracker.") {
		if h.devSpeed == nil {
			h.devSpeed = map[string]devHint{}
		}
		var sp *float64
		if v, ok := toFloat(s.Attributes["speed"]); ok && v >= 0 {
			v *= haSpeedScale.Load()
			sp = &v
		}
		h.devSpeed[id] = devHint{speed: sp, ts: now}
		// Only the phones people follow: a household's other trackers (routers, tags) are not worth a log.
		if person := h.personForDevice(id, ""); person != "" {
			attrs := map[string]any{}
			for _, k := range trackerAttrs {
				if v, ok := s.Attributes[k]; ok {
					attrs[k] = v
				}
			}
			ev = &SensorEvent{TS: now, Person: person, Entity: id, Kind: sensorSpeed, Value: sp, Attrs: attrs}
		}
		return true
	}
	return false
}

// enrich adds the phone's latest speed and activity to a fix from its person entity.
func (h *HA) enrich(p *Point, s haState) {
	src, _ := s.Attributes["source"].(string)
	if src == "" || !strings.HasPrefix(src, "device_tracker.") {
		return
	}
	h.hintMu.Lock()
	defer h.hintMu.Unlock()
	h.notePersonSource(s.EntityID, s)
	if p.Speed == nil {
		if d, ok := h.devSpeed[src]; ok && d.speed != nil && p.TS-d.ts <= speedHintMaxAgeS && d.ts-p.TS <= speedHintMaxAgeS {
			v := *d.speed
			p.Speed = &v
		}
	}
	if p.Activity == "" {
		if d, ok := h.devAct[strings.TrimPrefix(src, "device_tracker.")]; ok && d.act != "" && p.TS-d.ts <= actHintMaxAgeS && d.ts-p.TS <= actHintMaxAgeS {
			p.Activity = d.act
		}
	}
}

// fixEvent is the log entry for a stored person fix: what speed and activity it got, and how old the
// readings they came from were, or why it got none.
func (h *HA) fixEvent(p Point, s haState) SensorEvent {
	src, _ := s.Attributes["source"].(string)
	e := SensorEvent{TS: p.TS, Person: p.Source, Entity: p.Source, Kind: sensorFix, Value: p.Speed, Text: p.Activity,
		Attrs: map[string]any{"source": src}}
	if p.Acc != nil {
		e.Attrs["accuracy"] = *p.Acc
	}
	h.hintMu.Lock()
	defer h.hintMu.Unlock()
	if d, ok := h.devSpeed[src]; !ok {
		e.Attrs["speed_note"] = "no update from the device tracker yet"
	} else if d.speed == nil {
		e.Attrs["speed_note"] = "the device tracker reports no speed"
	} else {
		e.Attrs["speed_age_s"] = p.TS - d.ts
		if p.Speed == nil {
			e.Attrs["speed_note"] = "too old to use"
		}
	}
	if d, ok := h.devAct[strings.TrimPrefix(src, "device_tracker.")]; !ok {
		e.Attrs["activity_note"] = "no activity sensor named after " + strings.TrimPrefix(src, "device_tracker.")
	} else {
		e.Attrs["activity_age_s"] = p.TS - d.ts
		e.Attrs["activity_raw"] = d.act
		if p.Activity == "" && d.act != "" {
			e.Attrs["activity_note"] = "too old to use"
		} else if d.act == "" {
			e.Attrs["activity_note"] = "unknown or unavailable"
		}
	}
	return e
}

// pointFromState converts an entity state to a fix, if it carries GPS.
func pointFromState(s haState) (Point, bool) {
	lat, ok1 := toFloat(s.Attributes["latitude"])
	lon, ok2 := toFloat(s.Attributes["longitude"])
	if !ok1 || !ok2 || s.LastUpdated.IsZero() {
		return Point{}, false
	}
	p := Point{TS: s.LastUpdated.Unix(), Lat: lat, Lon: lon, Source: s.EntityID}
	if v, ok := toFloat(s.Attributes["gps_accuracy"]); ok {
		p.Acc = &v
	}
	if v, ok := toFloat(s.Attributes["altitude"]); ok {
		p.Alt = &v
	}
	if v, ok := toFloat(s.Attributes["speed"]); ok && v >= 0 {
		v *= haSpeedScale.Load() // stored in m/s whatever Home Assistant reports
		p.Speed = &v
	}
	if v, ok := toFloat(s.Attributes["battery_level"]); ok {
		p.Batt = &v
	}
	return p, valid(p)
}

// Run keeps a websocket subscription alive forever.
func (h *HA) Run(ctx context.Context) {
	backoff := time.Second
	go h.refreshLoop(ctx)
	for ctx.Err() == nil {
		start := time.Now()
		err := h.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		h.setStatus("disconnected: " + errString(err))
		log.Printf("ha: websocket closed: %v", err)
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func errString(err error) string {
	if err == nil {
		return "closed"
	}
	return err.Error()
}

func (h *HA) refreshLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if err := h.refresh(ctx); err != nil {
			log.Printf("ha: refresh: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *HA) wsURL() string {
	u, _ := url.Parse(h.base)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	if u.Host == "supervisor" {
		u.Path = "/core/websocket" // Supervisor's proxy path
	} else {
		u.Path = strings.TrimRight(u.Path, "/") + "/api/websocket"
	}
	return u.String()
}

func (h *HA) listen(ctx context.Context) error {
	c, _, err := websocket.Dial(ctx, h.wsURL(), nil)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(4 << 20)

	read := func(v any) error {
		_, b, err := c.Read(ctx)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, v)
	}
	write := func(v any) error {
		b, _ := json.Marshal(v)
		return c.Write(ctx, websocket.MessageText, b)
	}

	var msg struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := read(&msg); err != nil {
		return err
	}
	if err := write(map[string]string{"type": "auth", "access_token": h.token}); err != nil {
		return err
	}
	if err := read(&msg); err != nil {
		return err
	}
	if msg.Type != "auth_ok" {
		return fmt.Errorf("auth failed: %s %s", msg.Type, msg.Message)
	}
	if err := write(map[string]any{"id": 1, "type": "subscribe_events", "event_type": "state_changed"}); err != nil {
		return err
	}
	h.wsMu.Lock()
	h.wsConn, h.wsNext = c, 10
	h.wsMu.Unlock()
	defer func() {
		h.wsMu.Lock()
		h.wsConn = nil
		for id, ch := range h.wsWait {
			close(ch)
			delete(h.wsWait, id)
		}
		h.wsMu.Unlock()
	}()
	// Who is an admin. Needs an admin token; the Supervisor's has it.
	go func() {
		if res, err := h.CallWS(ctx, "config/auth/list", nil); err == nil {
			h.readAuthList(res)
		}
	}()
	h.setStatus("connected")
	log.Printf("ha: connected to %s", h.base)

	var ev struct {
		Type  string `json:"type"`
		Event struct {
			Data struct {
				EntityID string   `json:"entity_id"`
				NewState *haState `json:"new_state"`
			} `json:"data"`
		} `json:"event"`
	}
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(`"type":"result"`)) {
			var res struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(b, &res) == nil {
				h.wsMu.Lock()
				ch := h.wsWait[res.ID]
				delete(h.wsWait, res.ID)
				h.wsMu.Unlock()
				if ch != nil {
					ch <- b
					continue
				}
			}
		}
		// Cheap prefilter: most HA traffic is unrelated sensors.
		if !bytes.Contains(b, []byte(`"latitude"`)) && !bytes.Contains(b, []byte(`_activity"`)) && !h.isWatched(eventEntity(b)) {
			continue
		}
		ev.Event.Data.NewState = nil
		if json.Unmarshal(b, &ev) != nil || ev.Type != "event" || ev.Event.Data.NewState == nil {
			continue
		}
		id := ev.Event.Data.EntityID
		if h.isWatched(id) && h.OnSignal != nil {
			h.OnSignal(*ev.Event.Data.NewState, true)
		}
		if h.noteHint(id, *ev.Event.Data.NewState) && !h.isTracked(id) {
			continue // only a speed/activity source, not something we record
		}
		if strings.HasPrefix(id, "zone.") {
			go func() {
				h.refresh(context.Background())
				if h.OnZones != nil {
					h.OnZones()
				}
			}()
			continue
		}
		if !h.isTracked(id) {
			continue
		}
		h.ensureTracked(id)
		if p, ok := pointFromState(*ev.Event.Data.NewState); ok {
			h.enrich(&p, *ev.Event.Data.NewState)
			if added, err := h.st.InsertOne(p); err != nil {
				log.Printf("ha: insert: %v", err)
			} else if added {
				if strings.HasPrefix(p.Source, "person.") {
					h.logSensor(h.fixEvent(p, *ev.Event.Data.NewState))
				}
				h.mu.Lock()
				h.received++
				h.lastPoint, h.lastPointBy = time.Now().Unix(), p.Source
				h.mu.Unlock()
				if h.OnPoint != nil {
					h.OnPoint(p.Source)
				}
			}
		}
	}
}

func (h *HA) ensureTracked(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.tracked {
		if t == id {
			return
		}
	}
	h.tracked = append(h.tracked, id)
}

// Backfill imports recorder history for tracked entities, one day per call
// to keep HA's response (and our memory) small.
func (h *HA) Backfill(ctx context.Context, days int) (int64, error) {
	if h == nil {
		return 0, fmt.Errorf("home assistant not configured")
	}
	_, tracked := h.Status()
	if len(tracked) == 0 {
		return 0, fmt.Errorf("no tracked entities found")
	}
	var total int64
	end := time.Now().UTC()
	watched := h.Watched()
	ask := append(append([]string{}, tracked...), watched...)
	isWatched := map[string]bool{}
	for _, e := range watched {
		isWatched[e] = true
	}
	for d := 0; d < days; d++ {
		start := end.Add(-24 * time.Hour)
		path := fmt.Sprintf("/api/history/period/%s?end_time=%s&filter_entity_id=%s&significant_changes_only=0",
			url.PathEscape(start.Format(time.RFC3339)), url.QueryEscape(end.Format(time.RFC3339)),
			url.QueryEscape(strings.Join(ask, ",")))
		var hist [][]haState
		if err := h.get(ctx, path, &hist); err != nil {
			return total, err
		}
		in, err := h.st.NewInserter()
		if err != nil {
			return total, err
		}
		for _, series := range hist {
			for _, s := range series {
				if isWatched[s.EntityID] && h.OnSignal != nil {
					h.OnSignal(s, false) // a vehicle signal from the past
				}
				if p, ok := pointFromState(s); ok {
					if err := in.Add(p); err != nil {
						in.Abort()
						return total, err
					}
				}
			}
		}
		if err := in.Close(); err != nil {
			return total, err
		}
		total += in.Inserted
		end = start
	}
	if h.OnPoint != nil && len(tracked) > 0 {
		h.OnPoint(tracked[0])
	}
	return total, nil
}

func (h *HA) readAuthList(b []byte) {
	var res struct {
		Success bool `json:"success"`
		Result  []struct {
			ID       string   `json:"id"`
			IsOwner  bool     `json:"is_owner"`
			GroupIDs []string `json:"group_ids"`
		} `json:"result"`
	}
	if json.Unmarshal(b, &res) != nil || !res.Success {
		return
	}
	admins := map[string]bool{}
	for _, u := range res.Result {
		admin := u.IsOwner
		for _, g := range u.GroupIDs {
			if g == "system-admin" {
				admin = true
			}
		}
		admins[u.ID] = admin
	}
	h.mu.Lock()
	h.admins = admins
	h.mu.Unlock()
}

// CallWS sends one websocket command and waits for its result message.
func (h *HA) CallWS(ctx context.Context, typ string, payload map[string]any) ([]byte, error) {
	if h == nil {
		return nil, fmt.Errorf("home assistant not configured")
	}
	h.wsMu.Lock()
	c := h.wsConn
	if c == nil {
		h.wsMu.Unlock()
		return nil, fmt.Errorf("not connected to home assistant")
	}
	h.wsNext++
	id := h.wsNext
	ch := make(chan json.RawMessage, 1)
	h.wsWait[id] = ch
	msg := map[string]any{"id": id, "type": typ}
	for k, v := range payload {
		msg[k] = v
	}
	b, _ := json.Marshal(msg)
	err := c.Write(ctx, websocket.MessageText, b)
	h.wsMu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case res, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("connection closed")
		}
		var r struct {
			Success bool `json:"success"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(res, &r)
		if !r.Success {
			return res, fmt.Errorf("%s: %s", typ, r.Error.Message)
		}
		return res, nil
	case <-time.After(15 * time.Second):
		h.wsMu.Lock()
		delete(h.wsWait, id)
		h.wsMu.Unlock()
		return nil, fmt.Errorf("%s: timeout", typ)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *HA) statusIs(s string) bool {
	st, _ := h.Status()
	return st == s
}

// supervisorBase is where the Supervisor API is (a variable so tests can stand in for it).
var supervisorBase = "http://supervisor"

// supervisorGet calls the Supervisor API (add-on only).
func (h *HA) supervisorGet(ctx context.Context, path string, out any) error {
	return h.supervisorDo(ctx, "GET", path, nil, out)
}

func (h *HA) supervisorPost(ctx context.Context, path string, body any) error {
	return h.supervisorDo(ctx, "POST", path, body, nil)
}

func (h *HA) supervisorDo(ctx context.Context, method, path string, body, out any) error {
	tok := os.Getenv("SUPERVISOR_TOKEN")
	if tok == "" {
		return fmt.Errorf("not running under the Supervisor")
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, supervisorBase+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("supervisor %s: %s", path, resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// eventEntity is the entity id of a state_changed event, read without parsing the message: the first
// "entity_id" in it is the event's own (data.entity_id comes before the states).
func eventEntity(b []byte) string {
	k := []byte(`"entity_id":"`)
	i := bytes.Index(b, k)
	if i < 0 {
		return ""
	}
	rest := b[i+len(k):]
	j := bytes.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return string(rest[:j])
}

func (h *HA) isWatched(id string) bool {
	if h == nil || id == "" {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.watched[id]
}

// Watched is the entities vehicle rules read.
func (h *HA) Watched() []string {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.watched))
	for e := range h.watched {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// SetWatched sets the entities vehicle rules read. Ones not watched before have their current state read at
// once, so a phone already in the car counts without waiting for its next change.
func (h *HA) SetWatched(ids []string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	var fresh []string
	next := make(map[string]bool, len(ids))
	for _, id := range ids {
		next[id] = true
		if !h.watched[id] {
			fresh = append(fresh, id)
		}
	}
	h.watched = next
	h.mu.Unlock()
	if len(fresh) == 0 || h.OnSignal == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, id := range fresh {
			var st haState
			if h.get(ctx, "/api/states/"+id, &st) == nil && st.EntityID != "" {
				h.OnSignal(st, true)
			}
		}
	}()
}

// States is every entity's state now, straight from Home Assistant.
func (h *HA) States(ctx context.Context) ([]haState, error) {
	if h == nil {
		return nil, fmt.Errorf("home assistant not configured")
	}
	var states []haState
	err := h.get(ctx, "/api/states", &states)
	return states, err
}

// History is one entity's recorded states in [start, end), oldest first, with the state it had at start.
func (h *HA) History(ctx context.Context, entity string, start, end time.Time) ([]haState, error) {
	if h == nil {
		return nil, fmt.Errorf("home assistant not configured")
	}
	path := fmt.Sprintf("/api/history/period/%s?end_time=%s&filter_entity_id=%s&significant_changes_only=0",
		url.PathEscape(start.UTC().Format(time.RFC3339)), url.QueryEscape(end.UTC().Format(time.RFC3339)), url.QueryEscape(entity))
	var hist [][]haState
	if err := h.get(ctx, path, &hist); err != nil {
		return nil, err
	}
	var out []haState
	for _, series := range hist {
		for _, s := range series {
			if s.EntityID == "" {
				s.EntityID = entity
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// PhoneOf is the device tracker a person entity follows ("device_tracker.pixel_8"), "" if not known yet.
func (h *HA) PhoneOf(person string) string {
	if h == nil {
		return ""
	}
	h.hintMu.Lock()
	defer h.hintMu.Unlock()
	return h.personSrc[person]
}
