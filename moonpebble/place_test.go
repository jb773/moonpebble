package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPlaceDetailAndAllTimeStats(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "Home")
	st.AddPlaceIn("Downtown office", 52.5450, 13.3600, 80, "user", "Work")
	in, _ := st.NewInserter()
	for _, day := range []time.Time{time.Date(2025, 12, 29, 0, 0, 0, 0, loc), time.Date(2026, 5, 4, 0, 0, 0, 0, loc), time.Date(2026, 5, 5, 0, 0, 0, 0, loc)} {
		for _, p := range sampleDay(day) {
			in.Add(p)
		}
	}
	in.Close()
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	// All time is the default and spans both years; one year narrows it.
	var all, y26 Stats
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/stats?user=%d", uid)), &all)
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/stats?user=%d&year=2026", uid)), &y26)
	if all.Range != "all" || len(all.ByYear) != 2 || all.ByYear[0].Year != 2025 {
		t.Fatalf("all time: range %q by_year %+v", all.Range, all.ByYear)
	}
	if y26.Range != "2026" || y26.Totals["days"] != 2 || all.Totals["days"] != 3 {
		t.Fatalf("days: all %v, 2026 %v", all.Totals["days"], y26.Totals["days"])
	}

	// A group, then one place of it, then a narrower range.
	var g, p, none PlaceDetail
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&group=Work", uid)), &g)
	if !g.IsGroup || g.Visits != 3 || g.Days != 3 || g.DurationS <= 0 || g.AvgS*3 > g.DurationS+3 || len(g.Spots) != 1 || len(g.List) != 3 {
		t.Fatalf("group: %+v", g)
	}
	if g.List[0].Start < g.List[1].Start || g.First == 0 || g.Last <= g.First {
		t.Fatalf("list order or span: %+v", g.List)
	}
	var heat int64
	for _, row := range g.Heat {
		for _, v := range row {
			heat += v
		}
	}
	if heat != g.DurationS {
		t.Fatalf("heat %d != duration %d", heat, g.DurationS)
	}
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=downtown+office&from=2026-01-01&to=2026-12-31", uid)), &p)
	if p.IsGroup || p.Visits != 2 || p.Group != "Work" || p.From != "2026-01-01" || p.To != "2026-12-31" || p.Granularity != "month" {
		t.Fatalf("place in 2026: %+v", p)
	}
	var visits int
	for _, b := range p.Buckets {
		visits += b.Visits
	}
	if visits != 2 {
		t.Fatalf("buckets: %+v", p.Buckets)
	}
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=Downtown+office&from=2026-05-04&to=2026-05-04", uid)), &none)
	if none.Visits != 1 || none.Granularity != "day" || len(none.Buckets) != 1 {
		t.Fatalf("one day: %+v", none)
	}
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=Nowhere", uid)), &none)
	if none.Visits != 0 || none.List == nil || none.Buckets == nil {
		t.Fatalf("no visits should still give empty lists: %+v", none)
	}
}

func TestCountryAndCityPages(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "Home")
	st.AddPlaceIn("Downtown office", 52.5450, 13.3600, 80, "user", "Work")
	in, _ := st.NewInserter()
	// Two runs: three days in May, and a day in July.
	for _, day := range []time.Time{time.Date(2026, 5, 4, 0, 0, 0, 0, loc), time.Date(2026, 5, 5, 0, 0, 0, 0, loc), time.Date(2026, 5, 6, 0, 0, 0, 0, loc), time.Date(2026, 7, 20, 0, 0, 0, 0, loc)} {
		for _, p := range sampleDay(day) {
			in.Add(p)
		}
	}
	in.Close()
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km", Geocoder: "photon", GeocoderURL: "http://127.0.0.1:1"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, NewGeocoder(cfg, st)))
	defer srv.Close()

	// Every stop of those days is in Berlin, as far as the address cache knows.
	for _, d := range []string{"2026-05-04", "2026-05-05", "2026-05-06", "2026-07-20"} {
		var day DaySummary
		json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/day?date=%s&user=%d&tz=Europe/Berlin", d, uid)), &day)
		for _, e := range day.Entries {
			if e.Kind == "stay" {
				st.db.Exec(`INSERT OR REPLACE INTO geocache (key, data, fetched) VALUES (?,?,?)`, gridKey(e.Lat, e.Lon),
					`{"label":"Somewhere","city":"Berlin","country":"Germany","cc":"de"}`, time.Now().Unix())
			}
		}
	}

	var c, ci, none PlaceDetail
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&country=germany", uid)), &c)
	if c.Kind != "country" || c.Name != "Germany" || c.Visits == 0 || c.Days != 4 || len(c.Cities) != 1 || c.Cities[0].Name != "Berlin" || len(c.Spots) < 2 {
		t.Fatalf("country: %+v", c)
	}
	if len(c.Stints) != 2 || c.Stints[0].From != "2026-07-20" || c.Stints[1].Days != 3 || c.Stints[1].From != "2026-05-04" || c.Stints[1].To != "2026-05-06" || len(c.Stints[1].Places) == 0 {
		t.Fatalf("stints: %+v", c.Stints)
	}
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&city=Berlin&from=2026-05-01&to=2026-05-31", uid)), &ci)
	if ci.Kind != "city" || ci.Country != "Germany" || ci.Days != 3 || len(ci.Stints) != 1 {
		t.Fatalf("city: %+v", ci)
	}
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&country=France", uid)), &none)
	if none.Visits != 0 || none.Stints == nil || none.Cities == nil {
		t.Fatalf("empty country: %+v", none)
	}
}

func TestTripListIsKeptAndStaysCurrent(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	in, _ := st.NewInserter()
	for d := 0; d < 3; d++ {
		for _, p := range sampleDay(time.Date(2026, 5, 4+d, 0, 0, 0, 0, loc)) {
			in.Add(p)
		}
	}
	in.Close()
	for _, name := range []string{"May", "Again"} {
		st.db.Exec(`INSERT INTO trips (user_id, name, start, end, notes, created) VALUES (?,?,?,?,?,?)`, uid, name,
			time.Date(2026, 5, 4, 0, 0, 0, 0, loc).Unix(), time.Date(2026, 5, 6, 23, 59, 0, 0, loc).Unix(), "", 1)
	}
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()
	url := srv.URL + fmt.Sprintf("/api/trips?user=%d", uid)
	var first, again []TripSummary
	json.Unmarshal(get(t, url), &first)
	json.Unmarshal(get(t, url), &again) // from the kept summaries
	if len(first) != 2 || first[0].Days != 3 || first[0].DistanceM <= 0 {
		t.Fatalf("trips: %+v", first)
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Fatalf("kept summary differs:\n%s\n%s", a, b)
	}
	// Renaming a trip is not served from the old summary, and history changing makes them be worked out again.
	st.db.Exec(`UPDATE trips SET name = 'Renamed' WHERE name = 'May'`)
	json.Unmarshal(get(t, url), &again)
	var names []string
	for _, s := range again {
		names = append(names, s.Name)
	}
	if fmt.Sprint(names) != "[Again Renamed]" && fmt.Sprint(names) != "[Renamed Again]" {
		t.Fatalf("names after rename: %v", names)
	}
	invalidateHistory()
	json.Unmarshal(get(t, url), &again)
	if len(again) != 2 || again[0].Days != 3 {
		t.Fatalf("after history changed: %+v", again)
	}
	// Suggestions answer twice the same.
	var s1, s2 []TripSuggestion
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/trips/suggest?user=%d", uid)), &s1)
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/trips/suggest?user=%d", uid)), &s2)
	if len(s1) != len(s2) {
		t.Fatalf("suggestions differ: %v %v", s1, s2)
	}
}

func TestWarmingFillsTheTripCaches(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	in, _ := st.NewInserter()
	for _, p := range sampleDay(time.Date(2026, 5, 4, 0, 0, 0, 0, loc)) {
		in.Add(p)
	}
	in.Close()
	st.db.Exec(`INSERT INTO trips (user_id, name, start, end, notes, created) VALUES (?,?,?,?,?,?)`, uid, "One day",
		time.Date(2026, 5, 4, 0, 0, 0, 0, loc).Unix(), time.Date(2026, 5, 5, 0, 0, 0, 0, loc).Unix(), "", 1)
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	tripCacheMu.Lock()
	tripCache, suggCache = map[string]tripSumEntry{}, map[int64]suggEntry{}
	tripCacheMu.Unlock()
	s.warmTripsOnce(context.Background())
	tripCacheMu.Lock()
	n, m := len(tripCache), len(suggCache)
	tripCacheMu.Unlock()
	if n != 1 || m != 1 {
		t.Fatalf("after warming: %d trip summaries, %d suggestion lists", n, m)
	}
	// A trip that ends at midnight is one day, not two.
	for _, tr := range s.st.Trips(uid) {
		if sum := s.tripSummary(tr); sum.Days != 1 {
			t.Fatalf("a one-day trip counted %d days", sum.Days)
		}
	}
}

func TestTripSuggestionNames(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "mi"}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	at := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, loc) }
	stay := func(place string, h int64) Entry {
		return Entry{Kind: "stay", Place: place, Start: h * 3600, End: h*3600 + 3600*5}
	}
	first := func(names []string) string { return names[0] }
	has := func(names []string, want string) bool {
		for _, n := range names {
			if n == want {
				return true
			}
		}
		return false
	}

	day := s.suggestNames([]Entry{stay("Wilmington", 1)}, at(12, 5), at(12, 5).Add(24*time.Hour-time.Second), 1, now)
	if first(day) != "Day trip to Wilmington" || !has(day, "Wilmington, Dec 5") {
		t.Fatalf("day trip: %v", day)
	}
	weekend := s.suggestNames([]Entry{stay("Asheville", 1)}, at(12, 4), at(12, 6).Add(24*time.Hour-time.Second), 3, now)
	if first(weekend) != "Weekend in Asheville" || !has(weekend, "Asheville, Dec 4–6") || !has(weekend, "Trip to Asheville") {
		t.Fatalf("weekend: %v", weekend)
	}
	two := s.suggestNames([]Entry{stay("Asheville", 1), stay("Boone", 30)}, at(12, 7), at(12, 11).Add(24*time.Hour-time.Second), 5, now)
	if first(two) != "Asheville & Boone, Dec 7–11" {
		t.Fatalf("two places: %v", two)
	}
	// Evenly spread over many places with nothing to say where: the two busiest, never "and 13 more".
	many := s.suggestNames([]Entry{stay("A", 1), stay("B", 20), stay("C", 40), stay("D", 60), stay("E", 80)}, at(12, 7), at(12, 11).Add(24*time.Hour-time.Second), 5, now)
	if first(many) != "A & B, Dec 7–11" {
		t.Fatalf("many places: %v", many)
	}
	none := s.suggestNames(nil, at(12, 7), at(12, 11).Add(24*time.Hour-time.Second), 5, now)
	if first(none) != "Trip, Dec 7–11" {
		t.Fatalf("nowhere known: %v", none)
	}
	across := s.suggestNames(nil, time.Date(2025, 12, 28, 0, 0, 0, 0, loc), time.Date(2026, 1, 3, 23, 59, 59, 0, loc), 7, now)
	if first(across) != "Trip, Dec 28, 2025 – Jan 3, 2026" {
		t.Fatalf("across a year: %v", across)
	}
	seen := map[string]bool{}
	for _, n := range two {
		if seen[n] {
			t.Fatalf("duplicate name %q in %v", n, two)
		}
		seen[n] = true
	}
}

// A four-day trip with a dozen small stops: one or two destinations, or the state, not "and 13 more".
func TestTripNamesFocusOnWhereTheTimeWent(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "mi", Geocoder: "photon", GeocoderURL: "http://127.0.0.1:1"}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	start := time.Date(2026, 11, 9, 0, 0, 0, 0, loc) // a Monday, so not a weekend
	end := time.Date(2026, 11, 12, 23, 59, 59, 0, loc)
	n := 0
	stop := func(city, state, country string, hours int64) Entry {
		n++
		lat, lon := 35.0+float64(n)*0.01, -83.0+float64(n)*0.01
		st.db.Exec(`INSERT OR REPLACE INTO geocache (key, data, fetched) VALUES (?,?,?)`, gridKey(lat, lon),
			fmt.Sprintf(`{"label":"%s","city":"%s","state":"%s","country":"%s"}`, city, city, state, country), time.Now().Unix())
		return Entry{Kind: "stay", Lat: lat, Lon: lon, Start: int64(n) * 100000, End: int64(n)*100000 + hours*3600}
	}
	var stays []Entry
	stays = append(stays, stop("Pigeon Forge", "Tennessee", "United States", 40))
	for i := 0; i < 13; i++ {
		stays = append(stays, stop(fmt.Sprintf("Town %d", i), "Tennessee", "United States", 1))
	}
	if got := s.suggestNames(stays, start, end, 4, now)[0]; got != "Pigeon Forge, Nov 9–12" {
		t.Fatalf("one place held most of it: %q", got)
	}
	var even []Entry
	for _, c := range []string{"Gatlinburg", "Sevierville", "Knoxville", "Maryville"} {
		even = append(even, stop(c, "Tennessee", "United States", 10))
	}
	names := s.suggestNames(even, start, end, 4, now)
	if names[0] != "Tennessee, Nov 9–12" {
		t.Fatalf("spread over several towns of one state: %v", names)
	}
	var across []Entry
	for _, c := range []string{"Gatlinburg", "Knoxville"} {
		across = append(across, stop(c, "Tennessee", "United States", 10))
	}
	for _, c := range []string{"Asheville", "Cherokee"} {
		across = append(across, stop(c, "North Carolina", "United States", 10))
	}
	if got := s.suggestNames(across, start, end, 4, now)[0]; got != "Tennessee & North Carolina, Nov 9–12" {
		t.Fatalf("spread over two states: %q", got)
	}
	var two []Entry
	two = append(two, stop("Pigeon Forge", "Tennessee", "United States", 30), stop("Gatlinburg", "Tennessee", "United States", 20), stop("Townsend", "Tennessee", "United States", 2))
	if got := s.suggestNames(two, start, end, 4, now)[0]; got != "Pigeon Forge & Gatlinburg, Nov 9–12" {
		t.Fatalf("two places held most of it: %q", got)
	}
	var abroad []Entry
	abroad = append(abroad, stop("Lisbon", "Lisbon", "Portugal", 30), stop("Seville", "Andalusia", "Spain", 30), stop("Porto", "Porto", "Portugal", 10))
	if got := s.suggestNames(abroad, start, end, 4, now)[0]; got != "Portugal & Spain, Nov 9–12" {
		t.Fatalf("two countries: %q", got)
	}
	all := s.suggestNames(stays, start, end, 4, now)
	if !(len(all) > 3 && all[len(all)-1] == "Trip, Nov 2026") {
		t.Fatalf("other names: %v", all)
	}
	for _, name := range all {
		if strings.Contains(name, "more") {
			t.Fatalf("no 'and N more' any more: %v", all)
		}
	}
}

// A stay that runs through midnight is one stay, not two cut at 12:00 AM.
func TestPlaceStayAcrossMidnightIsOneVisit(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "Home")
	in, _ := st.NewInserter()
	// A fix every 30 minutes at home from 20:00 on the 4th to 06:00 on the 5th.
	start := time.Date(2026, 5, 4, 20, 0, 0, 0, loc)
	for i := 0; i <= 20; i++ {
		in.Add(Point{TS: start.Add(time.Duration(i) * 30 * time.Minute).Unix(), Lat: 52.5200, Lon: 13.4050, Source: "person.test"})
	}
	in.Close()
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	var p PlaceDetail
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=Flat", uid)), &p)
	if p.Visits != 1 || len(p.List) != 1 {
		t.Fatalf("one stay through midnight should be one visit: %+v", p)
	}
	if want := int64(10 * 3600); p.LongestS < want-1800 || p.LongestS != p.DurationS {
		t.Fatalf("longest %d, total %d: the stay was cut at midnight", p.LongestS, p.DurationS)
	}
}

// A day with no points of its own, after an evening at home, is still a day at home on the timeline.
// The stay must carry through it instead of looking like it ended at midnight.
func TestPlaceStayCarriesThroughADayWithoutPoints(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "Home")
	in, _ := st.NewInserter()
	// Home from 20:00 to 23:30 on the 4th.
	start := time.Date(2026, 5, 4, 20, 0, 0, 0, loc)
	for i := 0; i <= 7; i++ {
		in.Add(Point{TS: start.Add(time.Duration(i) * 30 * time.Minute).Unix(), Lat: 52.5200, Lon: 13.4050, Source: "person.test"})
	}
	// Nothing on the 5th, then a morning at home on the 6th.
	for i := 0; i <= 4; i++ {
		in.Add(Point{TS: time.Date(2026, 5, 6, 8, 0, 0, 0, loc).Add(time.Duration(i) * 30 * time.Minute).Unix(), Lat: 52.5200, Lon: 13.4050, Source: "person.test"})
	}
	in.Close()
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	var p PlaceDetail
	json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=Flat&from=2026-05-01&to=2026-05-10", uid)), &p)
	if p.Visits != 1 || p.Days != 3 {
		t.Fatalf("want one stay over three days, got %d visits over %d days: %+v", p.Visits, p.Days, p.List)
	}
	if p.LongestS < 40*3600 {
		t.Fatalf("stay was cut at midnight: longest %d s", p.LongestS)
	}
}

// Looking at a range that cuts through a long stay shows the whole stay, not a piece ending at 12:00 AM.
func TestPlaceStayIsShownWholeAcrossTheRangeEdge(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.test", "#ff0000")
	st.AddPlaceIn("Flat", 52.5200, 13.4050, 80, "user", "Home")
	in, _ := st.NewInserter()
	// Home from the evening of the 4th until the morning of the 7th.
	start := time.Date(2026, 5, 4, 20, 0, 0, 0, loc)
	end := time.Date(2026, 5, 7, 10, 0, 0, 0, loc)
	for ts := start; !ts.After(end); ts = ts.Add(30 * time.Minute) {
		in.Add(Point{TS: ts.Unix(), Lat: 52.5200, Lon: 13.4050, Source: "person.test"})
	}
	in.Close()
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	var firstEnd int64
	for _, r := range []string{"from=2026-05-04&to=2026-05-04", "from=2026-05-05&to=2026-05-05", "from=2026-05-07&to=2026-05-07", "from=2026-05-01&to=2026-05-31"} {
		var p PlaceDetail
		json.Unmarshal(get(t, srv.URL+fmt.Sprintf("/api/place?user=%d&place=Flat&%s", uid, r)), &p)
		if p.Visits != 1 || len(p.List) != 1 {
			t.Fatalf("%s: want one visit, got %+v", r, p.List)
		}
		v := p.List[0]
		// The timeline carries a stay on after the last fix, so it ends at or after that fix; what matters
		// is that every view of it agrees and none stops at midnight.
		if v.Start != start.Unix() || v.End < end.Unix() {
			t.Fatalf("%s: stay is %s to %s, want from %s to at least %s", r, time.Unix(v.Start, 0).In(loc), time.Unix(v.End, 0).In(loc), start, end)
		}
		if firstEnd == 0 {
			firstEnd = v.End
		} else if v.End != firstEnd {
			t.Fatalf("%s: ends %s, another view says %s", r, time.Unix(v.End, 0).In(loc), time.Unix(firstEnd, 0).In(loc))
		}
	}
}
