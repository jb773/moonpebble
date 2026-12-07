package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"sync/atomic"
	"time"
)

// Settings → Data processing: how fixes become visits and trips, which
// readings count as noise, and which transport modes may be guessed. Dawarich
// keeps these per account; here they belong to the whole install (one
// household, one set of rules) and apply to everyone's history at once.
//
// Everything is computed on read, so "recalculate" is just forgetting caches.

type Processing struct {
	VisitRadiusM      float64  `json:"visit_radius_meters"`
	VisitMinMinutes   int      `json:"visit_min_duration_minutes"`
	VisitMinPoints    int      `json:"visit_min_points"`
	MergeMinutes      int      `json:"merge_threshold_minutes"`
	GPSFiltering      bool     `json:"gps_filtering_enabled"`
	AccuracyFilter    bool     `json:"gps_accuracy_filter_enabled"`
	AccuracyThreshold float64  `json:"gps_accuracy_threshold"`
	CityMinMinutes    int      `json:"min_minutes_spent_in_city"`
	DisabledModes     []string `json:"disabled_transportation_modes"`
	Timezone          string   `json:"timezone"` // empty = Home Assistant's

	// Speed and activity. Speeds are stored in m/s.
	SpeedSource      string `json:"speed_source"`       // auto | reported | derived
	SpeedUnit        string `json:"speed_unit"`         // unit of speeds already stored: auto | m/s | km/h | mph | knots
	HASpeedUnit      string `json:"ha_speed_unit"`      // unit Home Assistant reports speed in
	UseActivityHints bool   `json:"use_activity_hints"` // use the phone's activity (walking, in vehicle) as a clue
}

const processingKey = "processing"

// allModes are the modes that can be switched off ("stationary" is not one).
var allModes = []string{"walking", "running", "cycling", "driving", "bus", "train", "boat", "motorcycle", "flying"}

// processingDefaults are what the add-on options / environment say.
func (c *Config) processingDefaults() Processing {
	b := c.baseTimeline
	return Processing{
		VisitRadiusM:      b.StayRadiusM,
		VisitMinMinutes:   int(b.StayMinSec / 60),
		VisitMinPoints:    max(b.MinPoints, 1),
		MergeMinutes:      int(b.MergeGapSec / 60),
		GPSFiltering:      true,
		AccuracyFilter:    true,
		AccuracyThreshold: b.MaxAccuracyM,
		CityMinMinutes:    60,
		DisabledModes:     []string{},
		SpeedSource:       speedAuto,
		SpeedUnit:         "auto",
		HASpeedUnit:       "m/s",
		UseActivityHints:  true,
	}
}

func (p Processing) validate() error {
	switch {
	case p.VisitRadiusM < 5 || p.VisitRadiusM > 500:
		return fmt.Errorf("visit radius must be between 5 and 500 m")
	case p.VisitMinMinutes < 1 || p.VisitMinMinutes > 240:
		return fmt.Errorf("minimum visit duration must be between 1 and 240 minutes")
	case p.VisitMinPoints < 1 || p.VisitMinPoints > 20:
		return fmt.Errorf("minimum points must be between 1 and 20")
	case p.MergeMinutes < 0 || p.MergeMinutes > 120:
		return fmt.Errorf("merge gap must be between 0 and 120 minutes")
	case p.AccuracyThreshold < 50 || p.AccuracyThreshold > 1000:
		return fmt.Errorf("accuracy threshold must be between 50 and 1000 m")
	case p.CityMinMinutes < 0 || p.CityMinMinutes > 1440:
		return fmt.Errorf("minimum minutes in a city must be between 0 and 1440")
	}
	if err := validSpeedSettings(p); err != nil {
		return err
	}
	if p.Timezone != "" {
		if _, err := time.LoadLocation(p.Timezone); err != nil {
			return fmt.Errorf("unknown time zone %q", p.Timezone)
		}
	}
	ok := map[string]bool{}
	for _, m := range allModes {
		ok[m] = true
	}
	for _, m := range p.DisabledModes {
		if !ok[m] {
			return fmt.Errorf("unknown transportation mode %q", m)
		}
	}
	return nil
}

// current reads the stored overrides over the defaults.
func (s *Server) processing() Processing {
	p := s.cfg.processingDefaults()
	if raw := s.st.Setting(processingKey, ""); raw != "" {
		json.Unmarshal([]byte(raw), &p) // missing keys keep their defaults
	}
	if p.DisabledModes == nil {
		p.DisabledModes = []string{}
	}
	return p
}

var disabledModes atomic.Pointer[map[string]bool]

func setDisabledModes(list []string) {
	m := map[string]bool{}
	for _, x := range list {
		if x != "stationary" {
			m[x] = true
		}
	}
	disabledModes.Store(&m)
}

func modeDisabled(m string) bool {
	if p := disabledModes.Load(); p != nil {
		return (*p)[m]
	}
	return false
}

// apply makes p the live behavior and forgets everything computed with the old.
func (s *Server) applyProcessing(p Processing) {
	t := &s.cfg.Timeline
	t.StayRadiusM = p.VisitRadiusM
	t.StayMinSec = int64(p.VisitMinMinutes) * 60
	t.MinPoints = p.VisitMinPoints
	t.MergeGapSec = int64(p.MergeMinutes) * 60
	t.JumpFilter = p.GPSFiltering
	glitchOn.Store(p.GPSFiltering)
	t.MaxAccuracyM = 1e12
	if p.AccuracyFilter {
		t.MaxAccuracyM = p.AccuracyThreshold
	}
	s.cfg.CityMinSec = int64(p.CityMinMinutes) * 60
	setDisabledModes(p.DisabledModes)
	setSpeedCfg(p)
	s.applyTimezone(p.Timezone)
}

// applyTimezone: an explicit zone wins over the TZ variable and Home Assistant's.
func (s *Server) applyTimezone(name string) {
	if name == "" {
		// "Home Assistant's" (or the TZ variable's): undo an explicit zone chosen before, now, not at the
		// next restart.
		env := os.Getenv("TZ")
		if s.cfg.TZ == env {
			return
		}
		loc := time.Local
		if env != "" {
			if l, err := time.LoadLocation(env); err == nil {
				loc = l
			}
		}
		s.cfg.TZ, s.cfg.Loc = env, loc
		if s.ha != nil {
			s.ha.mu.Lock()
			s.ha.loc = nil
			if env != "" {
				s.ha.loc = loc
			}
			s.ha.mu.Unlock()
			if env == "" {
				go func() { // fetch Home Assistant's zone again
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					s.ha.refresh(ctx)
					invalidateHistory()
				}()
			}
		}
		return
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return
	}
	s.cfg.TZ, s.cfg.Loc = name, loc
	if s.ha != nil {
		s.ha.mu.Lock()
		s.ha.loc = loc
		s.ha.mu.Unlock()
	}
}

// loadProcessing is called once at start.
func (s *Server) loadProcessing() { s.applyProcessing(s.processing()) }

type processingReply struct {
	Values   Processing `json:"values"`
	Defaults Processing `json:"defaults"`
	Modes    []string   `json:"modes"`
	Timezone string     `json:"effective_timezone"`
	Units    []string   `json:"speed_units"`
	Speeds   SpeedCheck `json:"speed_check"`
}

func (s *Server) reply() processingReply {
	loc := s.cfg.Loc
	if l := s.ha.Location(); l != nil {
		loc = l
	}
	return processingReply{Values: s.processing(), Defaults: s.cfg.processingDefaults(), Modes: allModes, Timezone: loc.String(),
		Units: speedUnitNames, Speeds: s.checkSpeeds(time.Now().Unix(), 7)}
}

func (s *Server) handleGetProcessing(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.reply())
}

// PUT /api/settings/processing — the whole object, or {"reset": true}.
func (s *Server) handlePutProcessing(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change these settings"))
		return
	}
	var in struct {
		Processing
		Reset bool `json:"reset"`
	}
	in.Processing = s.processing()
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	p := in.Processing
	if in.Reset {
		p = s.cfg.processingDefaults()
		s.st.SetSetting(processingKey, "")
	} else {
		if err := p.validate(); err != nil {
			httpErr(w, 400, err)
			return
		}
		sort.Strings(p.DisabledModes)
		b, _ := json.Marshal(p)
		if err := s.st.SetSetting(processingKey, string(b)); err != nil {
			httpErr(w, 500, err)
			return
		}
	}
	s.applyProcessing(p)
	s.cfg.DistanceUnit = s.resolveUnit(s.app().DistanceUnit) // "Automatic" follows the time zone
	s.changed()
	writeJSON(w, s.reply())
}

// POST /api/settings/recalculate forgets every calculated day and republishes
// the Home Assistant entities.
func (s *Server) handleRecalculate(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can do this"))
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}
