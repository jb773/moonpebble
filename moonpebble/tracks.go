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
}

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
	first := time.Unix(from, 0).In(loc)
	day := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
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
		s.st.Points(u.AllSources(), moves[0].start, moves[len(moves)-1].end+1, func(p Point) {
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
			line := simplify(pts[i:j], 6, 800)
			c := make([][2]float64, len(line))
			for k, p := range line {
				c[k] = [2]float64{p[1], p[0]}
			}
			out = append(out, TrackLine{Start: m.start, End: m.end, Mode: m.mode, Coords: c})
		}
	}
	writeJSON(w, out)
}
