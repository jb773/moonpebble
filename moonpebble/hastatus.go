package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type haEntityStatus struct {
	Entity string `json:"entity"`
	Name   string `json:"name"`
	Last   int64  `json:"last"`   // newest stored fix
	Linked bool   `json:"linked"` // belongs to a Moonpebble person
}

type haZoneStatus struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	RadiusM float64 `json:"radius"`
	Ignored bool    `json:"ignored"`
	Group   string  `json:"group"`
}

// handleHAStatus feeds the Home Assistant icon's popover.
func (s *Server) handleHAStatus(w http.ResponseWriter, r *http.Request) {
	status, tracked := s.ha.Status()
	out := map[string]any{
		"status":   status,
		"entities": s.rep.Mode(),
		"version":  version,
		"now":      time.Now().Unix(),
	}
	if s.ha != nil {
		s.ha.mu.RLock()
		out["since"], out["reconnects"] = s.ha.since, s.ha.reconnects
		out["received"], out["last_point"], out["last_point_by"] = s.ha.received, s.ha.lastPoint, s.ha.lastPointBy
		s.ha.mu.RUnlock()
	}
	names := map[string]string{}
	for _, p := range s.ha.Persons() {
		names[p.Entity] = p.Name
	}
	last := map[string]int64{}
	if infos, err := s.st.Sources(); err == nil {
		for _, si := range infos {
			last[si.Source] = si.Last
		}
	}
	linked := map[string]bool{}
	if us, err := s.st.Users(); err == nil {
		for _, u := range us {
			if u.Person != "" {
				linked[u.Person] = true
			}
		}
	}
	ents := []haEntityStatus{}
	for _, id := range tracked {
		n := names[id]
		if n == "" {
			n = id
		}
		ents = append(ents, haEntityStatus{id, n, last[id], linked[id]})
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Last > ents[j].Last })
	out["tracked"] = ents
	out["zones"] = s.haZones()
	out["publish"] = s.cfg.PublishSensors
	out["cards"] = cardStatus()
	out["integration"] = integrationStatus()
	writeJSON(w, out)
}

func (s *Server) haZones() []haZoneStatus {
	ign := map[string]bool{}
	for _, id := range s.ha.IgnoredZones() {
		ign[id] = true
	}
	groups := s.st.ZoneGroups()
	out := []haZoneStatus{}
	for _, z := range s.ha.AllZones() {
		g := groups[z.ID]
		if g == "" && z.ID == "zone.home" {
			g = "Home"
		}
		out = append(out, haZoneStatus{z.ID, z.Name, z.RadiusM, ign[z.ID], g})
	}
	return out
}

// PUT /api/ha/zones/group {"id": "zone.office", "group": "Work"}; an empty group removes it.
func (s *Server) handleHAZoneGroup(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change this"))
		return
	}
	var in struct {
		ID    string `json:"id"`
		Group string `json:"group"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&in) != nil || !strings.HasPrefix(in.ID, "zone.") {
		httpErr(w, 400, fmt.Errorf("bad request"))
		return
	}
	if err := s.st.SetZoneGroup(in.ID, s.st.CleanGroup(in.Group)); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, s.haZones())
}

// The sidebar entry for the app is the add-on's "Show in sidebar" switch in Home Assistant. These
// let the app show it and flip it, so it is not something to go and find on another page.
type sidebarState struct {
	Supported bool   `json:"supported"` // running as the add-on, so there is a switch to flip
	On        bool   `json:"on"`
	Path      string `json:"path"` // where the panel is when it is on
}

func (s *Server) sidebar(ctx context.Context) (sidebarState, error) {
	var out sidebarState
	if s.ha == nil || os.Getenv("SUPERVISOR_TOKEN") == "" {
		return out, nil
	}
	var info struct {
		Data struct {
			Slug         string `json:"slug"`
			IngressPanel bool   `json:"ingress_panel"`
		} `json:"data"`
	}
	if err := s.ha.supervisorGet(ctx, "/addons/self/info", &info); err != nil {
		return out, err
	}
	out.Supported, out.On = true, info.Data.IngressPanel
	if info.Data.Slug != "" {
		out.Path = "/" + info.Data.Slug
	}
	return out, nil
}

func (s *Server) handleSidebarGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.sidebar(r.Context())
	if err != nil {
		httpErr(w, 502, err)
		return
	}
	writeJSON(w, st)
}

// PUT /api/ha/sidebar {"show": true}
func (s *Server) handleSidebarPut(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change this"))
		return
	}
	var in struct {
		Show bool `json:"show"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&in) != nil {
		httpErr(w, 400, fmt.Errorf("bad request"))
		return
	}
	if st, _ := s.sidebar(r.Context()); !st.Supported {
		httpErr(w, 400, fmt.Errorf("the sidebar entry can be changed when Moonpebble runs as the Home Assistant add-on"))
		return
	}
	if err := s.ha.supervisorPost(r.Context(), "/addons/self/options", map[string]any{"ingress_panel": in.Show}); err != nil {
		httpErr(w, 502, err)
		return
	}
	st, err := s.sidebar(r.Context())
	if err != nil {
		httpErr(w, 502, err)
		return
	}
	writeJSON(w, st)
}

func (s *Server) handleHAZones(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.haZones())
}

// PUT /api/ha/zones/ignored {"ids": ["zone.home_expanded"]}
func (s *Server) handleHAIgnoreZones(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change this"))
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&in) != nil || s.ha == nil {
		httpErr(w, 400, fmt.Errorf("bad request"))
		return
	}
	if err := s.ha.SetIgnoredZones(in.IDs); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, s.haZones())
}
