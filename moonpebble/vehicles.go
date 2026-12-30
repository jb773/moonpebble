package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Vehicle presence (docs/design/vehicle-presence.md). The user sets up vehicles and says which Home Assistant
// signal means which vehicle for whom: a phone's Bluetooth connection, the Wi-Fi network wireless Android Auto
// puts it on, a helper a Shortcut sets. Moonpebble stores those entities' state changes and works out, from the
// rules, when each person was in which vehicle. Nothing about a vehicle is stored on the points: like a mode,
// it is derived, so a rule changed later re-applies to everything it touches.
//
// What a vehicle does to a journey is the user's choice too (Influence):
//   - set:    while connected and moving, the journey is the vehicle's mode, whatever the speed suggests;
//   - prefer: a strong lean toward the vehicle's mode in detection, which the speed can still overrule;
//   - label:  the mode is left alone, the journey only says which vehicle it was.

const vehicleSchema = `
CREATE TABLE IF NOT EXISTS vehicles (
  id        INTEGER PRIMARY KEY,
  name      TEXT    NOT NULL,
  kind      TEXT    NOT NULL DEFAULT '',
  mode      TEXT    NOT NULL DEFAULT '',
  influence TEXT    NOT NULL DEFAULT 'set',
  make      TEXT    NOT NULL DEFAULT '',
  model     TEXT    NOT NULL DEFAULT '',
  year      INTEGER NOT NULL DEFAULT 0,
  color     TEXT    NOT NULL DEFAULT '',
  display   TEXT    NOT NULL DEFAULT '',
  icon      TEXT    NOT NULL DEFAULT '',
  max_kmh   REAL    NOT NULL DEFAULT 0,
  archived  INTEGER NOT NULL DEFAULT 0,
  created   INTEGER NOT NULL DEFAULT 0,
  slug      TEXT    NOT NULL DEFAULT '',
  ha_device INTEGER NOT NULL DEFAULT 1,
  ha_events INTEGER NOT NULL DEFAULT 1,
  no_seat_guess INTEGER NOT NULL DEFAULT 0,
  confirm_s INTEGER NOT NULL DEFAULT 180,
  usual_first INTEGER NOT NULL DEFAULT 0,
  no_ride_along INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS vehicle_rules (
  id           INTEGER PRIMARY KEY,
  vehicle_id   INTEGER NOT NULL,
  user_id      INTEGER NOT NULL,
  entity       TEXT    NOT NULL,
  attribute    TEXT    NOT NULL DEFAULT '',
  matcher      TEXT    NOT NULL DEFAULT 'equals',
  value        TEXT    NOT NULL DEFAULT '',
  strong       INTEGER NOT NULL DEFAULT 0,
  role         TEXT    NOT NULL DEFAULT '',
  lag_s        INTEGER,
  grace_s      INTEGER,
  ignore_zones TEXT    NOT NULL DEFAULT '',
  enabled      INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS vehicle_rules_vehicle ON vehicle_rules (vehicle_id);
CREATE TABLE IF NOT EXISTS vehicle_signals (
  id     INTEGER PRIMARY KEY,
  ts     INTEGER NOT NULL,
  entity TEXT    NOT NULL,
  state  TEXT    NOT NULL,
  attrs  TEXT    NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS vehicle_signals_entity ON vehicle_signals (entity, ts);
CREATE TABLE IF NOT EXISTS vehicle_overrides (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL,
  start      INTEGER NOT NULL,
  end        INTEGER NOT NULL,
  vehicle_id INTEGER NOT NULL, -- > 0 a vehicle, 0 not in a vehicle, -1 another vehicle
  role       TEXT    NOT NULL DEFAULT '',
  created    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS vehicle_overrides_user ON vehicle_overrides (user_id, start);
CREATE TABLE IF NOT EXISTS vehicle_people (
  vehicle_id INTEGER NOT NULL,
  user_id    INTEGER NOT NULL,
  role       TEXT    NOT NULL DEFAULT 'either', -- drives | rides | either
  ride_along INTEGER, -- NULL inherits the vehicle default
  PRIMARY KEY (vehicle_id, user_id)
);
` + vehicleSeatSchema

// vehicleMigrations add the phase 2 columns to a vehicles table made by phase 1 (a duplicate column is not an error
// worth stopping for: the statement just fails).
var vehicleMigrations = []string{
	`ALTER TABLE vehicles ADD COLUMN no_ride_along INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE vehicle_people ADD COLUMN ride_along INTEGER`,
	`ALTER TABLE vehicle_overrides ADD COLUMN precise INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE vehicles ADD COLUMN slug TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE vehicles ADD COLUMN ha_device INTEGER NOT NULL DEFAULT 1`,
	`ALTER TABLE vehicles ADD COLUMN ha_events INTEGER NOT NULL DEFAULT 1`,
	`ALTER TABLE vehicles ADD COLUMN no_seat_guess INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE vehicles ADD COLUMN confirm_s INTEGER NOT NULL DEFAULT 180`,
	`ALTER TABLE vehicles ADD COLUMN usual_first INTEGER NOT NULL DEFAULT 0`,
}

// vehicleConfirmDefault is how long a vehicle must be connected while standing still before it counts, unless the
// vehicle says otherwise: long enough that a phone joining the car's Wi-Fi in the driveway does not, short enough that
// sitting down and waiting for someone does.
const vehicleConfirmDefault = 180

type Vehicle struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`      // car, motorcycle, bicycle, … : free text, the page offers presets
	Mode      string          `json:"mode"`      // the travel mode it means; "" = none (it only labels journeys)
	Influence string          `json:"influence"` // set | prefer | label
	Make      string          `json:"make"`
	Model     string          `json:"model"`
	Year      int             `json:"year,omitempty"`
	Color     string          `json:"color"`
	Display   string          `json:"display"` // template: "{year} {make} {model}"; empty = the name
	Icon      string          `json:"icon"`    // mdi:car-estate
	MaxKmh    float64         `json:"max_kmh,omitempty"`
	Archived  bool            `json:"archived,omitempty"`
	Slug      string          `json:"slug"`      // names its Home Assistant entities; made from the name once, then kept
	HADevice  bool            `json:"ha_device"` // a device in Home Assistant
	HAEvents  bool            `json:"ha_events"` // entered / left / trip ended events
	Rules     []VehicleRule   `json:"rules"`
	People    []VehiclePerson `json:"people"`
	// SeatRules say who is driving, in the user's words (vehicle_seats.go); the first that fits wins. NoSeatGuess turns
	// the built-in guesses (the strong signal, who usually drives it) off, for the cases the rules leave open.
	SeatRules   []SeatRule `json:"seat_rules"`
	NoSeatGuess bool       `json:"no_seat_guess"`
	NoRideAlong bool       `json:"no_ride_along"` // disable GPS matching by default for this vehicle
	// UsualFirst reverses the guess when two people are in it: the one who usually drives it before the one on the
	// strong connection, for a car where it is almost always the same person at the wheel, whichever phone connected.
	UsualFirst bool `json:"usual_first"`
	// ConfirmS is how long a connection must hold, while the vehicle is not moving, before it counts as being in
	// it: 0 at once, -1 only once it is moving. Moving always counts. A phone that joins the car's Wi-Fi in the
	// driveway for a minute is not a drive.
	ConfirmS int `json:"confirm_s"`
}

// VehiclePerson stores a usual seat and optional GPS preference for one vehicle.
type VehiclePerson struct {
	UserID    int64  `json:"user_id"`
	Role      string `json:"role"`
	RideAlong *bool  `json:"ride_along,omitempty"` // nil inherits the vehicle default
}

var vehiclePeopleRoles = map[string]bool{"drives": true, "rides": true, "either": true}

type VehicleRule struct {
	ID          int64    `json:"id"`
	VehicleID   int64    `json:"vehicle_id"`
	UserID      int64    `json:"user_id"`
	Entity      string   `json:"entity"`
	Attribute   string   `json:"attribute"` // "" = the state
	Match       string   `json:"match"`     // equals | contains | regex | on
	Value       string   `json:"value"`
	Strong      bool     `json:"strong"`
	Role        string   `json:"role"` // "" | driver | passenger
	LagS        *int64   `json:"lag_s"`
	GraceS      *int64   `json:"grace_s"`
	IgnoreZones []string `json:"ignore_zones"`
	Enabled     bool     `json:"enabled"`
}

var vehicleInfluences = map[string]bool{"set": true, "prefer": true, "label": true}
var vehicleMatchers = map[string]bool{"equals": true, "contains": true, "regex": true, "on": true}
var vehicleRoles = map[string]bool{"": true, "driver": true, "passenger": true}

// DisplayText is the vehicle as the user wants it read: the template filled in, or the name.
func (v Vehicle) DisplayText() string {
	t := strings.TrimSpace(v.Display)
	if t == "" {
		return v.Name
	}
	year := ""
	if v.Year > 0 {
		year = strconv.Itoa(v.Year)
	}
	out := strings.NewReplacer("{name}", v.Name, "{make}", v.Make, "{model}", v.Model, "{year}", year, "{color}", v.Color, "{kind}", v.Kind).Replace(t)
	out = strings.Join(strings.Fields(out), " ")
	if out == "" {
		return v.Name
	}
	return out
}

// normalize fills what follows from the rest: a vehicle with no mode can only label.
func (v *Vehicle) normalize() {
	v.Name = strings.TrimSpace(v.Name)
	v.Kind = strings.TrimSpace(v.Kind)
	if v.Influence == "" {
		v.Influence = "set"
	}
	if v.Mode == "" {
		v.Influence = "label"
	}
	if v.MaxKmh < 0 {
		v.MaxKmh = 0
	}
	for i := range v.Rules {
		r := &v.Rules[i]
		r.Entity = strings.TrimSpace(r.Entity)
		r.Attribute = strings.TrimSpace(r.Attribute)
		if r.Match == "" {
			r.Match = "equals"
		}
		if r.IgnoreZones == nil {
			r.IgnoreZones = []string{}
		}
	}
	if v.Rules == nil {
		v.Rules = []VehicleRule{}
	}
	people := []VehiclePerson{}
	seen := map[int64]bool{}
	for _, p := range v.People {
		if p.Role == "" {
			p.Role = "either"
		}
		if seen[p.UserID] || p.Role == "either" && p.RideAlong == nil {
			continue // "either" is the default: nothing to store
		}
		seen[p.UserID] = true
		people = append(people, p)
	}
	v.People = people
	if v.ConfirmS < -1 {
		v.ConfirmS = -1
	}
	if v.ConfirmS > 3600 {
		v.ConfirmS = 3600
	}
	if v.SeatRules == nil {
		v.SeatRules = []SeatRule{}
	}
	for i := range v.SeatRules {
		v.SeatRules[i].normalize()
	}
}

// vehicleSlug is what names a vehicle's Home Assistant entities: its name, lower case, unique among vehicles.
func vehicleSlug(name string, taken map[string]bool) string {
	base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if base == "" {
		base = "vehicle"
	}
	slug := base
	for n := 2; taken[slug]; n++ {
		slug = base + "_" + strconv.Itoa(n)
	}
	return slug
}

func (v Vehicle) validate(userExists func(int64) bool) error {
	if v.Name == "" {
		return fmt.Errorf("a vehicle needs a name")
	}
	if !vehicleInfluences[v.Influence] {
		return fmt.Errorf("unknown influence %q", v.Influence)
	}
	if v.Mode != "" && !editableModes[v.Mode] {
		return fmt.Errorf("unknown mode %q", v.Mode)
	}
	if v.Year < 0 || v.Year > 3000 {
		return fmt.Errorf("year %d is out of range", v.Year)
	}
	for i, r := range v.Rules {
		n := i + 1
		if r.Entity == "" || !strings.Contains(r.Entity, ".") {
			return fmt.Errorf("signal %d: pick a Home Assistant entity", n)
		}
		if !userExists(r.UserID) {
			return fmt.Errorf("signal %d: pick whose phone it is", n)
		}
		if !vehicleMatchers[r.Match] {
			return fmt.Errorf("signal %d: unknown match %q", n, r.Match)
		}
		if r.Match != "on" && strings.TrimSpace(r.Value) == "" {
			return fmt.Errorf("signal %d: say which value means this vehicle", n)
		}
		if r.Match == "regex" {
			if _, err := regexp.Compile(r.Value); err != nil {
				return fmt.Errorf("signal %d: %v", n, err)
			}
		}
		if !vehicleRoles[r.Role] {
			return fmt.Errorf("signal %d: unknown seat %q", n, r.Role)
		}
		for _, p := range []*int64{r.LagS, r.GraceS} {
			if p != nil && (*p < 0 || *p > 3600) {
				return fmt.Errorf("signal %d: lag and grace are 0 to 3600 seconds", n)
			}
		}
	}
	for i, r := range v.SeatRules {
		if err := r.validate(i+1, userExists); err != nil {
			return err
		}
	}
	for _, p := range v.People {
		if !vehiclePeopleRoles[p.Role] {
			return fmt.Errorf("unknown role %q: usually drives, usually rides or either", p.Role)
		}
		if !userExists(p.UserID) {
			return fmt.Errorf("pick an existing person for vehicle preferences")
		}
	}
	return nil
}

// ---------------------------------------------------------------- store

// vehicleCatalog is every vehicle with its rules, read once and kept until one changes: the day builder asks for
// it on every day it builds.
type vehicleCatalog struct {
	vehicles map[int64]Vehicle          // archived ones included: history keeps their names
	byUser   map[int64][]VehicleRule    // enabled rules of vehicles still in use
	watched  []string                   // the entities those rules read
	people   map[int64]map[int64]string // vehicle -> person -> drives | rides | either
}

// usually is what the person usually does in the vehicle: drives, rides or either.
func (c *vehicleCatalog) usually(vehicle, user int64) string {
	if r := c.people[vehicle][user]; r != "" {
		return r
	}
	return "either"
}

func (c *vehicleCatalog) any() bool { return c != nil && len(c.byUser) > 0 }

func (s *Store) vehicleCat() *vehicleCatalog {
	if c := s.veh.Load(); c != nil {
		return c
	}
	return s.reloadVehicles()
}

func (s *Store) reloadVehicles() *vehicleCatalog {
	c := &vehicleCatalog{vehicles: map[int64]Vehicle{}, byUser: map[int64][]VehicleRule{}, people: map[int64]map[int64]string{}}
	list, _ := s.Vehicles()
	seen := map[string]bool{}
	for _, v := range list {
		c.vehicles[v.ID] = v
		for _, p := range v.People {
			if c.people[v.ID] == nil {
				c.people[v.ID] = map[int64]string{}
			}
			c.people[v.ID][p.UserID] = p.Role
		}
		if v.Archived {
			continue
		}
		for _, r := range v.Rules {
			if !r.Enabled {
				continue
			}
			c.byUser[r.UserID] = append(c.byUser[r.UserID], r)
			if !seen[r.Entity] {
				seen[r.Entity] = true
				c.watched = append(c.watched, r.Entity)
			}
		}
	}
	sort.Strings(c.watched)
	s.veh.Store(c)
	return c
}

func (s *Store) Vehicles() ([]Vehicle, error) {
	rows, err := s.db.Query(`SELECT id, name, kind, mode, influence, make, model, year, color, display, icon, max_kmh, archived, slug, ha_device, ha_events, no_seat_guess, confirm_s, usual_first, no_ride_along FROM vehicles ORDER BY archived, name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var out []Vehicle
	idx := map[int64]int{}
	for rows.Next() {
		var v Vehicle
		if err := rows.Scan(&v.ID, &v.Name, &v.Kind, &v.Mode, &v.Influence, &v.Make, &v.Model, &v.Year, &v.Color, &v.Display, &v.Icon, &v.MaxKmh, &v.Archived, &v.Slug, &v.HADevice, &v.HAEvents, &v.NoSeatGuess, &v.ConfirmS, &v.UsualFirst, &v.NoRideAlong); err != nil {
			rows.Close()
			return nil, err
		}
		v.Rules = []VehicleRule{}
		v.People = []VehiclePerson{}
		v.SeatRules = []SeatRule{}
		idx[v.ID] = len(out)
		out = append(out, v)
	}
	rows.Close()
	rr, err := s.db.Query(`SELECT id, vehicle_id, user_id, entity, attribute, matcher, value, strong, role, lag_s, grace_s, ignore_zones, enabled FROM vehicle_rules ORDER BY id`)
	if err != nil {
		return out, err
	}
	defer rr.Close()
	for rr.Next() {
		var r VehicleRule
		var lag, grace sql.NullInt64
		var zones string
		if err := rr.Scan(&r.ID, &r.VehicleID, &r.UserID, &r.Entity, &r.Attribute, &r.Match, &r.Value, &r.Strong, &r.Role, &lag, &grace, &zones, &r.Enabled); err != nil {
			return out, err
		}
		if lag.Valid {
			r.LagS = &lag.Int64
		}
		if grace.Valid {
			r.GraceS = &grace.Int64
		}
		r.IgnoreZones = []string{}
		if zones != "" {
			json.Unmarshal([]byte(zones), &r.IgnoreZones)
		}
		if i, ok := idx[r.VehicleID]; ok {
			out[i].Rules = append(out[i].Rules, r)
		}
	}
	rr.Close()
	if err := s.loadSeatRules(out, idx); err != nil {
		return out, err
	}
	pr, err := s.db.Query(`SELECT vehicle_id, user_id, role, ride_along FROM vehicle_people ORDER BY user_id`)
	if err != nil {
		return out, err
	}
	defer pr.Close()
	for pr.Next() {
		var vid int64
		var p VehiclePerson
		if err := pr.Scan(&vid, &p.UserID, &p.Role, &p.RideAlong); err != nil {
			return out, err
		}
		if i, ok := idx[vid]; ok {
			out[i].People = append(out[i].People, p)
		}
	}
	return out, nil
}

func (s *Store) Vehicle(id int64) (*Vehicle, error) {
	list, err := s.Vehicles()
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		if v.ID == id {
			return &v, nil
		}
	}
	return nil, sql.ErrNoRows
}

// SaveVehicle creates the vehicle (ID 0) or replaces it and all its rules, and returns its id.
func (s *Store) SaveVehicle(v Vehicle) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	taken := map[string]bool{}
	trows, err := tx.Query(`SELECT slug FROM vehicles WHERE id != ? AND slug != ''`, v.ID)
	if err != nil {
		return 0, err
	}
	for trows.Next() {
		var sl string
		trows.Scan(&sl)
		taken[sl] = true
	}
	trows.Close()
	if v.ID == 0 {
		// The slug names the entities in Home Assistant: made from the name now and kept, so renaming a vehicle
		// does not rename them.
		v.Slug = vehicleSlug(v.Name, taken)
		res, err := tx.Exec(`INSERT INTO vehicles (name, kind, mode, influence, make, model, year, color, display, icon, max_kmh, archived, created, slug, ha_device, ha_events, no_seat_guess, confirm_s, usual_first, no_ride_along) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			v.Name, v.Kind, v.Mode, v.Influence, v.Make, v.Model, v.Year, v.Color, v.Display, v.Icon, v.MaxKmh, v.Archived, time.Now().Unix(), v.Slug, v.HADevice, v.HAEvents, v.NoSeatGuess, v.ConfirmS, v.UsualFirst, v.NoRideAlong)
		if err != nil {
			return 0, err
		}
		v.ID, _ = res.LastInsertId()
	} else {
		res, err := tx.Exec(`UPDATE vehicles SET name=?, kind=?, mode=?, influence=?, make=?, model=?, year=?, color=?, display=?, icon=?, max_kmh=?, archived=?, ha_device=?, ha_events=?, no_seat_guess=?, confirm_s=?, usual_first=?, no_ride_along=? WHERE id=?`,
			v.Name, v.Kind, v.Mode, v.Influence, v.Make, v.Model, v.Year, v.Color, v.Display, v.Icon, v.MaxKmh, v.Archived, v.HADevice, v.HAEvents, v.NoSeatGuess, v.ConfirmS, v.UsualFirst, v.NoRideAlong, v.ID)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, sql.ErrNoRows
		}
		var have string
		tx.QueryRow(`SELECT slug FROM vehicles WHERE id = ?`, v.ID).Scan(&have)
		if have == "" {
			if _, err := tx.Exec(`UPDATE vehicles SET slug = ? WHERE id = ?`, vehicleSlug(v.Name, taken), v.ID); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`DELETE FROM vehicle_rules WHERE vehicle_id = ?`, v.ID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM vehicle_people WHERE vehicle_id = ?`, v.ID); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM vehicle_seat_rules WHERE vehicle_id = ?`, v.ID); err != nil {
			return 0, err
		}
	}
	for i, r := range v.SeatRules {
		if _, err := tx.Exec(`INSERT INTO vehicle_seat_rules (vehicle_id, pos, user_id, company, with_user, signal, days, from_min, to_min, seat) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			v.ID, i, r.UserID, r.Company, r.WithUser, r.Signal, daysText(r.Days), r.FromMin, r.ToMin, r.Seat); err != nil {
			return 0, err
		}
	}
	for _, p := range v.People {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO vehicle_people (vehicle_id, user_id, role, ride_along) VALUES (?,?,?,?)`, v.ID, p.UserID, p.Role, p.RideAlong); err != nil {
			return 0, err
		}
	}
	for _, r := range v.Rules {
		zones, _ := json.Marshal(r.IgnoreZones)
		if len(r.IgnoreZones) == 0 {
			zones = nil
		}
		if _, err := tx.Exec(`INSERT INTO vehicle_rules (vehicle_id, user_id, entity, attribute, matcher, value, strong, role, lag_s, grace_s, ignore_zones, enabled) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			v.ID, r.UserID, r.Entity, r.Attribute, r.Match, r.Value, r.Strong, r.Role, r.LagS, r.GraceS, string(zones), r.Enabled); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.reloadVehicles()
	return v.ID, nil
}

// DeleteVehicle removes the vehicle and its rules. Signals stay while another rule still reads their entity;
// the ones nothing reads any more go too.
func (s *Store) DeleteVehicle(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM vehicles WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := s.db.Exec(`DELETE FROM vehicle_rules WHERE vehicle_id = ?`, id); err != nil {
		return true, err
	}
	s.db.Exec(`DELETE FROM vehicle_people WHERE vehicle_id = ?`, id)
	s.db.Exec(`DELETE FROM vehicle_seat_rules WHERE vehicle_id = ?`, id)
	// Journeys the person put in this vehicle stay "in a vehicle": another one, as far as Moonpebble knows now.
	s.db.Exec(`UPDATE vehicle_overrides SET vehicle_id = -1 WHERE vehicle_id = ?`, id)
	s.db.Exec(`DELETE FROM settings WHERE key = ?`, vehicleLastKey(id))
	s.pruneVehicleSignals()
	s.reloadVehicles()
	return true, nil
}

// pruneVehicleSignals drops the stored states of entities no rule reads any more.
func (s *Store) pruneVehicleSignals() {
	s.db.Exec(`DELETE FROM vehicle_signals WHERE entity NOT IN (SELECT DISTINCT entity FROM vehicle_rules)`)
}

// Attributes never worth keeping: how HA draws the entity, and the Bluetooth sensor's list of every device the
// phone was ever paired with (rules read the connected ones).
var skipSignalAttrs = map[string]bool{
	"friendly_name": true, "icon": true, "entity_picture": true, "unit_of_measurement": true, "device_class": true,
	"state_class": true, "paired_devices": true, "options": true, "editable": true, "id": true, "supported_features": true,
}

func signalAttrs(attrs map[string]any) string {
	keep := map[string]any{}
	for k, v := range attrs {
		if !skipSignalAttrs[k] {
			keep[k] = v
		}
	}
	if len(keep) == 0 {
		return ""
	}
	b, _ := json.Marshal(keep) // map keys come out sorted, so equal attributes compare equal
	return string(b)
}

// AddVehicleSignal stores one state of a watched entity, unless it says the same as the one before it.
func (s *Store) AddVehicleSignal(entity string, ts int64, state string, attrs map[string]any) (bool, error) {
	a := signalAttrs(attrs)
	var prevState, prevAttrs string
	if s.db.QueryRow(`SELECT state, attrs FROM vehicle_signals WHERE entity = ? AND ts <= ? ORDER BY ts DESC LIMIT 1`, entity, ts).Scan(&prevState, &prevAttrs) == nil &&
		prevState == state && prevAttrs == a {
		return false, nil
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO vehicle_signals (ts, entity, state, attrs) VALUES (?,?,?,?)`, ts, entity, state, a)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

type vSignal struct {
	TS    int64
	State string
	Attrs map[string]any
}

// vehicleSignals is the entity's stored states in [from, to), with the last one before from first (what it
// said when the period began).
func (s *Store) vehicleSignals(entity string, from, to int64) []vSignal {
	var out []vSignal
	scan := func(rows *sql.Rows, err error) {
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var g vSignal
			var a string
			if rows.Scan(&g.TS, &g.State, &a) == nil {
				if a != "" {
					json.Unmarshal([]byte(a), &g.Attrs)
				}
				out = append(out, g)
			}
		}
	}
	scan(s.rdb.Query(`SELECT ts, state, attrs FROM vehicle_signals WHERE entity = ? AND ts < ? ORDER BY ts DESC LIMIT 1`, entity, from))
	scan(s.rdb.Query(`SELECT ts, state, attrs FROM vehicle_signals WHERE entity = ? AND ts >= ? AND ts < ? ORDER BY ts`, entity, from, to))
	return out
}

// ---------------------------------------------------------------- matching

func signalValues(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, e := range t {
			out = append(out, signalValues(e)...)
		}
		return out
	case []string:
		return t
	case float64:
		return []string{strconv.FormatFloat(t, 'f', -1, 64)}
	case bool:
		return []string{strconv.FormatBool(t)}
	default:
		b, _ := json.Marshal(t)
		return []string{string(b)}
	}
}

var truthy = map[string]bool{"on": true, "true": true, "yes": true, "1": true, "home": true, "connected": true, "open": true}

// match reports whether one state of the rule's entity means the vehicle, and the value that did it.
func (r VehicleRule) match(state string, attrs map[string]any) (bool, string) {
	if state == "unavailable" || state == "unknown" || state == "" {
		return false, ""
	}
	vals := []string{state}
	if r.Attribute != "" {
		vals = signalValues(attrs[r.Attribute])
	}
	want := strings.ToLower(strings.TrimSpace(r.Value))
	var re *regexp.Regexp
	if r.Match == "regex" {
		re, _ = regexp.Compile("(?i)" + r.Value)
	}
	for _, v := range vals {
		lv := strings.ToLower(strings.TrimSpace(v))
		switch r.Match {
		case "equals":
			if lv == want {
				return true, v
			}
		case "contains":
			if want != "" && strings.Contains(lv, want) {
				return true, v
			}
		case "regex":
			if re != nil && re.MatchString(v) {
				return true, v
			}
		case "on":
			if r.Attribute == "" && truthy[lv] || r.Attribute != "" && lv != "" && lv != "false" && lv != "off" && lv != "0" {
				return true, v
			}
		}
	}
	return false, ""
}

// ---------------------------------------------------------------- presence

const vehicleFlapS = 120 // a dropped connection shorter than this was a hiccup (a call, a reconnect), not leaving

// Presence is a stretch of time a person was in a vehicle, as the signals and rules have it.
type Presence struct {
	VehicleID   int64    `json:"vehicle_id"`
	UserID      int64    `json:"user_id"`
	Start       int64    `json:"start"` // as the signal said
	End         int64    `json:"end"`
	PadStart    int64    `json:"pad_start"` // stretched for how late signals arrive (lag) and linger (grace)
	PadEnd      int64    `json:"pad_end"`
	Open        bool     `json:"open"` // still connected when the period ended
	Strong      bool     `json:"strong"`
	Role        string   `json:"role,omitempty"`
	Entity      string   `json:"entity"`
	Value       string   `json:"value"`
	IgnoreZones []string `json:"-"`
}

// signalTiming is how long a kind of signal takes to say "connected" after it happened (lag) and to say
// "disconnected" after it did (grace), unless the rule says otherwise.
func signalTiming(r VehicleRule) (lag, grace int64) {
	e := r.Entity
	switch {
	case strings.Contains(e, "wifi_connection") || strings.Contains(e, "wifi_bssid"):
		lag, grace = 60, 60 // Android: wireless Android Auto is the Wi-Fi connection, so it changes at once
	case strings.HasSuffix(e, "_ssid") || strings.HasSuffix(e, "_bssid"):
		lag, grace = 300, 120 // iOS: refreshed only when the app gets background time
	case strings.Contains(e, "bluetooth") || strings.Contains(e, "android_auto") || strings.Contains(e, "car_"):
		lag, grace = 90, 60
	default:
		lag, grace = 60, 60
	}
	if r.LagS != nil {
		lag = *r.LagS
	}
	if r.GraceS != nil {
		grace = *r.GraceS
	}
	return lag, grace
}

// presenceFor works out every stretch the rules' signals say someone was in a vehicle in [from, to).
func presenceFor(rules []VehicleRule, from, to int64, signals func(entity string) []vSignal) []Presence {
	var raw []Presence
	cache := map[string][]vSignal{}
	for _, r := range rules {
		sigs, ok := cache[r.Entity]
		if !ok {
			sigs = signals(r.Entity)
			cache[r.Entity] = sigs
		}
		lag, grace := signalTiming(r)
		var cur *Presence
		closeAt := func(ts int64, open bool) {
			if cur == nil {
				return
			}
			cur.End, cur.Open = ts, open
			cur.PadEnd = ts
			if !open {
				cur.PadEnd = ts + grace
			}
			if cur.End > cur.Start || cur.Open {
				raw = append(raw, *cur)
			}
			cur = nil
		}
		for _, g := range sigs {
			if g.TS >= to {
				break
			}
			ok, val := r.match(g.State, g.Attrs)
			switch {
			case ok && cur == nil:
				cur = &Presence{VehicleID: r.VehicleID, UserID: r.UserID, Start: g.TS, PadStart: g.TS - lag, Strong: r.Strong,
					Role: r.Role, Entity: r.Entity, Value: val, IgnoreZones: r.IgnoreZones}
			case !ok && cur != nil:
				closeAt(g.TS, false)
			}
		}
		closeAt(to, true)
	}
	// One stretch per vehicle and person: several rules for one car, and the hiccups of one rule, merge.
	sort.Slice(raw, func(i, j int) bool {
		a, b := raw[i], raw[j]
		if a.UserID != b.UserID {
			return a.UserID < b.UserID
		}
		if a.VehicleID != b.VehicleID {
			return a.VehicleID < b.VehicleID
		}
		return a.Start < b.Start
	})
	var out []Presence
	for _, p := range raw {
		if p.End < from && !p.Open && p.PadEnd < from {
			continue
		}
		if n := len(out); n > 0 {
			q := &out[n-1]
			if q.UserID == p.UserID && q.VehicleID == p.VehicleID && p.Start-q.End <= vehicleFlapS {
				q.End, q.Open = max(q.End, p.End), q.Open || p.Open
				q.PadStart, q.PadEnd = min(q.PadStart, p.PadStart), max(q.PadEnd, p.PadEnd)
				q.Strong = q.Strong || p.Strong
				if q.Role == "" {
					q.Role = p.Role
				}
				q.IgnoreZones = append(append([]string{}, q.IgnoreZones...), p.IgnoreZones...) // never into a rule's own slice
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

func (s *Store) presence(rules []VehicleRule, from, to int64) []Presence {
	return presenceFor(rules, from, to, func(e string) []vSignal { return s.vehicleSignals(e, from, to) })
}

// useKey is one connection of one person to one vehicle: they are counted as in it from the first time it passes
// the test, and stay so until it ends, so a stop at a red light does not undo it.
type useKey struct{ user, vehicle, start int64 }

// vehicleInUse says whether a live connection counts as being in the vehicle. Moving does, always; sitting in it
// counts once it has held for the vehicle's ConfirmS (never when that is -1). Before that it is a phone that joined
// the car's Wi-Fi in the driveway, or someone looking for their sunglasses: not a drive, no events, no status.
func (s *Store) vehicleInUse(p *Presence, moving bool, now int64) bool {
	v, ok := s.vehicleCat().vehicles[p.VehicleID]
	if !ok || v.ConfirmS == 0 {
		return true
	}
	key := useKey{p.UserID, p.VehicleID, p.Start}
	if _, ok := s.vuse.Load(key); ok {
		return true
	}
	if !moving && (v.ConfirmS < 0 || now-p.Start < int64(v.ConfirmS)) {
		return false
	}
	s.vuse.Range(func(k, at any) bool { // old ones go: a connection that long ago is over
		if now-at.(int64) > 2*86400 {
			s.vuse.Delete(k)
		}
		return true
	})
	s.vuse.Store(key, now)
	return true
}

// LivePresence is the vehicle the person is in right now by the signals, nil if none.
func (s *Store) LivePresence(userID, now int64) *Presence {
	rules := s.vehicleCat().byUser[userID]
	if len(rules) == 0 {
		return nil
	}
	var best *Presence
	for _, p := range s.presence(rules, now-86400, now+1) {
		if !p.Open {
			continue
		}
		if best == nil || p.Strong && !best.Strong || p.Strong == best.Strong && p.Start > best.Start {
			q := p
			best = &q
		}
	}
	return best
}

// ---------------------------------------------------------------- journeys

// dayVehicles is what the day builder needs to know about vehicles: the vehicles, and when whose phone said what.
type dayVehicles struct {
	cat  *vehicleCatalog
	pres []Presence
	// self is the person the day is for (0 when it is for several), and others is the presence, over the same
	// period, of everyone else with a rule for a vehicle self was in: it settles the seat when two people share a
	// car. Never used to tag journeys.
	self   int64
	others []Presence
	loc    *time.Location // the household's time zone, for seat rules about the time of day
}

// vehicleEvidence is the presence of the people these sources belong to around [from, to), or nil when none
// of them has a vehicle set up (the common case, which costs nothing).
func (s *Store) vehicleEvidence(sources []string, from, to int64) *dayVehicles {
	cat := s.vehicleCat()
	if !cat.any() || len(sources) == 0 {
		return nil
	}
	seen := map[int64]bool{}
	var rules []VehicleRule
	for _, src := range sources {
		if isImport(src) {
			continue
		}
		u := s.UserForSource(src)
		if u == nil || seen[u.ID] {
			continue
		}
		seen[u.ID] = true
		rules = append(rules, cat.byUser[u.ID]...)
	}
	if len(rules) == 0 {
		return nil
	}
	pres := s.presence(rules, from, to)
	if len(pres) == 0 {
		return nil
	}
	dv := &dayVehicles{cat: cat, pres: pres}
	if len(seen) == 1 {
		for id := range seen {
			dv.self = id
		}
		in := map[int64]bool{}
		for _, p := range pres {
			in[p.VehicleID] = true
		}
		var orules []VehicleRule
		for uid, rs := range cat.byUser {
			if uid == dv.self {
				continue
			}
			for _, r := range rs {
				if in[r.VehicleID] {
					orules = append(orules, r)
				}
			}
		}
		if len(orules) > 0 {
			dv.others = s.presence(orules, from, to)
		}
	}
	return dv
}

// seatPerson is one occupant of a vehicle when the seat is settled.
type seatPerson struct {
	user   int64
	strong bool
}

// seat is the seat of the leg in the vehicle of presence p, and why: the seat set on the signal, else the vehicle's
// seat rules, else what the others in the vehicle and who usually drives it settle.
func (dv *dayVehicles) seat(p *Presence, sg Segment) (string, string) {
	if p.Role != "" {
		return p.Role, "signal"
	}
	self := seatPerson{user: p.UserID, strong: p.Strong}
	if dv.self != 0 && p.UserID != dv.self {
		return "", "" // a day for several people: whose seat is not a question this day can answer
	}
	var others []seatPerson
	d := sg.End - sg.Start
	seen := map[int64]bool{}
	for _, q := range dv.others {
		if q.VehicleID != p.VehicleID || q.UserID == p.UserID || seen[q.UserID] {
			continue
		}
		if cover := overlap(q.PadStart, q.PadEnd, sg.Start, sg.End); cover*2 >= max(d, 1) && (d > 0 || sg.Start >= q.PadStart && sg.Start <= q.PadEnd) {
			seen[q.UserID] = true
			others = append(others, seatPerson{user: q.UserID, strong: q.Strong})
		}
	}
	return dv.cat.settleSeatAt(p.VehicleID, self, others, seatCtx{at: sg.Start, loc: dv.loc})
}

// vSpan is a stretch the mode detection should lean toward a vehicle's mode.
type vSpan struct {
	start, end int64
	mode       string
	strong     bool
	maxKmh     float64
}

func (dv *dayVehicles) spans() []vSpan {
	if dv == nil {
		return nil
	}
	var out []vSpan
	for _, p := range dv.pres {
		v, ok := dv.cat.vehicles[p.VehicleID]
		if !ok || v.Influence == "label" || v.Mode == "" || modeDisabled(v.Mode) {
			continue
		}
		out = append(out, vSpan{start: p.PadStart, end: p.PadEnd, mode: v.Mode, strong: p.Strong, maxKmh: v.MaxKmh})
	}
	return out
}

// spanSays: a vehicle of this mode covers at least half of [start, end].
func spanSays(spans []vSpan, start, end int64, mode string) bool {
	for _, sp := range spans {
		if sp.mode == mode && overlap(sp.start, sp.end, start, end)*2 >= max(end-start, 1) {
			return true
		}
	}
	return false
}

// spanOther: a vehicle of another mode than this covers at least half of [start, end].
func spanOther(spans []vSpan, start, end int64, mode string) bool {
	for _, sp := range spans {
		if sp.mode != mode && overlap(sp.start, sp.end, start, end)*2 >= max(end-start, 1) {
			return true
		}
	}
	return false
}

// pick is the presence that covers the segment, if any, and a note when one was set aside for its speed.
func (dv *dayVehicles) pick(sg Segment) (*Presence, Vehicle, string) {
	d := sg.End - sg.Start
	var best *Presence
	var bestV Vehicle
	var bestCover int64
	note := ""
	for i := range dv.pres {
		p := &dv.pres[i]
		cover := overlap(p.PadStart, p.PadEnd, sg.Start, sg.End)
		if d > 0 && cover*2 < d || d == 0 && (sg.Start < p.PadStart || sg.Start > p.PadEnd) {
			continue
		}
		v, ok := dv.cat.vehicles[p.VehicleID]
		if !ok {
			continue
		}
		if v.MaxKmh > 0 && sg.AvgKmh > v.MaxKmh {
			note = fmt.Sprintf("%s ignored: %.0f km/h is above its %.0f km/h", v.Name, sg.AvgKmh, v.MaxKmh)
			continue
		}
		if best == nil || p.Strong && !best.Strong || p.Strong == best.Strong && (cover > bestCover || cover == bestCover && p.Start > best.Start) {
			best, bestV, bestCover = p, v, cover
		}
	}
	if best != nil {
		note = ""
	}
	return best, bestV, note
}

// apply gives each journey segment the vehicle the person was in, and, for vehicles that set the mode, that mode.
func (dv *dayVehicles) apply(entries []Entry) {
	if dv == nil || len(dv.pres) == 0 {
		return
	}
	for k := range entries {
		e := &entries[k]
		if e.Kind != "move" || len(e.Segments) == 0 {
			continue
		}
		changed := false
		for i := range e.Segments {
			sg := &e.Segments[i]
			p, v, note := dv.pick(*sg)
			sg.VehicleNote = note
			if p == nil {
				continue
			}
			switch v.Influence {
			case "set":
				if sg.Mode != "stationary" && sg.Mode != v.Mode && !modeDisabled(v.Mode) {
					sg.Mode, changed = v.Mode, true
				}
			case "prefer":
				if sg.Mode != v.Mode && sg.Mode != "stationary" {
					continue // detection leaned toward it and still said otherwise
				}
			}
			sg.Vehicle, changed = v.ID, true
			sg.VehicleRole, sg.VehicleSeatWhy = dv.seat(p, *sg)
			sg.VehicleFrom, sg.VehicleSignal = "signal", p.Entity+" = "+p.Value
		}
		// A signal that came up a minute into the drive does not make that minute another vehicle: an
		// untagged leg of the same mode next to a tagged one (stops between them aside) gets its vehicle.
		for _, dir := range []int{1, -1} {
			var last *Segment
			for n := 0; n < len(e.Segments); n++ {
				i := n
				if dir < 0 {
					i = len(e.Segments) - 1 - n
				}
				sg := &e.Segments[i]
				if sg.Mode == "stationary" {
					continue
				}
				if sg.Vehicle == 0 && sg.VehicleNote == "" && last != nil {
					if v := dv.cat.vehicles[last.Vehicle]; v.Influence == "label" || v.Mode == sg.Mode {
						sg.Vehicle, sg.VehicleRole, changed = last.Vehicle, last.VehicleRole, true
						sg.VehicleFrom, sg.VehicleSignal, sg.VehicleSeatWhy = "fill", "", last.VehicleSeatWhy
					}
				}
				if sg.Vehicle != 0 {
					last = sg
				} else {
					last = nil
				}
			}
		}
		if changed {
			e.Segments = joinSameMode(e.Segments)
			e.Mode = dominantMode(e.Segments)
		}
		e.Vehicle = dv.cat.entryVehicle(e.Segments)
	}
}

// EntryVehicle is the vehicle of a journey, as the timeline shows it.
type EntryVehicle struct {
	ID      int64  `json:"id"` // -1: another vehicle
	Name    string `json:"name"`
	Display string `json:"display"`
	Kind    string `json:"kind,omitempty"`
	Mode    string `json:"mode,omitempty"` // the mode it means, which is what the app draws it as
	Icon    string `json:"icon,omitempty"`
	Role    string `json:"role,omitempty"`
}

// otherVehicle is what "another vehicle" (a rental, a friend's car) is called.
const otherVehicleName = "Another vehicle"

// sameVehicleSeat: two neighbouring legs are one leg only when they agree on the seat, if the person set it.
func sameVehicleSeat(a, b Segment) bool {
	if a.VehicleFrom == "corrected" || b.VehicleFrom == "corrected" {
		return a.VehicleFrom == b.VehicleFrom && a.VehicleRole == b.VehicleRole
	}
	return true
}

// entryVehicle is the vehicle a journey spent most of its moving time in.
func (c *vehicleCatalog) entryVehicle(segs []Segment) *EntryVehicle {
	t := map[int64]int64{}
	role := map[int64]string{}
	for _, s := range segs {
		if s.Vehicle == 0 {
			continue
		}
		w := s.End - s.Start + 1
		if s.Mode == "stationary" {
			w = 1
		}
		t[s.Vehicle] += w
		if role[s.Vehicle] == "" {
			role[s.Vehicle] = s.VehicleRole
		}
	}
	var best int64
	for id, d := range t {
		if best == 0 || d > t[best] || d == t[best] && id < best {
			best = id
		}
	}
	if best == 0 {
		return nil
	}
	if best == otherVehicleID {
		return &EntryVehicle{ID: otherVehicleID, Name: otherVehicleName, Display: otherVehicleName, Role: role[best]}
	}
	v, ok := c.vehicles[best]
	if !ok {
		return nil
	}
	return &EntryVehicle{ID: v.ID, Name: v.Name, Display: v.DisplayText(), Kind: v.Kind, Mode: v.Mode, Icon: v.Icon, Role: role[best]}
}

// ---------------------------------------------------------------- live

// LiveVehicle is the vehicle someone is in right now, for the status and Home Assistant.
type LiveVehicle struct {
	ID      int64  `json:"vehicle_id"`
	Name    string `json:"name"`
	Display string `json:"display"`
	Kind    string `json:"kind"`
	Mode    string `json:"mode"`
	Make    string `json:"make"`
	Model   string `json:"model"`
	Year    int    `json:"year,omitempty"`
	Color   string `json:"color"`
	Icon    string `json:"icon"`
	Role    string `json:"role"`
	Since   int64  `json:"since"`
	Entity  string `json:"signal"`
	Value   string `json:"value"`
	Strong  bool   `json:"strong"`
}

func (s *Store) liveVehicle(p *Presence) *LiveVehicle {
	v, ok := s.vehicleCat().vehicles[p.VehicleID]
	if !ok {
		return nil
	}
	return &LiveVehicle{ID: v.ID, Name: v.Name, Display: v.DisplayText(), Kind: v.Kind, Mode: v.Mode, Make: v.Make, Model: v.Model,
		Year: v.Year, Color: v.Color, Icon: v.Icon, Role: p.Role, Since: p.Start, Entity: p.Entity, Value: p.Value, Strong: p.Strong}
}

// ensureVehicleSlugs gives a vehicle made before phase 2 (or restored from a backup that had none) the slug its
// entities will be named by.
func (s *Store) ensureVehicleSlugs() {
	rows, err := s.db.Query(`SELECT id, name, slug FROM vehicles ORDER BY id`)
	if err != nil {
		return
	}
	type row struct {
		id         int64
		name, slug string
	}
	var all []row
	taken := map[string]bool{}
	for rows.Next() {
		var r row
		rows.Scan(&r.id, &r.name, &r.slug)
		all = append(all, r)
		if r.slug != "" {
			taken[r.slug] = true
		}
	}
	rows.Close()
	for _, r := range all {
		if r.slug == "" {
			slug := vehicleSlug(r.name, taken)
			taken[slug] = true
			s.db.Exec(`UPDATE vehicles SET slug = ? WHERE id = ?`, slug, r.id)
		}
	}
}

// vehicleLastKey is the setting that keeps where a vehicle was last left, so a restart does not lose it.
func vehicleLastKey(id int64) string { return "vehicle_last_" + strconv.FormatInt(id, 10) }
