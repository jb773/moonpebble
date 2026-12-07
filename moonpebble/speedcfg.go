package main

import (
	"fmt"
	"sort"
	"sync/atomic"
)

// Settings → Data processing → Speed and activity: which speed mode detection uses and what unit the
// stored speeds are in. Speeds are stored in metres per second; Home Assistant's companion app reports
// m/s, but other sources (imports, other trackers) may not.

const (
	speedAuto     = "auto"     // reported speed where there is one, cross-checked against the positions
	speedReported = "reported" // reported speed wherever there is one, taken as it is
	speedDerived  = "derived"  // ignore reported speeds, work it out from the positions
)

// speedUnits maps a unit name to the factor that turns it into m/s.
var speedUnits = map[string]float64{"m/s": 1, "km/h": 1 / 3.6, "mph": 1 / 2.236936, "knots": 1 / 1.943844}

var speedUnitNames = []string{"m/s", "km/h", "mph", "knots"}

type speedCfg struct {
	source       string  // speedAuto / speedReported / speedDerived
	storedScale  float64 // factor for already-stored speeds; 0 = detect it per trip
	activityHint bool    // use the phone's activity (walking, in vehicle...) as a clue
}

var liveSpeedCfg atomic.Pointer[speedCfg]

func setSpeedCfg(p Processing) {
	c := &speedCfg{source: p.SpeedSource, storedScale: speedUnits[p.SpeedUnit], activityHint: p.UseActivityHints}
	liveSpeedCfg.Store(c)
	haSpeedScale.Store(speedUnits[p.HASpeedUnit])
}

func curSpeedCfg() speedCfg {
	if c := liveSpeedCfg.Load(); c != nil {
		return *c
	}
	return speedCfg{source: speedAuto, activityHint: true}
}

// haSpeedScale turns a speed Home Assistant reports into m/s (stored as the float's bits would be overkill:
// it is only ever written from settings).
var haSpeedScale atomicFloat

type atomicFloat struct{ v atomic.Pointer[float64] }

func (a *atomicFloat) Store(f float64) { a.v.Store(&f) }
func (a *atomicFloat) Load() float64 {
	if p := a.v.Load(); p != nil && *p > 0 {
		return *p
	}
	return 1
}

func validSpeedSettings(p Processing) error {
	switch p.SpeedSource {
	case speedAuto, speedReported, speedDerived:
	default:
		return fmt.Errorf("unknown speed source %q", p.SpeedSource)
	}
	if p.SpeedUnit != "auto" && speedUnits[p.SpeedUnit] == 0 {
		return fmt.Errorf("unknown speed unit %q", p.SpeedUnit)
	}
	if speedUnits[p.HASpeedUnit] == 0 {
		return fmt.Errorf("unknown Home Assistant speed unit %q", p.HASpeedUnit)
	}
	return nil
}

// unitForRatio names the unit a stored speed is in, given the median of stored speed / speed worked out
// from the positions, and the factor that turns it into m/s. ok is false when it fits none of them.
func unitForRatio(ratio float64) (name string, scale float64, ok bool) {
	switch {
	case ratio >= 0.6 && ratio < 1.7:
		return "m/s", 1, true
	case ratio >= 1.7 && ratio < 2.09:
		return "knots", 1 / 1.944, true
	case ratio >= 2.09 && ratio < 2.5:
		return "mph", 1 / 2.237, true
	case ratio >= 3.0 && ratio < 4.3:
		return "km/h", 1 / 3.6, true
	}
	return "", 0, false
}

// speedRatio is the median of stored speed / speed worked out from the positions, over moving fixes.
func speedRatio(rows []mrow) (ratio float64, n int) {
	var ratios []float64
	for _, r := range rows {
		if r.velocity == nil || *r.velocity <= 0 || !r.hasPrev || r.dt <= 0 || r.dt > tGapResetS {
			continue
		}
		derived := r.dist / r.dt
		if derived < 1 {
			continue
		}
		ratios = append(ratios, *r.velocity/derived)
	}
	if len(ratios) == 0 {
		return 0, 0
	}
	sort.Float64s(ratios)
	return ratios[len(ratios)/2], len(ratios)
}

// SpeedCheck is what the settings page shows about the speeds actually in the data.
type SpeedCheck struct {
	Points    int     `json:"points"`     // fixes looked at
	WithSpeed int     `json:"with_speed"` // of them, how many carry a speed
	WithAct   int     `json:"with_activity"`
	Compared  int     `json:"compared"` // moving fixes the speed was checked against the positions on
	Ratio     float64 `json:"ratio"`    // stored / derived, median
	Detected  string  `json:"detected"` // m/s, km/h, mph, knots, or "" if unclear / no data
	Days      int     `json:"days"`
}

// checkSpeeds looks at points from the last few days.
func (s *Server) checkSpeeds(now int64, days int) SpeedCheck {
	c := SpeedCheck{Days: days}
	var prev *Point
	var rows []mrow
	s.st.Points(nil, now-int64(days)*86400, now+1, func(p Point) {
		c.Points++
		if p.Speed != nil {
			c.WithSpeed++
		}
		if p.Activity != "" {
			c.WithAct++
		}
		r := mrow{velocity: p.Speed}
		if prev != nil && prev.Source == p.Source {
			r.hasPrev, r.dt, r.dist = true, float64(p.TS-prev.TS), haversine(prev.Lat, prev.Lon, p.Lat, p.Lon)
		}
		rows = append(rows, r)
		q := p
		prev = &q
	})
	ratio, n := speedRatio(rows)
	c.Compared, c.Ratio = n, ratio
	if n >= 20 {
		if name, _, ok := unitForRatio(ratio); ok {
			c.Detected = name
		}
	}
	return c
}
