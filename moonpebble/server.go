package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	placeIndexes placeIndexCache
	cfg          *Config
	st           *Store
	ha           *HA
	geo          *Geocoder
	rep          *Reporter
	mux          *http.ServeMux
	importMu     sync.Mutex // one import at a time keeps memory predictable
	exportMu     sync.Mutex // one folder export at a time
	exportSt     sync.Mutex // guards exportInfo
	exportInfo   ExportStatus
	exportCh     chan struct{} // wakes the folder export when its setting changes
	jobsMu       sync.Mutex
	jobs         map[string]*importJob // uploads that were finished or canceled, by upload id
}

// NewServer builds the HTTP handler (used by tests).
func NewServer(cfg *Config, st *Store, ha *HA, geo *Geocoder) http.Handler {
	return newServer(cfg, st, ha, geo).handler()
}

func (s *Server) handler() http.Handler { return logRequests(s.guard(s.mux)) }

func newServer(cfg *Config, st *Store, ha *HA, geo *Geocoder) *Server {
	s := &Server{cfg: cfg, st: st, ha: ha, geo: geo, mux: http.NewServeMux(), exportCh: make(chan struct{}, 1), jobs: map[string]*importJob{}}
	if cfg.baseTimeline == (TimelineConfig{}) {
		cfg.baseTimeline = cfg.Timeline
	}
	static, _ := fs.Sub(webFS, "web")
	// WEB_DIR serves the page from disk while working on it.
	if dir := os.Getenv("WEB_DIR"); dir != "" {
		static = os.DirFS(dir)
	}
	fileServer := http.FileServer(http.FS(staticFS{static}))
	s.mux.Handle("GET /", cacheStatic(fileServer))
	s.mux.HandleFunc("GET /api/config", s.handleConfig)
	s.mux.HandleFunc("GET /api/sources", s.handleSources)
	s.mux.HandleFunc("DELETE /api/sources", s.handleDeleteSource)
	s.mux.HandleFunc("GET /api/zones", s.handleZones)
	s.mux.HandleFunc("POST /api/places", s.handleAddPlace)
	s.mux.HandleFunc("PATCH /api/places/{id}", s.handleRenamePlace)
	s.mux.HandleFunc("DELETE /api/places/{id}", s.handleDeletePlace)
	s.mux.HandleFunc("GET /api/day", s.handleDay)
	s.mux.HandleFunc("GET /api/calendar", s.handleCalendar)
	s.mux.HandleFunc("GET /api/points", s.handlePoints)
	s.mux.HandleFunc("POST /api/import", s.handleImport)
	s.mux.HandleFunc("GET /api/imports", s.handleImports)
	s.mux.HandleFunc("GET /api/export.geojson", s.handleExport)
	s.mux.HandleFunc("GET /api/sensors", s.handleSensors)
	s.mux.HandleFunc("GET /api/sensors/log.json", s.handleSensorLog)
	s.mux.HandleFunc("GET /api/export.gpx", s.handleExportGPX)
	s.mux.HandleFunc("GET /api/export/daily.zip", s.handleExportDaily)
	s.mux.HandleFunc("GET /api/export/mileage.csv", s.handleExportMileage)
	s.mux.HandleFunc("GET /api/mileage", s.handleMileage)
	s.mux.HandleFunc("GET /api/backup.zip", s.handleBackup)
	s.mux.HandleFunc("GET /api/export/status", s.handleExportStatus)
	s.mux.HandleFunc("POST /api/export/run", s.handleExportRun)
	s.mux.HandleFunc("GET /api/points/table", s.handlePointsTable)
	s.mux.HandleFunc("POST /api/ha/backfill", s.handleBackfill)
	s.mux.HandleFunc("POST /api/import/chunk", s.handleImportChunk)
	s.mux.HandleFunc("GET /api/import/job", s.handleImportJob)
	s.mux.HandleFunc("DELETE /api/import/job", s.handleImportCancel)
	s.mux.HandleFunc("GET /api/geocode/status", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.geo.Status()) })
	s.mux.HandleFunc("POST /api/geocode/retry", func(w http.ResponseWriter, r *http.Request) {
		if !s.viewer(r).IsAdmin {
			httpErr(w, 403, fmt.Errorf("only administrators can do this"))
			return
		}
		s.geo.Retry()
		writeJSON(w, s.geo.Status())
	})
	s.mux.HandleFunc("GET /api/settings/app", s.handleGetApp)
	s.mux.HandleFunc("PUT /api/settings/app", s.handlePutApp)
	s.mux.HandleFunc("POST /api/settings/geocoder-test", s.handleGeocoderTest)
	s.mux.HandleFunc("GET /api/settings/processing", s.handleGetProcessing)
	s.mux.HandleFunc("PUT /api/settings/processing", s.handlePutProcessing)
	s.mux.HandleFunc("POST /api/settings/recalculate", s.handleRecalculate)
	s.mux.HandleFunc("GET /api/ha/status", s.handleHAStatus)
	s.mux.HandleFunc("GET /api/ha/sidebar", s.handleSidebarGet)
	s.mux.HandleFunc("PUT /api/ha/sidebar", s.handleSidebarPut)
	s.mux.HandleFunc("GET /api/ha/zones", s.handleHAZones)
	s.mux.HandleFunc("PUT /api/ha/zones/ignored", s.handleHAIgnoreZones)
	s.mux.HandleFunc("PUT /api/ha/zones/group", s.handleHAZoneGroup)
	s.mux.HandleFunc("GET /api/groups", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.st.GroupNames()) })
	s.mux.HandleFunc("GET /api/ha/preview", s.handleHAPreview)
	s.mux.HandleFunc("POST /api/ha/dashboard", s.handleHADashboard)
	s.mux.HandleFunc("GET /api/integration/entities", s.handleIntegrationEntities)
	s.mux.HandleFunc("POST /api/integration/press/{key}", s.handleIntegrationPress)
	s.mux.HandleFunc("GET /api/me", s.handleMe)
	s.mux.HandleFunc("PUT /api/incognito", s.handleIncognito)
	s.mux.HandleFunc("GET /api/users", s.handleUsers)
	s.mux.HandleFunc("POST /api/users", s.handleCreateUser)
	s.mux.HandleFunc("PUT /api/users/{id}", s.handleUpdateUser)
	s.mux.HandleFunc("DELETE /api/users/{id}", s.handleDeleteUser)
	s.mux.HandleFunc("GET /api/persons", s.handlePersons)
	s.mux.HandleFunc("GET /api/sources/unassigned", s.handleUnassigned)
	s.mux.HandleFunc("GET /api/geocode/nearby", s.handleGeoNearby)
	s.mux.HandleFunc("GET /api/geocode/search", s.handleGeoSearch)
	s.mux.HandleFunc("POST /api/trips/{id}/vehicle", s.handleTripVehicle)
	s.mux.HandleFunc("POST /api/visits/place", s.handleVisitPlace)
	s.mux.HandleFunc("GET /api/visits/place-names", s.handleVisitPlaceNames)
	s.mux.HandleFunc("POST /api/visits/review", s.handleReview)
	s.mux.HandleFunc("POST /api/modes", s.handleModeOverride)
	s.mux.HandleFunc("POST /api/vehicles/override", s.handleVehicleOverride)
	s.mux.HandleFunc("GET /api/vehicles", s.handleVehicles)
	s.mux.HandleFunc("POST /api/vehicles", s.handleSaveVehicle)
	s.mux.HandleFunc("PUT /api/vehicles/{id}", s.handleSaveVehicle)
	s.mux.HandleFunc("DELETE /api/vehicles/{id}", s.handleDeleteVehicle)
	s.mux.HandleFunc("GET /api/vehicles/entities", s.handleVehicleEntities)
	s.mux.HandleFunc("GET /api/vehicles/values", s.handleVehicleValues)
	s.mux.HandleFunc("POST /api/vehicles/test", s.handleVehicleTest)
	s.mux.HandleFunc("GET /api/tracks", s.handleTracks)
	s.mux.HandleFunc("POST /api/points/delete", s.handleDeletePoints)
	s.mux.HandleFunc("GET /api/tz", s.handleTZ)
	s.mux.HandleFunc("POST /api/tz", s.handleTZBatch)
	s.mux.HandleFunc("PUT /api/notes", s.handleSaveNote)
	s.mux.HandleFunc("GET /api/notes", s.handleNotes)
	s.mux.HandleFunc("DELETE /api/notes/{id}", s.handleDeleteNote)
	s.mux.HandleFunc("POST /api/groups/rename", s.handleRenameGroup)
	s.mux.HandleFunc("GET /api/points/strays", s.handleStrays)
	s.mux.HandleFunc("GET /api/points/{id}", s.handlePoint)
	s.mux.HandleFunc("PATCH /api/points/{id}", s.handleMovePoint)
	s.mux.HandleFunc("GET /api/edits", s.handleEdits)
	s.mux.HandleFunc("POST /api/edits/{id}/undo", s.handleUndo)
	s.mux.HandleFunc("GET /api/trips", s.handleTrips)
	s.mux.HandleFunc("GET /api/trips/suggest", s.handleSuggestTrips)
	s.mux.HandleFunc("POST /api/trips", s.handleSaveTrip)
	s.mux.HandleFunc("GET /api/trips/{id}", s.handleTrip)
	s.mux.HandleFunc("PUT /api/trips/{id}", s.handleSaveTrip)
	s.mux.HandleFunc("DELETE /api/trips/{id}", s.handleDeleteTrip)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/place", s.handlePlace)
	s.mux.HandleFunc("GET /api/places/search", s.handlePlaceSearch)
	s.mux.HandleFunc("DELETE /api/visits/review/{id}", s.handleDeleteReview)
	s.mux.HandleFunc("GET /api/formats", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, supportedFormats) })
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	return s
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/vendor/") || strings.HasPrefix(r.URL.Path, "/styles/") || strings.HasPrefix(r.URL.Path, "/fonts/") {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		switch ext := path.Ext(r.URL.Path); ext {
		case ".mjs", ".js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".json":
			w.Header().Set("Content-Type", "application/json")
		default:
			if ct := mime.TypeByExtension(ext); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		h.ServeHTTP(w, r)
	})
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != "GET" {
			log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, err error) {
	msg := err.Error()
	if code == 500 {
		// Database and other internal errors are for the log, not for a toast in the page.
		log.Printf("internal error: %v", err)
		msg = "something went wrong on the server; the add-on log has the details"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// loc picks the request's time zone: ?tz=, then HA's, then the server's.
func (s *Server) loc(r *http.Request) *time.Location {
	if tz := r.URL.Query().Get("tz"); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	if l := s.ha.Location(); l != nil {
		return l
	}
	return s.cfg.Loc
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	status, tracked := s.ha.Status()
	loc := s.cfg.Loc
	if l := s.ha.Location(); l != nil {
		loc = l
	}
	writeJSON(w, map[string]any{
		"version":          version,
		"tile_url":         s.cfg.TileURL,
		"ha_status":        status,
		"tracked":          tracked,
		"tz":               loc.String(),
		"stay_radius_m":    s.cfg.Timeline.StayRadiusM,
		"stay_min_minutes": s.cfg.Timeline.StayMinSec / 60,
		"geocoder":         s.geo.Provider(),
		"watch_dir":        s.cfg.WatchDir,
		"export_dir":       s.cfg.ExportDir,
		"debadge":          s.cfg.Debadge,
		"distance_unit":    s.cfg.DistanceUnit,
		"entities":         s.rep.Mode(),
		"cards":            cardStatus(),
		"integration":      integrationStatus(),
	})
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	src, err := s.st.Sources()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	writeJSON(w, src)
}

func (s *Server) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	// Deleting a source cannot be undone: administrators only.
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can delete imported data"))
		return
	}
	// Repeat ?source= to remove a whole batch of files at once.
	srcs := r.URL.Query()["source"]
	if len(srcs) == 0 || srcs[0] == "" {
		httpErr(w, 400, fmt.Errorf("source required"))
		return
	}
	live := r.URL.Query().Get("live") == "1"
	for _, src := range srcs {
		// Home Assistant's own recording is a person's whole history, and goes on being written: it is not
		// removed by accident with the imports. ?live=1 says it is meant (points can also be deleted, with
		// undo, in the point editor).
		if !live && (strings.HasPrefix(src, "person.") || strings.HasPrefix(src, "device_tracker.")) {
			httpErr(w, 400, fmt.Errorf("%s is live Home Assistant recording; add live=1 to really delete all of it", src))
			return
		}
		if !s.st.SourceExists(src) {
			httpErr(w, 404, fmt.Errorf("no such source: %s", src))
			return
		}
	}
	var n int64
	for _, src := range srcs {
		k, err := s.st.DeleteSource(src)
		if err != nil {
			httpErr(w, 500, err)
			return
		}
		n += k
	}
	s.changed()
	writeJSON(w, map[string]int64{"deleted": n})
}

// allZones is HA zones plus the user's own named places.
func (s *Server) allZones() []Zone {
	return mergeZones(s.ha.Zones(), s.st)
}

func mergeZones(ha []Zone, st *Store) []Zone {
	places, _ := st.Places()
	out := make([]Zone, 0, len(ha)+len(places))
	out = append(out, places...) // user names win over zones on ties
	groups := st.ZoneGroups()
	for _, z := range ha {
		z.Group = groups[z.ID]
		if z.Group == "" && z.ID == "zone.home" {
			z.Group = "Home" // Home Assistant's own home zone is the home
		}
		out = append(out, z)
	}
	return out
}

func (s *Server) handleZones(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.allZones())
}

func (s *Server) handleAddPlace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   string   `json:"name"`
		Lat    *float64 `json:"lat"`
		Lon    *float64 `json:"lon"`
		Radius float64  `json:"radius"`
		Group  string   `json:"group"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if strings.TrimSpace(in.Name) == "" || in.Lat == nil || in.Lon == nil {
		httpErr(w, 400, fmt.Errorf("name, lat, lon required"))
		return
	}
	if !validLatLon(*in.Lat, *in.Lon) {
		httpErr(w, 400, fmt.Errorf("lat must be between -90 and 90 and lon between -180 and 180"))
		return
	}
	if in.Radius == 0 {
		in.Radius = 75
	}
	if !(in.Radius >= 10 && in.Radius <= 5000) {
		httpErr(w, 400, fmt.Errorf("radius must be between 10 and 5000 m"))
		return
	}
	id, err := s.st.AddPlaceIn(strings.TrimSpace(in.Name), *in.Lat, *in.Lon, in.Radius, "user", s.st.CleanGroup(in.Group))
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]string{"id": fmt.Sprintf("place:%d", id)})
}

func placeID(r *http.Request) (int64, error) {
	return strconv.ParseInt(strings.TrimPrefix(r.PathValue("id"), "place:"), 10, 64)
}

func (s *Server) handleRenamePlace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "place:")
	if !ok {
		return
	}
	var in struct {
		Name   string   `json:"name"`
		Radius *float64 `json:"radius"`
		Group  *string  `json:"group"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if strings.TrimSpace(in.Name) == "" && in.Radius == nil && in.Group == nil {
		httpErr(w, 400, fmt.Errorf("give a name, radius or group"))
		return
	}
	if !s.st.PlaceExists(id) {
		httpErr(w, 404, fmt.Errorf("no such place"))
		return
	}
	if in.Radius != nil && (*in.Radius < 10 || *in.Radius > 5000) {
		httpErr(w, 400, fmt.Errorf("radius must be between 10 and 5000 m"))
		return
	}
	var grp *string
	if in.Group != nil {
		g := s.st.CleanGroup(*in.Group)
		grp = &g
	}
	if err := s.st.UpdatePlace(id, strings.TrimSpace(in.Name), in.Radius, grp); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) handleDeletePlace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "place:")
	if !ok {
		return
	}
	found, err := s.st.DeletePlace(id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	if !found {
		httpErr(w, 404, fmt.Errorf("no such place"))
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

func buildDayFor(st *Store, sources []string, dayStart time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone, geo *Geocoder) DaySummary {
	return buildDayUntil(st, sources, dayStart, loc, cfg, zones, geo, time.Now())
}

// buildDayUntil builds the day as it looked at "at" (fixes after it ignored).
func buildDayUntil(st *Store, sources []string, dayStart time.Time, loc *time.Location, cfg TimelineConfig, zones []Zone, geo *Geocoder, at time.Time) DaySummary {
	dayEnd := time.Date(dayStart.Year(), dayStart.Month(), dayStart.Day()+1, 0, 0, 0, 0, loc)
	until := dayEnd.Unix()
	if at.Unix()+1 < until {
		until = at.Unix() + 1
	}
	// The day's fixes, judged by the stray filter with the fixes around the day in view, and the last
	// believable fix before it (dayread.go).
	raw, before, after := st.dayPoints(sources, dayStart.Unix(), until, cfg.MaxAccuracyM)
	var pts []Point
	var lastTS int64 = -1
	for _, p := range raw {
		// Two sources of one person (HA + an import) can report the same second.
		if p.TS == lastTS {
			continue
		}
		lastTS = p.TS
		pts = append(pts, p)
	}
	var seed *Point
	if sources != nil {
		// Only seed from the previous day; older than that is a guess.
		if p := before; p != nil && dayStart.Unix()-p.TS < 36*3600 {
			seed = p
		}
	}
	now := at.Unix()
	if dayStart.Unix() > now {
		return DaySummary{Entries: []Entry{}, Track: [][3]float64{}}
	}
	// The vehicles the person was in, an hour either side so a drive across midnight keeps its car.
	dv := st.vehicleEvidence(sources, dayStart.Unix()-3600, min(until, dayEnd.Unix())+3600)
	if dv != nil {
		dv.loc = dayStart.Location()
	}
	if until < dayEnd.Unix() || after != nil && after.TS > now {
		after = nil
	}
	day := buildTimeline(pts, seed, after, dayStart.Unix(), dayEnd.Unix(), now, cfg, zones, dv)
	// Stops with no zone or place get an address, like Dawarich's geocoded visits.
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind != "stay" || e.Place != "" {
			continue
		}
		addr, pending := geo.Cached(e.Lat, e.Lon)
		e.Address = addr
		if pending {
			day.Pending++
		}
	}
	if day.Pending > 0 {
		st := geo.Status()
		day.Geocoding = &st
	}
	annotateZones(&day, loc)
	return day
}

func (s *Server) handleDay(w http.ResponseWriter, r *http.Request) {
	loc := s.loc(r)
	q := r.URL.Query()
	d, err := time.ParseInLocation("2006-01-02", q.Get("date"), loc)
	if err != nil {
		httpErr(w, 400, fmt.Errorf("date must be YYYY-MM-DD"))
		return
	}
	var day DaySummary
	if u := s.userParam(r); u != nil {
		day = userDay(s.st, *u, d, loc, s.cfg.Timeline, s.allZones(), s.geo, time.Now())
	} else {
		day = buildDayFor(s.st, s.sources(r), d, loc, s.cfg.Timeline, s.allZones(), s.geo)
	}
	writeJSON(w, day)
}

func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	loc := s.loc(r)
	q := r.URL.Query()
	m, err := time.ParseInLocation("2006-01", q.Get("month"), loc)
	if err != nil {
		httpErr(w, 400, fmt.Errorf("month must be YYYY-MM"))
		return
	}
	end := m.AddDate(0, 1, 0)
	counts, err := s.st.DayCounts(s.sources(r), m.Unix(), end.Unix(), loc)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	// How busy each day was comes from how much the person moved, not from how many points they have:
	// a tracker that writes every 30 seconds records 2,880 points a day sitting still.
	u := s.userParam(r)
	var zones []Zone
	if u != nil {
		zones = s.allZones()
	}
	out := make(map[string]CalDay, len(counts))
	for date, n := range counts {
		cd := CalDay{Points: n}
		if u != nil && n > 0 {
			if day, err := time.ParseInLocation("2006-01-02", date, loc); err == nil {
				d := cachedUserDay(s.st, *u, day, loc, s.cfg.Timeline, zones)
				cd.DistanceM = d.DistanceM
				for _, e := range d.Entries {
					if e.Kind == "move" {
						cd.Trips++
					} else {
						cd.Visits++
					}
				}
			}
		}
		cd.Heat = cd.heat(u != nil)
		out[date] = cd
	}
	writeJSON(w, out)
}

// CalDay is one day on the calendar: what was recorded, how much was moved, and the shade that earns.
type CalDay struct {
	Points    int     `json:"p"`
	DistanceM float64 `json:"m"`
	Trips     int     `json:"t"`
	Visits    int     `json:"v"`
	Heat      int     `json:"h"` // 0 nothing recorded, then 1 (least) to 5 (most) active
}

// heat shades a day by movement: the distance moved between places, with every trip counting as one
// more kilometer, so a day of errands (many short drives) outweighs one straight line, and walking
// around the house, which never leaves a visit, stays at the lightest shade. Without a person to work
// the movement out for, it falls back to how many points there are.
func (c CalDay) heat(known bool) int {
	if c.Points == 0 {
		return 0
	}
	if !known {
		return min(5, 1+int(math.Log(float64(c.Points))/math.Log(3000)*5))
	}
	score := c.DistanceM + 1000*float64(c.Trips)
	for i, limit := range []float64{1000, 5000, 20000, 60000} {
		if score < limit {
			return i + 1
		}
	}
	return 5
}

// jitterKeep: how many fixes per drawn fix /api/points holds for the jitter pass on a long range.
const jitterKeep = 2

// handlePoints streams a (downsampled) track for an arbitrary range:
// [[ts,lat,lon],...]. Output is capped at ?max= points (default 20000).
func (s *Server) handlePoints(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	if to <= from {
		httpErr(w, 400, fmt.Errorf("from/to (unix seconds) required"))
		return
	}
	withIDs := q.Get("ids") == "1" // editing needs ids: [ts, lat, lon, id]
	maxPts, _ := strconv.Atoi(q.Get("max"))
	if maxPts <= 0 || maxPts > 200000 {
		maxPts = 20000
	}
	var total int
	sources := s.sources(r)
	cq, cargs := sourceFilter(`SELECT COUNT(*) FROM points WHERE ts >= ? AND ts < ?`, []any{from, to}, sources)
	s.st.rdb.QueryRow(cq, cargs...).Scan(&total)
	stride := 1
	if total > maxPts {
		stride = (total + maxPts - 1) / maxPts
	}
	w.Header().Set("Content-Type", "application/json")
	bw := bufio.NewWriterSize(w, 32<<10)
	bw.WriteString("[")
	i, first := 0, true
	var last Point
	read := s.st.Points
	if withIDs {
		read = s.st.PointsRaw // the edit tool shows every point, strays too, so they can be deleted
	}
	var heldNames []string // the place that holds each fix of the filtered list, when it does
	row := func(p Point, held string) {
		if withIDs {
			fmt.Fprintf(bw, "[%d,%.6f,%.6f,%d]", p.TS, p.Lat, p.Lon, p.ID)
			return
		}
		// The map gets what a click on a dot shows: id (for the rest), accuracy, and the place holding it.
		acc := "null"
		if p.Acc != nil {
			acc = strconv.FormatFloat(*p.Acc, 'f', 1, 64)
		}
		hj, _ := json.Marshal(held)
		fmt.Fprintf(bw, "[%d,%.6f,%.6f,%d,%s,%s]", p.TS, p.Lat, p.Lon, p.ID, acc, hj)
	}
	emit := func(p Point) {
		last = p
		if i%stride == 0 {
			if !first {
				bw.WriteByte(',')
			}
			first = false
			row(p, "")
		}
		i++
	}
	lastHeld := ""
	var err error
	if !withIDs && glitchOn.Load() {
		// The map shows a place's visit without the jitter around it; see noise.go. That needs the fixes in
		// hand, so a long range is thinned while it is read: at most jitterKeep times what is drawn is ever
		// held, whatever the range (a year of 30-second fixes used to be a third of a gigabyte).
		var all []Point
		keep := 1
		if limit := maxPts * jitterKeep; total > limit {
			keep = (total + limit - 1) / limit
		}
		n := 0
		var tail Point
		err = read(sources, from, to, func(p Point) {
			if n%keep == 0 {
				all = append(all, p)
			}
			n++
			tail = p
		})
		if n > 0 && (n-1)%keep != 0 {
			all = append(all, tail) // the newest fix is always drawn
		}
		all, heldNames = zoneJitter(all, s.allZones())
		stride = 1
		if len(all) > maxPts {
			stride = (len(all) + maxPts - 1) / maxPts
		}
		for n, p := range all {
			held := ""
			if heldNames != nil {
				held = heldNames[n]
			}
			last, lastHeld = p, held
			if i%stride == 0 {
				if !first {
					bw.WriteByte(',')
				}
				first = false
				row(p, held)
			}
			i++
		}
	} else {
		err = read(sources, from, to, emit)
	}
	if i > 0 && (i-1)%stride != 0 { // always include the final fix
		if !first {
			bw.WriteByte(',')
		}
		row(last, lastHeld)
	}
	bw.WriteString("]")
	bw.Flush()
	if err != nil {
		log.Printf("points: %v", err)
	}
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("name")
	if !s.importMu.TryLock() {
		httpErr(w, 409, fmt.Errorf("another import is running"))
		return
	}
	defer s.importMu.Unlock()

	body := http.MaxBytesReader(w, r.Body, s.cfg.MaxImportMB<<20)
	var reader io.Reader = body
	// Accept multipart too, for curl -F users.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			httpErr(w, 400, err)
			return
		}
		part, err := mr.NextPart()
		if err != nil {
			httpErr(w, 400, err)
			return
		}
		if part.FileName() != "" && name == "" {
			name = part.FileName()
		}
		reader = part
	}
	if name == "" {
		name = "upload.json"
	}
	// Spool to disk: format detection needs to peek, zips need random access,
	// and memory stays flat whatever the size.
	tmp, err := os.CreateTemp(s.cfg.DataDir, "upload-*"+filepath.Ext(name))
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, reader); err != nil {
		tmp.Close()
		httpErr(w, 400, err)
		return
	}
	tmp.Close()
	if !s.viewer(r).IsAdmin && isBackupZip(tmp.Name()) {
		httpErr(w, 403, fmt.Errorf("only administrators can restore a backup"))
		return
	}
	opt := ImportOptions{Thin: s.app().ThinImports}
	if t := q.Get("thin"); t != "" {
		opt.Thin = t == "1"
	}
	if b := q.Get("batch"); uploadID.MatchString(b) {
		opt.Batch = b
	}
	res, err := s.importFileWith(tmp.Name(), name, q.Get("user"), q.Get("source"), opt)
	if err != nil {
		jsonErr(w, 400, err.Error(), map[string]any{"no_retry": importNoRetry(err)})
		return
	}
	writeJSON(w, res)
}

type importResponse struct {
	ImportResult
	Source   string `json:"source"`
	Name     string `json:"name"`
	First    int64  `json:"first"`     // time of the earliest and latest point now stored from this file
	Last     int64  `json:"last"`      //
	UserID   int64  `json:"user_id"`   // whose history it went into, 0 when nobody's
	UserName string `json:"user_name"` //
}

// where fills in who an import belongs to and the dates it covers, so the page can say so.
func (s *Server) where(r importResponse) importResponse {
	if infos, err := s.st.Sources(); err == nil {
		for _, si := range infos {
			if si.Source == r.Source {
				r.First, r.Last = si.First, si.Last
			}
		}
	}
	if u := s.st.UserForSource(r.Source); u != nil {
		r.UserID, r.UserName = u.ID, u.Name
	}
	return r
}

// importFile imports one file for a user (by id) or into a named source.
// Each file becomes its own source, owned by the user, so it can be
// removed again on its own.
func (s *Server) importFile(path, name, userID, source string) (importResponse, error) {
	return s.importFileWith(path, name, userID, source, ImportOptions{Thin: s.app().ThinImports})
}

func (s *Server) importFileWith(path, name, userID, source string, opt ImportOptions) (importResponse, error) {
	base := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	var uid int64
	if id, err := strconv.ParseInt(userID, 10, 64); err == nil {
		if _, err := s.st.User(id); err != nil {
			return importResponse{}, fmt.Errorf("no such user")
		}
		uid = id
	}
	explicitSource := source != ""
	if source == "" {
		source = "import:" + base
		// Keep sources unique per file even when names repeat (index lookups, not a count of every point).
		for n := 2; s.st.SourceExists(source); n++ {
			source = fmt.Sprintf("import:%s (%d)", base, n)
		}
	}
	if isBackupZip(path) {
		res, err := s.restoreBackup(path)
		if err != nil {
			return importResponse{}, err
		}
		s.changed()
		log.Printf("restore %q: %d points added, %d already there", name, res.Points, res.Skipped)
		return importResponse{ImportResult: res, Source: "backup", Name: name}, nil
	}
	start := time.Now()
	// The same fix is never stored twice for one person: what they already have (an earlier import of the
	// same file, live recording) is skipped and counted as a duplicate. Without a person, the imports that
	// belong to nobody are what a repeat is checked against.
	opt.Dedupe = s.dedupeSources(uid, source)
	// A canceled import removes what it stored, and only that: rows above this id in its source.
	before := s.st.MaxPointID()
	res, err := ImportFileWith(s.st, path, name, source, opt)
	if err == nil && opt.Cancel != nil && opt.Cancel.Load() {
		err = errImportCanceled // asked to stop just as it finished
	}
	if err == nil && res.Points == 0 && res.Duplicates == 0 && res.Places == 0 {
		// Nothing in the file was a position (or a usable one): say so, rather than "0 new points".
		if res.Seen == 0 {
			err = errNoPositions
		} else if !explicitSource {
			err = errNoUsablePositions // a new source can only end up empty when no fix was valid
		}
	}
	if err != nil {
		if errors.Is(err, errImportCanceled) {
			s.st.DeleteSourceSince(source, before) // batches already stored go too: a canceled import leaves nothing
			s.changed()
		}
		return importResponse{}, err
	}
	if uid != 0 && res.Points > 0 {
		s.st.AssignSource(uid, source)
	}
	s.changed()
	s.st.RecordImport(ImportInfo{Name: name, Source: source, Created: time.Now().Unix(), Points: res.Points, Skipped: res.Skipped, Format: res.Format, Places: res.Places, Batch: opt.Batch})
	log.Printf("import %q (%s) -> %s: %d new, %d skipped, %d places in %s", name, res.Format, source, res.Points, res.Skipped, res.Places, time.Since(start).Round(time.Millisecond))
	return s.where(importResponse{ImportResult: res, Source: source, Name: name}), nil
}

func (s *Server) handleImports(w http.ResponseWriter, r *http.Request) {
	ii, err := s.st.Imports()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	writeJSON(w, ii)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if err != nil || to == 0 {
		to = time.Now().Unix() + 1
	}
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Content-Disposition", `attachment; filename="moonpebble-export.geojson"`)
	bw := bufio.NewWriterSize(w, 64<<10)
	defer bw.Flush()
	bw.WriteString(`{"type":"FeatureCollection","features":[`)
	first := true
	sources := s.rangeSources(r)
	s.st.FullPoints(sources, from, to, func(p Point) error {
		if !first {
			bw.WriteByte(',')
		}
		first = false
		bw.Write(pointFeature(p))
		return nil
	})
	bw.WriteString("]")
	// What the phones reported besides positions (speed, activity), for the people in the export: a foreign
	// member, which GeoJSON readers (Moonpebble's own importer too) skip.
	if q.Get("sensors") != "0" {
		bw.WriteString(`,"moonpebble_sensor_log":`)
		writeSensorLog(bw, s.st, personSources(sources), from, to)
	}
	bw.WriteString("}")
}

func (s *Server) handleBackfill(w http.ResponseWriter, r *http.Request) {
	// Part of the Home Assistant settings, which only administrators can change.
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can import Home Assistant's history"))
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 3650 {
		days = 10
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	n, err := s.ha.Backfill(ctx, days)
	if n > 0 || len(s.ha.Watched()) > 0 { // new points, or past vehicle signals
		s.changed() // past days, the cached ones, have new points
	}
	if err != nil {
		httpErr(w, 502, err)
		return
	}
	writeJSON(w, map[string]int64{"points": n})
}

// userParam is the ?user= person, if any (resolved once per request, see guard).
func (s *Server) userParam(r *http.Request) *User { return s.requestUser(r) }

// changed: history differs now (import, edit, review, place, person, source). Cached days, stats, trips
// and Home Assistant's view are refreshed, whether or not Home Assistant is connected.
func (s *Server) changed() {
	invalidateHistory()
	s.st.forgetSources()
	s.rep.HistoryChanged() // nil-safe; with a reporter it also refreshes Home Assistant's entities
}

// handleHAPreview returns the entities Home Assistant would get right now, in
// hass.states shape: {"sensor.moonpebble_ana_place": {state, attributes}}.
// ?at=<unix> previews another moment. It works without a Home Assistant
// connection, which is how the dashboard cards are developed and tested.
func (s *Server) handleHAPreview(w http.ResponseWriter, r *http.Request) {
	users, err := s.st.Users()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	now := time.Now()
	if at, _ := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64); at > 0 {
		now = time.Unix(at, 0)
	}
	unit, div := "km", 1000.0
	if s.cfg.DistanceUnit == "mi" {
		unit, div = "mi", 1609.344
	}
	calc := newStatusCalc(s.st, s.cfg, s.ha.Zones, s.geo)
	states := map[string]any{}
	add := func(es entityState) {
		a := map[string]any{"friendly_name": es.Def.Device.Name + " " + es.Def.Name}
		for k, v := range es.Attrs {
			a[k] = v
		}
		for k, v := range map[string]string{"device_class": es.Def.DeviceClass, "state_class": es.Def.StateClass, "unit_of_measurement": es.Def.Unit, "icon": es.Def.Icon} {
			if v != "" {
				a[k] = v
			}
		}
		states[es.Def.Component+"."+es.Def.ObjectID] = map[string]any{"state": es.State, "attributes": a, "last_updated": now.UTC().Format(time.RFC3339)}
	}
	statuses := map[int64]PersonStatus{}
	for _, u := range users {
		ps := calc.compute(u, s.loc(r), now)
		statuses[u.ID] = ps
		for _, es := range personStates(u, ps, unit, div, "/hassio/ingress/moonpebble") {
			add(es)
		}
	}
	vr := newVehicleReport(s.st, s.cfg, s.ha.Zones)
	for _, vs := range vr.compute(users, statuses, s.loc(r), now) {
		for _, es := range vehicleEntityStates(vs, unit, div) {
			add(es)
		}
	}
	for _, es := range hubStates(s.st, s.geo, users, "/hassio/ingress/moonpebble") {
		add(es)
	}
	writeJSON(w, map[string]any{"now": now.Unix(), "unit": unit, "states": states})
}

// handleHADashboard adds the Moonpebble dashboard to Home Assistant.
func (s *Server) handleHADashboard(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only Home Assistant administrators can add dashboards"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	path, err := installDashboard(ctx, s.ha)
	if err != nil {
		httpErr(w, 502, err)
		return
	}
	writeJSON(w, map[string]string{"path": path})
}

var (
	errNoPositions       = errors.New("no positions found in this file")
	errNoUsablePositions = errors.New("no usable positions in this file (none had a valid time and place)")
)

// importNoRetry reports whether trying the same file again cannot help (the UI hides Retry for these).
func importNoRetry(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return errors.Is(err, ErrUnsupported) || errors.Is(err, errNoPositions) || errors.Is(err, errNoUsablePositions) ||
		strings.Contains(msg, "not supported") || strings.Contains(msg, "no location files") || strings.Contains(msg, "no such user") ||
		strings.Contains(msg, "not a Moonpebble backup") || strings.Contains(msg, "too large to unpack")
}

// dedupeSources is what an import into source for person uid is checked against for fixes already stored.
func (s *Server) dedupeSources(uid int64, source string) []string {
	var out []string
	if uid != 0 {
		if u, err := s.st.User(uid); err == nil {
			out = u.AllSources()
		}
	} else if infos, err := s.st.Sources(); err == nil {
		owned := map[string]bool{}
		if us, err := s.st.Users(); err == nil {
			for _, u := range us {
				for _, src := range u.AllSources() {
					owned[src] = true
				}
			}
		}
		for _, si := range infos {
			if !owned[si.Source] && strings.HasPrefix(si.Source, "import:") {
				out = append(out, si.Source)
			}
		}
	}
	// Never the target itself: its own repeats are the (source, second) rule's job.
	for i := 0; i < len(out); i++ {
		if out[i] == source {
			out = append(out[:i], out[i+1:]...)
			i--
		}
	}
	return out
}
