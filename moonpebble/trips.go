package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Trips, as in Dawarich: a named stretch of days for one person, with its
// route, places, countries and day-by-day summary. Moonpebble also suggests
// trips: runs of days spent far from home.

type Trip struct {
	ID      int64  `json:"id"`
	UserID  int64  `json:"user_id"`
	Name    string `json:"name"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
	Notes   string `json:"notes"`
	Created int64  `json:"created"`
}

type TripSummary struct {
	Trip
	DistanceM float64            `json:"distance_m"`
	Days      int                `json:"days"`
	Countries []string           `json:"countries"`
	Cities    []string           `json:"cities"`
	Route     string             `json:"route"` // encoded polyline, thinned
	Modes     map[string]float64 `json:"modes"` // meters per mode
}

type TripDay struct {
	Date      string   `json:"date"`
	DistanceM float64  `json:"distance_m"`
	Places    []string `json:"places"`
	Visits    int      `json:"visits"`
}

type TripPlace struct {
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Visits    int     `json:"visits"`
	DurationS int64   `json:"duration_s"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	First     int64   `json:"first"`
}

func (s *Store) Trips(userID int64) []Trip {
	q := `SELECT id, user_id, name, start, end, notes, created FROM trips`
	var args []any
	if userID != 0 {
		q += ` WHERE user_id = ?`
		args = append(args, userID)
	}
	rows, err := s.db.Query(q+` ORDER BY start DESC`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Trip
	for rows.Next() {
		var t Trip
		rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Start, &t.End, &t.Notes, &t.Created)
		out = append(out, t)
	}
	return out
}

func (s *Store) Trip(id int64) (*Trip, error) {
	var t Trip
	err := s.db.QueryRow(`SELECT id, user_id, name, start, end, notes, created FROM trips WHERE id = ?`, id).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Start, &t.End, &t.Notes, &t.Created)
	if err != nil {
		return nil, fmt.Errorf("no such trip")
	}
	return &t, nil
}

// tripDays walks the trip's local days.
func (s *Server) tripDays(t Trip, u User, loc *time.Location, fn func(day time.Time, d DaySummary)) {
	start := time.Unix(t.Start, 0).In(loc)
	d := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	zones := s.allZones()
	for ; d.Unix() < t.End && d.Before(time.Now()); d = d.AddDate(0, 0, 1) {
		day := cachedUserDay(s.st, u, d, loc, s.cfg.Timeline, zones)
		if t.Start > d.Unix() || t.End < d.AddDate(0, 0, 1).Unix() {
			day = tripSlice(day, t)
		}
		fn(d, day)
	}
}

func (s *Server) stayAddress(e Entry) *Address {
	a, _ := s.geo.Cached(e.Lat, e.Lon)
	return a
}

func (s *Server) summarize(t Trip, detail bool) (TripSummary, []TripDay, []TripPlace) {
	sum := TripSummary{Trip: t, Countries: []string{}, Cities: []string{}, Modes: map[string]float64{}}
	u, err := s.st.User(t.UserID)
	if err != nil {
		return sum, nil, nil
	}
	loc := s.locNow()
	countries, cities := map[string]bool{}, map[string]bool{}
	homeCities := map[string]bool{}
	atHome := s.homeTest(*u, loc, time.Unix(t.Start, 0).In(loc).AddDate(-2, 0, 0))
	t = s.tripWindow(t, *u, loc, atHome)
	sum.Trip = t
	places := map[string]*TripPlace{}
	var days []TripDay
	var route [][3]float64
	var prevEnd int64 = -1
	prevName := ""
	s.tripDays(t, *u, loc, func(day time.Time, d DaySummary) {
		td := TripDay{Date: day.Format("2006-01-02")}
		for _, e := range d.Entries {
			if e.Kind == "move" {
				td.DistanceM += e.DistanceM
				// Every metre in one mode, so "How you moved" adds up to the distance.
				counted := 0.0
				for _, sg := range e.Segments {
					if sg.Mode != "stationary" {
						sum.Modes[sg.Mode] += sg.DistanceM
						counted += sg.DistanceM
					}
				}
				if rest := e.DistanceM - counted; rest >= 1 && len(e.Segments) == 0 {
					sum.Modes[firstNonEmpty(e.Mode, "unknown")] += rest
				}
				prevEnd = -1
				continue
			}
			td.Visits++
			name, kind := placeName(e)
			home := atHome(e)
			if a := s.stayAddress(e); a != nil {
				if a.Country != "" {
					countries[a.Country] = true
				}
				if a.City != "" {
					if home {
						homeCities[a.City] = true
					} else {
						cities[a.City] = true
					}
				}
				if kind == "unknown" {
					name, kind = a.Label, "address"
				}
			}
			// One stay through midnight arrives as two entries: one visit, as on the place page.
			cont := e.Start == day.Unix() && prevEnd == e.Start && prevName == name
			prevEnd, prevName = e.End, name
			if len(td.Places) < 6 && name != "Unknown place" {
				td.Places = append(td.Places, name)
			}
			if home {
				continue // the trip's places are where it went
			}
			p := places[name]
			if p == nil {
				p = &TripPlace{Name: name, Kind: kind, Lat: e.Lat, Lon: e.Lon, First: e.Start}
				places[name] = p
			}
			if !cont {
				p.Visits++
			}
			p.DurationS += e.End - e.Start
		}
		if len(d.Track) > 0 || td.Visits > 0 || td.DistanceM > 0 {
			sum.Days++
		}
		sum.DistanceM += td.DistanceM
		route = append(route, d.Track...)
		days = append(days, td)
	})
	for c := range homeCities {
		delete(cities, c) // where you live is not where you went
	}
	sum.Countries, sum.Cities = sortedKeys(countries), sortedKeys(cities)
	sum.Route = encodePolyline(simplify(route, 200, 250))
	var pl []TripPlace
	for _, p := range places {
		pl = append(pl, *p)
	}
	sort.Slice(pl, func(i, j int) bool { return pl[i].DurationS > pl[j].DurationS })
	if !detail {
		return sum, nil, nil
	}
	return sum, days, pl
}

func (s *Server) locNow() *time.Location {
	if l := s.ha.Location(); l != nil {
		return l
	}
	return s.cfg.Loc
}

// ---- suggestions ----

type TripSuggestion struct {
	SelectedStart int64      `json:"selected_start,omitempty"`
	SelectedEnd   int64      `json:"selected_end,omitempty"`
	Name          string     `json:"name"`
	Names         []string   `json:"names"` // the name above and other ways to say it, to pick from
	Route         string     `json:"route"` // the way it went, as an encoded polyline, to draw before it is added
	Stops         []SuggStop `json:"stops"` // where it stopped, well away from home, to label on that map
	Start         int64      `json:"start"`
	End           int64      `json:"end"`
	Days          int        `json:"days"`
	DistanceM     float64    `json:"distance_m"`
	FarthestKm    float64    `json:"farthest_km"`
}

// SuggStop is a place a suggested trip stopped at.
type SuggStop struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

// home is where the person spends nights: the HA home zone if there is one,
// else their most-stayed place.
func (s *Server) home(u User, loc *time.Location, from time.Time) (float64, float64, bool) {
	for _, z := range s.allZones() {
		if z.ID == "zone.home" || z.inGroup("home") || strings.EqualFold(z.Name, "home") {
			return z.Lat, z.Lon, true
		}
	}
	type acc struct{ lat, lon, dur float64 }
	cells := map[string]*acc{}
	zones := s.allZones()
	// Whole days only: the day cache is keyed by date, and a day built from noon on would be cached as the
	// whole day for Stats and the calendar to read.
	f := from.In(loc)
	for d := time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc); d.Before(time.Now()); d = d.AddDate(0, 0, 7) { // a sample day a week is enough
		for _, e := range cachedUserDay(s.st, u, d, loc, s.cfg.Timeline, zones).Entries {
			if e.Kind == "stay" {
				k := gridKey(e.Lat, e.Lon)
				c := cells[k]
				if c == nil {
					c = &acc{lat: e.Lat, lon: e.Lon}
					cells[k] = c
				}
				c.dur += float64(e.End - e.Start)
			}
		}
	}
	var best *acc
	for _, c := range cells {
		if best == nil || c.dur > best.dur {
			best = c
		}
	}
	if best == nil {
		return 0, 0, false
	}
	return best.lat, best.lon, true
}

// dataDays lists local dates with any points in [from, to). Each fix is put on its own local date: the rows
// are quarter hours (every zone's offset is a whole number of them), turned into dates in Go, so a range
// that crosses a daylight-saving change puts every fix on the right day.
func (s *Server) dataDays(u User, from, to time.Time, loc *time.Location) []time.Time {
	q, args := sourceFilter(`SELECT DISTINCT ts / 900 FROM points WHERE ts >= ? AND ts < ?`, []any{from.Unix(), to.Unix()}, u.AllSources())
	rows, err := s.st.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	seen := map[time.Time]bool{}
	var out []time.Time
	for rows.Next() {
		var n int64
		rows.Scan(&n)
		t := time.Unix(n*900, 0).In(loc)
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func (s *Server) suggestTrips(u User) []TripSuggestion {
	loc := s.locNow()
	now := time.Now().In(loc)
	from := now.AddDate(-2, 0, 0)
	homeLat, homeLon, ok := s.home(u, loc, from)
	if !ok {
		return []TripSuggestion{}
	}
	existing := s.st.Trips(u.ID)
	dismissed := map[string]bool{}
	var dl []string
	json.Unmarshal([]byte(s.st.Setting(fmt.Sprintf("trip_dismissed_%d", u.ID), "[]")), &dl)
	for _, d := range dl {
		dismissed[d] = true
	}
	zones := s.allZones()
	type awayDay struct {
		day      time.Time
		far      float64
		dist     float64
		farStay  Entry
		hasStay  bool
		lastSeen int64
		stays    []Entry // the stops well away from home, for naming the trip
		track    [][3]float64
	}
	var away []awayDay
	makeDay := func(day time.Time, d DaySummary) awayDay {
		ad := awayDay{day: day, dist: d.DistanceM, track: d.Track}
		for _, p := range d.Track {
			ad.far = math.Max(ad.far, haversine(homeLat, homeLon, p[1], p[2]))
		}
		for _, e := range d.Entries {
			if e.Kind != "stay" {
				continue
			}
			if dd := haversine(homeLat, homeLon, e.Lat, e.Lon); !ad.hasStay || dd > haversine(homeLat, homeLon, ad.farStay.Lat, ad.farStay.Lon) {
				ad.farStay, ad.hasStay = e, true
			}
			ad.far = math.Max(ad.far, haversine(homeLat, homeLon, e.Lat, e.Lon))
			if haversine(homeLat, homeLon, e.Lat, e.Lon) > 20000 {
				ad.stays = append(ad.stays, e)
			}
		}
		return ad
	}
	home := s.homeTest(u, loc, from)
	dayData := func(day time.Time) DaySummary { return cachedUserDay(s.st, u, day, loc, s.cfg.Timeline, zones) }
	for _, day := range s.dataDays(u, from, now, loc) {
		ad := makeDay(day, dayData(day))
		if ad.far > 80000 {
			away = append(away, ad)
		}
	}
	var out []TripSuggestion
	for i := 0; i < len(away); {
		j := i
		// A day without data between two away days stays in the trip.
		for j+1 < len(away) && away[j+1].day.Sub(away[j].day) <= 49*time.Hour {
			j++
		}
		run := away[i : j+1]
		start := run[0].day
		end := run[len(run)-1].day.AddDate(0, 0, 1).Add(-time.Second)
		sg := TripSuggestion{Start: start.Unix(), End: end.Unix(), Days: len(run)}
		if len(run) > 1 {
			last := len(run) - 1
			a, b := dayData(start), dayData(run[last].day)
			window := homeWindow(Trip{Start: sg.Start, End: sg.End}, a, b, home)
			sg.SelectedStart, sg.SelectedEnd = sg.Start, sg.End
			sg.Start, sg.End = window.Start, window.End
			run[0] = makeDay(start, tripSlice(a, window))
			run[last] = makeDay(run[last].day, tripSlice(b, window))
		}
		var far awayDay
		for _, a := range run {
			sg.DistanceM += a.dist
			if a.far > far.far {
				far = a
			}
		}
		sg.FarthestKm = math.Round(far.far / 1000)
		var stays []Entry
		for _, a := range run {
			stays = append(stays, a.stays...)
		}
		if len(stays) == 0 && far.hasStay {
			stays = []Entry{far.farStay}
		}
		sg.Names = s.suggestNames(stays, start, end, len(run), now)
		sg.Name = sg.Names[0]
		var route [][3]float64
		for _, a := range run {
			route = append(route, a.track...)
		}
		sg.Route = encodePolyline(simplify(route, 200, 250))
		sg.Stops = s.suggestStops(stays)
		overlaps := false
		for _, t := range existing {
			if t.Start <= sg.End && t.End >= sg.Start {
				overlaps = true
			}
		}
		if !overlaps && !dismissed[start.Format("2006-01-02")] {
			out = append(out, sg)
		}
		i = j + 1
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	if len(out) > 25 {
		out = out[:25]
	}
	if out == nil {
		out = []TripSuggestion{}
	}
	return out
}

// suggestNames names a trip after where it went, and offers other ways to say it. Where comes from the
// addresses of the stops far from home (the city, else the state or country), or the name of a place;
// how it is said from how long it was: a day trip, a weekend, or the place and the dates.
func (s *Server) suggestNames(stays []Entry, start, end time.Time, days int, now time.Time) []string {
	sort.Slice(stays, func(i, j int) bool { return stays[i].Start < stays[j].Start })
	type spot struct {
		name    string
		secs    int64
		country string
		region  string
	}
	var order []string
	by := map[string]*spot{}
	countrySecs, regionSecs := map[string]int64{}, map[string]int64{}
	var countryOrder, regionOrder []string
	var total int64
	for _, e := range stays {
		var name, country, region string
		if a, _ := s.geo.Cached(e.Lat, e.Lon); a != nil {
			name, country, region = firstNonEmpty(a.City, a.State, a.Country), a.Country, a.State
		}
		if name == "" {
			name = e.Place
		}
		if name == "" {
			continue
		}
		sp := by[name]
		if sp == nil {
			sp = &spot{name: name, country: country, region: region}
			by[name] = sp
			order = append(order, name)
		}
		dur := e.End - e.Start
		sp.secs += dur
		total += dur
		if country != "" {
			if _, ok := countrySecs[country]; !ok {
				countryOrder = append(countryOrder, country)
			}
			countrySecs[country] += dur
		}
		if region != "" {
			if _, ok := regionSecs[region]; !ok {
				regionOrder = append(regionOrder, region)
			}
			regionSecs[region] += dur
		}
	}
	// What took the time, most first.
	sort.SliceStable(order, func(i, j int) bool { return by[order[i]].secs > by[order[j]].secs })
	sort.SliceStable(countryOrder, func(i, j int) bool { return countrySecs[countryOrder[i]] > countrySecs[countryOrder[j]] })
	sort.SliceStable(regionOrder, func(i, j int) bool { return regionSecs[regionOrder[i]] > regionSecs[regionOrder[j]] })
	// A part is worth naming when it took at least this share of the time away.
	big := func(secs int64, pct int64) bool { return total > 0 && secs*100 >= total*pct }
	list := func(xs []string) string {
		switch len(xs) {
		case 1:
			return xs[0]
		case 2:
			return xs[0] + " & " + xs[1]
		}
		return strings.Join(xs[:len(xs)-1], ", ") + " & " + xs[len(xs)-1]
	}
	// Where: one or two destinations that took the time. Another country (or two) by name; a place that
	// held most of the trip alone (60%); two places that held most of it; and when it was spread over many, the
	// state or states it was in.
	named := func(names []string, secs func(string) int64, pct int64) []string {
		var out []string
		for _, n := range names {
			if big(secs(n), pct) {
				out = append(out, n)
			}
		}
		return out
	}
	placeSecs := func(n string) int64 { return by[n].secs }
	var where, plain string
	if len(order) > 0 {
		plain = order[0]
	}
	if cs := named(countryOrder, func(n string) int64 { return countrySecs[n] }, 15); len(cs) >= 2 && len(cs) <= 3 {
		where = list(cs)
	} else if len(order) > 0 {
		top := order[0]
		meaningful := named(order, placeSecs, 20)
		regions := named(regionOrder, func(n string) int64 { return regionSecs[n] }, 20)
		switch {
		case len(order) == 1 || big(by[top].secs, 60):
			where = top
		case len(meaningful) == 2:
			where = list(meaningful)
		case len(regions) >= 1 && len(regions) <= 2:
			where = list(regions)
		case len(meaningful) >= 2:
			where = list(meaningful[:2])
		default:
			where = top
		}
	}
	region := ""
	if len(regionOrder) > 0 {
		region = regionOrder[0]
	}
	span := dateSpan(start, end, now)
	month := start.Format("Jan 2006")
	if where == "" {
		return []string{"Trip, " + span, "Trip, " + month}
	}
	weekend := days <= 3 && (start.Weekday() == time.Friday || start.Weekday() == time.Saturday) && (end.Weekday() == time.Sunday || end.Weekday() == time.Monday)
	var primary string
	switch {
	case days == 1:
		primary = "Day trip to " + where
	case weekend:
		primary = "Weekend in " + where
	default:
		primary = where + ", " + span
	}
	cands := []string{primary, where + ", " + span, "Trip to " + where, where}
	if weekend && days > 1 {
		cands = append(cands, "Weekend in "+where)
	}
	// The single busiest place and the state are other ways to say it.
	if plain != "" && plain != where {
		cands = append(cands, plain, plain+", "+span)
	}
	if region != "" && region != where && region != plain {
		cands = append(cands, region, region+", "+span)
	}
	cands = append(cands, "Trip, "+month)
	seen := map[string]bool{}
	out := []string{}
	for _, c := range cands {
		if !seen[c] && len(out) < 6 {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// suggestStops lists where a trip stopped, the places that took most of the time first, one point each.
func (s *Server) suggestStops(stays []Entry) []SuggStop {
	type acc struct {
		SuggStop
		secs int64
	}
	by := map[string]*acc{}
	var order []*acc
	for _, e := range stays {
		name, _, _ := s.entryPlace(e)
		if name == "Unknown place" {
			continue
		}
		a := by[name]
		if a == nil {
			a = &acc{SuggStop: SuggStop{Name: name, Lat: round5(e.Lat), Lon: round5(e.Lon)}}
			by[name] = a
			order = append(order, a)
		}
		a.secs += e.End - e.Start
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].secs > order[j].secs })
	out := []SuggStop{}
	for _, a := range order {
		if len(out) == 12 {
			break
		}
		out = append(out, a.SuggStop)
	}
	return out
}

// dateSpan is "Dec 3", "Dec 3–6" or "Dec 28 – Jan 3", with the year when it is not this one.
func dateSpan(start, end, now time.Time) string {
	year := ""
	if start.Year() != now.Year() || end.Year() != now.Year() {
		year = ", " + strconv.Itoa(end.Year())
		if start.Year() != end.Year() {
			return start.Format("Jan 2, 2006") + " – " + end.Format("Jan 2, 2006")
		}
	}
	switch {
	case start.YearDay() == end.YearDay() && start.Year() == end.Year():
		return start.Format("Jan 2") + year
	case start.Month() == end.Month() && start.Year() == end.Year():
		return start.Format("Jan 2") + "–" + strconv.Itoa(end.Day()) + year
	}
	return start.Format("Jan 2") + " – " + end.Format("Jan 2") + year
}

// ---- HTTP ----

// Reading a trip means reading every one of its days, so what is worked out is kept: a finished trip's
// summary until history changes, and the suggestions for a while. Both are rebuilt on the first request
// after that, and the trips of one list are worked out side by side.
type tripSumEntry struct {
	gen int64
	sum TripSummary
}
type suggEntry struct {
	gen  int64
	key  string
	at   time.Time
	list []TripSuggestion
}

var (
	tripCacheMu sync.Mutex
	tripCache   = map[string]tripSumEntry{}
	suggCache   = map[int64]suggEntry{}
)

// tripSummary is summarize without the detail, remembered for trips that are over.
func (s *Server) tripSummary(t Trip) TripSummary {
	loc := s.locNow()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Unix()
	finished := t.End < today
	// Everything the summary shows is in the key, notes too, so an edit is never answered with the old trip.
	key := fmt.Sprintf("%d|%d|%d|%d|%q|%q|%d|%s", t.ID, t.UserID, t.Start, t.End, t.Name, t.Notes, t.Created, loc)
	gen := historyGen.Load()
	if finished {
		tripCacheMu.Lock()
		e, ok := tripCache[key]
		tripCacheMu.Unlock()
		if ok && e.gen == gen {
			return e.sum
		}
	}
	// The warmer and a visitor asking for the same trip share one computation.
	return tripFlight.do(fmt.Sprintf("%s|%d", key, gen), func() TripSummary {
		sum, _, _ := s.summarize(t, false)
		// A trip read while addresses are still being looked up is missing its countries and cities; do not keep it.
		if finished && s.geo.Pending() == 0 {
			tripCacheMu.Lock()
			if len(tripCache) >= 500 {
				// Make room by dropping entries from an older history first, then any.
				for k, e := range tripCache {
					if e.gen != gen || len(tripCache) >= 500 {
						delete(tripCache, k)
					}
					if len(tripCache) < 450 {
						break
					}
				}
			}
			tripCache[key] = tripSumEntry{gen, sum}
			tripCacheMu.Unlock()
		}
		return sum
	})
}

var tripFlight flightGroup[TripSummary]

func (s *Server) handleTrips(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	trips := s.st.Trips(u.ID)
	out := make([]TripSummary, len(trips))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, t := range trips {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, t Trip) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = s.tripSummary(t)
		}(i, t)
	}
	wg.Wait()
	writeJSON(w, out)
}

func (s *Server) handleTrip(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	t, err := s.st.Trip(id)
	if err != nil {
		httpErr(w, 404, err)
		return
	}
	sum, days, places := s.summarize(*t, true)
	if places == nil {
		places = []TripPlace{}
	}
	writeJSON(w, map[string]any{"trip": sum, "selected": t, "days": days, "places": places})
}

func (s *Server) handleSuggestTrips(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	if d := r.URL.Query().Get("dismiss"); d != "" {
		key := fmt.Sprintf("trip_dismissed_%d", u.ID)
		var list []string
		json.Unmarshal([]byte(s.st.Setting(key, "[]")), &list)
		b, _ := json.Marshal(append(list, d))
		s.st.SetSetting(key, string(b))
	}
	writeJSON(w, s.cachedSuggestions(*u))
}

// cachedSuggestions: looking through two years of days is the slow part of the Trips page, and the answer
// changes slowly. It is kept for a while, and until history, the day or the dismissed list changes.
func (s *Server) cachedSuggestions(u User) []TripSuggestion {
	key := time.Now().In(s.locNow()).Format("2006-01-02") + "|" + s.st.Setting(fmt.Sprintf("trip_dismissed_%d", u.ID), "[]") + "|" + strconv.Itoa(len(s.st.Trips(u.ID)))
	gen := historyGen.Load()
	tripCacheMu.Lock()
	e, ok := suggCache[u.ID]
	tripCacheMu.Unlock()
	if ok && e.gen == gen && e.key == key && time.Since(e.at) < 30*time.Minute {
		return e.list
	}
	list := s.suggestTrips(u)
	at := time.Now()
	if s.geo.Pending() > 0 {
		at = at.Add(-29 * time.Minute) // names wait on addresses: ask again in about a minute
	}
	tripCacheMu.Lock()
	suggCache[u.ID] = suggEntry{gen, key, at, list}
	tripCacheMu.Unlock()
	return list
}

// warmTrips has the Trips page ready before anyone asks: shortly after start, again whenever history has
// changed (an import, an edit, a review), and once an hour in any case (addresses arrive, the day turns).
// It works one trip at a time in the background, so it stays out of the way.
func (s *Server) warmTrips(ctx context.Context) {
	select {
	case <-time.After(20 * time.Second): // let Home Assistant and the time zone arrive first
	case <-ctx.Done():
		return
	}
	hour, minute := time.NewTicker(time.Hour), time.NewTicker(time.Minute)
	defer hour.Stop()
	defer minute.Stop()
	seen := int64(-1)
	for {
		if gen := historyGen.Load(); gen != seen {
			seen = gen
			s.warmDays(ctx) // the stats page reads these days
			s.warmTripsOnce(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-hour.C:
			seen = -1
		case <-minute.C:
		}
	}
}

func (s *Server) warmTripsOnce(ctx context.Context) {
	users, err := s.st.Users()
	if err != nil {
		return
	}
	for _, u := range users {
		for _, t := range s.st.Trips(u.ID) {
			if ctx.Err() != nil {
				return
			}
			s.tripSummary(t)
		}
		if ctx.Err() != nil {
			return
		}
		s.cachedSuggestions(u)
	}
}

// tripSaveMu makes "is there already this trip? if not, add it" one step, so a double click adds one trip.
var tripSaveMu sync.Mutex

func (s *Server) handleSaveTrip(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var ok bool
		if id, ok = pathID(w, r, ""); !ok {
			return
		}
	}
	var t Trip
	if !decodeJSON(w, r, &t, 0) {
		return
	}
	if strings.TrimSpace(t.Name) == "" || t.End <= t.Start {
		httpErr(w, 400, fmt.Errorf("name, start and end required"))
		return
	}
	if _, err := s.st.User(t.UserID); err != nil {
		httpErr(w, 400, fmt.Errorf("no such user"))
		return
	}
	t.Name = strings.TrimSpace(t.Name)
	tripSaveMu.Lock()
	defer tripSaveMu.Unlock()
	if id != 0 {
		t.ID = id
		res, err := s.st.db.Exec(`UPDATE trips SET user_id = ?, name = ?, start = ?, end = ?, notes = ? WHERE id = ?`, t.UserID, t.Name, t.Start, t.End, t.Notes, t.ID)
		if err != nil {
			httpErr(w, 500, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			httpErr(w, 404, fmt.Errorf("no such trip"))
			return
		}
		s.st.db.QueryRow(`SELECT created FROM trips WHERE id = ?`, t.ID).Scan(&t.Created)
	} else {
		// The same person, start and end saved again (a double click, a retried request) is the trip that is
		// already there: it is answered with that one, and nothing is added.
		var have Trip
		err := s.st.db.QueryRow(`SELECT id, user_id, name, start, end, notes, created FROM trips WHERE user_id = ? AND start = ? AND end = ? ORDER BY id LIMIT 1`,
			t.UserID, t.Start, t.End).Scan(&have.ID, &have.UserID, &have.Name, &have.Start, &have.End, &have.Notes, &have.Created)
		if err == nil {
			w.Header().Set("X-Trip-Existing", "1")
			writeJSON(w, have)
			return
		}
		t.Created = time.Now().Unix()
		res, err := s.st.db.Exec(`INSERT INTO trips (user_id, name, start, end, notes, created) VALUES (?,?,?,?,?,?)`, t.UserID, t.Name, t.Start, t.End, t.Notes, t.Created)
		if err != nil {
			httpErr(w, 500, err)
			return
		}
		t.ID, _ = res.LastInsertId()
	}
	writeJSON(w, t)
}

func (s *Server) handleDeleteTrip(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	res, err := s.st.db.Exec(`DELETE FROM trips WHERE id = ?`, id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpErr(w, 404, fmt.Errorf("no such trip"))
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
