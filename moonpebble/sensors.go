package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Sensor log: what each person's phone told Home Assistant besides its position (the speed on its device
// tracker, the activity sensor), as it arrived, and what each new fix ended up carrying. Settings → Sensors
// shows it, and the GeoJSON export carries it, so a trip in the wrong mode can be traced back to what the
// phone actually said. Kept for sensorLogDays.

const sensorLogDays = 30

const sensorSchema = `
CREATE TABLE IF NOT EXISTS sensor_log (
  id      INTEGER PRIMARY KEY,
  ts      INTEGER NOT NULL,
  person  TEXT    NOT NULL DEFAULT '',
  entity  TEXT    NOT NULL,
  kind    TEXT    NOT NULL,
  value   REAL,
  text    TEXT    NOT NULL DEFAULT '',
  attrs   TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS sensor_log_person ON sensor_log (person, ts);
CREATE INDEX IF NOT EXISTS sensor_log_ts ON sensor_log (ts);
`

// Sensor log kinds.
const (
	sensorSpeed    = "speed"    // a device tracker update: value is its speed in m/s (none if it had none)
	sensorActivity = "activity" // the phone's activity sensor changed: text is its state
	sensorFix      = "fix"      // a person fix was stored: value / text are the speed / activity it was given
	sensorVehicle  = "vehicle"  // an entity a vehicle rule reads changed: text is its state, attrs say whether it matched
)

type SensorEvent struct {
	TS     int64          `json:"ts"`
	Person string         `json:"person,omitempty"`
	Entity string         `json:"entity"`
	Kind   string         `json:"kind"`
	Value  *float64       `json:"value,omitempty"`
	Text   string         `json:"text,omitempty"`
	Attrs  map[string]any `json:"attrs,omitempty"`
}

var lastSensorPrune atomic.Int64

func (s *Store) AddSensorEvent(e SensorEvent) error {
	attrs := ""
	if len(e.Attrs) > 0 {
		b, _ := json.Marshal(e.Attrs)
		attrs = string(b)
	}
	if _, err := s.db.Exec(`INSERT INTO sensor_log (ts, person, entity, kind, value, text, attrs) VALUES (?,?,?,?,?,?,?)`,
		e.TS, e.Person, e.Entity, e.Kind, e.Value, e.Text, attrs); err != nil {
		return err
	}
	if now := time.Now().Unix(); now-lastSensorPrune.Load() > 3600 {
		lastSensorPrune.Store(now)
		s.db.Exec(`DELETE FROM sensor_log WHERE ts < ?`, now-sensorLogDays*86400)
	}
	return nil
}

// SensorEvents calls fn for the log entries of these people (nil = everyone) in [from, to), oldest first.
// limit > 0 keeps only the newest that many.
func (s *Store) SensorEvents(persons []string, from, to int64, limit int, fn func(SensorEvent)) error {
	q := `SELECT ts, person, entity, kind, value, text, attrs FROM sensor_log WHERE ts >= ? AND ts < ?`
	args := []any{from, to}
	if persons != nil {
		if len(persons) == 0 {
			return nil
		}
		q += ` AND person IN (?` + strings.Repeat(",?", len(persons)-1) + `)`
		for _, p := range persons {
			args = append(args, p)
		}
	}
	if limit > 0 {
		q = `SELECT * FROM (` + q + ` ORDER BY ts DESC, id DESC LIMIT ?) ORDER BY ts`
		args = append(args, limit)
	} else {
		q += ` ORDER BY ts, id`
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e SensorEvent
		var v sql.NullFloat64
		var attrs string
		if err := rows.Scan(&e.TS, &e.Person, &e.Entity, &e.Kind, &v, &e.Text, &attrs); err != nil {
			return err
		}
		if v.Valid {
			e.Value = &v.Float64
		}
		if attrs != "" {
			json.Unmarshal([]byte(attrs), &e.Attrs)
		}
		fn(e)
	}
	return rows.Err()
}

// personSources: the person entities among sources (nil = everyone).
func personSources(sources []string) []string {
	if sources == nil {
		return nil
	}
	out := []string{}
	for _, s := range sources {
		if strings.HasPrefix(s, "person.") {
			out = append(out, s)
		}
	}
	return out
}

// ---- Home Assistant side ----

// trackerAttrs are the device tracker attributes worth keeping with a speed reading (not the position: the
// fix has that).
var trackerAttrs = []string{"speed", "course", "gps_accuracy", "vertical_accuracy", "altitude", "source_type", "battery_level"}

// personForDevice is the person whose phone this device tracker (or activity sensor's device) is, if known.
// Call with hintMu held.
func (h *HA) personForDevice(tracker, device string) string {
	for person, src := range h.personSrc {
		if (tracker != "" && src == tracker) || (device != "" && strings.TrimPrefix(src, "device_tracker.") == device) {
			return person
		}
	}
	return ""
}

// notePersonSource remembers which device tracker a person entity follows. Call with hintMu held.
func (h *HA) notePersonSource(person string, s haState) {
	src, _ := s.Attributes["source"].(string)
	if src == "" {
		return
	}
	if h.personSrc == nil {
		h.personSrc = map[string]string{}
	}
	h.personSrc[person] = src
}

func (h *HA) logSensor(e SensorEvent) {
	if h.st == nil {
		return
	}
	h.st.AddSensorEvent(e)
}

// SensorPerson is one person's phone as Moonpebble last heard from it.
type SensorPerson struct {
	Person         string   `json:"person"`
	Tracker        string   `json:"tracker,omitempty"`         // the device tracker the person entity follows
	ActivitySensor string   `json:"activity_sensor,omitempty"` // the activity sensor that would match it
	Speed          *float64 `json:"speed,omitempty"`           // m/s
	SpeedTS        int64    `json:"speed_ts,omitempty"`
	SpeedSeen      bool     `json:"speed_seen"` // the tracker has reported at all since start
	Activity       string   `json:"activity,omitempty"`
	ActivityTS     int64    `json:"activity_ts,omitempty"`
	ActivitySeen   bool     `json:"activity_seen"`
}

// SensorDevice is any phone sensor heard since start, linked to a person or not.
type SensorDevice struct {
	Entity string   `json:"entity"`
	Kind   string   `json:"kind"`
	Person string   `json:"person,omitempty"`
	Value  *float64 `json:"value,omitempty"`
	Text   string   `json:"text,omitempty"`
	TS     int64    `json:"ts"`
}

// SensorSnapshot is the live state of every phone sensor, for the debug page.
func (h *HA) SensorSnapshot() (persons []SensorPerson, devices []SensorDevice) {
	if h == nil {
		return []SensorPerson{}, []SensorDevice{}
	}
	h.hintMu.Lock()
	defer h.hintMu.Unlock()
	for person, src := range h.personSrc {
		p := SensorPerson{Person: person, Tracker: src}
		if dev, ok := strings.CutPrefix(src, "device_tracker."); ok {
			p.ActivitySensor = "sensor." + dev + "_detected_activity"
			if d, ok := h.devSpeed[src]; ok {
				p.SpeedSeen, p.Speed, p.SpeedTS = true, d.speed, d.ts
			}
			if d, ok := h.devAct[dev]; ok {
				p.ActivitySeen, p.Activity, p.ActivityTS = true, d.act, d.ts
				if d.entity != "" {
					p.ActivitySensor = d.entity
				}
			}
		}
		persons = append(persons, p)
	}
	for id, d := range h.devSpeed {
		devices = append(devices, SensorDevice{Entity: id, Kind: sensorSpeed, Person: h.personForDevice(id, ""), Value: d.speed, TS: d.ts})
	}
	for dev, d := range h.devAct {
		e := d.entity
		if e == "" {
			e = "sensor." + dev + "_detected_activity"
		}
		devices = append(devices, SensorDevice{Entity: e, Kind: sensorActivity, Person: h.personForDevice("", dev), Text: d.act, TS: d.ts})
	}
	sort.Slice(persons, func(i, j int) bool { return persons[i].Person < persons[j].Person })
	sort.Slice(devices, func(i, j int) bool { return devices[i].Entity < devices[j].Entity })
	if persons == nil {
		persons = []SensorPerson{}
	}
	if devices == nil {
		devices = []SensorDevice{}
	}
	return persons, devices
}

// ---- HTTP ----

type sensorUser struct {
	UserID int64         `json:"user_id"`
	Name   string        `json:"name"`
	Person string        `json:"person,omitempty"`
	Live   *SensorPerson `json:"live,omitempty"`
	// Over the range asked for.
	Fixes        int `json:"fixes"`
	WithSpeed    int `json:"with_speed"`
	WithActivity int `json:"with_activity"`
	SpeedEvents  int `json:"speed_events"`
	ActEvents    int `json:"activity_events"`
}

// GET /api/sensors?user=&from=&to=&limit= — every person's phone sensors now, and for the chosen person
// (default: the first) the sensor log and the fixes in the range, newest last.
func (s *Server) handleSensors(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := rangeParams(r)
	if q.Get("from") == "" {
		from = to - 86400
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	users, err := s.st.Users()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	live, devices := s.ha.SensorSnapshot()
	liveBy := map[string]*SensorPerson{}
	for i := range live {
		liveBy[live[i].Person] = &live[i]
	}
	cfg := curSpeedCfg()
	out := struct {
		Users    []sensorUser   `json:"users"`
		Devices  []SensorDevice `json:"devices"`
		User     int64          `json:"user"`
		From     int64          `json:"from"`
		To       int64          `json:"to"`
		Events   []SensorEvent  `json:"events"`
		Settings map[string]any `json:"settings"`
	}{Devices: devices, From: from, To: to, Events: []SensorEvent{}, Users: []sensorUser{},
		Settings: map[string]any{"speed_source": cfg.source, "use_activity_hints": cfg.activityHint, "ha_speed_scale": haSpeedScale.Load(),
			"speed_max_age_s": speedHintMaxAgeS, "activity_max_age_s": actHintMaxAgeS, "keep_days": sensorLogDays}}
	want, _ := strconv.ParseInt(q.Get("user"), 10, 64)
	var chosen *User
	for i, u := range users {
		su := sensorUser{UserID: u.ID, Name: u.Name, Person: u.Person, Live: liveBy[u.Person]}
		s.st.Points(u.AllSources(), from, to, func(p Point) {
			su.Fixes++
			if p.Speed != nil {
				su.WithSpeed++
			}
			if p.Activity != "" {
				su.WithActivity++
			}
		})
		if u.Person != "" {
			s.st.SensorEvents([]string{u.Person}, from, to, 0, func(e SensorEvent) {
				switch e.Kind {
				case sensorSpeed:
					su.SpeedEvents++
				case sensorActivity:
					su.ActEvents++
				}
			})
		}
		out.Users = append(out.Users, su)
		if chosen == nil && (want == 0 || u.ID == want) {
			chosen = &users[i]
		}
	}
	if chosen != nil {
		out.User = chosen.ID
		if chosen.Person != "" {
			s.st.SensorEvents([]string{chosen.Person}, from, to, limit, func(e SensorEvent) { out.Events = append(out.Events, e) })
		}
	}
	writeJSON(w, out)
}

// GET /api/sensors/log.json?user=&from=&to= — the sensor log as a download.
func (s *Server) handleSensorLog(w http.ResponseWriter, r *http.Request) {
	from, to := rangeParams(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="moonpebble-sensors.json"`)
	w.Write([]byte(`{"sensor_log":`))
	writeSensorLog(w, s.st, personSources(s.sources(r)), from, to)
	w.Write([]byte("}\n"))
}

// writeSensorLog writes the log entries as a JSON array.
func writeSensorLog(w interface{ Write([]byte) (int, error) }, st *Store, persons []string, from, to int64) {
	w.Write([]byte("["))
	first := true
	st.SensorEvents(persons, from, to, 0, func(e SensorEvent) {
		if !first {
			w.Write([]byte(","))
		}
		first = false
		b, _ := json.Marshal(e)
		w.Write(b)
	})
	w.Write([]byte("]"))
}
