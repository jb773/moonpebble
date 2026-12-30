package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Reverse geocoding, as Dawarich does it: Photon (default) or Nominatim,
// self-hosted or public. Lookups run in the background at one per second,
// are cached forever in SQLite on a ~50 m grid, and never block a page.

type Address struct {
	Name        string `json:"name,omitempty"`
	Street      string `json:"street,omitempty"`
	Housenumber string `json:"housenumber,omitempty"`
	City        string `json:"city,omitempty"`
	State       string `json:"state,omitempty"`
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"cc,omitempty"` // lower case ISO 3166 code
	Postcode    string `json:"postcode,omitempty"`
	County      string `json:"county,omitempty"` // only when there is no city, town or village (addrnorm.go)
	V           int    `json:"v,omitempty"`      // addrVersion for addresses looked up since the county got its own field
	Kind        string `json:"kind,omitempty"`   // osm key/value, e.g. amenity/cafe
	Label       string `json:"label"`            // what the timeline shows
	Secondary   string `json:"secondary,omitempty"`
}

type geoConf struct {
	provider string // photon | nominatim | none
	base     string
	lang     string
}

type Geocoder struct {
	cf       atomic.Pointer[geoConf]
	st       *Store
	client   *http.Client
	queue    chan [2]float64
	mu       sync.Mutex
	inflight map[string]bool
	pauseTil time.Time
	lastCall time.Time // the latest request slot handed out, background or interactive (one per geoTickEvery)

	// What the Settings page and the timeline say about how lookups are going.
	done, failed int64
	fails        int // in a row; zero after a success
	lastOK       int64
	lastErr      string
	lastErrAt    int64
}

// GeoStatus is how address lookup is doing, for people wondering why a stop still has no address.
type GeoStatus struct {
	Provider    string `json:"provider"`
	State       string `json:"state"` // off | idle | working | waiting (told to slow down) | failing
	Queued      int    `json:"queued"`
	Done        int64  `json:"done"`
	Failed      int64  `json:"failed"`
	LastOK      int64  `json:"last_ok"`
	Error       string `json:"error,omitempty"`
	ErrorAt     int64  `json:"error_at,omitempty"`
	RetryAt     int64  `json:"retry_at,omitempty"` // when lookups resume after a pause
	ConsecFails int    `json:"fails,omitempty"`
}

func (g *Geocoder) Status() GeoStatus {
	st := GeoStatus{Provider: g.Provider(), State: "off"}
	if !g.on() {
		return st
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st.Queued, st.Done, st.Failed, st.LastOK = len(g.inflight), g.done, g.failed, g.lastOK
	st.ConsecFails = g.fails
	now := time.Now()
	if g.pauseTil.After(now) {
		st.RetryAt = g.pauseTil.Unix()
	}
	switch {
	case g.fails >= 3:
		st.State, st.Error, st.ErrorAt = "failing", g.lastErr, g.lastErrAt
	case g.pauseTil.After(now):
		st.State, st.Error, st.ErrorAt = "waiting", g.lastErr, g.lastErrAt
	case len(g.inflight) > 0:
		st.State = "working"
	default:
		st.State = "idle"
	}
	return st
}

// Retry drops any pause and the failure count, so the next lookup goes out now.
func (g *Geocoder) Retry() {
	g.mu.Lock()
	g.pauseTil, g.fails = time.Time{}, 0
	g.mu.Unlock()
}

// How fast lookups go out, and the first wait after a failure (variables so tests need not wait).
var (
	geoTickEvery   = 1100 * time.Millisecond
	geoBackoffUnit = 20 * time.Second
)

// geoHTTPError is a refusal from the lookup service.
type geoHTTPError struct {
	path       string
	status     string
	code       int
	retryAfter time.Duration
}

func (e *geoHTTPError) Error() string { return fmt.Sprintf("%s: %s", e.path, e.status) }

// backoff is how long to leave the service alone after n failures in a row: 20 seconds, doubling, to a quarter
// of an hour. A service that said how long to wait (Retry-After) is believed.
func backoff(n int, told time.Duration) time.Duration {
	if told > 0 {
		return min(told, time.Hour)
	}
	d := geoBackoffUnit << min(max(n-1, 0), 6)
	return min(d, 15*time.Minute)
}

// NewGeocoder always returns a geocoder; with provider "none" it does nothing.
func NewGeocoder(cfg *Config, st *Store) *Geocoder {
	g := &Geocoder{
		st:       st,
		client:   &http.Client{Timeout: 15 * time.Second},
		queue:    make(chan [2]float64, 2000),
		inflight: map[string]bool{},
	}
	g.Configure(cfg.Geocoder, cfg.GeocoderURL, cfg.GeocoderLang)
	return g
}

// Configure changes provider, server and language while running.
func (g *Geocoder) Configure(provider, base, lang string) {
	if g == nil {
		return
	}
	p := strings.ToLower(provider)
	if p == "" || p == "off" {
		p = "none"
	}
	if base == "" {
		if p == "nominatim" {
			base = "https://nominatim.openstreetmap.org"
		} else {
			base = "https://photon.komoot.io"
		}
	}
	g.cf.Store(&geoConf{provider: p, base: strings.TrimRight(base, "/"), lang: lang})
}

func (g *Geocoder) conf() geoConf {
	if g == nil {
		return geoConf{provider: "none"}
	}
	return *g.cf.Load()
}

// on reports whether address lookup is switched on.
func (g *Geocoder) on() bool { return g.conf().provider != "none" }

// Pending is how many lookups are queued.
func (g *Geocoder) Pending() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.inflight)
}

func (g *Geocoder) Provider() string {
	c := g.conf()
	if c.provider == "none" {
		return "none"
	}
	return c.provider + " (" + c.base + ")"
}

func gridKey(lat, lon float64) string {
	const step = 0.0005 // ~55 m of latitude
	return fmt.Sprintf("%.4f,%.4f", math.Round(lat/step)*step, math.Round(lon/step)*step)
}

// Cached returns the address for a spot if we already know it. A miss is
// queued for the background worker; pending tells the caller to ask again.
func (g *Geocoder) Cached(lat, lon float64) (addr *Address, pending bool) {
	if !g.on() {
		return nil, false
	}
	key := gridKey(lat, lon)
	var data string
	var fetched int64
	err := g.st.db.QueryRow(`SELECT data, fetched FROM geocache WHERE key = ?`, key).Scan(&data, &fetched)
	if err == nil {
		var a Address
		if json.Unmarshal([]byte(data), &a) == nil && a.Label != "" {
			if a.V < addrVersion && a.City != "" && a.code() == "us" {
				// Looked up before counties were kept apart from cities: a US "city" may be a county
				// ("Mecklenburg"). Ask again in the background; until then the old answer stands.
				g.refresh(key, lat, lon)
			}
			if f := a.finish(); f != nil {
				return f, false
			}
			return &a, false
		}
		// Known miss: retry after a month.
		if time.Since(time.Unix(fetched, 0)) < 30*24*time.Hour {
			return nil, false
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.inflight[key] {
		select {
		case g.queue <- [2]float64{lat, lon}:
			g.inflight[key] = true
		default: // queue full; a later request will try again
		}
	}
	return nil, true
}

// refresh queues a lookup for a spot whose cached address is out of date, if there is room and it is not
// already waiting. It never makes a caller wait or report the spot as pending.
func (g *Geocoder) refresh(key string, lat, lon float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.inflight[key] || len(g.queue) > cap(g.queue)/2 {
		return
	}
	select {
	case g.queue <- [2]float64{lat, lon}:
		g.inflight[key] = true
	default:
	}
}

func (g *Geocoder) Run(ctx context.Context) {
	if g == nil {
		return
	}
	tick := time.NewTicker(geoTickEvery) // public instances ask for ≤ 1/s
	defer tick.Stop()
	for {
		var job [2]float64
		select {
		case <-ctx.Done():
			return
		case job = <-g.queue:
		}
		key := gridKey(job[0], job[1])
		if !g.on() { // switched off while this waited
			g.mu.Lock()
			delete(g.inflight, key)
			g.mu.Unlock()
			continue
		}
		g.mu.Lock()
		wait := time.Until(g.pauseTil)
		g.mu.Unlock()
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		<-tick.C
		if g.turn(ctx, false) != nil {
			return
		}
		addr, err := g.reverse(ctx, job[0], job[1])
		if err != nil {
			var he *geoHTTPError
			var told time.Duration
			if errors.As(err, &he) {
				told = he.retryAfter
			}
			g.mu.Lock()
			g.failed++
			g.fails++
			g.lastErr, g.lastErrAt = err.Error(), time.Now().Unix()
			g.pauseTil = time.Now().Add(backoff(g.fails, told))
			n := g.fails
			g.mu.Unlock()
			if n <= 3 || n%10 == 0 {
				log.Printf("geocode %s: %v (waiting %s before the next try)", key, err, backoff(n, told).Round(time.Second))
			}
		} else {
			g.mu.Lock()
			g.done++
			g.fails = 0
			g.lastOK = time.Now().Unix()
			g.mu.Unlock()
			b, _ := json.Marshal(addr)
			if addr == nil {
				b = []byte(`{}`)
			}
			// An empty answer never replaces an address already known (a refresh that found nothing).
			g.st.db.Exec(`INSERT INTO geocache (key, data, fetched) VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET
				data = CASE WHEN excluded.data = '{}' THEN geocache.data ELSE excluded.data END, fetched = excluded.fetched`,
				key, string(b), time.Now().Unix())
		}
		g.mu.Lock()
		delete(g.inflight, key)
		g.mu.Unlock()
	}
}

func (g *Geocoder) get(ctx context.Context, path string, q url.Values, out any) error {
	c := g.conf()
	if c.lang != "" {
		q.Set(map[bool]string{true: "accept-language", false: "lang"}[c.provider == "nominatim"], c.lang)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", c.base+path+"?"+q.Encode(), nil)
	// Nominatim's usage policy requires an identifying agent; no personal data.
	req.Header.Set("User-Agent", "Moonpebble/"+version+" (self-hosted location history)")
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, resp.Body)
		he := &geoHTTPError{path: path, status: resp.Status, code: resp.StatusCode}
		if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
			he.retryAfter = time.Duration(secs) * time.Second
		}
		return he
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

type photonFC struct {
	Features []struct {
		Geometry struct {
			Coordinates []float64 `json:"coordinates"`
		} `json:"geometry"`
		Properties map[string]any `json:"properties"`
	} `json:"features"`
}

type nominatimResult struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"display_name"`
	Category    string            `json:"category"`
	Type        string            `json:"type"`
	Lat         string            `json:"lat"`
	Lon         string            `json:"lon"`
	Address     map[string]string `json:"address"`
}

func str(m map[string]any, k string) string { v, _ := m[k].(string); return v }

func fromPhoton(p map[string]any) *Address {
	a := &Address{
		Name: str(p, "name"), Street: str(p, "street"), Housenumber: str(p, "housenumber"),
		City:   firstNonEmpty(str(p, "city"), str(p, "town"), str(p, "village"), str(p, "district")),
		County: str(p, "county"), V: addrVersion,
		State: str(p, "state"), Country: str(p, "country"), CountryCode: strings.ToLower(str(p, "countrycode")), Postcode: str(p, "postcode"),
		Kind: strings.Trim(str(p, "osm_key")+"/"+str(p, "osm_value"), "/"),
	}
	if str(p, "type") == "street" && a.Street == "" {
		a.Street, a.Name = a.Name, ""
	}
	return a.finish()
}

func fromNominatim(r nominatimResult) *Address {
	ad := r.Address
	a := &Address{
		Name:   r.Name,
		Street: firstNonEmpty(ad["road"], ad["pedestrian"], ad["footway"], ad["path"]), Housenumber: ad["house_number"],
		City:  firstNonEmpty(ad["city"], ad["town"], ad["village"], ad["hamlet"], ad["municipality"], ad["suburb"]),
		State: ad["state"], Country: ad["country"], CountryCode: strings.ToLower(ad["country_code"]), Postcode: ad["postcode"],
		County: ad["county"], V: addrVersion,
		Kind: strings.Trim(r.Category+"/"+r.Type, "/"),
	}
	if a.Name == a.Street {
		a.Name = ""
	}
	return a.finish()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// finish builds Dawarich-style display parts: a primary line (venue, or
// street and number) and the rest of the address under it.
func (a *Address) finish() *Address {
	a.tidy()
	if a.County != "" && a.City != "" {
		a.County = "" // only kept when it is all there is
	}
	streetLine := a.streetLine()
	town := firstNonEmpty(a.City, a.countyLabel())
	switch {
	case a.Name != "" && a.Name != a.Street:
		a.Label = a.Name
		a.Secondary = joinNonEmpty(", ", streetLine, town)
	case streetLine != "":
		a.Label = streetLine
		a.Secondary = a.regionLine()
	default:
		a.Label = firstNonEmpty(a.Name, town, a.State, a.Country)
		if a.Label == town {
			a.Secondary = joinNonEmpty(", ", a.State, a.Country)
		}
	}
	if a.Label == "" {
		return nil
	}
	return a
}

// Countries that write the house number before the street ("123 Main Street").
// Most of the rest of Europe writes it after ("Torstraße 12"). With no country
// known, the US way is used.
var numberFirstCountries = map[string]bool{
	"us": true, "ca": true, "au": true, "nz": true, "gb": true, "ie": true, "fr": true,
	"sg": true, "hk": true, "in": true, "ph": true, "za": true, "th": true, "my": true,
}

var countryCodes = map[string]string{
	"united states": "us", "united states of america": "us", "usa": "us", "canada": "ca", "australia": "au",
	"new zealand": "nz", "united kingdom": "gb", "ireland": "ie", "france": "fr",
}

func (a *Address) code() string {
	if a.CountryCode != "" {
		return a.CountryCode
	}
	return countryCodes[strings.ToLower(a.Country)]
}

func (a *Address) streetLine() string {
	if a.Street == "" {
		return strings.TrimSpace(a.Housenumber)
	}
	if a.Housenumber == "" {
		return a.Street
	}
	if cc := a.code(); cc == "" && a.Country != "" || cc != "" && !numberFirstCountries[cc] {
		return a.Street + " " + a.Housenumber
	}
	return a.Housenumber + " " + a.Street
}

// regionLine is the city and what is needed to place it: the state in the US
// (where the country is no news), the country elsewhere.
func (a *Address) regionLine() string {
	town := firstNonEmpty(a.City, a.countyLabel())
	if a.code() == "us" {
		return joinNonEmpty(", ", town, a.State)
	}
	return joinNonEmpty(", ", town, a.Country)
}

// Full is the whole postal address on one line, the way the country writes
// it: "17235 Westmill Lane, Charlotte, North Carolina 28277" in the US,
// "Torstraße 12, 10119 Berlin, Germany" in most of Europe.
func (a *Address) Full() string {
	if a == nil {
		return ""
	}
	street := a.streetLine()
	if street == "" {
		street = a.Name
	}
	if a.code() == "us" || a.code() == "ca" || a.code() == "au" {
		return joinNonEmpty(", ", street, a.City, joinNonEmpty(" ", a.State, a.Postcode))
	}
	return joinNonEmpty(", ", street, joinNonEmpty(" ", a.Postcode, a.City), a.Country)
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func (g *Geocoder) reverse(ctx context.Context, lat, lon float64) (*Address, error) {
	q := url.Values{"lat": {ftoa(lat)}, "lon": {ftoa(lon)}}
	if g.conf().provider == "nominatim" {
		q.Set("format", "jsonv2")
		q.Set("zoom", "18")
		q.Set("addressdetails", "1")
		var r nominatimResult
		if err := g.get(ctx, "/reverse", q, &r); err != nil {
			return nil, err
		}
		return fromNominatim(r), nil
	}
	q.Set("limit", "1")
	var fc photonFC
	if err := g.get(ctx, "/reverse", q, &fc); err != nil {
		return nil, err
	}
	if len(fc.Features) == 0 {
		return nil, nil
	}
	return fromPhoton(fc.Features[0].Properties), nil
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 6, 64) }

type GeoResult struct {
	Label     string  `json:"label"`
	Secondary string  `json:"secondary"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Kind      string  `json:"kind"`
}

// turn waits for the next request slot: the background lookups and the interactive ones (Nearby, Search)
// share one pace, so together they stay within a public instance's 1 request/second. An interactive call
// (failFast) does not wait out a pause the service asked for: it says so instead.
func (g *Geocoder) turn(ctx context.Context, failFast bool) error {
	g.mu.Lock()
	if w := time.Until(g.pauseTil); failFast && w > 0 {
		g.mu.Unlock()
		return fmt.Errorf("the address service asked us to slow down; try again in %s", w.Round(time.Second))
	}
	now := time.Now()
	next := g.lastCall.Add(geoTickEvery)
	if next.Before(now) {
		next = now
	}
	g.lastCall = next
	g.mu.Unlock()
	if d := time.Until(next); d > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
	return nil
}

// limitedGet is get for interactive lookups: paced with the background ones, and a refusal (429, or the
// service failing) pauses everything as the background worker's failures do.
func (g *Geocoder) limitedGet(ctx context.Context, path string, q url.Values, out any) error {
	if err := g.turn(ctx, true); err != nil {
		return err
	}
	err := g.get(ctx, path, q, out)
	var he *geoHTTPError
	if errors.As(err, &he) && (he.code == 429 || he.code >= 500) {
		g.mu.Lock()
		if until := time.Now().Add(backoff(max(1, g.fails), he.retryAfter)); until.After(g.pauseTil) {
			g.pauseTil = until
		}
		g.mu.Unlock()
	}
	return err
}

// Nearby lists named things around a spot, for "which place is this?".
func (g *Geocoder) Nearby(ctx context.Context, lat, lon float64) ([]GeoResult, error) {
	return g.nearby(ctx, lat, lon, "")
}

func (g *Geocoder) nearby(ctx context.Context, lat, lon float64, tag string) ([]GeoResult, error) {
	out := []GeoResult{}
	seen := map[GeoResult]bool{}
	add := func(a *Address, la, lo float64) {
		if a == nil {
			return
		}
		item := GeoResult{Label: a.Label, Secondary: a.Secondary, Lat: la, Lon: lo, Kind: a.Kind}
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	if g.conf().provider == "nominatim" {
		var failure error
		for _, zoom := range []string{"18", "17", "16"} {
			var r nominatimResult
			q := url.Values{"lat": {ftoa(lat)}, "lon": {ftoa(lon)}, "format": {"jsonv2"}, "zoom": {zoom}, "addressdetails": {"1"}}
			if err := g.limitedGet(ctx, "/reverse", q, &r); err != nil {
				failure = err
				break
			}
			la, _ := strconv.ParseFloat(r.Lat, 64)
			lo, _ := strconv.ParseFloat(r.Lon, 64)
			add(fromNominatim(r), la, lo)
		}
		return out, failure
	}
	var fc photonFC
	q := url.Values{"lat": {ftoa(lat)}, "lon": {ftoa(lon)}, "limit": {"12"}, "radius": {"0.15"}}
	if tag != "" {
		q.Set("osm_tag", tag)
		q.Set("radius", "5")
	}
	if err := g.limitedGet(ctx, "/reverse", q, &fc); err != nil {
		return out, err
	}
	for _, f := range fc.Features {
		c := f.Geometry.Coordinates
		if len(c) >= 2 {
			add(fromPhoton(f.Properties), c[1], c[0])
		}
	}
	return out, nil
}

// Search is forward geocoding for the map's search tab.
func (g *Geocoder) Search(ctx context.Context, text string, nearLat, nearLon float64) ([]GeoResult, error) {
	out := []GeoResult{}
	if g.conf().provider == "nominatim" {
		var rs []nominatimResult
		q := url.Values{"q": {text}, "format": {"jsonv2"}, "limit": {"8"}, "addressdetails": {"1"}}
		if nearLat != 0 || nearLon != 0 {
			// Bias toward a roughly 10 km box around the requested point.
			dx := .05 / max(.05, math.Cos(nearLat*math.Pi/180))
			q.Set("viewbox", strings.Join([]string{ftoa(max(-180, nearLon-dx)), ftoa(min(90, nearLat+.05)), ftoa(min(180, nearLon+dx)), ftoa(max(-90, nearLat-.05))}, ","))
		}
		if err := g.limitedGet(ctx, "/search", q, &rs); err != nil {
			return out, err
		}
		for _, r := range rs {
			la, _ := strconv.ParseFloat(r.Lat, 64)
			lo, _ := strconv.ParseFloat(r.Lon, 64)
			if a := fromNominatim(r); a != nil {
				out = append(out, GeoResult{Label: a.Label, Secondary: firstNonEmpty(a.Secondary, r.DisplayName), Lat: la, Lon: lo, Kind: a.Kind})
			}
		}
		return out, nil
	}
	q := url.Values{"q": {text}, "limit": {"8"}}
	if nearLat != 0 || nearLon != 0 {
		q.Set("lat", ftoa(nearLat))
		q.Set("lon", ftoa(nearLon))
	}
	var fc photonFC
	if err := g.limitedGet(ctx, "/api", q, &fc); err != nil {
		return out, err
	}
	for _, f := range fc.Features {
		c := f.Geometry.Coordinates
		if a := fromPhoton(f.Properties); a != nil && len(c) >= 2 {
			out = append(out, GeoResult{Label: a.Label, Secondary: a.Secondary, Lat: c[1], Lon: c[0], Kind: a.Kind})
		}
	}
	return out, nil
}

// Photon searches names in /api. Use its reverse tag filter for common
// categories so a cafe need not have "cafe" in its name.
var nearbyTags = map[string]string{
	"cafe": "amenity:cafe", "café": "amenity:cafe", "coffee": "amenity:cafe", "coffee shop": "amenity:cafe",
	"restaurant": "amenity:restaurant", "pharmacy": "amenity:pharmacy", "gas station": "amenity:fuel",
	"bakery": "shop:bakery", "supermarket": "shop:supermarket", "grocery store": "shop:supermarket",
	"hotel": "tourism:hotel", "museum": "tourism:museum", "park": "leisure:park",
}

// ---- HTTP ----

func (s *Server) handleGeoNearby(w http.ResponseWriter, r *http.Request) {
	if !s.geo.on() {
		writeJSON(w, []GeoResult{})
		return
	}
	lat, _ := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, _ := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	var res []GeoResult
	var err error
	if text := strings.TrimSpace(r.URL.Query().Get("q")); text != "" {
		if tag := nearbyTags[strings.ToLower(text)]; tag != "" && s.geo.conf().provider == "photon" {
			res, err = s.geo.nearby(r.Context(), lat, lon, tag)
		} else {
			res, err = s.geo.Search(r.Context(), text, lat, lon)
		}
	} else {
		res, err = s.geo.Nearby(r.Context(), lat, lon)
	}
	if err != nil && len(res) == 0 {
		httpErr(w, 502, err)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleGeoSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	out := []GeoResult{}
	// Your own places first, like Dawarich's "places you visited".
	if text != "" {
		for _, z := range s.allZones() {
			if strings.Contains(strings.ToLower(z.Name), strings.ToLower(text)) {
				kind := "place"
				if !strings.HasPrefix(z.ID, "place:") {
					kind = "zone"
				}
				out = append(out, GeoResult{Label: z.Name, Lat: z.Lat, Lon: z.Lon, Kind: kind})
			}
		}
	}
	if s.geo.on() && len(text) >= 3 {
		lat, _ := strconv.ParseFloat(q.Get("lat"), 64)
		lon, _ := strconv.ParseFloat(q.Get("lon"), 64)
		res, err := s.geo.Search(r.Context(), text, lat, lon)
		if err != nil && len(out) == 0 {
			httpErr(w, 502, err)
			return
		}
		out = append(out, res...)
	}
	writeJSON(w, out)
}
