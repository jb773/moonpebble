package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// The Moonpebble integration for Home Assistant.
//
// Moonpebble keeps the entities it gives to Home Assistant (one device per person, one per vehicle, the hub) in
// memory (integrationPublisher). A small custom integration, embedded in this binary under
// web/ha/custom_components/moonpebble/, asks for them over HTTP (GET /api/integration/entities, a long poll) and
// turns them into real Home Assistant entities and devices with unique ids. The buttons call
// POST /api/integration/press/{key}. No MQTT broker is involved.
//
// As an add-on with homeassistant_config mapped, Moonpebble copies the integration into <config>/custom_components/
// and, once Home Assistant has loaded it, sets it up (a config entry pointing back at this add-on). Elsewhere the
// folder can be copied by hand (see the wiki). Until the integration is installed or has called, entities are set as
// plain REST states, as before.

const integrationDomain = "moonpebble"
const integrationPort = 3581

type integEntity struct {
	Key         string         `json:"key"`
	Component   string         `json:"component"`
	ObjectID    string         `json:"object_id"`
	Name        string         `json:"name"`
	DeviceID    string         `json:"device_id"`
	DeviceName  string         `json:"device_name"`
	ViaDevice   string         `json:"via_device,omitempty"`
	DeviceClass string         `json:"device_class,omitempty"`
	StateClass  string         `json:"state_class,omitempty"`
	Unit        string         `json:"unit,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Category    string         `json:"entity_category,omitempty"`
	Options     []string       `json:"options,omitempty"`
	Precision   *int           `json:"precision,omitempty"`
	LastReset   bool           `json:"last_reset,omitempty"` // the state's last_reset attribute is the total's last_reset
	State       string         `json:"state"`
	Attrs       map[string]any `json:"attributes,omitempty"`
}

// integrationPublisher is the Publisher that holds the entities for the Home Assistant integration to fetch.
// While no integration is installed it also sets the states over the REST API.
type integrationPublisher struct {
	mu      sync.Mutex
	rev     int64
	ents    map[string]integEntity
	changed chan struct{} // closed (and replaced) whenever rev moves
	onPress func(key string)

	rest      *restPublisher
	installed atomic.Bool  // the integration's files are in Home Assistant's config folder
	polled    atomic.Int64 // when the integration last asked (unix seconds), 0 = never since start
}

func newIntegrationPublisher(rest *restPublisher, onPress func(string)) *integrationPublisher {
	return &integrationPublisher{ents: map[string]integEntity{}, changed: make(chan struct{}), rest: rest, onPress: onPress}
}

// expected reports whether Home Assistant is (or is about to be) getting its entities from the integration.
func (p *integrationPublisher) expected() bool { return p.installed.Load() || p.polled.Load() > 0 }

func (p *integrationPublisher) Kind() string {
	if p.expected() || p.rest == nil {
		return "integration"
	}
	return "rest"
}
func (p *integrationPublisher) Close() {}

func (p *integrationPublisher) Publish(e EntityDef, state string, attrs map[string]any) error {
	ie := integEntity{
		Key: e.Key, Component: e.Component, ObjectID: e.ObjectID, Name: e.Name,
		DeviceID: e.Device.ID, DeviceName: e.Device.Name, DeviceClass: e.DeviceClass, StateClass: e.StateClass,
		Unit: e.Unit, Icon: e.Icon, Category: e.Category, Options: e.Options, LastReset: e.LastReset,
		State: state, Attrs: attrs,
	}
	if e.Device.ID != "moonpebble" {
		ie.ViaDevice = "moonpebble"
	}
	if e.Precision >= 0 && e.Component == "sensor" && e.Unit != "" {
		n := e.Precision
		ie.Precision = &n
	}
	if e.Component == "button" {
		ie.State, ie.Attrs = "", nil
	}
	p.mu.Lock()
	old, had := p.ents[e.Key]
	if !had || !sameEntity(old, ie) {
		p.ents[e.Key] = ie
		p.bump()
	}
	p.mu.Unlock()
	if p.rest != nil && !p.expected() {
		return p.rest.Publish(e, state, attrs)
	}
	return nil
}

// Unpublish takes an entity back (a person or vehicle that is gone).
func (p *integrationPublisher) Unpublish(e EntityDef) {
	p.mu.Lock()
	if _, had := p.ents[e.Key]; had {
		delete(p.ents, e.Key)
		p.bump()
	}
	p.mu.Unlock()
}

func sameEntity(a, b integEntity) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// bump marks a change and wakes the waiting long polls. Callers hold p.mu.
func (p *integrationPublisher) bump() {
	p.rev++
	close(p.changed)
	p.changed = make(chan struct{})
}

// snapshot returns the revision and every entity, in a stable order.
func (p *integrationPublisher) snapshot() (int64, []integEntity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]integEntity, 0, len(p.ents))
	for _, e := range p.ents {
		out = append(out, e)
	}
	sortEntities(out)
	return p.rev, out
}

func sortEntities(l []integEntity) {
	for i := 1; i < len(l); i++ {
		for j := i; j > 0 && l[j].Key < l[j-1].Key; j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
}

// wait blocks until the revision differs from have, or the time is up, or ctx ends.
func (p *integrationPublisher) wait(ctx context.Context, have int64, d time.Duration) {
	p.mu.Lock()
	if p.rev != have {
		p.mu.Unlock()
		return
	}
	ch := p.changed
	p.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(d):
	case <-ctx.Done():
	}
}

// ---------------------------------------------------------------- HTTP, for the integration

// GET /api/integration/entities?rev=N&wait=S: the entities now, or, when rev is the current revision, as soon as
// something changes (at most wait seconds, 30 at the most).
func (s *Server) handleIntegrationEntities(w http.ResponseWriter, r *http.Request) {
	ip := s.rep.integ()
	if ip == nil {
		httpErr(w, 503, fmt.Errorf("Moonpebble is not connected to Home Assistant"))
		return
	}
	ip.polled.Store(time.Now().Unix())
	have, _ := strconv.ParseInt(r.URL.Query().Get("rev"), 10, 64)
	secs, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	if secs > 30 {
		secs = 30
	}
	if have > 0 && secs > 0 {
		ip.wait(r.Context(), have, time.Duration(secs)*time.Second)
	}
	rev, ents := ip.snapshot()
	writeJSON(w, map[string]any{"version": version, "rev": rev, "entities": ents})
}

// POST /api/integration/press/{key}: a Moonpebble button pressed in Home Assistant.
func (s *Server) handleIntegrationPress(w http.ResponseWriter, r *http.Request) {
	ip := s.rep.integ()
	if ip == nil || ip.onPress == nil {
		httpErr(w, 503, fmt.Errorf("Moonpebble is not connected to Home Assistant"))
		return
	}
	key := r.PathValue("key")
	if key != "backfill" && key != "refresh" {
		httpErr(w, 404, fmt.Errorf("no such button"))
		return
	}
	ip.onPress(key)
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- installing it into Home Assistant

const integrationSrc = "web/ha/custom_components/" + integrationDomain

var (
	integMu    sync.Mutex
	integState = map[string]any{"status": "not installed"}
)

func setIntegState(status, detail string) {
	integMu.Lock()
	integState["status"], integState["detail"] = status, detail
	integMu.Unlock()
	log.Printf("integration: %s %s", status, detail)
}

func integrationStatus() map[string]any {
	integMu.Lock()
	defer integMu.Unlock()
	out := map[string]any{}
	for k, v := range integState {
		out[k] = v
	}
	return out
}

// copyIntegration writes the embedded integration into <config>/custom_components/moonpebble/ and reports whether
// any file was new or different. Files it no longer ships are left alone.
func copyIntegration(configDir string) (changed bool, err error) {
	dest := filepath.Join(configDir, "custom_components", integrationDomain)
	err = fs.WalkDir(webFS, integrationSrc, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := p[len(integrationSrc)+1:]
		b, err := webFS.ReadFile(p)
		if err != nil {
			return err
		}
		if rel == "manifest.json" {
			b = bytes.ReplaceAll(b, []byte("@VERSION@"), []byte(version))
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, b) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		changed = true
		return os.WriteFile(target, b, 0o644)
	})
	return changed, err
}

// installIntegration puts the integration into Home Assistant's config folder and sets it up once HA has loaded it.
func installIntegration(ctx context.Context, ha *HA, ip *integrationPublisher) {
	dir := haConfigDir()
	if dir == "" {
		setIntegState("manual", "Home Assistant's config folder is not mapped. Copy custom_components/moonpebble into it by hand (see the wiki), restart Home Assistant and add the Moonpebble integration.")
		return
	}
	changed, err := copyIntegration(dir)
	if err != nil {
		setIntegState("error", err.Error())
		return
	}
	ip.installed.Store(true)
	if changed {
		setIntegState("restart", "Installed. Restart Home Assistant once so it loads the Moonpebble integration; Moonpebble then sets it up by itself.")
	}
	// Set it up: wait for Home Assistant, then, until it has been, try every half minute for the first half hour
	// (a restart may still be ahead).
	for i := 0; i < 60; i++ {
		if ha.statusIs("connected") {
			done, firstSetup, detail := setupIntegrationEntry(ctx, ha)
			if done {
				if !changed || firstSetup {
					setIntegState("installed", detail)
				}
				return
			}
			if !changed {
				setIntegState("restart", detail)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// moonpebbleURL is where Home Assistant can reach this add-on (its Supervisor host name), or "" when unknown.
func moonpebbleURL(ctx context.Context, ha *HA) string {
	if u := os.Getenv("MOONPEBBLE_URL"); u != "" {
		return u
	}
	var info struct {
		Data struct {
			Hostname string `json:"hostname"`
		} `json:"data"`
	}
	if ha.supervisorGet(ctx, "/addons/self/info", &info) != nil || info.Data.Hostname == "" {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", info.Data.Hostname, integrationPort)
}

// setupIntegrationEntry makes sure Home Assistant has a Moonpebble integration entry. It returns whether that is so.
func setupIntegrationEntry(ctx context.Context, ha *HA) (done, created bool, detail string) {
	raw, err := ha.CallWS(ctx, "config_entries/get", map[string]any{"domain": integrationDomain})
	if err != nil {
		return false, false, "Could not read Home Assistant's integrations: " + err.Error()
	}
	var list struct {
		Result []struct {
			EntryID string `json:"entry_id"`
		} `json:"result"`
	}
	json.Unmarshal(raw, &list)
	if len(list.Result) > 0 {
		return true, false, "The Moonpebble integration is set up in Home Assistant."
	}
	url := moonpebbleURL(ctx, ha)
	if url == "" {
		return false, false, "Add the Moonpebble integration under Settings → Devices & services, with this app's address."
	}
	var flow struct {
		FlowID string `json:"flow_id"`
		Type   string `json:"type"`
		Step   string `json:"step_id"`
	}
	if err := ha.postOut(ctx, "/api/config/config_entries/flow", map[string]any{"handler": integrationDomain, "show_advanced_options": false}, &flow); err != nil {
		return false, false, "Waiting for Home Assistant to load the integration (restart it if you have not): " + err.Error()
	}
	var res struct {
		Type string `json:"type"`
	}
	if err := ha.postOut(ctx, "/api/config/config_entries/flow/"+flow.FlowID, map[string]any{"url": url}, &res); err != nil {
		return false, false, "Could not set up the integration: " + err.Error()
	}
	if res.Type != "create_entry" {
		return false, false, "Home Assistant did not accept the integration's setup (" + res.Type + "). Add it by hand under Settings → Devices & services."
	}
	return true, true, "The Moonpebble integration was added to Home Assistant."
}

// postOut is post with the answer decoded.
func (h *HA) postOut(ctx context.Context, p string, body, out any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", h.base+p, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %s %s", path.Clean(p), resp.Status, bytes.TrimSpace(data[:min(len(data), 200)]))
	}
	return json.Unmarshal(data, out)
}
