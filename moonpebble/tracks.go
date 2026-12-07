package main

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Tracks, as Dawarich draws them: one smoothed line per journey between
// visits, so a stop's GPS jitter is not a scribble on the map. Journeys come
// from the (cached) day timelines; their lines from the raw points.

type TrackLine struct {
	Start  int64        `json:"start"`
	End    int64        `json:"end"`
	Mode   string       `json:"mode"`
	Coords [][2]float64 `json:"coords"` // [lon, lat]
	// LeadTS is when the phone was last seen where the journey began, when that was before Start: the stay was
	// extended through a silence (no fix for minutes after leaving), so the line begins at that last fix and
	// not at the first fix out on the road. 0 when the journey starts at a fix.
	LeadTS int64 `json:"lead_ts,omitempty"`
}

// trackLookbackS is how far before a journey the last fix at the place it left from is looked for.
const trackLookbackS = 7 * 86400

const maxTrackDays = 400

func (s *Server) handleTracks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	u := s.userParam(r)
	if u == nil || to <= from {
		httpErr(w, 400, fmt.Errorf("need user, from and to"))
		return
	}
	loc := s.loc(r)
	zones := s.allZones()
	now := time.Now()
	type span struct {
		start, end int64
		mode       string
	}
	var moves []span
	// Only days that can have data are looked at: the range is clamped to the person's first and last fix.
	// A span still longer than maxTrackDays keeps its newest days (the end of the period is what is on
	// screen), and says so in X-Tracks-Truncated / X-Tracks-From so the page can tell.
	dfirst, dlast := s.st.Bounds(u.AllSources())
	if dfirst == 0 {
		writeJSON(w, []TrackLine{})
		return
	}
	from, to = max(from, dfirst), min(to, dlast+1)
	if to <= from {
		writeJSON(w, []TrackLine{})
		return
	}
	end := time.Unix(to-1, 0).In(loc)
	lastDay := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, loc)
	first := time.Unix(from, 0).In(loc)
	day := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
	if oldest := lastDay.AddDate(0, 0, -(maxTrackDays - 1)); day.Before(oldest) {
		day, from = oldest, oldest.Unix()
		w.Header().Set("X-Tracks-Truncated", "1")
		w.Header().Set("X-Tracks-From", strconv.FormatInt(from, 10))
	}
	for n := 0; day.Unix() < to && n < maxTrackDays; n++ {
		var d DaySummary
		if day.AddDate(0, 0, 1).After(now) {
			d = userDay(s.st, *u, day, loc, s.cfg.Timeline, zones, nil, now)
		} else {
			d = cachedUserDay(s.st, *u, day, loc, s.cfg.Timeline, zones)
		}
		for _, e := range d.Entries {
			if e.Kind == "move" && e.End > from && e.Start < to {
				moves = append(moves, span{e.Start, e.End, e.Mode})
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	out := []TrackLine{}
	if len(moves) > 0 {
		var pts [][3]float64
		s.st.Points(u.AllSources(), moves[0].start-trackLookbackS, moves[len(moves)-1].end+1, func(p Point) {
			pts = append(pts, [3]float64{float64(p.TS), p.Lat, p.Lon})
		})
		i := 0
		for _, m := range moves {
			for i < len(pts) && int64(pts[i][0]) < m.start {
				i++
			}
			j := i
			for j < len(pts) && int64(pts[j][0]) <= m.end {
				j++
			}
			if j-i < 2 {
				continue
			}
			// The stay before a journey can be extended through a silence (see BuildDay), so that the journey
			// starts later than the last fix at the place: the first fix in the journey is then already out on
			// the road. The line starts from the last fix before it, which is where the person left from.
			from, lead := i, int64(0)
			if i > 0 && int64(pts[i][0]) > m.start {
				from, lead = i-1, int64(pts[i-1][0])
			}
			line := simplify(pts[from:j], 6, 800)
			c := make([][2]float64, len(line))
			for k, p := range line {
				c[k] = [2]float64{p[1], p[0]}
			}
			out = append(out, TrackLine{Start: m.start, End: m.end, Mode: m.mode, Coords: c, LeadTS: lead})
		}
	}
	writeJSON(w, out)
}
