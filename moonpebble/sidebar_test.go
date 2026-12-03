package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A stand-in for the Supervisor: it holds the add-on's "Show in sidebar" switch.
func fakeSupervisor(t *testing.T) (on *bool, posted *[]string) {
	state := false
	var bodies []string
	sup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", 401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /addons/self/info":
			json.NewEncoder(w).Encode(map[string]any{"result": "ok", "data": map[string]any{"slug": "local_moonpebble", "ingress_panel": state}})
		case "POST /addons/self/options":
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(b))
			var in struct {
				Panel *bool `json:"ingress_panel"`
			}
			json.Unmarshal(b, &in)
			if in.Panel != nil {
				state = *in.Panel
			}
			w.Write([]byte(`{"result":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(sup.Close)
	old := supervisorBase
	supervisorBase = sup.URL
	t.Cleanup(func() { supervisorBase = old })
	t.Setenv("SUPERVISOR_TOKEN", "tok")
	return &state, &bodies
}

func TestSidebarSwitch(t *testing.T) {
	on, posted := fakeSupervisor(t)
	st := newStore(t)
	ha := &HA{st: st, client: http.DefaultClient, ignored: map[string]bool{}}
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, ha, nil)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	var got sidebarState
	json.Unmarshal(get(t, srv.URL+"/api/ha/sidebar"), &got)
	if !got.Supported || got.On || got.Path != "/local_moonpebble" {
		t.Fatalf("start: %+v", got)
	}
	if code, body := putJSON(t, srv.URL+"/api/ha/sidebar", map[string]bool{"show": true}); code != 200 {
		t.Fatalf("show: %d %s", code, body)
	}
	if !*on || len(*posted) != 1 || (*posted)[0] != `{"ingress_panel":true}` {
		t.Fatalf("supervisor was asked: on=%v %v", *on, *posted)
	}
	json.Unmarshal(get(t, srv.URL+"/api/ha/sidebar"), &got)
	if !got.On {
		t.Fatalf("not on: %+v", got)
	}
	putJSON(t, srv.URL+"/api/ha/sidebar", map[string]bool{"show": false})
	if *on {
		t.Fatal("not removed")
	}
}

func TestSidebarOutsideTheAddon(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "")
	st := newStore(t)
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC}, st, nil, nil)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	var got sidebarState
	json.Unmarshal(get(t, srv.URL+"/api/ha/sidebar"), &got)
	if got.Supported || got.On {
		t.Fatalf("%+v", got)
	}
	if code, _ := putJSON(t, srv.URL+"/api/ha/sidebar", map[string]bool{"show": true}); code != 400 {
		t.Fatalf("should refuse outside the add-on: %d", code)
	}
}
