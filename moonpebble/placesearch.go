package main

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Search over where you have actually been. GET /api/places/search?user=&q=Gym answers with the places,
// groups, cities and countries in your history whose names match, most relevant first, each with its
// visit count, time spent and last visit, so a result is already a small place summary and links on to
// the place page (#place/<kind>/<name>/all). It reads the same cached days as the stats and place pages.

type PlaceHit struct {
	Kind      string  `json:"kind"`             // p a place or an address, g a group, t a city, c a country: the place page's kinds
	Name      string  `json:"name"`             //
	Sub       string  `json:"sub,omitempty"`    // the group a place is in, or the country a city is in
	Source    string  `json:"source,omitempty"` // for a p: place, zone or address
	Visits    int     `json:"visits"`
	DurationS int64   `json:"duration_s"`
	Last      int64   `json:"last"` // the end of the latest visit
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
}

type placeIndexEntry struct {
	at   time.Time
	hits []PlaceHit
}

var placeIndexes = struct {
	sync.Mutex
	m map[int64]placeIndexEntry
}{m: map[int64]placeIndexEntry{}}

const placeIndexTTL = 45 * time.Second

// placeIndex lists everything the person has visited. It is rebuilt at most every so often: a search asks on
// every keystroke, and what it needs changes only when days do.
func (s *Server) placeIndex(u User) []PlaceHit {
	placeIndexes.Lock()
	if e, ok := placeIndexes.m[u.ID]; ok && time.Since(e.at) < placeIndexTTL {
		placeIndexes.Unlock()
		return e.hits
	}
	placeIndexes.Unlock()

	loc := s.locNow()
	years := s.years(u)
	hits := []PlaceHit{}
	if len(years) > 0 {
		from := time.Date(years[len(years)-1], 1, 1, 0, 0, 0, 0, loc)
		to := time.Date(years[0]+1, 1, 1, 0, 0, 0, 0, loc)
		zones := s.allZones()
		places := map[string]*PlaceHit{}
		groups := map[string]*PlaceHit{}
		cities := map[string]*PlaceHit{}
		countries := map[string]*PlaceHit{}
		// cont: the stay is the one before carrying on past midnight (days are cut there, so one night away
		// arrives as two entries). It is one visit, as on the place page.
		cont := false
		bump := func(m map[string]*PlaceHit, key string, mk func() PlaceHit, e Entry) {
			h := m[key]
			if h == nil {
				n := mk()
				h = &n
				m[key] = h
			}
			if !cont {
				h.Visits++
			}
			h.DurationS += e.End - e.Start
			if e.End > h.Last {
				h.Last = e.End
			}
		}
		var prevEnd int64 = -1
		prevName := ""
		for _, day := range s.stayDays(u, from, to, loc) {
			d := cachedUserDay(s.st, u, day, loc, s.cfg.Timeline, zones)
			for _, e := range d.Entries {
				if e.Kind != "stay" {
					prevEnd = -1
					continue
				}
				name, kind := placeName(e)
				a, _ := s.geo.Cached(e.Lat, e.Lon)
				if a != nil && kind == "unknown" {
					// A stop with no name of its own is known by its address, as on the stats page.
					name, kind = a.Label, "address"
				}
				cont = e.Start == day.Unix() && prevEnd == e.Start && prevName == name
				prevEnd, prevName = e.End, name
				if a != nil {
					if c := a.City; c != "" {
						bump(cities, c, func() PlaceHit {
							return PlaceHit{Kind: "t", Name: c, Sub: a.Country, Lat: e.Lat, Lon: e.Lon}
						}, e)
					}
					if c := a.Country; c != "" {
						bump(countries, c, func() PlaceHit { return PlaceHit{Kind: "c", Name: c, Lat: e.Lat, Lon: e.Lon} }, e)
					}
				}
				if name == "Unknown place" || kind == "unknown" && name == "" {
					continue
				}
				source := kind
				bump(places, name, func() PlaceHit {
					return PlaceHit{Kind: "p", Name: name, Sub: e.Group, Source: source, Lat: e.Lat, Lon: e.Lon}
				}, e)
				if e.Group != "" {
					bump(groups, strings.ToLower(e.Group), func() PlaceHit { return PlaceHit{Kind: "g", Name: e.Group, Lat: e.Lat, Lon: e.Lon} }, e)
				}
			}
		}
		for _, m := range []map[string]*PlaceHit{places, groups, cities, countries} {
			for _, h := range m {
				hits = append(hits, *h)
			}
		}
	}
	placeIndexes.Lock()
	placeIndexes.m[u.ID] = placeIndexEntry{at: time.Now(), hits: hits}
	placeIndexes.Unlock()
	return hits
}

// rankPlaceHits keeps the hits that match the text and puts the best first: names that start with it, then names
// with a word that does, then the rest; within each, the ones visited most. Groups, cities and countries are held to
// a few so a common word does not push the places out.
func rankPlaceHits(hits []PlaceHit, text string, limit int) []PlaceHit {
	q := strings.ToLower(strings.TrimSpace(text))
	if q == "" {
		return []PlaceHit{}
	}
	type scored struct {
		h    PlaceHit
		rank int
	}
	var found []scored
	for _, h := range hits {
		name := strings.ToLower(h.Name)
		rank := -1
		switch {
		case strings.HasPrefix(name, q):
			rank = 0
		case strings.Contains(name, " "+q) || strings.Contains(name, "-"+q) || strings.Contains(name, ","+q):
			rank = 1
		case strings.Contains(name, q):
			rank = 2
		case h.Sub != "" && strings.Contains(strings.ToLower(h.Sub), q):
			rank = 3
		}
		if rank >= 0 {
			found = append(found, scored{h, rank})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.h.Visits != b.h.Visits {
			return a.h.Visits > b.h.Visits
		}
		return a.h.Name < b.h.Name
	})
	out := make([]PlaceHit, 0, limit)
	wide := 0
	for _, f := range found {
		if f.h.Kind != "p" {
			if wide >= 4 {
				continue
			}
			wide++
		}
		out = append(out, f.h)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Server) handlePlaceSearch(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	writeJSON(w, rankPlaceHits(s.placeIndex(*u), r.URL.Query().Get("q"), 12))
}
