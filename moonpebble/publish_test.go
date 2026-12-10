package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the Home Assistant integration sees: definitions, states, a long poll that wakes on change, buttons.
func TestIntegrationPublisherServesEntities(t *testing.T) {
	pressed := make(chan string, 1)
	p := newIntegrationPublisher(nil, func(k string) { pressed <- k })
	u := User{ID: 7, Name: "Ana", Person: "person.ana"}
	d := personEntities(u, userSlug(u), "km")["u7_distance_today"]
	if err := p.Publish(d, "12.30", map[string]any{"person": "person.ana", "last_reset": "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	btn := EntityDef{Component: "button", Key: "backfill", ObjectID: "moonpebble_import_history", Name: "Import recorder history", Device: Device{ID: "moonpebble", Name: "Moonpebble"}, Precision: -1}
	p.Publish(btn, "", nil)

	rev, ents := p.snapshot()
	if len(ents) != 2 || rev != 2 {
		t.Fatalf("rev %d, %d entities", rev, len(ents))
	}
	var got integEntity
	for _, e := range ents {
		if e.Key == "u7_distance_today" {
			got = e
		}
	}
	if got.ObjectID != "moonpebble_ana_distance_today" || got.DeviceID != "moonpebble_u7" || got.DeviceName != "Moonpebble Ana" ||
		got.ViaDevice != "moonpebble" || got.DeviceClass != "distance" || got.Unit != "km" || !got.LastReset || got.State != "12.30" ||
		got.Precision == nil || *got.Precision != 1 {
		t.Fatalf("entity: %+v", got)
	}

	// The same thing again changes nothing; a new state moves the revision and wakes a waiting poll.
	p.Publish(d, "12.30", map[string]any{"person": "person.ana", "last_reset": "2026-01-01T00:00:00Z"})
	if r2, _ := p.snapshot(); r2 != rev {
		t.Fatalf("an unchanged state moved the revision: %d -> %d", rev, r2)
	}
	woke := make(chan struct{})
	go func() { p.wait(context.Background(), rev, 5*time.Second); close(woke) }()
	time.Sleep(50 * time.Millisecond)
	p.Publish(d, "13.00", map[string]any{"person": "person.ana"})
	select {
	case <-woke:
	case <-time.After(2 * time.Second):
		t.Fatal("the long poll did not wake on a change")
	}

	// Taken back: gone from the list.
	p.Unpublish(d)
	if _, ents := p.snapshot(); len(ents) != 1 {
		t.Fatalf("after Unpublish: %d entities", len(ents))
	}

	// Over HTTP, with the reporter that owns it.
	st := newStore(t)
	rep := &Reporter{ip: p, pub: p}
	app := newServer(&Config{Timeline: defaultTimeline}, st, nil, nil)
	app.rep = rep
	srv := httptest.NewServer(app.handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/integration/entities")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("entities: %v %v", resp, err)
	}
	var body struct {
		Rev      int64         `json:"rev"`
		Entities []integEntity `json:"entities"`
	}
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if len(body.Entities) != 1 || body.Rev == 0 || !p.expected() || p.Kind() != "integration" {
		t.Fatalf("served %+v, expected=%v kind=%s", body, p.expected(), p.Kind())
	}
	resp, _ = http.Post(srv.URL+"/api/integration/press/nope", "application/json", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("an unknown button: %d", resp.StatusCode)
	}
	resp, _ = http.Post(srv.URL+"/api/integration/press/backfill", "application/json", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("press: %d", resp.StatusCode)
	}
	select {
	case k := <-pressed:
		if k != "backfill" {
			t.Fatalf("pressed %q", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("button press never arrived")
	}
}

// The integration is copied into the config folder with this build's version, and only rewritten when it differs.
func TestCopyIntegration(t *testing.T) {
	dir := t.TempDir()
	changed, err := copyIntegration(dir)
	if err != nil || !changed {
		t.Fatalf("first copy: changed=%v err=%v", changed, err)
	}
	base := filepath.Join(dir, "custom_components", "moonpebble")
	for _, f := range []string{"__init__.py", "manifest.json", "config_flow.py", "sensor.py", "binary_sensor.py", "button.py", "device_tracker.py", "translations/en.json"} {
		if _, err := os.Stat(filepath.Join(base, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	m, _ := os.ReadFile(filepath.Join(base, "manifest.json"))
	var man map[string]any
	if err := json.Unmarshal(m, &man); err != nil || man["version"] != version || strings.Contains(string(m), "@VERSION@") {
		t.Fatalf("manifest: %s (%v)", m, err)
	}
	if changed, err := copyIntegration(dir); err != nil || changed {
		t.Fatalf("second copy: changed=%v err=%v", changed, err)
	}
}
