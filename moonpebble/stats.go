package main

import (
	"context"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Stats & insights: a lighter take on Dawarich's stats and insights pages.
// One person, all their years or just one: distance by month, a calendar of active days, how
// they moved, where they spent time, countries and cities, and a few records.

type StatsPlace struct {
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Visits    int     `json:"visits"`
	DurationS int64   `json:"duration_s"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Group     string  `json:"group,omitempty"`
}

func placeBefore(a, b StatsPlace) bool {
	if a.DurationS != b.DurationS {
		return a.DurationS > b.DurationS
	}
	return a.Name < b.Name
}

// StatsGroup adds up the places of one group (every "Work" office, both homes)
// and keeps each place's own share, so you see "at work" and which office.
type StatsGroup struct {
	Name      string       `json:"name"`
	Visits    int          `json:"visits"`
	DurationS int64        `json:"duration_s"`
	Places    []StatsPlace `json:"places"`
}

type StatsMonth struct {
	DistanceM float64 `json:"distance_m"`
	Days      int     `json:"days"`
	Visits    int     `json:"visits"`
	MovingS   int64   `json:"moving_s"`
}

// StatsYear is one year of an all-time view.
type StatsYear struct {
	Year      int     `json:"year"`
	DistanceM float64 `json:"distance_m"`
	Days      int     `json:"days"`
	Visits    int     `json:"visits"`
	MovingS   int64   `json:"moving_s"`
}

type StatsMode struct {
	Mode      string  `json:"mode"`
	DistanceM float64 `json:"distance_m"`
	DurationS int64   `json:"duration_s"`
	Trips     int     `json:"trips"`
}

// StatsVehicleSeat is what a person did in a vehicle as driver, passenger, or in a seat nobody knows.
type StatsVehicleSeat struct {
	DistanceM float64 `json:"distance_m"`
	DurationS int64   `json:"duration_s"`
	Journeys  int     `json:"journeys"`
}

// StatsVehicle is one vehicle's share of the person's moving. Legs in "another vehicle" (a rental, a friend's car)
// all count under one row, Other.
type StatsVehicle struct {
	ID        int64                       `json:"id"` // -1 for the Other row
	Name      string                      `json:"name"`
	Display   string                      `json:"display"`
	Kind      string                      `json:"kind,omitempty"`
	Mode      string                      `json:"mode,omitempty"`
	Icon      string                      `json:"icon,omitempty"`
	Other     bool                        `json:"other,omitempty"`
	Archived  bool                        `json:"archived,omitempty"`
	DistanceM float64                     `json:"distance_m"`
	DurationS int64                       `json:"duration_s"`
	Journeys  int                         `json:"journeys"`
	Seats     map[string]StatsVehicleSeat `json:"seats"` // driver | passenger | unknown
}

type StatsCount struct {
	Name    string `json:"name"`
	Country string `json:"country,omitempty"`
	Days    int    `json:"days"`
}

type StatsRecord struct {
	Label string  `json:"label"`
	Date  string  `json:"date"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	Note  string  `json:"note,omitempty"`
}

type Stats struct {
	Years       []int              `json:"years"`
	Year        int                `json:"year"`
	Totals      map[string]float64 `json:"totals"`
	Months      [12]StatsMonth     `json:"months"`
	ByYear      []StatsYear        `json:"by_year"` // every year with data, oldest first
	Range       string             `json:"range"`   // "all" or the year
	Days        map[string]float64 `json:"days"`    // date -> meters
	Modes       []StatsMode        `json:"modes"`
	Vehicles    []StatsVehicle     `json:"vehicles"`
	Places      []StatsPlace       `json:"places"`
	OtherPlaces []StatsPlace       `json:"other_places,omitempty"`
	Groups      []StatsGroup       `json:"groups"`
	Country     []StatsCount       `json:"countries"`
	Cities      []StatsCount       `json:"cities"`
	Records     []StatsRecord      `json:"records"`
	Shares      map[string]int64   `json:"time_shares"` // home, work, other, moving, untracked seconds
	Pending     int                `json:"geocoding_pending"`
	Stale       bool               `json:"stale,omitempty"` // served from the last answer; a fresh one is being worked out
}

func (s *Server) years(u User) []int {
	// Bounds is a few index steps; MIN and MAX together over several sources read the whole index.
	lo, hi := s.st.Bounds(u.AllSources())
	if lo == 0 && hi == 0 {
		return []int{}
	}
	loc := s.locNow()
	var out []int
	for y := time.Unix(hi, 0).In(loc).Year(); y >= time.Unix(lo, 0).In(loc).Year(); y-- {
		out = append(out, y)
	}
	return out
}

func (s *Server) computeStats(u User, year int) Stats {
	loc := s.locNow()
	st := Stats{Years: s.years(u), Year: year, Totals: map[string]float64{}, Days: map[string]float64{}, Shares: map[string]int64{}}
	from := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	to := from.AddDate(1, 0, 0)
	// Year 0 is all time: from the first year with data to the end of the last.
	if year == 0 {
		st.Range = "all"
		if n := len(st.Years); n > 0 {
			from = time.Date(st.Years[n-1], 1, 1, 0, 0, 0, 0, loc)
			to = time.Date(st.Years[0]+1, 1, 1, 0, 0, 0, 0, loc)
		} else {
			from = time.Date(time.Now().In(loc).Year(), 1, 1, 0, 0, 0, 0, loc)
			to = from.AddDate(1, 0, 0)
		}
	} else {
		st.Range = strconv.Itoa(year)
	}
	yearAgg := map[int]*StatsYear{}
	homeLat, homeLon, hasHome := s.home(u, loc, from)
	zones := s.allZones()
	// With a Home (or Work) group, "at home" means any place in it, so two homes count together.
	// Without one, the old rule applies: near the home zone, or the most-stayed place.
	homeGroup, workGroup := false, false
	for _, z := range zones {
		homeGroup = homeGroup || z.inGroup("home")
		workGroup = workGroup || z.inGroup("work")
	}
	groupAgg := map[string]*StatsGroup{}
	groupPlaces := map[string]map[string]*StatsPlace{}
	modes := map[string]*StatsMode{}
	vehicles := newStatsVehicles(s.st.vehicleCat())
	places := map[string]*StatsPlace{}
	manual := map[string]StatsPlace{}
	for _, z := range zones {
		if z.Origin == "user" {
			manual[z.Name] = StatsPlace{Name: z.Name, Kind: "place", Lat: z.Lat, Lon: z.Lon, Group: z.Group}
		}
	}
	countries, cities := map[string]map[string]bool{}, map[string]map[string]int64{}
	cityCountry := map[string]string{}
	var longestDay, longestTrip StatsRecord
	mostPlaces := StatsRecord{Label: "Most places in a day", Unit: "places"}
	days := s.dataDays(u, from, to, loc)
	s.prefetchDays(context.Background(), u, days, loc, zones, min(4, runtime.NumCPU())) // cold days in parallel
	for _, day := range days {
		d := cachedUserDay(s.st, u, day, loc, s.cfg.Timeline, zones)
		date := day.Format("2006-01-02")
		m := &st.Months[int(day.Month())-1]
		if len(d.Track) == 0 && len(d.Entries) == 0 {
			continue
		}
		ya := yearAgg[day.Year()]
		if ya == nil {
			ya = &StatsYear{Year: day.Year()}
			yearAgg[day.Year()] = ya
		}
		ya.Days++
		ya.DistanceM += d.DistanceM
		m.Days++
		m.DistanceM += d.DistanceM
		st.Days[date] = d.DistanceM
		if d.DistanceM > longestDay.Value {
			longestDay = StatsRecord{Label: "Longest day", Date: date, Value: d.DistanceM, Unit: "m"}
		}
		visits := 0
		// Distance and the journey belong to departure. Time shares follow
		// the clock so the continuation isn't also counted as untracked.
		midnight := day.AddDate(0, 0, 1).Unix()
		tracked := max(int64(0), d.FlightUntil-day.Unix())
		m.MovingS += tracked
		ya.MovingS += tracked
		st.Shares["moving"] += tracked
		for _, e := range d.Entries {
			seconds := min(e.End, midnight) - e.Start
			tracked += seconds
			if e.Kind == "move" {
				m.MovingS += seconds
				ya.MovingS += seconds
				st.Shares["moving"] += seconds
				if e.DistanceM > longestTrip.Value {
					longestTrip = StatsRecord{Label: "Longest trip", Date: date, Value: e.DistanceM, Unit: "m", Note: e.Mode}
				}
				for _, sg := range e.Segments {
					if sg.Mode == "stationary" {
						continue
					}
					sm := modes[sg.Mode]
					if sm == nil {
						sm = &StatsMode{Mode: sg.Mode}
						modes[sg.Mode] = sm
					}
					sm.DistanceM += sg.DistanceM
					sm.DurationS += sg.End - sg.Start
				}
				if sm := modes[e.Mode]; sm != nil {
					sm.Trips++
				}
				vehicles.add(e.Segments)
				continue
			}
			visits++
			name, kind := placeName(e)
			a, pending := s.geo.Cached(e.Lat, e.Lon)
			if pending {
				st.Pending++
			}
			if a != nil {
				if kind == "unknown" {
					name, kind = a.Label, "address"
				}
				if a.Country != "" {
					if countries[a.Country] == nil {
						countries[a.Country] = map[string]bool{}
					}
					countries[a.Country][date] = true
				}
				if a.City != "" {
					if cities[a.City] == nil {
						cities[a.City] = map[string]int64{}
					}
					cities[a.City][date] += e.End - e.Start
					cityCountry[a.City] = a.Country
				}
			}
			atHome := hasHome && haversine(homeLat, homeLon, e.Lat, e.Lon) < 150
			if homeGroup {
				atHome = strings.EqualFold(e.Group, "home")
			} else if atHome && kind == "address" && e.Place == "" {
				// With no Home place, stops at home are known by their address, and the geocoder's nearest
				// house moves with the GPS: one home became "17235" and "17231 Westmill Lane". Within the
				// home's 150 m they are all called what home's own spot is called.
				if ha, _ := s.geo.Cached(homeLat, homeLon); ha != nil {
					name = ha.Label
				}
			}
			switch {
			case atHome:
				st.Shares["home"] += e.End - e.Start
			case workGroup && strings.EqualFold(e.Group, "work"):
				st.Shares["work"] += e.End - e.Start
			default:
				st.Shares["other"] += e.End - e.Start
			}
			if name == "Unknown place" {
				continue
			}
			if e.PlaceCorrected && e.ZoneID == "" {
				manual[name] = StatsPlace{Name: name, Kind: kind, Lat: e.Lat, Lon: e.Lon}
			}
			p := places[name]
			if p == nil {
				p = &StatsPlace{Name: name, Kind: kind, Lat: e.Lat, Lon: e.Lon}
				places[name] = p
			}
			p.Visits++
			p.DurationS += e.End - e.Start
			if e.Group != "" {
				p.Group = e.Group
				key := strings.ToLower(e.Group)
				g := groupAgg[key]
				if g == nil {
					g = &StatsGroup{Name: e.Group}
					groupAgg[key] = g
					groupPlaces[key] = map[string]*StatsPlace{}
				}
				g.Visits++
				g.DurationS += e.End - e.Start
				gp := groupPlaces[key][name]
				if gp == nil {
					gp = &StatsPlace{Name: name, Kind: kind, Lat: e.Lat, Lon: e.Lon, Group: e.Group}
					groupPlaces[key][name] = gp
				}
				gp.Visits++
				gp.DurationS += e.End - e.Start
			}
		}
		m.Visits += visits
		ya.Visits += visits
		if float64(visits) > mostPlaces.Value {
			mostPlaces.Value, mostPlaces.Date = float64(visits), date
		}
		end := day.AddDate(0, 0, 1)
		if end.After(time.Now()) {
			end = time.Now()
		}
		if gap := int64(end.Sub(day).Seconds()) - tracked; gap > 0 {
			st.Shares["untracked"] += gap
		}
	}
	for _, sm := range modes {
		st.Modes = append(st.Modes, *sm)
	}
	sort.Slice(st.Modes, func(i, j int) bool { return st.Modes[i].DistanceM > st.Modes[j].DistanceM })
	st.Vehicles = vehicles.list()
	for _, p := range places {
		st.Places = append(st.Places, *p)
	}
	sort.Slice(st.Places, func(i, j int) bool { return placeBefore(st.Places[i], st.Places[j]) })
	for key, g := range groupAgg {
		for _, gp := range groupPlaces[key] {
			g.Places = append(g.Places, *gp)
		}
		sort.Slice(g.Places, func(i, j int) bool { return g.Places[i].DurationS > g.Places[j].DurationS })
		st.Groups = append(st.Groups, *g)
	}
	sort.Slice(st.Groups, func(i, j int) bool { return st.Groups[i].DurationS > st.Groups[j].DurationS })
	if st.Groups == nil {
		st.Groups = []StatsGroup{}
	}
	st.Totals["places"] = float64(len(st.Places))
	if len(st.Places) > 20 {
		st.Places = st.Places[:20]
	}
	// Keep the ranking and visited totals intact. Show manually named places
	// outside the ranking, including saved places with no visits this period.
	for _, p := range st.Places {
		delete(manual, p.Name)
	}
	for name, p := range manual {
		if visited := places[name]; visited != nil {
			p = *visited
		}
		st.OtherPlaces = append(st.OtherPlaces, p)
	}
	sort.Slice(st.OtherPlaces, func(i, j int) bool { return placeBefore(st.OtherPlaces[i], st.OtherPlaces[j]) })
	for y := range yearAgg {
		st.ByYear = append(st.ByYear, *yearAgg[y])
	}
	sort.Slice(st.ByYear, func(i, j int) bool { return st.ByYear[i].Year < st.ByYear[j].Year })
	if st.ByYear == nil {
		st.ByYear = []StatsYear{}
	}
	for name, days := range countries {
		st.Country = append(st.Country, StatsCount{Name: name, Days: len(days)})
	}
	sort.Slice(st.Country, func(i, j int) bool { return st.Country[i].Days > st.Country[j].Days })
	for name, days := range cities {
		n := 0
		for _, secs := range days {
			if secs >= s.cfg.CityMinSec {
				n++
			}
		}
		if n > 0 {
			st.Cities = append(st.Cities, StatsCount{Name: name, Country: cityCountry[name], Days: n})
		}
	}
	sort.Slice(st.Cities, func(i, j int) bool {
		if st.Cities[i].Days != st.Cities[j].Days {
			return st.Cities[i].Days > st.Cities[j].Days
		}
		return st.Cities[i].Name < st.Cities[j].Name
	})
	for _, m := range st.Months {
		st.Totals["distance_m"] += m.DistanceM
		st.Totals["days"] += float64(m.Days)
		st.Totals["visits"] += float64(m.Visits)
		st.Totals["moving_s"] += float64(m.MovingS)
	}
	st.Totals["countries"] = float64(len(st.Country))
	st.Totals["cities"] = float64(len(st.Cities))
	trips := 0
	for _, t := range s.st.Trips(u.ID) {
		if t.Start < to.Unix() && t.End >= from.Unix() {
			trips++
		}
	}
	st.Totals["trips"] = float64(trips)
	for _, r := range []StatsRecord{longestDay, longestTrip, mostPlaces} {
		if r.Value > 0 {
			st.Records = append(st.Records, r)
		}
	}
	if st.Modes == nil {
		st.Modes = []StatsMode{}
	}
	if st.Vehicles == nil {
		st.Vehicles = []StatsVehicle{}
	}
	if st.Places == nil {
		st.Places = []StatsPlace{}
	}
	if st.Country == nil {
		st.Country = []StatsCount{}
	}
	if st.Cities == nil {
		st.Cities = []StatsCount{}
	}
	if st.Records == nil {
		st.Records = []StatsRecord{}
	}
	return st
}

// statsVehicles adds up each vehicle's share of the journeys, from the legs that have one.
type statsVehicles struct {
	cat *vehicleCatalog
	by  map[int64]*StatsVehicle
}

func newStatsVehicles(cat *vehicleCatalog) *statsVehicles {
	return &statsVehicles{cat: cat, by: map[int64]*StatsVehicle{}}
}

// add counts one journey's legs. A journey counts once for each vehicle (and seat) it had a leg in.
func (sv *statsVehicles) add(segs []Segment) {
	type key struct {
		id   int64
		seat string
	}
	counted := map[int64]bool{}
	countedSeat := map[key]bool{}
	for _, sg := range segs {
		if sg.Vehicle == 0 || sg.Mode == "stationary" {
			continue
		}
		id := sg.Vehicle
		if _, ok := sv.cat.vehicles[id]; !ok {
			id = otherVehicleID // a vehicle that is gone is no more than "another vehicle" now
		}
		a := sv.by[id]
		if a == nil {
			a = &StatsVehicle{ID: id, Seats: map[string]StatsVehicleSeat{}}
			if id == otherVehicleID {
				a.Name, a.Display, a.Other = "Other vehicles", "Other vehicles", true
			} else {
				v := sv.cat.vehicles[id]
				a.Name, a.Display, a.Kind, a.Mode, a.Icon, a.Archived = v.Name, v.DisplayText(), v.Kind, v.Mode, v.Icon, v.Archived
			}
			sv.by[id] = a
		}
		seat := sg.VehicleRole
		if seat == "" {
			seat = "unknown"
		}
		d := sg.End - sg.Start
		a.DistanceM += sg.DistanceM
		a.DurationS += d
		s := a.Seats[seat]
		s.DistanceM += sg.DistanceM
		s.DurationS += d
		if !countedSeat[key{id, seat}] {
			countedSeat[key{id, seat}] = true
			s.Journeys++
		}
		a.Seats[seat] = s
		if !counted[id] {
			counted[id] = true
			a.Journeys++
		}
	}
}

func (sv *statsVehicles) list() []StatsVehicle {
	out := make([]StatsVehicle, 0, len(sv.by))
	for _, a := range sv.by {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Other != out[j].Other {
			return !out[i].Other // the Other row is last
		}
		if out[i].DistanceM != out[j].DistanceM {
			return out[i].DistanceM > out[j].DistanceM
		}
		return out[i].ID < out[j].ID
	})
	return out
}
