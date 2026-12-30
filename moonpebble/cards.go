package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Dashboard cards. The card bundle lives in web/ha/ and is embedded in the
// binary. As an add-on with homeassistant_config mapped, Moonpebble copies it
// to <config>/www/moonpebble/ and registers it as a dashboard resource, so
// the cards show up in "Add card" with nothing to install. Elsewhere it is
// served at /ha/moonpebble-cards.js for adding by hand.

const cardFile = "moonpebble-cards.js"

var (
	cardMu    sync.Mutex
	cardState = map[string]any{"status": "not installed", "manual_url": "/ha/" + cardFile}
)

func setCardState(status, detail string) {
	cardMu.Lock()
	cardState["status"], cardState["detail"] = status, detail
	cardMu.Unlock()
	log.Printf("cards: %s %s", status, detail)
}

func cardStatus() map[string]any {
	cardMu.Lock()
	defer cardMu.Unlock()
	out := map[string]any{}
	for k, v := range cardState {
		out[k] = v
	}
	return out
}

func haConfigDir() string {
	for _, d := range []string{os.Getenv("HA_CONFIG_DIR"), "/homeassistant", "/config"} {
		if d == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(d, "configuration.yaml")); err == nil {
			return d
		}
	}
	return ""
}

func installCards(ctx context.Context, ha *HA) {
	dir := haConfigDir()
	if dir == "" {
		setCardState("manual", "Home Assistant's config folder is not mapped; add /local or the URL below as a dashboard resource by hand.")
		return
	}
	www := filepath.Join(dir, "www")
	_, statErr := os.Stat(www)
	wwwIsNew := os.IsNotExist(statErr)
	js, err := webFS.ReadFile("web/ha/" + cardFile)
	if err != nil {
		setCardState("error", err.Error())
		return
	}
	target := filepath.Join(www, "moonpebble", cardFile)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		setCardState("error", err.Error())
		return
	}
	if err := os.WriteFile(target, js, 0o644); err != nil {
		setCardState("error", err.Error())
		return
	}
	// The resource needs the websocket; wait for it.
	for i := 0; i < 120 && !ha.statusIs("connected"); i++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
	// A rebuilt card bundle must invalidate HA's cached resource even between releases.
	url := fmt.Sprintf("/local/moonpebble/%s?v=%s-%08x", cardFile, version, crc32.ChecksumIEEE(js))
	raw, err := ha.CallWS(ctx, "lovelace/resources", nil)
	if err != nil {
		setCardState("manual", "Dashboards are in YAML mode or resources are unavailable ("+err.Error()+"). Add "+url+" as a JavaScript module resource.")
		return
	}
	var list struct {
		Result []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"result"`
	}
	json.Unmarshal(raw, &list)
	for _, r := range list.Result {
		if strings.Contains(r.URL, "/local/moonpebble/"+cardFile) {
			if r.URL != url {
				_, err = ha.CallWS(ctx, "lovelace/resources/update", map[string]any{"resource_id": r.ID, "res_type": "module", "url": url})
			}
			finishCards(err, wwwIsNew, url)
			return
		}
	}
	_, err = ha.CallWS(ctx, "lovelace/resources/create", map[string]any{"res_type": "module", "url": url})
	finishCards(err, wwwIsNew, url)
}

func finishCards(err error, wwwIsNew bool, url string) {
	switch {
	case err != nil:
		setCardState("manual", fmt.Sprintf("Could not register the resource (%v). Add %s as a JavaScript module resource.", err, url))
	case wwwIsNew:
		// HA only serves /local when www/ existed at startup.
		setCardState("restart", "Installed. Restart Home Assistant once so it serves the new www folder, then refresh the browser.")
	default:
		setCardState("installed", "Registered "+url+". Refresh the browser, then look for Moonpebble in “Add card”.")
	}
}

// dashboardPath is the URL of the dashboard Moonpebble can add for you.
// (HA requires a hyphen in dashboard paths.)
const dashboardPath = "moonpebble-dashboard"

// installDashboard adds a Home Assistant dashboard that builds itself from the
// Moonpebble cards: the overview, a page per person and a system page. It is
// stored as `strategy: {type: custom:moonpebble}`, so it follows people as they
// are added or renamed, and the user can still "take control" in HA to edit it.
// It returns the dashboard's path in HA.
func installDashboard(ctx context.Context, ha *HA) (string, error) {
	raw, err := ha.CallWS(ctx, "lovelace/dashboards/list", nil)
	if err != nil {
		return "", err
	}
	var list struct {
		Result []struct {
			URLPath string `json:"url_path"`
		} `json:"result"`
	}
	json.Unmarshal(raw, &list)
	exists := false
	for _, d := range list.Result {
		if d.URLPath == dashboardPath {
			exists = true
		}
	}
	if !exists {
		if _, err := ha.CallWS(ctx, "lovelace/dashboards/create", map[string]any{
			"url_path": dashboardPath, "title": "Moonpebble", "icon": "mdi:map-marker-path",
			"show_in_sidebar": true, "require_admin": false, "mode": "storage",
		}); err != nil {
			return "", err
		}
	}
	_, err = ha.CallWS(ctx, "lovelace/config/save", map[string]any{
		"url_path": dashboardPath,
		"config":   map[string]any{"strategy": map[string]any{"type": "custom:moonpebble"}},
	})
	return "/" + dashboardPath, err
}
