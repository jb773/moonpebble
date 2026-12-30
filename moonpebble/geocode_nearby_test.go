package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVisitNearbyLookup(t *testing.T) {
	for _, tc := range []struct{ provider, query, path string }{
		{"photon", "Market", "/api"},
		{"photon", "pharmacy", "/reverse"},
		{"photon", "", "/reverse"},
		{"nominatim", "Market", "/search"},
		{"none", "Market", ""},
	} {
		t.Run(tc.provider+tc.query, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path != tc.path || q.Has("user") || q.Has("start") {
					t.Errorf("unexpected lookup %v", r.URL)
				}
				if tc.provider == "nominatim" {
					if q.Get("viewbox") == "" || q.Get("q") != tc.query {
						t.Errorf("missing bias or query: %v", q)
					}
					fmt.Fprint(w, "[]")
					return
				}
				if q.Get("lat") != "40.000000" || q.Get("lon") != "-74.000000" {
					t.Errorf("wrong center %v", q)
				}
				if tc.path == "/api" && q.Get("q") != tc.query || tc.query == "pharmacy" && q.Get("osm_tag") != "amenity:pharmacy" {
					t.Errorf("wrong search %v", q)
				}
				fmt.Fprint(w, `{"features":[{"properties":{"name":"Market"},"geometry":{"coordinates":[-74,40]}},{"properties":{"name":"Market"},"geometry":{"coordinates":[-74,40.01]}}]}`)
			}))
			defer upstream.Close()
			s := Server{geo: NewGeocoder(&Config{Geocoder: tc.provider, GeocoderURL: upstream.URL}, nil)}
			w := httptest.NewRecorder()
			s.handleGeoNearby(w, httptest.NewRequest("GET", "/api/geocode/nearby?lat=40&lon=-74&start=123&user=Sam&q="+tc.query, nil))
			var got []GeoResult
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || tc.provider == "photon" && len(got) != 2 || tc.provider == "none" && len(got) != 0 {
				t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
			}
		})
	}
}
