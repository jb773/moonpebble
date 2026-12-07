package main

import (
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
)

// Stray points. A phone sometimes reports one position from somewhere it has never been (a cached fix from
// last week's trip, a wrong cell tower): one point on another continent between two points at home. The
// filter spots those by what is physically possible, and hides them from the map, the timeline and the
// numbers. Nothing is deleted: Settings → Data processing turns the filter off, My data → Points lists the
// stray points so they can be deleted for good, and the edit tool on the map still shows every point.
//
// A point is a stray when getting to it from the last good point, or from it to the next one, is impossible
// (faster than a plane), while the last good point to the next one is not.

// glitchOn is the filter's switch (Settings → Data processing → GPS noise filtering).
var glitchOn atomic.Bool

func init() { glitchOn.Store(true) }

const (
	glitchMaxSpeed = 340.0  // m/s, about Mach 1: faster than that between two fixes is a glitch
	glitchMinDist  = 1000.0 // meters: nearer than this is noise, never a jump
	glitchWindow   = 5      // fixes looked at together
)

// impossible: these two fixes, in that order, cannot both be right.
func impossible(a, b Point) bool {
	d := haversine(a.Lat, a.Lon, b.Lat, b.Lon)
	if d < glitchMinDist {
		return false
	}
	dt := float64(b.TS - a.TS)
	if dt < 1 {
		dt = 1
	}
	return d/dt > glitchMaxSpeed
}

// glitchFilter sees fixes in time order, and passes on the ones that are believable, a few fixes late.
type glitchFilter struct {
	last   *Point  // the last fix let through
	since  int64   // when the phone was first at last's position (last may be the same fix written again)
	buf    []Point // waiting, so the next few can be looked at too
	emit   func(Point)
	onDrop func(p Point, near Point) // optional: what was held back, and the good fix before it
}

func (g *glitchFilter) push(p Point) {
	g.buf = append(g.buf, p)
	g.settle(false)
}

func (g *glitchFilter) flush() { g.settle(true) }

func (g *glitchFilter) settle(final bool) {
	for len(g.buf) > 0 && (final || len(g.buf) >= glitchWindow) {
		cur := g.buf[0]
		if g.last == nil {
			g.pass(cur)
			continue
		}
		ref := *g.last
		ref.TS = g.since
		if impossible(ref, cur) {
			// Cannot be reached from the last good fix. If one of the next few can, what came between is stray.
			skip := 0
			for k := 1; k < len(g.buf) && k < glitchWindow; k++ {
				if !impossible(ref, g.buf[k]) {
					skip = k
					break
				}
			}
			if skip > 0 {
				for _, d := range g.buf[:skip] {
					g.drop(d)
				}
				g.buf = g.buf[skip:]
				continue
			}
			g.pass(cur) // nothing follows that fits either: they really are somewhere else now
			continue
		}
		// Reachable from the last good fix, but the next fix is not reachable from this one while it is from the
		// last good one: this was the odd one out (a stray reached over a long silence looks possible at first).
		// Only a fix that went somewhere can be that: one still where the last good fix was (the same position
		// written again, a little jitter) is as good as it, and the next fix is the one to doubt; it is judged
		// against this one in its turn, so the stray found is the real one and its distance means something.
		if len(g.buf) >= 2 && impossible(cur, g.buf[1]) && !impossible(ref, g.buf[1]) &&
			haversine(g.last.Lat, g.last.Lon, cur.Lat, cur.Lon) >= glitchMinDist {
			g.drop(cur)
			g.buf = g.buf[1:]
			continue
		}
		g.pass(cur)
	}
}

func (g *glitchFilter) pass(p Point) {
	g.buf = g.buf[1:]
	// The same position written again (some imports repeat the last fix they had every 30 seconds) says
	// nothing new about when the phone was there: what comes next is judged from the first time it was (ref),
	// or a drive that resumes after a stale copy looks faster than a plane.
	if g.last == nil || !sameSpot(*g.last, p) {
		g.since = p.TS
	}
	q := p
	g.last = &q
	g.emit(p)
}

func (g *glitchFilter) drop(p Point) {
	if g.onDrop != nil && g.last != nil {
		g.onDrop(p, *g.last)
	}
}

// strayFilter is the filter for a person's points, which may come from several sources: a phone and an
// import, say. Each source is its own track, judged on its own, since two devices can be in two places at
// once; the points that pass are put back in time order, still streaming.
type strayFilter struct {
	per     map[string]*glitchFilter
	pending []Point // passed, but not yet released: an older fix may still come out of a slower source
	emit    func(Point)
	onDrop  func(p Point, near Point)
}

func newStrayFilter(emit func(Point), onDrop func(p, near Point)) *strayFilter {
	return &strayFilter{per: map[string]*glitchFilter{}, emit: emit, onDrop: onDrop}
}

func (f *strayFilter) push(p Point) {
	g := f.per[p.Source]
	if g == nil {
		g = &glitchFilter{onDrop: f.onDrop}
		g.emit = func(q Point) {
			i := len(f.pending)
			for i > 0 && f.pending[i-1].TS > q.TS { // time order; ties stay in the order they came
				i--
			}
			f.pending = append(f.pending, Point{})
			copy(f.pending[i+1:], f.pending[i:])
			f.pending[i] = q
		}
		f.per[p.Source] = g
	}
	g.push(p)
	// Nothing newer than what some source is still holding can go out yet.
	mark := p.TS
	for _, h := range f.per {
		if len(h.buf) > 0 && h.buf[0].TS < mark {
			mark = h.buf[0].TS
		}
	}
	n := 0
	for n < len(f.pending) && f.pending[n].TS <= mark {
		f.emit(f.pending[n])
		n++
	}
	f.pending = f.pending[n:]
}

func (f *strayFilter) flush() {
	for _, g := range f.per {
		g.flush()
	}
	for _, p := range f.pending {
		f.emit(p)
	}
	f.pending = nil
}

// dropGlitches filters a whole day's worth.
func dropGlitches(pts []Point) []Point {
	out := make([]Point, 0, len(pts))
	f := newStrayFilter(func(p Point) { out = append(out, p) }, nil)
	for _, p := range pts {
		f.push(p)
	}
	f.flush()
	return out
}

// ---- the list of strays on My data → Points

type stray struct {
	ID     int64   `json:"id"`
	TS     int64   `json:"ts"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Source string  `json:"source"`
	AwayM  float64 `json:"away_m"` // how far from the last good fix
	GapS   int64   `json:"gap_s"`  // how long after it
	NearLa float64 `json:"near_lat"`
	NearLo float64 `json:"near_lon"`
}

// GET /api/points/strays?user=&from=&to=
func (s *Server) handleStrays(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if err != nil || to <= from {
		httpErr(w, 400, fmt.Errorf("from and to (unix seconds) required"))
		return
	}
	sources := s.rangeSources(r)
	if sources == nil {
		httpErr(w, 400, fmt.Errorf("choose a person"))
		return
	}
	out := []stray{}
	total := 0
	err = s.st.pointsOpt(sources, from, to, true, func(Point) {}, func(p, near Point) {
		total++
		if len(out) < 500 {
			out = append(out, stray{ID: p.ID, TS: p.TS, Lat: p.Lat, Lon: p.Lon, Source: p.Source,
				AwayM: haversine(p.Lat, p.Lon, near.Lat, near.Lon), GapS: p.TS - near.TS, NearLa: near.Lat, NearLo: near.Lon})
		}
	})
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	writeJSON(w, map[string]any{"total": total, "strays": out})
}
