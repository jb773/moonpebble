package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Five quiet minutes after leaving home, then the first fix 2 km out on the road (a phone that reports on
// change, with a delay). The journey's line has to start at home, not mid-road, and the person must not have
// "left" 30 seconds before a fix 2 km away (240 km/h).
func TestDepartureLineStartsAtHome(t *testing.T) {
	st := newStore(t)
	base := time.Date(2026, 12, 6, 21, 0, 0, 0, time.UTC).Unix() // 16:00 local, any zone: the data is zone-free
	home := [2]float64{35.02010, -80.83660}
	in, _ := st.NewInserter()
	add := func(ts int64, lat, lon float64) {
		acc := 5.0
		in.Add(Point{TS: ts, Lat: lat, Lon: lon, Acc: &acc, Source: "person.test"})
	}
	for k := int64(0); k < 12; k++ { // an hour at home, a fix every five minutes
		add(base+k*300, home[0]+float64(k%3)*0.00001, home[1])
	}
	lastHome := base + 11*300
	first := lastHome + 318
	add(first, 35.00942, -80.81818)     // 2 km out
	add(first+190, 35.00830, -80.79351) // 4 km
	add(first+260, 35.01175, -80.77034) // 6 km
	add(first+450, 35.02151, -80.76283) // arrives
	for k := int64(1); k < 6; k++ {
		add(first+450+k*60, 35.02151, -80.76283)
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir()}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()
	resp, err := http.Get(fmt.Sprintf("%s/api/tracks?user=1&tz=UTC&from=%d&to=%d", srv.URL, base-3600, base+86400))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("tracks: %v", err)
	}
	var tracks []TrackLine
	json.NewDecoder(resp.Body).Decode(&tracks)
	resp.Body.Close()
	if len(tracks) != 1 {
		t.Fatalf("want one journey, got %+v", tracks)
	}
	tr := tracks[0]
	c0 := tr.Coords[0]
	if d := haversine(home[0], home[1], c0[1], c0[0]); d > 100 {
		t.Errorf("the line starts %.0f m from home, mid-road", d)
	}
	if tr.LeadTS != lastHome {
		t.Errorf("lead_ts = %d, want the last fix at home %d", tr.LeadTS, lastHome)
	}
	// Left in time to drive the 2 km (at the usual 20 m/s that is 100 s), not 30 s before the first fix.
	if lead := first - tr.Start; lead < 90 {
		t.Errorf("left only %d s before a fix 2 km away", lead)
	}
}
