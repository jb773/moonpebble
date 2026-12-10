package main

import (
	"math"
	"sort"
	"strings"
)

// Transport mode detection, ported from Dawarich's TransportationModes
// (Preprocessor → Windower → Emissions → Decoder → SegmentAssembler): a
// trip's fixes are cut into overlapping windows, each window is scored
// against per-mode speed/heading profiles plus any activity hints from the
// source (Google, Overland), and a Viterbi pass picks the most likely mode
// sequence with switching penalties. Runs of one mode become segments.

type Segment struct {
	Mode      string  `json:"mode"`
	Start     int64   `json:"start"`
	End       int64   `json:"end"`
	DistanceM float64 `json:"distance_m"`
	AvgKmh    float64 `json:"avg_kmh"`
	MaxKmh    float64 `json:"max_kmh"`
	Corrected bool    `json:"corrected,omitempty"`
	// The vehicle the person was in (vehicles.go), the seat its signal implies, and why a vehicle that was
	// connected was set aside (too fast for it).
	// Vehicle is a vehicle's id, or -1 for "another vehicle" (a rental, a friend's car: one the person set by hand).
	Vehicle     int64  `json:"vehicle,omitempty"`
	VehicleRole string `json:"vehicle_role,omitempty"`
	VehicleNote string `json:"vehicle_note,omitempty"`
	// Why the leg has its vehicle: signal (a rule matched), fill (the same trip's next or previous leg had it) or
	// corrected (the person said so, including "not in a vehicle"). VehicleSignal is the entity and the value that
	// matched, for a leg whose vehicle came from a signal.
	VehicleFrom   string `json:"vehicle_from,omitempty"`
	VehicleSignal string `json:"vehicle_signal,omitempty"`
	// VehicleSeatWhy says how the seat was settled: signal (set on the signal), rule:N (the vehicle's Nth seat rule),
	// strong, usually, alone, unsure (nothing settled it) or off (the rules left it open and guessing is off).
	VehicleSeatWhy string `json:"vehicle_seat_why,omitempty"`
}

const (
	tWindowS      = 60
	tGapResetS    = 300
	tAccuracyMask = 100.0
	tAccelMask    = 10.0
	tSparseDT     = 45.0 // was 30, which is exactly an import's usual interval and made most windows "sparse"
	tMinSliver    = 30
)

var inferredModes = []string{"stationary", "walking", "running", "cycling", "driving", "train", "flying"}
var hintOnlyModes = map[string]bool{"bus": true, "boat": true, "motorcycle": true}

var modePriors = map[string]float64{
	"stationary": 0, "walking": 0, "running": -0.3, "cycling": -0.9, "driving": 0,
	"train": -1.75, "flying": -2.5, "bus": -0.7, "boat": -1.5, "motorcycle": -1.0,
}

type feat struct {
	logNormal bool
	a, b, w   float64 // center/mean, sigma, weight
}

type profile struct{ p50, p95, heading, variance, stop *feat }

func ln(c, s, w float64) *feat { return &feat{true, c, s, w} }
func nd(m, s, w float64) *feat { return &feat{false, m, s, w} }

var modeProfiles = map[string]profile{
	"stationary": {ln(0.4, 1.2, 1), ln(1.5, 1.5, .7), nil, nil, nd(.9, .15, .6)},
	"walking":    {ln(4.5, .35, 1), ln(6.5, .4, .7), nd(12, 8, .8), nd(1.5, 1.5, .25), nd(.15, .2, .4)},
	"running":    {ln(10, .25, 1), ln(14, .3, .7), nd(6, 5, .8), nd(2.5, 2, .25), nd(.05, .1, .4)},
	"cycling":    {ln(17, .35, 1), ln(28, .35, .7), nd(3, 3, .8), nd(4, 3, .25), nd(.08, .15, .4)},
	"driving":    {ln(55, .75, 1), ln(110, .6, .7), nd(1.2, 1.5, .8), nd(14, 10, .25), nd(.15, .2, .4)},
	"train":      {ln(110, .45, 1), ln(170, .5, .7), nd(.3, .5, .8), nd(8, 6, .25), nd(.05, .1, .4)},
	"flying":     {ln(500, .5, 1), ln(750, .4, .7), nd(.1, .3, .8), nd(30, 25, .25), nd(.01, .05, .4)},
	"boat":       {ln(15, .9, 1), nil, nil, nil, nil},
}

// Activity hints, as Dawarich maps Google and Overland types.
var activityModes = map[string]string{
	"STILL": "stationary", "WALKING": "walking", "ON_FOOT": "walking", "RUNNING": "running",
	"CYCLING": "cycling", "ON_BICYCLE": "cycling", "IN_VEHICLE": "driving", "IN_ROAD_VEHICLE": "driving",
	"IN_PASSENGER_VEHICLE": "driving", "DRIVING": "driving", "AUTOMOTIVE": "driving", "IN_RAIL_VEHICLE": "train",
	"IN_BUS": "bus", "BUS": "bus", "IN_SUBWAY": "train", "IN_TRAM": "train", "IN_TRAIN": "train", "TRAIN": "train",
	"IN_FERRY": "boat", "SAILING": "boat", "FLYING": "flying", "IN_AIRPLANE": "flying", "MOTORCYCLING": "motorcycle",
	"STATIONARY": "stationary",
}

// normalizeActivity turns a source's activity label into one of our modes.
func normalizeActivity(s string) string {
	return activityModes[strings.ToUpper(strings.TrimSpace(s))]
}

var hintBoost = math.Log(1 + 8*0.6) // Dawarich's DEFAULT_PROBABILITY through boost()

type mrow struct {
	ts                   int64
	lat, lon             float64
	acc, alt             *float64
	velocity             *float64
	hint                 string
	dt, dist, bearing    float64
	hasPrev, hasBearing  bool
	speed                float64
	speedValid, hasSpeed bool
	fromPhone            bool // the speed is the one the phone reported, not worked out from positions
	bearingDelta         float64
	hasDelta             bool
}

type mwindow struct {
	start, end                       int64
	gapBefore, sparse                bool
	p50, p95, altP50                 float64
	hasAlt                           bool
	heading, variance, stop          float64
	hasHeading, hasVariance, hasStop bool
	hints                            map[string]float64
	vmode                            string  // the mode of a vehicle the person was in (vehicles.go)
	vfrac                            float64 // how much of the window that vehicle covers
	vstrong                          bool    // its signal was marked strong (a head-unit session: Android Auto, CarPlay)
}

// DetectSegments splits a trip's fixes into mode segments. Fixes must be in
// time order. Too little data yields one segment guessed from speed alone.
func DetectSegments(pts []Point) []Segment { return DetectSegmentsWith(pts, nil) }

// DetectSegmentsWith is DetectSegments leaning toward the modes of the vehicles the person was in (spans).
func DetectSegmentsWith(pts []Point, spans []vSpan) []Segment {
	rows := prepRows(pts)
	if len(rows) < 2 || rows[len(rows)-1].ts-rows[0].ts < 30 {
		return fallbackSegment(pts)
	}
	windows := makeWindows(rows)
	if len(windows) == 0 {
		return fallbackSegment(pts)
	}
	markVehicleWindows(windows, spans)
	modes := decode(windows)
	segs := assemble(rows, windows, modes)
	if len(segs) == 0 {
		return fallbackSegment(pts)
	}
	return vehicleContinuity(rows, fixPlausibility(rows, segs), spans)
}

// How hard a vehicle the person was in pulls the detection: well above the phone's own activity guess (the user
// said what this signal means; the phone only guessed), pushing away the other wheeled modes it is most often
// confused with. Standing still is left alone: being connected never makes anyone move.
const (
	vehicleBoost       = 4.0
	vehiclePenalty     = 3.0
	vehicleWalkPenalty = 1.0 // only for strong signals: Bluetooth alone reaches across a car park
)

var wheeledModes = map[string]bool{"cycling": true, "driving": true, "motorcycle": true, "bus": true, "train": true, "boat": true}

// markVehicleWindows notes, on each window, the vehicle covering most of it. A window faster than the vehicle's
// speed limit (a bike on a car rack) keeps no vehicle.
func markVehicleWindows(ws []mwindow, spans []vSpan) {
	if len(spans) == 0 {
		return
	}
	for i := range ws {
		w := &ws[i]
		d := float64(max(w.end-w.start, 1))
		for _, sp := range spans {
			if sp.maxKmh > 0 && w.p50 > sp.maxKmh {
				continue
			}
			f := float64(overlap(sp.start, sp.end, w.start, w.end)) / d
			if f <= 0 {
				continue
			}
			if w.vmode == "" || sp.strong && !w.vstrong || sp.strong == w.vstrong && f > w.vfrac {
				w.vmode, w.vfrac, w.vstrong = sp.mode, math.Min(f, 1), sp.strong
			}
		}
	}
}

func prepRows(pts []Point) []mrow {
	rows := make([]mrow, len(pts))
	for i, p := range pts {
		r := mrow{ts: p.TS, lat: p.Lat, lon: p.Lon, acc: p.Acc, alt: p.Alt, velocity: p.Speed, hint: hintOf(p.Activity)}
		if i > 0 {
			q := pts[i-1]
			r.hasPrev = true
			r.dt = float64(p.TS - q.TS)
			r.dist = haversine(q.Lat, q.Lon, p.Lat, p.Lon)
			if r.dist > 0 {
				r.bearing, r.hasBearing = bearing(q.Lat, q.Lon, p.Lat, p.Lon), true
			}
		}
		rows[i] = r
	}
	calibrateSpeeds(rows)
	var prevValid *float64
	for i := range rows {
		r := &rows[i]
		resolveSpeed(r, prevValid)
		if r.speedValid {
			v := r.speed
			prevValid = &v
		}
		if i > 0 && rows[i-1].hasBearing && r.hasBearing {
			d := math.Mod(math.Abs(r.bearing-rows[i-1].bearing), 360)
			if d > 180 {
				d = 360 - d
			}
			r.bearingDelta, r.hasDelta = d, true
		}
	}
	return rows
}

// hintOf is the phone's activity label, unless the user turned activity hints off.
func hintOf(a string) string {
	if curSpeedCfg().activityHint {
		return a
	}
	return ""
}

func bearing(lat1, lon1, lat2, lon2 float64) float64 {
	φ1, φ2 := lat1*math.Pi/180, lat2*math.Pi/180
	dλ := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dλ) * math.Cos(φ2)
	x := math.Cos(φ1)*math.Sin(φ2) - math.Sin(φ1)*math.Cos(φ2)*math.Cos(dλ)
	return math.Mod(math.Atan2(y, x)*180/math.Pi+360, 360)
}

// calibrateSpeeds detects stored speeds in km/h, mph or knots (Dawarich's
// SpeedCalibrator) by comparing them with speeds derived from positions.
func calibrateSpeeds(rows []mrow) {
	cfg := curSpeedCfg()
	if cfg.source == speedDerived {
		for i := range rows {
			rows[i].velocity = nil
		}
		return
	}
	scale := cfg.storedScale // the user said what unit the stored speeds are in
	if scale == 0 {
		ratio, n := speedRatio(rows)
		if n < 20 {
			return
		}
		if _, sc, ok := unitForRatio(ratio); ok {
			scale = sc
		}
	}
	if scale == 0 || scale == 1 {
		return
	}
	for i := range rows {
		if v := rows[i].velocity; v != nil && *v >= 0 {
			s := *v * scale
			rows[i].velocity = &s
		}
	}
}

func derivedSpeed(r *mrow) (float64, bool) {
	if !r.hasPrev || r.dt <= 0 || r.dt > tGapResetS {
		return 0, false
	}
	return r.dist / r.dt, true
}

func resolveSpeed(r *mrow, prevValid *float64) {
	var stored *float64
	if r.velocity != nil {
		if *r.velocity < 0 {
			return
		}
		stored = r.velocity
		if curSpeedCfg().source != speedReported {
			// A reported speed far below how fast the position really moved is stale or a phone's "no
			// speed" zero (Home Assistant's Android app rounds to whole m/s and often says 0 or 1 while
			// driving). A speed above it is left alone: the car may have slowed between the fixes.
			if d, ok := derivedSpeed(r); ok && r.dist > math.Max(ptrOr(r.acc, 0), 50) && *stored < d/3 {
				stored = nil
			}
		}
	}
	speed := 0.0
	if stored != nil {
		speed = *stored
	} else if d, ok := derivedSpeed(r); ok {
		speed = d
	} else {
		return
	}
	r.speed, r.hasSpeed = speed, true
	if r.acc != nil && *r.acc > tAccuracyMask {
		return
	}
	if stored != nil {
		r.speedValid, r.fromPhone = true, true
		return
	}
	if r.dt <= 0 {
		return
	}
	r.speedValid = prevValid == nil || math.Abs(speed-*prevValid)/r.dt <= tAccelMask
}

func ptrOr(p *float64, d float64) float64 {
	if p == nil {
		return d
	}
	return *p
}

func makeWindows(rows []mrow) []mwindow {
	var out []mwindow
	var chain []mrow
	first := true
	flush := func() {
		ws := chainWindows(chain)
		for i := range ws {
			ws[i].gapBefore = !first && i == 0
		}
		if len(chain) > 0 {
			first = false
		}
		out = append(out, ws...)
		chain = nil
	}
	for _, r := range rows {
		if len(chain) > 0 && r.hasPrev && r.dt > tGapResetS {
			flush()
			r.hasPrev, r.dt, r.dist = false, 0, 0
		}
		chain = append(chain, r)
	}
	flush()
	return out
}

func chainWindows(rows []mrow) []mwindow {
	if len(rows) == 0 {
		return nil
	}
	firstTS, lastTS := rows[0].ts, rows[len(rows)-1].ts
	var dts []float64
	for _, r := range rows {
		if r.hasPrev && r.dt > 0 {
			dts = append(dts, r.dt)
		}
	}
	span := int64(tWindowS)
	if len(dts) > 0 {
		if s := int64(math.Ceil(mean(dts) * 3)); s > span {
			span = s
		}
	}
	step := span / 2
	var out []mwindow
	left := 0
	lastWS := max(lastTS-span, firstTS)
	for ws := firstTS; ws <= lastWS+step-1; ws += step {
		// The last window ends at the last fix, so the end of a trip (often its fastest part, once the
		// phone has woken up) is always scored, not lost to the step not dividing the chain evenly.
		ws := min(ws, lastWS)
		we := ws + span
		if ws == lastWS {
			we = lastTS + 1
		}
		for left < len(rows) && rows[left].ts < ws {
			left++
		}
		right := left
		for right < len(rows) && rows[right].ts < we {
			right++
		}
		if w, ok := buildWindow(rows[left:right], ws, we); ok {
			// A window that falls in a stretch of silence between two fixes is still moving, if the
			// fixes are far apart: use the speed of that whole interval, not just the fixes inside.
			if net := netSpeedKmh(rows, max(left, 1), ws, we); net > w.p50 {
				w.p50 = net
				w.p95 = math.Max(w.p95, net)
			}
			out = append(out, w)
		}
	}
	return out
}

// netSpeedKmh is how fast the position moved across a window, counting the silent stretches between fixes:
// the distance of every long interval that really went somewhere, spread evenly over its length, divided
// by the time the window's intervals cover. A phone that reports in bursts from one spot and then jumps a
// few kilometres has a median speed of zero, but this is the speed of the train. Jitter never counts: an
// interval has to be at least 20 s long and cover more than 100 m (and twice the accuracy).
func netSpeedKmh(rows []mrow, from int, ws, we int64) float64 {
	var moved, covered float64
	for i := from; i < len(rows) && rows[i-1].ts < we; i++ {
		r := rows[i]
		if !r.hasPrev || r.dt <= 0 {
			continue
		}
		lo, hi := max(rows[i-1].ts, ws), min(r.ts, we)
		if hi <= lo {
			continue
		}
		covered += float64(hi - lo)
		if r.dt >= 20 && r.dist >= math.Max(100, 2*ptrOr(r.acc, 0)) {
			moved += r.dist * float64(hi-lo) / r.dt
		}
	}
	if covered <= 0 {
		return 0
	}
	return moved / covered * 3.6
}

func buildWindow(rows []mrow, start, end int64) (mwindow, bool) {
	var speeds, moving, dts []float64
	var alts []float64
	var headings []float64
	validCount := 0
	for _, r := range rows {
		if r.hasPrev && r.dt > 0 {
			dts = append(dts, r.dt)
		}
		if !r.speedValid {
			continue
		}
		validCount++
		kmh := r.speed * 3.6
		speeds = append(speeds, kmh)
		if kmh > 2 {
			moving = append(moving, kmh)
		}
		if r.alt != nil && *r.alt > -500 && *r.alt < 20000 {
			alts = append(alts, *r.alt)
		}
		if r.hasDelta && r.dt > 0 {
			headings = append(headings, r.bearingDelta/r.dt)
		}
	}
	if validCount < 2 {
		return mwindow{}, false
	}
	sort.Float64s(speeds)
	w := mwindow{start: start, end: end, p50: percentile(speeds, .5), p95: percentile(speeds, .95), hints: map[string]float64{}}
	w.stop, w.hasStop = float64(len(speeds)-len(moving))/float64(len(speeds)), true
	if len(headings) > 0 {
		w.heading, w.hasHeading = mean(headings), true
	}
	if len(moving) >= 2 {
		w.variance, w.hasVariance = stddev(moving), true
	}
	if len(alts) >= 3 && float64(len(alts)) >= float64(validCount)/2 {
		sort.Float64s(alts)
		w.altP50, w.hasAlt = percentile(alts, .5), true
	}
	w.sparse = len(dts) > 0 && mean(dts) > tSparseDT
	for _, r := range rows {
		if m := normalizeActivity(r.hint); m != "" {
			w.hints[m] += hintBoost / float64(len(rows))
			if m == "driving" && (strings.EqualFold(r.hint, "IN_VEHICLE") || strings.EqualFold(r.hint, "AUTOMOTIVE")) {
				w.hints["train"] += hintBoost * 0.7 / float64(len(rows))
			}
		}
	}
	return w, true
}

func percentile(sorted []float64, f float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := f * float64(len(sorted)-1)
	lo, hi := sorted[int(math.Floor(rank))], sorted[int(math.Ceil(rank))]
	return lo + (hi-lo)*(rank-math.Floor(rank))
}

func mean(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func stddev(v []float64) float64 {
	m := mean(v)
	s := 0.0
	for _, x := range v {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(v)-1))
}

func featureScore(f *feat, value float64, has, sparse, droppable bool) float64 {
	if f == nil || !has || (sparse && droppable) {
		return 0
	}
	sigma := f.b
	if f.logNormal {
		if sparse {
			sigma *= 1.5
		}
		x, mu := math.Log(value+0.1), math.Log(f.a)
		return f.w * (-((x-mu)*(x-mu))/(2*sigma*sigma) - math.Log(sigma))
	}
	return f.w * (-((value-f.a)*(value-f.a))/(2*sigma*sigma) - math.Log(sigma))
}

func scoreMode(mode string, w mwindow) float64 {
	p, ok := modeProfiles[mode]
	if !ok {
		p = modeProfiles["driving"] // bus, motorcycle move like traffic
	}
	s := featureScore(p.p50, w.p50, true, w.sparse, false) +
		featureScore(p.p95, w.p95, true, w.sparse, false) +
		featureScore(p.heading, w.heading, w.hasHeading, w.sparse, true) +
		featureScore(p.variance, w.variance, w.hasVariance, w.sparse, true) +
		featureScore(p.stop, w.stop, w.hasStop, w.sparse, true)
	if mode == "flying" && w.hasAlt && w.altP50 >= 2500 && w.p50 >= 180 && w.stop < 0.1 {
		s += 2
	}
	// The source said "in a vehicle" for most of the window: at a speed a bike could also do, that is not a bike.
	if (mode == "cycling" || mode == "walking" || mode == "running") && w.p50 > 12 &&
		math.Max(math.Max(w.hints["driving"], w.hints["bus"]), math.Max(w.hints["motorcycle"], w.hints["train"]))/hintBoost >= 0.5 {
		s -= 2
	}
	if w.vmode != "" {
		switch {
		case mode == w.vmode:
			s += vehicleBoost * w.vfrac
		case wheeledModes[mode]:
			s -= vehiclePenalty * w.vfrac
		case w.vstrong && (mode == "walking" || mode == "running"):
			s -= vehicleWalkPenalty * w.vfrac
		}
	}
	return s + modePriors[mode] + w.hints[mode]
}

func emissions(w mwindow) map[string]float64 {
	out := map[string]float64{}
	for _, m := range inferredModes {
		if !modeDisabled(m) {
			out[m] = scoreMode(m, w)
		}
	}
	for m := range w.hints {
		if hintOnlyModes[m] && !modeDisabled(m) {
			out[m] = scoreMode(m, w)
		}
	}
	if w.vmode != "" && hintOnlyModes[w.vmode] && !modeDisabled(w.vmode) {
		out[w.vmode] = scoreMode(w.vmode, w) // a motorcycle the user set up counts like a hint of one
	}
	return out
}

func transition(from, to string) float64 {
	switch {
	case from == to:
		return 0
	case from == "flying" || to == "flying":
		return -6
	case from == "stationary" || from == "walking" || to == "stationary" || to == "walking":
		return -2.5
	case (from == "driving" && to == "train") || (from == "train" && to == "driving"):
		return -8
	}
	return -5
}

func decode(windows []mwindow) []string {
	out := make([]string, 0, len(windows))
	start := 0
	for i := 1; i <= len(windows); i++ {
		if i == len(windows) || windows[i].gapBefore {
			out = append(out, viterbi(windows[start:i])...)
			start = i
		}
	}
	return out
}

func viterbi(ws []mwindow) []string {
	em := make([]map[string]float64, len(ws))
	set := map[string]bool{}
	for i, w := range ws {
		em[i] = emissions(w)
		for m := range em[i] {
			set[m] = true
		}
	}
	var modes []string
	for m := range set {
		modes = append(modes, m)
	}
	sort.Strings(modes)
	score := func(i int, m string) float64 {
		if v, ok := em[i][m]; ok {
			return v
		}
		return -1e4
	}
	cur := map[string]float64{}
	for _, m := range modes {
		cur[m] = score(0, m)
	}
	back := make([]map[string]string, len(ws))
	for i := 1; i < len(ws); i++ {
		next, ptr := map[string]float64{}, map[string]string{}
		for _, to := range modes {
			best, bestV := "", math.Inf(-1)
			for _, from := range modes {
				if v := cur[from] + transition(from, to); v > bestV {
					best, bestV = from, v
				}
			}
			ptr[to], next[to] = best, bestV+score(i, to)
		}
		cur, back[i] = next, ptr
	}
	last, lastV := "", math.Inf(-1)
	for _, m := range modes {
		if cur[m] > lastV {
			last, lastV = m, cur[m]
		}
	}
	path := make([]string, len(ws))
	path[len(ws)-1] = last
	for i := len(ws) - 1; i > 0; i-- {
		path[i-1] = back[i][path[i]]
	}
	return path
}

func assemble(rows []mrow, ws []mwindow, modes []string) []Segment {
	type run struct {
		mode       string
		start, end int64
	}
	var runs []run
	for i, w := range ws {
		end := rows[len(rows)-1].ts
		if i+1 < len(ws) {
			if ws[i+1].gapBefore {
				for j := len(rows) - 1; j >= 0; j-- {
					if rows[j].ts < ws[i+1].start {
						end = rows[j].ts
						break
					}
				}
			} else {
				end = ws[i+1].start
			}
		}
		if n := len(runs); n > 0 && runs[n-1].mode == modes[i] && !w.gapBefore {
			runs[n-1].end = end
		} else {
			runs = append(runs, run{modes[i], w.start, end})
		}
	}
	var segs []Segment
	for _, r := range runs {
		var seg []mrow
		for _, row := range rows {
			if row.ts >= r.start && row.ts <= r.end {
				seg = append(seg, row)
			}
		}
		if len(seg) < 2 || seg[len(seg)-1].ts-seg[0].ts < tMinSliver {
			continue
		}
		d := 0.0
		pos := make([]Point, len(seg))
		for i, row := range seg {
			if i > 0 {
				d += haversine(seg[i-1].lat, seg[i-1].lon, row.lat, row.lon)
			}
			pos[i] = Point{TS: row.ts, Lat: row.lat, Lon: row.lon}
		}
		// The top speed is one that was held: over two 30-second stretches in a row from the positions, or
		// reported at two fixes in a row. One wrong fix or one odd reading is not a top speed.
		maxV := math.Max(peakKmh(pos), sustainedReportedKmh(seg))
		dur := float64(seg[len(seg)-1].ts - seg[0].ts)
		segs = append(segs, Segment{Mode: r.mode, Start: seg[0].ts, End: seg[len(seg)-1].ts,
			DistanceM: math.Round(d), AvgKmh: math.Round(d/dur*36) / 10, MaxKmh: math.Round(math.Max(maxV, d/dur*3.6)*10) / 10})
	}
	// Overlaps can only come from rounding; trim them.
	for i := 1; i < len(segs); i++ {
		if segs[i].Start < segs[i-1].End {
			segs[i].Start = segs[i-1].End
		}
	}
	return segs
}

// fallbackSegment: sparse data (Home Assistant reports on change, so a trip
// may be 3 fixes) still deserves a mode. Score one sparse window built from
// the trip's average and peak speed.
func fallbackSegment(pts []Point) []Segment {
	if len(pts) < 2 {
		return nil
	}
	d, maxV := 0.0, 0.0
	var hints []string
	for i := 1; i < len(pts); i++ {
		step := haversine(pts[i-1].Lat, pts[i-1].Lon, pts[i].Lat, pts[i].Lon)
		d += step
		if dt := pts[i].TS - pts[i-1].TS; dt >= 20 && dt <= 900 {
			maxV = math.Max(maxV, step/float64(dt)*3.6)
		}
	}
	for _, p := range pts {
		if h := hintOf(p.Activity); h != "" {
			hints = append(hints, h)
		}
	}
	dur := float64(pts[len(pts)-1].TS - pts[0].TS)
	if dur <= 0 {
		return nil
	}
	avg := d / dur * 3.6
	w := mwindow{p50: avg, p95: math.Max(avg, maxV), sparse: true, hints: map[string]float64{}}
	for _, h := range hints {
		if m := normalizeActivity(h); m != "" {
			w.hints[m] += hintBoost / float64(len(pts))
		}
	}
	best, bestV := "unknown", math.Inf(-1)
	for m, v := range emissions(w) {
		if m == "stationary" {
			continue
		}
		if v > bestV {
			best, bestV = m, v
		}
	}
	return []Segment{{Mode: best, Start: pts[0].TS, End: pts[len(pts)-1].TS, DistanceM: math.Round(d), AvgKmh: math.Round(avg*10) / 10, MaxKmh: math.Round(math.Max(maxV, avg)*10) / 10}}
}

// dominantMode is the moving mode that took the most time, unless the trip's average speed is more than that
// mode can do (a train ride with a few minutes of walking at each end is not "walked"): then the one that
// covered the most ground.
func dominantMode(segs []Segment) string {
	t, dm := map[string]int64{}, map[string]float64{}
	var total, dur float64
	for _, s := range segs {
		total += s.DistanceM // ground covered, whatever the segment was called
		dur += float64(s.End - s.Start)
		if s.Mode != "stationary" {
			t[s.Mode] += s.End - s.Start
			dm[s.Mode] += s.DistanceM
		}
	}
	pick := func(by func(string) float64) string {
		best, bestV := "unknown", math.Inf(-1)
		for m := range t {
			if v := by(m); v > bestV || v == bestV && m < best {
				best, bestV = m, v
			}
		}
		return best
	}
	best := pick(func(m string) float64 { return float64(t[m]) })
	if c := modeCapKmh[best]; c > 0 && dur > 0 && total/dur*3.6 > c {
		return pick(func(m string) float64 { return dm[m] })
	}
	return best
}
