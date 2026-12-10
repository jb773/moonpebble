package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Who is driving, as the user says. Phones can say who is in a vehicle but rarely who drives it, and every
// household differs: one car only one person drives, a car a grandparent without Home Assistant drives, a shared
// car where whoever's phone joined Android Auto is at the wheel, a school run on weekday mornings. So the guess is a
// list of rules the user writes per vehicle; the first that fits wins. What the rules leave open falls to the
// built-in guesses (the strong signal, who usually drives it), which the user can turn off.
//
// Order of authority for a leg's seat: the person's own correction, the seat set on the signal, then these rules,
// then the built-in guesses.

const vehicleSeatSchema = `
CREATE TABLE IF NOT EXISTS vehicle_seat_rules (
  id         INTEGER PRIMARY KEY,
  vehicle_id INTEGER NOT NULL,
  pos        INTEGER NOT NULL DEFAULT 0,
  user_id    INTEGER NOT NULL DEFAULT 0, -- whose seat; 0 = anyone
  company    TEXT    NOT NULL DEFAULT 'any',
  with_user  INTEGER NOT NULL DEFAULT 0,
  signal     TEXT    NOT NULL DEFAULT 'any',
  days       TEXT    NOT NULL DEFAULT '',
  from_min   INTEGER NOT NULL DEFAULT 0,
  to_min     INTEGER NOT NULL DEFAULT 0,
  seat       TEXT    NOT NULL DEFAULT 'driver'
);
CREATE INDEX IF NOT EXISTS vehicle_seat_rules_vehicle ON vehicle_seat_rules (vehicle_id, pos);
`

// SeatRule says what seat a person has in a vehicle when every one of its conditions holds. An empty condition
// holds for everything.
type SeatRule struct {
	ID        int64 `json:"id"`
	VehicleID int64 `json:"vehicle_id"`
	// UserID is whose seat this is: 0 for anyone.
	UserID int64 `json:"user_id"`
	// Company: any | alone (nobody else I know of is in it) | together (somebody else is) | with (WithUser is in it too)
	// | without (WithUser is not in it).
	Company  string `json:"company"`
	WithUser int64  `json:"with_user"`
	// Signal: any | strong (their phone is connected the strong way: Android Auto, CarPlay) | weak (it is not).
	Signal string `json:"signal"`
	// Days of the week it applies to (0 is Sunday, as in Go); none = every day. From and To are minutes after local
	// midnight, From to To, running over midnight when To is earlier; the same two means all day.
	Days    []int `json:"days"`
	FromMin int   `json:"from_min"`
	ToMin   int   `json:"to_min"`
	// Seat: driver | passenger | unknown (stop here and say it is not known: "when Gran is along, nobody can tell").
	Seat string `json:"seat"`
}

var (
	seatCompanies = map[string]bool{"any": true, "alone": true, "together": true, "with": true, "without": true}
	seatSignals   = map[string]bool{"any": true, "strong": true, "weak": true}
	seatResults   = map[string]bool{"driver": true, "passenger": true, "unknown": true}
)

func (r *SeatRule) normalize() {
	if r.Company == "" {
		r.Company = "any"
	}
	if r.Signal == "" {
		r.Signal = "any"
	}
	if r.Seat == "" {
		r.Seat = "driver"
	}
	if r.Company != "with" && r.Company != "without" {
		r.WithUser = 0
	}
	seen := map[int]bool{}
	days := []int{}
	for _, d := range r.Days {
		if d >= 0 && d <= 6 && !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	if len(days) == 7 {
		days = []int{} // every day is no condition
	}
	for i := 1; i < len(days); i++ { // few and small: insertion sort keeps them in week order
		for j := i; j > 0 && days[j-1] > days[j]; j-- {
			days[j-1], days[j] = days[j], days[j-1]
		}
	}
	r.Days = days
	if r.FromMin == r.ToMin {
		r.FromMin, r.ToMin = 0, 0
	}
}

func (r SeatRule) validate(n int, userExists func(int64) bool) error {
	if !seatCompanies[r.Company] {
		return fmt.Errorf("seat rule %d: unknown company %q", n, r.Company)
	}
	if !seatSignals[r.Signal] {
		return fmt.Errorf("seat rule %d: unknown signal %q", n, r.Signal)
	}
	if !seatResults[r.Seat] {
		return fmt.Errorf("seat rule %d: the seat is driver, passenger or not known", n)
	}
	if r.UserID != 0 && !userExists(r.UserID) {
		return fmt.Errorf("seat rule %d: pick a person who exists", n)
	}
	if (r.Company == "with" || r.Company == "without") && (r.WithUser == 0 || !userExists(r.WithUser)) {
		return fmt.Errorf("seat rule %d: pick who else it is about", n)
	}
	if r.FromMin < 0 || r.FromMin > 1439 || r.ToMin < 0 || r.ToMin > 1439 {
		return fmt.Errorf("seat rule %d: the time of day is 00:00 to 23:59", n)
	}
	return nil
}

// seatCtx is when the seat is asked about: the start of the leg, or now, in the household's time zone.
type seatCtx struct {
	at  int64
	loc *time.Location
}

// when is the condition on days and hours met? Without a time (zero) a rule with such a condition cannot match.
func (r SeatRule) timeFits(c seatCtx) bool {
	if len(r.Days) == 0 && r.FromMin == r.ToMin {
		return true
	}
	if c.at == 0 {
		return false
	}
	loc := c.loc
	if loc == nil {
		loc = time.Local
	}
	t := time.Unix(c.at, 0).In(loc)
	min := t.Hour()*60 + t.Minute()
	if r.FromMin != r.ToMin {
		if r.FromMin < r.ToMin {
			if min < r.FromMin || min >= r.ToMin {
				return false
			}
		} else if min < r.FromMin && min >= r.ToMin { // over midnight
			return false
		}
	}
	if len(r.Days) == 0 {
		return true
	}
	// The weekday a rule over midnight started on is the one the user thought of: 23:00 to 02:00 on Friday covers
	// early Saturday.
	day := t.Weekday()
	if r.FromMin > r.ToMin && min < r.ToMin {
		day = (day + 6) % 7
	}
	for _, d := range r.Days {
		if time.Weekday(d) == day {
			return true
		}
	}
	return false
}

func (r SeatRule) matches(self seatPerson, others []seatPerson, c seatCtx) bool {
	if r.UserID != 0 && r.UserID != self.user {
		return false
	}
	switch r.Signal {
	case "strong":
		if !self.strong {
			return false
		}
	case "weak":
		if self.strong {
			return false
		}
	}
	has := func(id int64) bool {
		for _, o := range others {
			if o.user == id {
				return true
			}
		}
		return false
	}
	switch r.Company {
	case "alone":
		if len(others) > 0 {
			return false
		}
	case "together":
		if len(others) == 0 {
			return false
		}
	case "with":
		if !has(r.WithUser) {
			return false
		}
	case "without":
		if has(r.WithUser) {
			return false
		}
	}
	return r.timeFits(c)
}

// settleSeatAt says what seat self has in the vehicle, and why ("" and a reason when it cannot be told). The reasons
// are short codes the page words: signal, rule:N, strong, usually, alone, unsure, off.
func (c *vehicleCatalog) settleSeatAt(vehicle int64, self seatPerson, others []seatPerson, ctx seatCtx) (seat, why string) {
	v := c.vehicles[vehicle]
	for i, r := range v.SeatRules {
		if !r.matches(self, others, ctx) {
			continue
		}
		why = "rule:" + strconv.Itoa(i+1)
		if r.Seat == "driver" || r.Seat == "passenger" {
			return r.Seat, why
		}
		return "", why
	}
	if v.NoSeatGuess {
		return "", "off"
	}
	all := append([]seatPerson{self}, others...)
	if len(others) == 0 {
		switch c.usually(vehicle, self.user) {
		case "drives":
			return "driver", "alone"
		case "rides":
			return "passenger", "alone"
		}
		return "", "unsure"
	}
	pick := func(match func(seatPerson) bool) (int64, bool) {
		var who int64
		n := 0
		for _, p := range all {
			if match(p) {
				who, n = p.user, n+1
			}
		}
		return who, n == 1
	}
	byStrong := func() (int64, bool) { return pick(func(p seatPerson) bool { return p.strong }) }
	byUsual := func() (int64, bool) {
		return pick(func(p seatPerson) bool { return c.usually(vehicle, p.user) == "drives" })
	}
	steps := []struct {
		by   string
		find func() (int64, bool)
	}{{"strong", byStrong}, {"usually", byUsual}}
	if v.UsualFirst {
		steps[0], steps[1] = steps[1], steps[0]
	}
	var who int64
	var ok bool
	by := ""
	for _, st := range steps {
		if who, ok = st.find(); ok {
			by = st.by
			break
		}
	}
	switch {
	case !ok:
		return "", "unsure"
	case who == self.user:
		return "driver", by
	}
	return "passenger", by
}

// settleSeat is settleSeatAt without a time or a reason, for what only wants the seat.
func (c *vehicleCatalog) settleSeat(vehicle int64, self seatPerson, others []seatPerson) string {
	seat, _ := c.settleSeatAt(vehicle, self, others, seatCtx{})
	return seat
}

// ---------------------------------------------------------------- store

func (s *Store) loadSeatRules(out []Vehicle, idx map[int64]int) error {
	rows, err := s.db.Query(`SELECT id, vehicle_id, user_id, company, with_user, signal, days, from_min, to_min, seat FROM vehicle_seat_rules ORDER BY vehicle_id, pos, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r SeatRule
		var days string
		if err := rows.Scan(&r.ID, &r.VehicleID, &r.UserID, &r.Company, &r.WithUser, &r.Signal, &days, &r.FromMin, &r.ToMin, &r.Seat); err != nil {
			return err
		}
		r.Days = []int{}
		for _, f := range strings.Split(days, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
				r.Days = append(r.Days, n)
			}
		}
		if i, ok := idx[r.VehicleID]; ok {
			out[i].SeatRules = append(out[i].SeatRules, r)
		}
	}
	return rows.Err()
}

func daysText(days []int) string {
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ",")
}
