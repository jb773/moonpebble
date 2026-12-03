package main

import (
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
	applyModeOverrides(&day, st.ModeOverrides(u.ID, dayStart.Unix(), dayEnd.Unix()))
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
	}
	day := userDay(st, u, dayStart, loc, cfg, zones, nil, now)
	thin := simplify(day.Track, 30, 120)
	day.Track = make([][3]float64, len(thin))
	for i, p := range thin {
		day.Track[i] = [3]float64{0, p[0], p[1]}
	}
	if finished {
		dayCache.mu.Lock()
		if len(dayCache.m) > 20000 {
			dayCache.m = map[string]cachedDay{}
		}
		dayCache.m[key] = cachedDay{gen, day}
		dayCache.mu.Unlock()
	}
	return day
}
