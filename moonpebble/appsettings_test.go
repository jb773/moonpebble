package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppSettingsLive(t *testing.T) {
	st := newStore(t)
	dir := t.TempDir()
	cfg := &Config{
		Timeline: defaultTimeline, Loc: time.UTC, Geocoder: "photon", DistanceUnit: "km", TileURL: defaultTiles,
		PublishSensors: true, exportDirBase: dir, ExportDir: dir,
	}
	cfg.baseApp = AppSettings{Geocoder: "photon", DistanceUnit: "km", TileURL: defaultTiles, PublishSensors: true, TrackedEntities: []string{}, ExportToShare: true}
	geo := NewGeocoder(cfg, st)
	s := newServer(cfg, st, nil, geo)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	if !geo.on() || geo.Provider() == "none" {
		t.Fatal("geocoder should start on")
	}
	var got appReply
	if err := json.Unmarshal(get(t, srv.URL+"/api/settings/app"), &got); err != nil {
		t.Fatal(err)
	}
	a := got.Values
	a.Geocoder, a.GeocoderURL, a.GeocoderLanguage = "nominatim", "http://192.168.1.10:8080", "de"
	a.DistanceUnit, a.PublishSensors, a.ExportToShare = "mi", false, false
	a.TrackedEntities = []string{"person.sam", "device_tracker.car"}
	if code, body := putJSON(t, srv.URL+"/api/settings/app", a); code != 200 {
		t.Fatalf("put: %d %s", code, body)
	}
	if c := geo.conf(); c.provider != "nominatim" || c.base != "http://192.168.1.10:8080" || c.lang != "de" {
		t.Fatalf("geocoder not reconfigured: %+v", c)
	}
	if cfg.DistanceUnit != "mi" || cfg.PublishSensors || cfg.ExportDir != "" || len(cfg.Entities) != 2 {
		t.Fatalf("not applied: %+v", cfg)
	}

	// Off means off, and it can come back without a restart.
	a.Geocoder = "none"
	putJSON(t, srv.URL+"/api/settings/app", a)
	if geo.on() || geo.Provider() != "none" {
		t.Fatal("geocoder should be off")
	}
	if addr, pending := geo.Cached(52.5, 13.4); addr != nil || pending {
		t.Fatal("an off geocoder must not queue lookups")
	}
	a.Geocoder, a.ExportToShare = "photon", true
	putJSON(t, srv.URL+"/api/settings/app", a)
	if !geo.on() || cfg.ExportDir != dir {
		t.Fatalf("not back on: %v %q", geo.on(), cfg.ExportDir)
	}

	// Mistakes are refused and change nothing.
	for _, bad := range []func(*AppSettings){
		func(a *AppSettings) { a.Geocoder = "bing" },
		func(a *AppSettings) { a.GeocoderURL = "ftp://x" },
		func(a *AppSettings) { a.GeocoderLanguage = "english please" },
		func(a *AppSettings) { a.TileURL = "https://example.com/tiles.png" },
		func(a *AppSettings) { a.DistanceUnit = "furlongs" },
		func(a *AppSettings) { a.TrackedEntities = []string{"light.kitchen"} },
	} {
		b := a
		bad(&b)
		if code, _ := putJSON(t, srv.URL+"/api/settings/app", b); code != 400 {
			t.Fatalf("accepted %+v", b)
		}
	}
	if code, _ := putJSON(t, srv.URL+"/api/settings/app", map[string]bool{"reset": true}); code != 200 || cfg.DistanceUnit != "km" || !cfg.PublishSensors {
		t.Fatalf("reset: %+v", cfg)
	}

	// It is remembered by a new server on the same database.
	putJSON(t, srv.URL+"/api/settings/app", a)
	cfg2 := &Config{Timeline: defaultTimeline, Loc: time.UTC, baseApp: cfg.baseApp, exportDirBase: dir}
	s2 := newServer(cfg2, st, nil, NewGeocoder(cfg2, st))
	s2.loadApp()
	if cfg2.Geocoder != "photon" || cfg2.DistanceUnit != "mi" {
		t.Fatalf("not reloaded: %+v", cfg2)
	}
}

func TestOldAddonOptionsAreKept(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "x")
	st := newStore(t)
	cfg := &Config{Timeline: TimelineConfig{StayRadiusM: 250, StayMinSec: 1800, MergeGapSec: 900, MaxAccuracyM: 250, MinPoints: 1}, Loc: time.UTC}
	cfg.baseTimeline = cfg.Timeline
	cfg.baseApp = AppSettings{Geocoder: "nominatim", GeocoderURL: "http://geo.lan", DistanceUnit: "mi", PublishSensors: true, TrackedEntities: []string{"person.sam"}}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	s.loadProcessing()
	s.loadApp()

	// The add-on is later updated and the options are gone: defaults would now be the built-in ones.
	cfg2 := &Config{Timeline: defaultTimeline, Loc: time.UTC}
	cfg2.baseTimeline = cfg2.Timeline
	cfg2.baseApp = AppSettings{Geocoder: "photon", DistanceUnit: "km", PublishSensors: true, TrackedEntities: []string{}}
	s2 := newServer(cfg2, st, nil, NewGeocoder(cfg2, st))
	s2.loadProcessing()
	s2.loadApp()
	if cfg2.Geocoder != "nominatim" || cfg2.GeocoderURL != "http://geo.lan" || cfg2.DistanceUnit != "mi" || len(cfg2.Entities) != 1 {
		t.Fatalf("app options lost: %+v", cfg2)
	}
	if cfg2.Timeline.StayRadiusM != 250 || cfg2.Timeline.StayMinSec != 1800 {
		t.Fatalf("stay options lost: %+v", cfg2.Timeline)
	}
}

func TestImportFolderNames(t *testing.T) {
	st := newStore(t)
	uid, _ := st.CreateUser("Sam Smith", "", "#ff0000")
	_ = uid
	dir := t.TempDir()
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir(), WatchDir: dir}, st, nil, nil)
	// A folder with a space or an underscore still finds the person.
	for _, name := range []string{"Sam Smith", "sam_smith", "sam-smith"} {
		sub := filepath.Join(dir, name)
		os.MkdirAll(sub, 0o755)
		doc := `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1700000000}}]}`
		f := filepath.Join(sub, "track-"+name+".geojson")
		os.WriteFile(f, []byte(doc), 0o644)
		old := time.Now().Add(-time.Minute)
		os.Chtimes(f, old, old)
	}
	s.scanWatchDir(dir)
	us, _ := st.Users()
	if len(us) != 1 || len(us[0].Sources) == 0 {
		t.Fatalf("nothing filed under the person: %+v", us)
	}
	// And the hyphenated folder is there for next time.
	if fi, err := os.Stat(filepath.Join(dir, "sam-smith")); err != nil || !fi.IsDir() {
		t.Fatalf("person folder not made: %v", err)
	}
}

func TestDistanceUnitDefaults(t *testing.T) {
	st := newStore(t)
	mk := func(zone string, ha *HA) *Server {
		loc, _ := time.LoadLocation(zone)
		return newServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, ha, nil)
	}
	// Explicit choices win, whatever the country.
	if mk("Europe/Berlin", nil).resolveUnit("mi") != "mi" || mk("America/Chicago", nil).resolveUnit("km") != "km" {
		t.Fatal("an explicit unit must win")
	}
	// Automatic without Home Assistant: the time zone decides.
	if got := mk("America/Chicago", nil).resolveUnit("auto"); got != "mi" {
		t.Fatalf("Chicago: %s", got)
	}
	if got := mk("Pacific/Honolulu", nil).resolveUnit("auto"); got != "mi" {
		t.Fatalf("Honolulu: %s", got)
	}
	if got := mk("Europe/Berlin", nil).resolveUnit("auto"); got != "km" {
		t.Fatalf("Berlin: %s", got)
	}
	if got := mk("America/Toronto", nil).resolveUnit("auto"); got != "km" {
		t.Fatalf("Toronto: %s", got)
	}
	// Home Assistant's own unit system outranks the zone (a US house, a phone abroad).
	ha := &HA{st: st, ignored: map[string]bool{}, unitSys: "mi"}
	if got := mk("Europe/Berlin", ha).resolveUnit("auto"); got != "mi" {
		t.Fatalf("HA says miles, got %s", got)
	}
}

func TestStoredKilometersBecomeAutomaticOnce(t *testing.T) {
	st := newStore(t)
	st.SetSetting(appKey, `{"geocoder":"photon","distance_unit":"km","publish_sensors":true,"tracked_entities":[]}`)
	loc, _ := time.LoadLocation("America/New_York")
	cfg := &Config{Timeline: defaultTimeline, Loc: loc}
	cfg.baseApp = AppSettings{Geocoder: "photon", DistanceUnit: "auto", PublishSensors: true, TrackedEntities: []string{}}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	s.loadApp()
	if cfg.DistanceUnit != "mi" {
		t.Fatalf("a US install that never chose should now be in miles: %q", cfg.DistanceUnit)
	}
	// After that, a deliberate choice sticks.
	a := s.app()
	a.DistanceUnit = "km"
	b, _ := json.Marshal(a)
	st.SetSetting(appKey, string(b))
	s2 := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	s2.loadApp()
	if cfg.DistanceUnit != "km" {
		t.Fatalf("a chosen km was overridden: %q", cfg.DistanceUnit)
	}
}

func TestDebadge(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DistanceUnit: "km"}
	cfg.baseApp = AppSettings{Geocoder: "photon", DistanceUnit: "km", PublishSensors: true, TrackedEntities: []string{}}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	conf := func() bool {
		var c struct {
			Debadge bool `json:"debadge"`
		}
		json.Unmarshal(get(t, srv.URL+"/api/config"), &c)
		return c.Debadge
	}
	if conf() {
		t.Fatal("branding should be shown by default")
	}
	var got appReply
	json.Unmarshal(get(t, srv.URL+"/api/settings/app"), &got)
	a := got.Values
	a.Debadge = true
	if code, body := putJSON(t, srv.URL+"/api/settings/app", a); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if !conf() {
		t.Fatal("debadge not applied")
	}
	// Remembered.
	cfg2 := &Config{Timeline: defaultTimeline, Loc: time.UTC, baseApp: cfg.baseApp}
	s2 := newServer(cfg2, st, nil, NewGeocoder(cfg2, st))
	s2.loadApp()
	if !cfg2.Debadge {
		t.Fatal("debadge not remembered")
	}
}
