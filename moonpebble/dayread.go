package main

import (
	"database/sql"
	"sort"
)

// Reading one day's fixes for its timeline. The stray filter (glitch.go) judges a fix by the ones after it, so
// a day's last fixes need a look past midnight, and the fix that opens the next day (the seed) must be one the
// filter let through: a stray at 23:50 used to stay on its own day's map and then seed the next day too, so
// both days drove to Madrid and back.

// dayContext is how many fixes per source are read on either side of a day, for the filter to judge its edges.
const dayContext = glitchWindow + 3

// pointsAround reads up to limit fixes per source just before ts (before) or from ts on (!before), in time
// order. It is a few indexed lookups (points are unique per source and time).
func (s *Store) pointsAround(sources []string, ts int64, before bool, limit int) []Point {
	q := `SELECT id, source, ts, lat, lon, alt, acc, speed, COALESCE(activity, '') FROM points WHERE source = ? AND ts >= ? ORDER BY ts LIMIT ?`
	if before {
		q = `SELECT id, source, ts, lat, lon, alt, acc, speed, COALESCE(activity, '') FROM points WHERE source = ? AND ts < ? ORDER BY ts DESC LIMIT ?`
	}
	var out []Point
	for _, src := range sources {
		rows, err := s.db.Query(q, src, ts, limit)
		if err != nil {
			continue
		}
		for rows.Next() {
			var p Point
			var alt, acc, speed sql.NullFloat64
			if rows.Scan(&p.ID, &p.Source, &p.TS, &p.Lat, &p.Lon, &alt, &acc, &speed, &p.Activity) == nil {
				p.Alt, p.Acc, p.Speed = nf(alt), nf(acc), nf(speed)
				out = append(out, p)
			}
		}
		rows.Close()
	}
	// Live recording first when two copies tie, as Points does.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].TS != out[j].TS {
			return out[i].TS < out[j].TS
		}
		return !isImport(out[i].Source) && isImport(out[j].Source)
	})
	return out
}

func isImport(src string) bool { return len(src) >= 7 && src[:7] == "import:" }

// dayPoints is a person's fixes in [from, until) with strays left out (when the filter is on), judged with the
// fixes around the day in view, and the last believable fix before from (nil if none): what the day opens with.
//
// The fix before only counts when its accuracy is within maxAcc, as the day's own fixes must be.
func (s *Store) dayPoints(sources []string, from, until int64, maxAcc float64) (pts []Point, before, after *Point) {
	if sources == nil || !glitchOn.Load() {
		// Everyone's points, or no filter: as Points reads them, and the seed as it is.
		s.Points(sources, from, until, func(p Point) { pts = append(pts, p) })
		before, _ = s.PointBefore(sources, from)
		if sources != nil {
			for _, p := range s.pointsAround(sources, until, false, dayContext) {
				if p.Acc == nil || *p.Acc <= maxAcc {
					after = &p
					break
				}
			}
		}
		return
	}
	var all []Point
	all = append(all, s.pointsAround(sources, from, true, dayContext)...)
	s.PointsRaw(sources, from, until, func(p Point) { all = append(all, p) })
	all = append(all, s.pointsAround(sources, until, false, dayContext)...)
	var dup *dupFilter
	if len(sources) > 1 {
		dup = &dupFilter{}
	}
	f := newStrayFilter(func(p Point) {
		switch {
		case p.TS < from:
			if (p.Acc == nil || *p.Acc <= maxAcc) && (before == nil || p.TS >= before.TS) {
				q := p
				before = &q
			}
		case p.TS < until:
			pts = append(pts, p)
		case after == nil && (p.Acc == nil || *p.Acc <= maxAcc):
			after = &p
		}
	}, nil)
	for _, p := range all {
		if dup != nil && dup.drop(p) {
			continue
		}
		f.push(p)
	}
	f.flush()
	return
}
