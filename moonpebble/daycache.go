package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Finished days don't change unless history does (imports, edits, reviews,
// places). Stats and trips read many days, so finished days are cached per
// person until historyGen moves.

var historyGen atomic.Int64

// invalidateHistory marks every cached day stale.
func invalidateHistory() { historyGen.Add(1) }

type dayCacheT struct {
	mu sync.Mutex
	m  map[string]cachedDay
}

type cachedDay struct {
	gen int64
	day DaySummary
}

var dayCache = &dayCacheT{m: map[string]cachedDay{}}

// userDay builds one person's day as of "at", with their visit reviews.
func userDay(st *Store, u User, dayStart time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone, geo *Geocoder, at time.Time) DaySummary {
	day := buildDayUntil(st, u.AllSources(), dayStart, loc, cfg, zones, geo, at)
	dayEnd := time.Date(dayStart.Year(), dayStart.Month(), dayStart.Day()+1, 0, 0, 0, 0, loc)
	applyReviews(&day, st.Reviews(u.ID, dayStart.Unix(), dayEnd.Unix()))
	applyVehicleOverrides(&day, st.vehicleCat(), st.VehicleOverrides(u.ID, dayStart.Unix(), dayEnd.Unix()))
	applyModeOverrides(&day, st.ModeOverrides(u.ID, dayStart.Unix(), dayEnd.Unix()))
	st.inferRides(&day, u, dayStart, loc, cfg, zones, at)
	st.applyVisitPlaces(&day, u.ID, dayStart.Unix(), dayEnd.Unix(), zones)
	applyNotes(&day, st.NotesIn(u.ID, dayStart.Unix(), dayEnd.Unix(), dayStart.Format("2006-01-02")), st.PlaceNotes())
	return day
}

// zonesFingerprint is a short hash of the zones that name places in a day.
func zonesFingerprint(zones []Zone) string {
	h := fnv.New64a()
	for _, z := range zones {
		fmt.Fprintf(h, "%s|%s|%g|%g|%g|%s;", z.ID, z.Name, z.Lat, z.Lon, z.RadiusM, z.Group)
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// cachedUserDay is userDay for whole days, cached once the day is over.
// The track is thinned to keep the cache small.
func cachedUserDay(st *Store, u User, dayStart time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone) DaySummary {
	now := time.Now()
	dayEnd := time.Date(dayStart.Year(), dayStart.Month(), dayStart.Day()+1, 0, 0, 0, 0, loc)
	finished := !dayEnd.After(now)
	// The zones are part of the key: a day computed with one set of named places
	// must never be served to a caller that passed another (status used to pass none).
	key := fmt.Sprintf("%d|%s|%s|%s", u.ID, loc.String(), dayStart.Format("2006-01-02"), zonesFingerprint(zones))
	gen := historyGen.Load()
	if finished {
		dayCache.mu.Lock()
		c, ok := dayCache.m[key]
		dayCache.mu.Unlock()
		if ok && c.gen == gen {
			return c.day
		}
		// The warmer, the stats page and the trips page often want the same day at once: build it once.
		return dayFlight.do(key+"|"+strconv.FormatInt(gen, 10), func() DaySummary {
			return buildCachedDay(st, u, dayStart, loc, cfg, zones, now, key, gen, true)
		})
	}
	return buildCachedDay(st, u, dayStart, loc, cfg, zones, now, key, gen, false)
}

var dayFlight flightGroup[DaySummary]

func buildCachedDay(st *Store, u User, dayStart time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone, now time.Time, key string, gen int64, finished bool) DaySummary {
	day := userDay(st, u, dayStart, loc, cfg, zones, nil, now)
	day.Track = simplifyTrack(day.Track, 30, 120)
	// An arrival reported today can still change yesterday's last stay.
	if finished && !day.awaitingArrival {
		dayCache.mu.Lock()
		if len(dayCache.m) > 20000 {
			// Days from an older history can never be served again: they go first.
			for k, c := range dayCache.m {
				if c.gen != gen {
					delete(dayCache.m, k)
				}
			}
			if len(dayCache.m) > 20000 {
				dayCache.m = map[string]cachedDay{}
			}
		}
		dayCache.m[key] = cachedDay{gen, day}
		dayCache.mu.Unlock()
	}
	return day
}

// prefetchDays fills the day cache for the finished days in days, a few at a time. A cold stats
// page used to build every day one after the other; this keeps a few cores busy instead, and the
// background warmer uses it too so that the page is rarely cold at all.
func (s *Server) prefetchDays(ctx context.Context, u User, days []time.Time, loc *time.Location, zones []Zone, workers int) {
	now := time.Now()
	todo := make(chan time.Time)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for d := range todo {
				cachedUserDay(s.st, u, d, loc, s.cfg.Timeline, zones)
			}
		}()
	}
	for _, d := range days {
		if ctx.Err() != nil {
			break
		}
		if d.AddDate(0, 0, 1).After(now) {
			continue // today is never cached
		}
		todo <- d
	}
	close(todo)
	wg.Wait()
}

// warmDays has every person's finished days cached before the stats page asks for them.
func (s *Server) warmDays(ctx context.Context) {
	users, err := s.st.Users()
	if err != nil {
		return
	}
	loc, zones := s.locNow(), s.allZones()
	for _, u := range users {
		if ctx.Err() != nil {
			return
		}
		days := s.dataDays(u, time.Date(2000, 1, 1, 0, 0, 0, 0, loc), time.Now().AddDate(0, 0, 1), loc)
		s.prefetchDays(ctx, u, days, loc, zones, 2) // two at a time: quick, but the add-on's other work comes first
		if ctx.Err() == nil {
			s.cachedStats(u, 0) // and the all-time page itself, so the first visit has an answer ready
			s.cachedStats(u, time.Now().In(loc).Year())
		}
	}
	s.warmPlaces(ctx) // and the pages people open most from there
}
