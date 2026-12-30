package main

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// The stats page shows what was computed last, then checks in the background (see swrCache).
var statsCache = newSWR[Stats](30*time.Second, 200)

func (s *Server) cachedStats(u User, year int) Stats {
	st, stale := statsCache.get(fmt.Sprintf("%d|%d", u.ID, year), func() Stats { return s.computeStats(u, year) })
	st.Stale = stale
	return st
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	// No year, or "all", is all time; a year narrows it.
	raw := r.URL.Query().Get("year")
	year, err := strconv.Atoi(raw)
	if raw != "" && raw != "all" && raw != "0" && (err != nil || year < 1) {
		httpErr(w, 400, fmt.Errorf("year must be a year, or all"))
		return
	}
	if err != nil {
		year = 0
	}
	var st Stats
	if years := s.years(*u); year != 0 && !slices.Contains(years, year) {
		// Nothing was recorded that year: an empty answer, at once, instead of working through no data.
		st = emptyStats(years, year)
	} else {
		st = s.cachedStats(*u, year)
	}
	switch r.URL.Query().Get("view") {
	case "summary": // what the page draws first: the numbers, the charts, the calendar, the records
		st.OtherPlaces = nil
		st.Modes, st.Vehicles, st.Places, st.Groups, st.Country, st.Cities = []StatsMode{}, []StatsVehicle{}, []StatsPlace{}, []StatsGroup{}, []StatsCount{}, []StatsCount{}
	case "details": // the long lists
		st = Stats{Years: st.Years, Year: st.Year, Range: st.Range, Totals: st.Totals, Modes: st.Modes, Vehicles: st.Vehicles, Places: st.Places, OtherPlaces: st.OtherPlaces, Groups: st.Groups,
			Country: st.Country, Cities: st.Cities, Pending: st.Pending, Stale: st.Stale,
			Months: [12]StatsMonth{}, ByYear: []StatsYear{}, Days: map[string]float64{}, Records: []StatsRecord{}, Shares: map[string]int64{}}
	}
	writeJSON(w, st)
}

// emptyStats is the answer for a year without data.
func emptyStats(years []int, year int) Stats {
	return Stats{Years: years, Year: year, Range: strconv.Itoa(year), Totals: map[string]float64{}, ByYear: []StatsYear{},
		Days: map[string]float64{}, Modes: []StatsMode{}, Vehicles: []StatsVehicle{}, Places: []StatsPlace{}, Groups: []StatsGroup{}, Country: []StatsCount{},
		Cities: []StatsCount{}, Records: []StatsRecord{}, Shares: map[string]int64{}}
}
