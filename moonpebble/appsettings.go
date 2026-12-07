package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// What used to live in the add-on's Configuration tab, now set in the app
// (Settings → Integrations and General). The Configuration tab keeps nothing
// but a note; options an older install still has are carried over once.

type AppSettings struct {
	Geocoder         string   `json:"geocoder"` // photon | nominatim | none
	GeocoderURL      string   `json:"geocoder_url"`
	GeocoderLanguage string   `json:"geocoder_language"`
	TileURL          string   `json:"tile_url"`
	DistanceUnit     string   `json:"distance_unit"`
	PublishSensors   bool     `json:"publish_sensors"`
	TrackedEntities  []string `json:"tracked_entities"`
	ExportToShare    bool     `json:"export_to_share"`
	ThinImports      bool     `json:"thin_imports"` // skip repeated positions when importing (the importer's default)
	Debadge          bool     `json:"debadge"`      // hide the logo, name and version, so the page looks like part of Home Assistant
}

const appKey = "app"

var (
	langRe   = regexp.MustCompile(`^[a-zA-Z]{2,3}([-_][a-zA-Z0-9]{2,8})?$`)
	entityRe = regexp.MustCompile(`^(person|device_tracker)\.[a-z0-9_]+$`)
)

// appDefaults are what the environment (and, on an old install, the add-on
// options) said at start.
func (c *Config) appDefaults() AppSettings {
	return c.baseApp
}

func (a AppSettings) validate() error {
	switch a.Geocoder {
	case "photon", "nominatim", "none":
	default:
		return fmt.Errorf("address lookup must be photon, nominatim or none")
	}
	if a.GeocoderURL != "" {
		u, err := url.Parse(a.GeocoderURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("the address lookup URL must start with http:// or https://")
		}
	}
	if a.GeocoderLanguage != "" && !langRe.MatchString(a.GeocoderLanguage) {
		return fmt.Errorf("the address language must be a code like en or de")
	}
	if a.TileURL != "" && !strings.Contains(a.TileURL, "{z}") {
		return fmt.Errorf("the map tile URL must contain {z}/{x}/{y}")
	}
	if a.DistanceUnit != "km" && a.DistanceUnit != "mi" && a.DistanceUnit != "auto" {
		return fmt.Errorf("distance unit must be auto, km or mi")
	}
	for _, e := range a.TrackedEntities {
		if !entityRe.MatchString(e) {
			return fmt.Errorf("%q is not a person.* or device_tracker.* entity", e)
		}
	}
	return nil
}

// usZones are the time zones where the US customary units are the everyday ones.
var usZonePrefixes = []string{"America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles", "America/Phoenix", "America/Anchorage",
	"America/Detroit", "America/Boise", "America/Juneau", "America/Adak", "America/Indiana/", "America/Kentucky/", "America/Menominee",
	"America/North_Dakota/", "America/Nome", "America/Sitka", "America/Yakutat", "America/Metlakatla", "Pacific/Honolulu", "US/"}

// resolveUnit turns the setting into "km" or "mi". Automatic follows Home
// Assistant's unit system; without it, the time zone decides (miles in the US).
func (s *Server) resolveUnit(choice string) string {
	if choice == "km" || choice == "mi" {
		return choice
	}
	if u := s.ha.UnitSystem(); u != "" {
		return u
	}
	// The zone the app works in: Home Assistant's, else the one chosen in Settings (or TZ), else the
	// machine's own. time.Local is called "Local", which says nothing: its real name is looked up.
	name := s.cfg.TZ
	if name == "" && s.cfg.Loc != nil {
		name = s.cfg.Loc.String()
	}
	if name == "Local" || name == "" {
		name = localZoneName()
	}
	if l := s.ha.Location(); l != nil {
		name = l.String() // the zone Home Assistant is set to
	}
	for _, p := range usZonePrefixes {
		if strings.HasPrefix(name, p) {
			return "mi"
		}
	}
	return "km"
}

// localZoneName is the IANA name of the machine's zone when it can be found (TZ, or /etc/localtime's link
// target on Linux), else "".
func localZoneName() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	return ""
}

func (s *Server) app() AppSettings {
	a := s.cfg.appDefaults()
	if raw := s.st.Setting(appKey, ""); raw != "" {
		json.Unmarshal([]byte(raw), &a)
	}
	if a.TrackedEntities == nil {
		a.TrackedEntities = []string{}
	}
	return a
}

// applyApp makes a the live behavior.
func (s *Server) applyApp(a AppSettings) {
	c := s.cfg
	c.Geocoder, c.GeocoderURL, c.GeocoderLang = a.Geocoder, a.GeocoderURL, a.GeocoderLanguage
	c.TileURL = a.TileURL
	if c.TileURL == "" {
		c.TileURL = defaultTiles
	}
	c.DistanceUnit = s.resolveUnit(a.DistanceUnit)
	c.PublishSensors = a.PublishSensors
	c.Entities = append([]string(nil), a.TrackedEntities...)
	c.ExportDir = ""
	if a.ExportToShare {
		c.ExportDir = c.exportDirBase
	}
	c.Debadge = a.Debadge
	s.geo.Configure(a.Geocoder, a.GeocoderURL, a.GeocoderLanguage)
	s.exportWake()
}

// loadApp runs once at start. An add-on that still has options from before
// they moved into the app keeps them: they are written down the first time.
func (s *Server) loadApp() {
	// 0.11: the unit used to default to km whether or not anyone chose it. A stored "km" becomes
	// "automatic" once, so miles can follow US settings; Kilometers can be picked again.
	if raw := s.st.Setting(appKey, ""); raw != "" && s.st.Setting("unit_auto_v1", "") == "" {
		var a AppSettings
		if json.Unmarshal([]byte(raw), &a) == nil && a.DistanceUnit == "km" {
			a.DistanceUnit = "auto"
			if b, err := json.Marshal(a); err == nil {
				s.st.SetSetting(appKey, string(b))
			}
		}
	}
	s.st.SetSetting("unit_auto_v1", "1")
	if s.st.Setting(appKey, "") == "" && os.Getenv("SUPERVISOR_TOKEN") != "" {
		if b, err := json.Marshal(s.cfg.appDefaults()); err == nil {
			s.st.SetSetting(appKey, string(b))
		}
		if s.st.Setting(processingKey, "") == "" {
			if b, err := json.Marshal(s.cfg.processingDefaults()); err == nil {
				s.st.SetSetting(processingKey, string(b))
			}
		}
	}
	s.applyApp(s.app())
}

type appReply struct {
	Values   AppSettings `json:"values"`
	Defaults AppSettings `json:"defaults"`
	// Whether the share folder exists at all (the export switch means nothing without one).
	ExportDir string `json:"export_dir_base"`
}

func (s *Server) appReply() appReply {
	return appReply{Values: s.app(), Defaults: s.cfg.appDefaults(), ExportDir: s.cfg.exportDirBase}
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.appReply()) }

// PUT /api/settings/app: the whole object, or {"reset": true}.
func (s *Server) handlePutApp(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change these settings"))
		return
	}
	var in struct {
		AppSettings
		Reset bool `json:"reset"`
	}
	in.AppSettings = s.app()
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	a := in.AppSettings
	if in.Reset {
		a = s.cfg.appDefaults()
		s.st.SetSetting(appKey, "")
	} else {
		a.GeocoderURL = strings.TrimSpace(a.GeocoderURL)
		a.TileURL = strings.TrimSpace(a.TileURL)
		if err := a.validate(); err != nil {
			httpErr(w, 400, err)
			return
		}
		b, _ := json.Marshal(a)
		if err := s.st.SetSetting(appKey, string(b)); err != nil {
			httpErr(w, 500, err)
			return
		}
	}
	prev := s.cfg.Entities
	s.applyApp(a)
	if s.ha != nil && strings.Join(prev, ",") != strings.Join(a.TrackedEntities, ",") {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.ha.refresh(ctx)
		}()
	}
	s.changed()
	writeJSON(w, s.appReply())
}

// POST /api/settings/geocoder-test looks up a known place with the current settings.
func (s *Server) handleGeocoderTest(w http.ResponseWriter, r *http.Request) {
	if !s.geo.on() {
		writeJSON(w, map[string]any{"ok": false, "error": "Address lookup is turned off."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	res, err := s.geo.Search(ctx, "Brandenburger Tor Berlin", 52.5, 13.4)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if len(res) == 0 {
		writeJSON(w, map[string]any{"ok": false, "error": "The service answered but found nothing. Check the URL and language."})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "label": res[0].Label, "secondary": res[0].Secondary})
}
