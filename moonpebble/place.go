package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A place's own page: every visit to one place, or to a group of places such as
// Work, with the numbers that make sense of them. GET /api/place?user=&place=Gym
// or &group=Work, optionally narrowed with from= and to= (YYYY-MM-DD, both
// included). It reads the same cached days the timeline and stats use, so a
// visit here is a visit there.

type PlaceBucket struct {
	Key       string `json:"key"` // 2026, 2026-03 or 2026-03-14, by granularity
	Visits    int    `json:"visits"`
	DurationS int64  `json:"duration_s"`
}

type PlaceVisit struct {
	Date      string `json:"date"`
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
	DurationS int64  `json:"duration_s"`
	Place     string `json:"place"` // which place of a group
	TZ        string `json:"tz,omitempty"`
	Note      string `json:"note,omitempty"`
}

type PlaceSpot struct {
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Visits int     `json:"visits"`
	// Seconds spent there.
	DurationS int64 `json:"duration_s"`
}

// PlaceStint is one unbroken run of days somewhere: a trip to a country, a stretch in a city.
type PlaceStint struct {
	From      string   `json:"from"`
	To        string   `json:"to"`
	Days      int      `json:"days"`
	Visits    int      `json:"visits"`
	DurationS int64    `json:"duration_s"`
	Places    []string `json:"places"` // the ones that took most of the time
}

// placeQuery says what the page is about: a place, a group of places, a country or a city.
type placeQuery struct {
	place, group, country, city string
}

type PlaceDetail struct {
	Kind        string         `json:"kind"`              // place, group, country or city
	Country     string         `json:"country,omitempty"` // the country a city is in
	Cities      []PlaceSpot    `json:"cities"`            // a country's cities
	Stints      []PlaceStint   `json:"stints"`            // countries and cities: each run of days there, newest first
	Name        string         `json:"name"`
	Years       []int          `json:"years"` // every year with data, newest first, for the range chips
	IsGroup     bool           `json:"is_group"`
	Group       string         `json:"group,omitempty"` // the group a single place belongs to
	From        string         `json:"from,omitempty"`  // the range asked for; empty is open
	To          string         `json:"to,omitempty"`
	Visits      int            `json:"visits"`
	DurationS   int64          `json:"duration_s"`
	AvgS        int64          `json:"avg_s"`
	LongestS    int64          `json:"longest_s"`
	LongestDate string         `json:"longest_date,omitempty"`
	ShortestS   int64          `json:"shortest_s"`
	Days        int            `json:"days"` // different days it was visited
	PerWeek     float64        `json:"per_week"`
	First       int64          `json:"first,omitempty"`
	Last        int64          `json:"last,omitempty"`
	Granularity string         `json:"granularity"` // day, month or year
	Buckets     []PlaceBucket  `json:"buckets"`
	Weekday     [7]PlaceBucket `json:"weekday"` // Monday first
	Heat        [7][24]int64   `json:"heat"`    // seconds there, by weekday (Monday first) and hour
	Spots       []PlaceSpot    `json:"spots"`
	List        []PlaceVisit   `json:"list"` // newest first
	ListTotal   int            `json:"list_total"`
	Pending     int            `json:"geocoding_pending"`
	Stale       bool           `json:"stale,omitempty"` // the last answer, while a fresh one is worked out
}

// entryPlace names a stay the way the stats page does, falling back to its address.
func (s *Server) entryPlace(e Entry) (name, kind string, pending bool) {
	name, kind = placeName(e)
	if kind == "unknown" {
		a, p := s.geo.Cached(e.Lat, e.Lon)
		if a != nil {
			return a.Label, "address", false
		}
		return name, kind, p
	}
	return name, kind, false
}

// stayDays is the days with points, plus the empty days between two that have them (up to three in a row).
// A day with no points of its own (the phone was off or still) is not empty on the timeline when a stay
// carries over into it: it shows the whole day there. Leaving those days out made such a stay look like it
// ended at midnight.
func (s *Server) stayDays(u User, from, to time.Time, loc *time.Location) []time.Time {
	days := s.dataDays(u, from, to, loc)
	now := time.Now()
	n := len(days)
	for i := 0; i+1 < n; i++ {
		a, b := days[i], days[i+1]
		var gap []time.Time
		for k := 1; k <= 4; k++ {
			d := time.Date(a.Year(), a.Month(), a.Day()+k, 0, 0, 0, 0, loc)
			if !d.Before(b) {
				break
			}
			gap = append(gap, d)
		}
		if len(gap) > 3 {
			continue // too long to be a stay; the data really stopped
		}
		for _, d := range gap {
			if d.Before(to) && d.Before(now) {
				days = append(days, d)
			}
		}
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	return days
}

func (s *Server) computePlace(u User, q placeQuery, from, to time.Time, openFrom, openTo bool) PlaceDetail {
	loc := s.locNow()
	place, group := q.place, q.group
	pd := PlaceDetail{Years: s.years(u), Name: place, IsGroup: group != "", Kind: "place", Buckets: []PlaceBucket{}, Spots: []PlaceSpot{}, List: []PlaceVisit{}, Cities: []PlaceSpot{}, Stints: []PlaceStint{}}
	switch {
	case group != "":
		pd.Name, pd.Kind = group, "group"
	case q.country != "":
		pd.Name, pd.Kind = q.country, "country"
	case q.city != "":
		pd.Name, pd.Kind = q.city, "city"
	}
	where := q.country != "" || q.city != ""
	cities := map[string]*PlaceSpot{}
	dayStats := map[string]*PlaceStint{}
	dayPlaces := map[string]map[string]int64{}
	if !openFrom {
		pd.From = from.Format("2006-01-02")
	}
	if !openTo {
		pd.To = to.AddDate(0, 0, -1).Format("2006-01-02")
	}
	zones := s.allZones()
	spots := map[string]*PlaceSpot{}
	days := map[string]bool{}
	var all []PlaceVisit
	type placePart struct {
		date string
		dur  int64
	}
	type placeHit struct {
		e          Entry
		name, kind string
		addr       *Address
		date       string
		parts      []placePart // the stay as the days saw it, for the counts that are about days
	}
	var hits []placeHit
	for _, day := range s.stayDays(u, from, to, loc) {
		d := cachedUserDay(s.st, u, day, loc, s.cfg.Timeline, zones)
		date := day.Format("2006-01-02")
		for _, e := range d.Entries {
			if e.Kind != "stay" {
				continue
			}
			name, kind, pending := s.entryPlace(e)
			var addr *Address
			switch {
			case where:
				// Countries and cities come from the address of the stop; one still being looked up is not counted yet.
				a, wait := s.geo.Cached(e.Lat, e.Lon)
				if a == nil {
					if wait {
						pd.Pending++
					}
					continue
				}
				if q.country != "" && !strings.EqualFold(a.Country, q.country) || q.city != "" && !strings.EqualFold(a.City, q.city) {
					continue
				}
				addr = a
				if pd.Country == "" {
					pd.Country = a.Country
					// Spelled the way the address says it, however it was asked for.
					if q.country != "" {
						pd.Name = a.Country
					} else {
						pd.Name = a.City
					}
				}
			case group != "":
				if !strings.EqualFold(e.Group, group) {
					continue
				}
			case !strings.EqualFold(name, place):
				continue
			}
			if pending {
				pd.Pending++
			}
			// Days are cut at midnight, so one stay running through it arrives as two entries: the second opens
			// exactly at the start of the day, where the first ended. Count them as the one stay they are.
			if n := len(hits); n > 0 && e.Start == day.Unix() && hits[n-1].e.End == e.Start && hits[n-1].name == name {
				hits[n-1].e.End = e.End
				hits[n-1].parts = append(hits[n-1].parts, placePart{date, e.End - e.Start})
				continue
			}
			hits = append(hits, placeHit{e: e, name: name, kind: kind, addr: addr, date: date, parts: []placePart{{date, e.End - e.Start}}})
		}
	}
	// A stay that runs across the edge of the range is cut there by the day-by-day view: a year ends at 12:00 AM
	// on January 1st even if you were home until the 3rd. Follow it past the edge, so the stay is shown whole.
	if len(hits) > 0 {
		now := time.Now()
		// The same rule as for the days inside the range: a day counts if it has points, or sits in a short gap
		// between days that do. Where the data simply stops, so does the stay.
		at := func(day time.Time, k int) time.Time {
			return time.Date(day.Year(), day.Month(), day.Day()+k, 0, 0, 0, 0, loc)
		}
		has := func(a, b time.Time) bool { return len(s.dataDays(u, a, b, loc)) > 0 }
		usable := func(day time.Time) bool {
			return has(day, at(day, 1)) || has(at(day, -3), day) && has(at(day, 1), at(day, 4))
		}
		sameStay := func(day time.Time, first bool, h *placeHit) (Entry, bool) {
			if !usable(day) {
				return Entry{}, false
			}
			d := cachedUserDay(s.st, u, day, loc, s.cfg.Timeline, zones)
			if len(d.Entries) == 0 {
				return Entry{}, false
			}
			e := d.Entries[len(d.Entries)-1]
			if first {
				e = d.Entries[0]
			}
			if e.Kind != "stay" {
				return Entry{}, false
			}
			if name, _, _ := s.entryPlace(e); name != h.name {
				return Entry{}, false
			}
			return e, true
		}
		if h := &hits[len(hits)-1]; !openTo && h.e.End == to.Unix() {
			for next, n := to, 0; n < 120 && next.Before(now); n++ {
				e, ok := sameStay(next, true, h)
				if !ok || e.Start != next.Unix() {
					break
				}
				h.e.End = e.End
				next = time.Date(next.Year(), next.Month(), next.Day()+1, 0, 0, 0, 0, loc)
				if e.End != next.Unix() {
					break
				}
			}
		}
		if h := &hits[0]; !openFrom && h.e.Start == from.Unix() {
			for prev, n := time.Date(from.Year(), from.Month(), from.Day()-1, 0, 0, 0, 0, loc), 0; n < 120; n++ {
				e, ok := sameStay(prev, false, h)
				if !ok || e.End != time.Date(prev.Year(), prev.Month(), prev.Day()+1, 0, 0, 0, 0, loc).Unix() {
					break
				}
				h.e.Start = e.Start
				if e.Start != prev.Unix() {
					break
				}
				prev = time.Date(prev.Year(), prev.Month(), prev.Day()-1, 0, 0, 0, 0, loc)
			}
		}
	}
	for _, h := range hits {
		e, name, kind, addr, date := h.e, h.name, h.kind, h.addr, h.date
		dur := e.End - e.Start
		if e.Group != "" && group == "" {
			pd.Group = e.Group
		}
		pd.Visits++
		pd.DurationS += dur
		for _, pt := range h.parts {
			days[pt.date] = true
		}
		if dur > pd.LongestS {
			pd.LongestS, pd.LongestDate = dur, date
		}
		if pd.ShortestS == 0 || dur < pd.ShortestS {
			pd.ShortestS = dur
		}
		if pd.First == 0 || e.Start < pd.First {
			pd.First = e.Start
		}
		if e.End > pd.Last {
			pd.Last = e.End
		}
		if where {
			for _, pt := range h.parts {
				ds := dayStats[pt.date]
				if ds == nil {
					ds = &PlaceStint{From: pt.date, To: pt.date}
					dayStats[pt.date] = ds
					dayPlaces[pt.date] = map[string]int64{}
				}
				ds.Visits++
				ds.DurationS += pt.dur
				dayPlaces[pt.date][name] += pt.dur
			}
		}
		if q.country != "" && addr.City != "" {
			c := cities[addr.City]
			if c == nil {
				c = &PlaceSpot{Name: addr.City, Kind: "city", Lat: e.Lat, Lon: e.Lon}
				cities[addr.City] = c
			}
			c.Visits++
			c.DurationS += dur
		}
		sp := spots[name]
		if sp == nil {
			sp = &PlaceSpot{Name: name, Kind: kind, Lat: e.Lat, Lon: e.Lon}
			spots[name] = sp
		}
		sp.Visits++
		sp.DurationS += dur
		// Time there by weekday and hour, in the zone the days are kept in.
		for t := e.Start; t < e.End; {
			lt := time.Unix(t, 0).In(loc)
			// The next hour on the local clock (Truncate works in absolute time, which is a half hour off in
			// zones such as India's).
			next := time.Date(lt.Year(), lt.Month(), lt.Day(), lt.Hour()+1, 0, 0, 0, loc).Unix()
			if next <= t {
				next = t + 3600
			}
			if next > e.End {
				next = e.End
			}
			pd.Heat[(int(lt.Weekday())+6)%7][lt.Hour()] += next - t
			t = next
		}
		wd := &pd.Weekday[(int(time.Unix(e.Start, 0).In(loc).Weekday())+6)%7]
		wd.Visits++
		wd.DurationS += dur
		all = append(all, PlaceVisit{Date: date, Start: e.Start, End: e.End, DurationS: dur, Place: name, TZ: e.TZ, Note: e.Note})
	}
	if pd.Visits == 0 {
		pd.Granularity = "month"
		return pd
	}
	pd.Days = len(days)
	pd.AvgS = pd.DurationS / int64(pd.Visits)

	// The span the charts cover: the range asked for, else first visit to now.
	lo, hi := time.Unix(pd.First, 0).In(loc), time.Now().In(loc)
	if !openFrom {
		lo = from
	}
	if !openTo && to.Before(hi) {
		hi = to.Add(-time.Second)
	}
	lo = time.Date(lo.Year(), lo.Month(), lo.Day(), 0, 0, 0, 0, loc)
	span := hi.Sub(lo)
	if weeks := span.Hours() / 24 / 7; weeks >= 1 {
		pd.PerWeek = float64(pd.Visits) / weeks
	} else {
		pd.PerWeek = float64(pd.Visits)
	}
	switch {
	case span <= 92*24*time.Hour:
		pd.Granularity = "day"
	case span <= 5*366*24*time.Hour:
		pd.Granularity = "month"
	default:
		pd.Granularity = "year"
	}
	key := func(t time.Time) string {
		switch pd.Granularity {
		case "day":
			return t.Format("2006-01-02")
		case "year":
			return t.Format("2006")
		}
		return t.Format("2006-01")
	}
	idx := map[string]int{}
	for t := lo; !t.After(hi); {
		k := key(t)
		if _, ok := idx[k]; !ok {
			idx[k] = len(pd.Buckets)
			pd.Buckets = append(pd.Buckets, PlaceBucket{Key: k})
		}
		switch pd.Granularity {
		case "day":
			t = t.AddDate(0, 0, 1)
		case "year":
			t = time.Date(t.Year()+1, 1, 1, 0, 0, 0, 0, loc)
		default:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
		}
	}
	for _, v := range all {
		bs := v.Start
		if !openFrom && bs < from.Unix() {
			bs = from.Unix() // a stay that began before the range counts in its first day
		}
		k := key(time.Unix(bs, 0).In(loc))
		i, ok := idx[k]
		if !ok { // a visit just past the span's edge
			i = len(pd.Buckets)
			idx[k] = i
			pd.Buckets = append(pd.Buckets, PlaceBucket{Key: k})
		}
		pd.Buckets[i].Visits++
		pd.Buckets[i].DurationS += v.DurationS
	}
	sort.Slice(pd.Buckets, func(i, j int) bool { return pd.Buckets[i].Key < pd.Buckets[j].Key })

	for _, sp := range spots {
		pd.Spots = append(pd.Spots, *sp)
	}
	sort.Slice(pd.Spots, func(i, j int) bool {
		if pd.Spots[i].DurationS != pd.Spots[j].DurationS {
			return pd.Spots[i].DurationS > pd.Spots[j].DurationS
		}
		return pd.Spots[i].Name < pd.Spots[j].Name
	})
	for _, c := range cities {
		pd.Cities = append(pd.Cities, *c)
	}
	sort.Slice(pd.Cities, func(i, j int) bool {
		if pd.Cities[i].DurationS != pd.Cities[j].DurationS {
			return pd.Cities[i].DurationS > pd.Cities[j].DurationS
		}
		return pd.Cities[i].Name < pd.Cities[j].Name
	})
	pd.Stints = stints(dayStats, dayPlaces)
	sort.Slice(all, func(i, j int) bool { return all[i].Start > all[j].Start })
	pd.ListTotal = len(all)
	if len(all) > 1000 {
		all = all[:1000]
	}
	pd.List = all
	return pd
}

// stints joins days into runs: a day with nothing between it and the next still makes one run, a longer gap starts another.
func stints(days map[string]*PlaceStint, places map[string]map[string]int64) []PlaceStint {
	keys := make([]string, 0, len(days))
	for k := range days {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []PlaceStint
	var cur *PlaceStint
	var curPlaces map[string]int64
	var last time.Time
	flush := func() {
		if cur == nil {
			return
		}
		type kv struct {
			n string
			s int64
		}
		var top []kv
		for n, secs := range curPlaces {
			top = append(top, kv{n, secs})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].s != top[j].s {
				return top[i].s > top[j].s
			}
			return top[i].n < top[j].n
		})
		for i := 0; i < len(top) && i < 3; i++ {
			cur.Places = append(cur.Places, top[i].n)
		}
		out = append(out, *cur)
	}
	for _, k := range keys {
		d, _ := time.Parse("2006-01-02", k)
		ds := days[k]
		if cur != nil && d.Sub(last) <= 48*time.Hour {
			cur.To = k
		} else {
			flush()
			cur = &PlaceStint{From: k, To: k, Places: []string{}}
			curPlaces = map[string]int64{}
		}
		cur.Days++
		cur.Visits += ds.Visits
		cur.DurationS += ds.DurationS
		for n, secs := range places[k] {
			curPlaces[n] += secs
		}
		last = d
	}
	flush()
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if out == nil {
		out = []PlaceStint{}
	}
	return out
}

// A place page is the same answer for everyone who asks for it, so it is kept like the stats (see swrCache).
// Its visit list is nearly all of the payload, so the page asks for the newest few and fetches the rest on "Show more".
var placeCache = newSWR[PlaceDetail](15*time.Second, 300)

func (s *Server) cachedPlace(u User, pq placeQuery, from, to time.Time, openFrom, openTo bool) (PlaceDetail, bool) {
	// An open end moves with the clock; it must not make every request a different key.
	f, t := from.Unix(), to.Unix()
	if openFrom {
		f = 0
	}
	if openTo {
		t = 0
	}
	key := fmt.Sprintf("%d|%q|%q|%q|%q|%d|%d", u.ID, pq.place, pq.group, pq.country, pq.city, f, t)
	return placeCache.get(key, func() PlaceDetail { return s.computePlace(u, pq, from, to, openFrom, openTo) })
}

// warmPlaces has the pages people open most ready: each person's top places and groups, all time.
func (s *Server) warmPlaces(ctx context.Context) {
	users, err := s.st.Users()
	if err != nil {
		return
	}
	loc := s.locNow()
	from, to := time.Date(1970, 1, 1, 0, 0, 0, 0, loc), time.Now().In(loc).AddDate(0, 0, 1)
	for _, u := range users {
		st := s.cachedStats(u, 0)
		var qs []placeQuery
		for i, p := range st.Places {
			if i >= 5 {
				break
			}
			qs = append(qs, placeQuery{place: p.Name})
		}
		for i, g := range st.Groups {
			if i >= 3 {
				break
			}
			qs = append(qs, placeQuery{group: g.Name})
		}
		for _, q := range qs {
			if ctx.Err() != nil {
				return
			}
			s.cachedPlace(u, q, from, to, true, true)
		}
	}
}

func (s *Server) handlePlace(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	q := r.URL.Query()
	pq := placeQuery{strings.TrimSpace(q.Get("place")), strings.TrimSpace(q.Get("group")), strings.TrimSpace(q.Get("country")), strings.TrimSpace(q.Get("city"))}
	if pq.place == "" && pq.group == "" && pq.country == "" && pq.city == "" {
		httpErr(w, 400, fmt.Errorf("place, group, country or city required"))
		return
	}
	loc := s.locNow()
	day := func(v string) (time.Time, bool) {
		t, err := time.ParseInLocation("2006-01-02", v, loc)
		return t, err == nil
	}
	from, okFrom := day(q.Get("from"))
	to, okTo := day(q.Get("to"))
	if (q.Get("from") != "" && !okFrom) || (q.Get("to") != "" && !okTo) {
		httpErr(w, 400, fmt.Errorf("from and to must be dates (YYYY-MM-DD)"))
		return
	}
	if okFrom && okTo && to.Before(from) {
		httpErr(w, 400, fmt.Errorf("from must not be after to"))
		return
	}
	if l := q.Get("list"); l != "" {
		if n, err := strconv.Atoi(l); err != nil || n < 0 {
			httpErr(w, 400, fmt.Errorf("list must be a number of visits"))
			return
		}
	}
	// A name nobody has been to is answered at once, not after working through every day.
	if !s.knownPlaceName(*u, pq) {
		// The usual empty page (no visits), without working through every day for nothing.
		empty := time.Date(1970, 1, 1, 0, 0, 0, 0, loc)
		writeJSON(w, s.computePlace(*u, pq, empty, empty, false, false))
		return
	}
	if okTo {
		to = to.AddDate(0, 0, 1) // the last day is included
	}
	if !okFrom {
		from = time.Date(1970, 1, 1, 0, 0, 0, 0, loc)
	}
	if !okTo {
		to = time.Now().In(loc).AddDate(0, 0, 1)
	}
	pd, stale := s.cachedPlace(*u, pq, from, to, !okFrom, !okTo)
	pd.Stale = stale
	// list=N sends only the newest N visits (list_total still says how many there are).
	if n, err := strconv.Atoi(q.Get("list")); err == nil && n >= 0 && n < len(pd.List) {
		pd.List = pd.List[:n]
	}
	writeJSON(w, pd)
}

// knownPlaceName reports whether a place page's name is one that can have visits: a named place or zone, a
// group, a name on the person's stats page, or an address, city or country some stop was ever looked up as
// (the address cache). All cheap lookups; it only says no for names that appear nowhere.
func (s *Server) knownPlaceName(u User, pq placeQuery) bool {
	eq := strings.EqualFold
	if pq.place != "" {
		if eq(pq.place, "Unknown place") {
			return true
		}
		for _, z := range s.allZones() {
			if eq(z.Name, pq.place) || z.ID == pq.place {
				return true
			}
		}
		// A visit-only label need not exist in saved places or the top 20.
		rows, err := s.st.db.Query("SELECT DISTINCT label FROM visit_places WHERE user_id=? AND label<>''", u.ID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var label string
				if rows.Scan(&label) == nil && eq(label, pq.place) {
					return true
				}
			}
		}
	}
	if pq.group != "" {
		if eq(pq.group, "home") {
			return true // Home Assistant's home zone is always in the Home group
		}
		for _, g := range s.st.GroupNames() {
			if eq(g, pq.group) {
				return true
			}
		}
	}
	if st, ok := statsCache.peek(fmt.Sprintf("%d|%d", u.ID, 0)); ok {
		for _, p := range st.Places {
			if pq.place != "" && eq(p.Name, pq.place) {
				return true
			}
		}
		for _, c := range st.Country {
			if pq.country != "" && eq(c.Name, pq.country) {
				return true
			}
		}
		for _, c := range st.Cities {
			if pq.city != "" && eq(c.Name, pq.city) {
				return true
			}
		}
	}
	inCache := func(field, v string) bool {
		b, _ := json.Marshal(v) // the cache holds JSON: look for the field spelled the same way
		var one int
		return s.st.db.QueryRow(`SELECT 1 FROM geocache WHERE instr(lower(data), lower(?)) > 0 LIMIT 1`, `"`+field+`":`+string(b)).Scan(&one) == nil
	}
	return (pq.place != "" && inCache("label", pq.place)) || (pq.country != "" && inCache("country", pq.country)) ||
		(pq.city != "" && inCache("city", pq.city))
}
