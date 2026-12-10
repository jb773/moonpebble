// Moonpebble: a small, LAN-only location history app for Home Assistant.
// A stripped-down fork of Dawarich (https://github.com/Freika/dawarich),
// AGPL-3.0. Map, timeline, GeoJSON import. One binary, one SQLite file.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"
)

//go:embed all:web
var webFS embed.FS

var version = "0.6.1"

// Same Protomaps vector tiles Dawarich uses by default. TILE_URL may point
// at other Protomaps-schema vector tiles ({z}/{x}/{y}.mvt|.pbf) or at any
// raster XYZ source (.png/.jpg/.webp).
const defaultTiles = "https://tyles.dwri.xyz/planet/{z}/{x}/{y}.mvt"

type Config struct {
	Listen         string
	DataDir        string
	HAURL          string
	HAToken        string
	Entities       []string
	PublishSensors bool
	TZ             string
	Loc            *time.Location
	Timeline       TimelineConfig
	TileURL        string
	MaxImportMB    int64
	Geocoder       string // photon | nominatim | none
	GeocoderURL    string // self-hosted instance; empty = public
	GeocoderLang   string
	WatchDir       string
	baseApp        AppSettings    // what the environment (or an old add-on option) said; Settings overrides sit on top
	exportDirBase  string         // where the daily files go when that is switched on
	baseTimeline   TimelineConfig // what the add-on options say; Settings overrides sit on top
	CityMinSec     int64          // minimum time in a city for it to count in Stats
	ExportDir      string         // raw daily GeoJSON files are kept here; empty = off
	Debadge        bool           // no logo, name or version in the page
	DistanceUnit   string         // km | mi
}

// addonOptions mirrors addon/moonpebble/config.yaml "options".
type addonOptions struct {
	TrackedEntities []string `json:"tracked_entities"`
	PublishSensors  *bool    `json:"publish_sensors"`
	StayRadiusM     float64  `json:"stay_radius_m"`
	StayMinMinutes  int64    `json:"stay_min_minutes"`
	TileURL         string   `json:"tile_url"`
	Geocoder        string   `json:"geocoder"`
	GeocoderURL     string   `json:"geocoder_url"`
	GeocoderLang    string   `json:"geocoder_language"`
	DistanceUnit    string   `json:"distance_unit"`
	ExportToShare   *bool    `json:"export_to_share"`
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func loadConfig() *Config {
	c := &Config{
		Listen:         env("LISTEN", ":3581"),
		DataDir:        env("DATA_DIR", "./data"),
		HAURL:          os.Getenv("HA_URL"),
		HAToken:        os.Getenv("HA_TOKEN"),
		PublishSensors: env("PUBLISH_SENSORS", "true") == "true",
		TZ:             os.Getenv("TZ"),
		Timeline:       defaultTimeline,
		TileURL:        env("TILE_URL", defaultTiles),
		MaxImportMB:    4096,
		Geocoder:       env("GEOCODER", "photon"),
		GeocoderURL:    os.Getenv("GEOCODER_URL"),
		GeocoderLang:   os.Getenv("GEOCODER_LANGUAGE"),
		WatchDir:       os.Getenv("WATCH_DIR"),
		ExportDir:      os.Getenv("EXPORT_DIR"),
		DistanceUnit:   os.Getenv("DISTANCE_UNIT"), // empty: follow Home Assistant, or the time zone
	}
	flag.StringVar(&c.Listen, "listen", c.Listen, "listen address")
	flag.StringVar(&c.DataDir, "data", c.DataDir, "data directory")
	flag.Parse()

	if e := os.Getenv("TRACKED_ENTITIES"); e != "" {
		c.Entities = splitList(e)
	}
	if v, err := strconv.ParseFloat(os.Getenv("STAY_RADIUS_M"), 64); err == nil && v > 0 {
		c.Timeline.StayRadiusM = v
	}
	if v, err := strconv.ParseInt(os.Getenv("STAY_MIN_MINUTES"), 10, 64); err == nil && v > 0 {
		c.Timeline.StayMinSec = v * 60
	}

	// Running as a Home Assistant add-on: Supervisor hands us a token and
	// the user's options. No URL/token setup needed.
	exportOn := true
	if tok := os.Getenv("SUPERVISOR_TOKEN"); tok != "" {
		c.HAURL, c.HAToken = "http://supervisor/core", tok
		if b, err := os.ReadFile("/data/options.json"); err == nil {
			var o addonOptions
			if json.Unmarshal(b, &o) == nil {
				if len(o.TrackedEntities) > 0 {
					c.Entities = o.TrackedEntities
				}
				if o.PublishSensors != nil {
					c.PublishSensors = *o.PublishSensors
				}
				if o.StayRadiusM > 0 {
					c.Timeline.StayRadiusM = o.StayRadiusM
				}
				if o.StayMinMinutes > 0 {
					c.Timeline.StayMinSec = o.StayMinMinutes * 60
				}
				if o.TileURL != "" {
					c.TileURL = o.TileURL
				}
				if o.Geocoder != "" {
					c.Geocoder = o.Geocoder
				}
				c.GeocoderURL = firstNonEmpty(o.GeocoderURL, c.GeocoderURL)
				c.GeocoderLang = firstNonEmpty(o.GeocoderLang, c.GeocoderLang)
				if o.DistanceUnit == "mi" { // "km" was only ever the old default
					c.DistanceUnit = "mi"
				}
				if o.ExportToShare != nil {
					exportOn = *o.ExportToShare
				}
			}
		}
		if c.WatchDir == "" {
			if _, err := os.Stat("/share"); err == nil {
				c.WatchDir = "/share/moonpebble"
			}
		}
		// The raw day files sit next to the import folder, on by default.
		if c.ExportDir == "" && c.WatchDir != "" {
			c.ExportDir = filepath.Join(c.WatchDir, "export")
		}
		if !exportOn {
			c.exportDirBase, c.ExportDir = c.ExportDir, ""
		}
		if os.Getenv("DATA_DIR") == "" {
			c.DataDir = "/data"
		}
	}

	c.Loc = time.Local
	if c.TZ != "" {
		if loc, err := time.LoadLocation(c.TZ); err == nil {
			c.Loc = loc
		}
	}
	c.baseTimeline = c.Timeline
	if c.exportDirBase == "" {
		c.exportDirBase = c.ExportDir
	}
	c.baseApp = AppSettings{
		Geocoder: strings.ToLower(c.Geocoder), GeocoderURL: c.GeocoderURL, GeocoderLanguage: c.GeocoderLang,
		TileURL: c.TileURL, DistanceUnit: c.DistanceUnit, PublishSensors: c.PublishSensors,
		TrackedEntities: append([]string{}, c.Entities...), ExportToShare: c.ExportDir != "", ThinImports: true,
	}
	if c.baseApp.Geocoder == "" {
		c.baseApp.Geocoder = "photon"
	}
	if c.baseApp.DistanceUnit != "mi" && c.baseApp.DistanceUnit != "km" {
		c.baseApp.DistanceUnit = "auto"
	}
	return c
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	// Keep the heap small; GC harder rather than grow. Override with GOMEMLIMIT.
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(48 << 20)
	}
	cfg := loadConfig()
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	st, err := OpenStore(cfg.DataDir)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ha := NewHA(cfg, st)
	if ha != nil {
		go ha.Run(ctx)
	} else {
		log.Printf("home assistant: not configured (set HA_URL and HA_TOKEN, or run as an add-on)")
	}

	geo := NewGeocoder(cfg, st)
	go geo.Run(ctx)
	rep := NewReporter(ha, st, cfg, geo)
	if ha != nil && rep != nil {
		ha.OnPoint = func(string) { rep.Kick() }
		ha.OnZones = rep.Kick
		go rep.Run(ctx)
	}
	server := newServer(cfg, st, ha, geo)
	server.rep = rep
	if ha != nil {
		ha.OnSignal = server.onVehicleSignal
	}
	server.syncVehicles() // and which entities the vehicles' rules read
	if ha != nil {
		go installCards(ctx, ha)
	}
	server.loadProcessing()
	server.loadApp()
	log.Printf("geocoder: %s", geo.Provider()) // after the stored settings, which may choose another one
	if ha != nil {
		ha.OnConfig = func() { server.applyApp(server.app()) }
	}
	go server.watchFolder(ctx)
	go server.warmTrips(ctx)
	go server.uploadJanitor(ctx)
	go server.exportLoop(ctx)
	srvHandler := server.handler()

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srvHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	log.Printf("moonpebble %s listening on %s, data in %s", version, cfg.Listen, cfg.DataDir)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
