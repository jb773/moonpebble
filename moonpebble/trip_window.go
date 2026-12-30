package main

import "time"

func localMidnight(ts int64, loc *time.Location) time.Time {
	d := time.Unix(ts, 0).In(loc)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

// A trip can start after errands and end before another outing. Only
// tighten a boundary when we have evidence of travel on its away side.
func homeWindow(t Trip, first, last DaySummary, home func(Entry) bool) Trip {
	departure, arrival := t.Start, t.End
	away := false
	for i := len(first.Entries) - 1; i >= 0; i-- {
		e := first.Entries[i]
		if home(e) {
			if away && e.End > t.Start && e.End < t.End {
				departure = e.End
				break
			}
		} else if !e.Carried {
			away = true
		}
	}
	away = false
	for _, e := range last.Entries {
		if home(e) {
			if away && e.Start < t.End && e.Start > departure {
				arrival = e.Start
				break
			}
		} else if !e.Carried {
			away = true
		}
	}
	t.Start, t.End = departure, arrival
	return t
}

func (s *Server) tripWindow(t Trip, u User, loc *time.Location, home func(Entry) bool) Trip {
	a, b := localMidnight(t.Start, loc), localMidnight(t.End-1, loc)
	if !a.Before(b) {
		return t
	}
	zones := s.allZones()
	day := func(d time.Time) DaySummary { return cachedUserDay(s.st, u, d, loc, s.cfg.Timeline, zones) }
	return homeWindow(t, day(a), day(b), home)
}

// Never edit the cached day. For explicit time bounds crossing a segment,
// apportion its distance by elapsed time.
func tripSlice(d DaySummary, t Trip) DaySummary {
	out := DaySummary{}
	// A thinned track can omit a fix at a home boundary. Retain the
	// adjacent stay center so a straight drive still has both endpoints.
	var arrival *[3]float64
	for _, e := range d.Entries {
		if e.Kind != "stay" {
			continue
		}
		if e.End == t.Start {
			out.Track = append(out.Track, [3]float64{float64(e.End), e.Lat, e.Lon})
		}
		if e.Start == t.End {
			arrival = &[3]float64{float64(e.Start), e.Lat, e.Lon}
		}
	}
	for _, p := range d.Track {
		if int64(p[0]) >= t.Start && int64(p[0]) <= t.End {
			out.Track = append(out.Track, p)
		}
	}
	if arrival != nil {
		out.Track = append(out.Track, *arrival)
	}
	for _, e := range d.Entries {
		if e.End <= t.Start || e.Start >= t.End {
			continue
		}
		a, b := max(e.Start, t.Start), min(e.End, t.End)
		if e.Kind == "move" {
			if a != e.Start || b != e.End {
				if len(e.Segments) == 0 {
					e.DistanceM *= float64(b-a) / float64(e.End-e.Start)
				} else {
					segs := e.Segments
					e.DistanceM, e.Segments = 0, nil
					for _, sg := range segs {
						x, y := max(a, sg.Start), min(b, sg.End)
						if x >= y {
							continue
						}
						sg.DistanceM *= float64(y-x) / float64(sg.End-sg.Start)
						sg.Start, sg.End = x, y
						e.DistanceM += sg.DistanceM
						e.Segments = append(e.Segments, sg)
					}
				}
			}
			out.DistanceM += e.DistanceM
		}
		e.Start, e.End = a, b
		out.Entries = append(out.Entries, e)
	}
	return out
}
