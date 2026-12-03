package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestGeocoderSaysWhatIsGoingOn(t *testing.T) {
	old1, old2 := geoTickEvery, geoBackoffUnit
	geoTickEvery, geoBackoffUnit = 2*time.Millisecond, 40*time.Millisecond
	defer func() { geoTickEvery, geoBackoffUnit = old1, old2 }()

	var broken atomic.Bool
	broken.Store(true)
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			http.Error(w, "busy", 429)
			return
		}
		w.Write([]byte(`{"features":[{"geometry":{"coordinates":[13.4,52.5]},"properties":{"name":"Café","street":"Torstraße","housenumber":"12","city":"Berlin","country":"Germany","countrycode":"DE"}}]}`))
	}))
	defer svc.Close()

	st := newStore(t)
	g := NewGeocoder(&Config{Geocoder: "photon", GeocoderURL: svc.URL}, st)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go g.Run(ctx)

	if s := g.Status(); s.State != "idle" || s.Queued != 0 {
		t.Fatalf("start: %+v", s)
	}
	for i := 0; i < 5; i++ {
		g.Cached(52.5+float64(i)*0.01, 13.4)
	}
	if s := g.Status(); s.State != "working" || s.Queued != 5 {
		t.Fatalf("queued: %+v", s)
	}
	// The service keeps refusing: after a few failures the status says so, and why.
	waitFor(t, "failing", func() bool { return g.Status().State == "failing" })
	s := g.Status()
	if s.Error == "" || s.Failed < 3 || s.ConsecFails < 3 {
		t.Fatalf("failing: %+v", s)
	}
	// A refused lookup is not a stuck one: it leaves the queue, to be asked for again.
	if s.Queued > 2 {
		t.Fatalf("queue should drain: %+v", s)
	}

	// The service recovers; "retry now" does not wait out the pause.
	broken.Store(false)
	g.Retry()
	if s := g.Status(); s.State == "failing" || s.RetryAt != 0 {
		t.Fatalf("retry: %+v", s)
	}
	for i := 0; i < 5; i++ {
		g.Cached(52.5+float64(i)*0.01, 13.4)
	}
	waitFor(t, "idle again", func() bool { s := g.Status(); return s.State == "idle" && s.Done >= 1 })
	if s := g.Status(); s.LastOK == 0 || s.ConsecFails != 0 {
		t.Fatalf("recovered: %+v", s)
	}
	if a, _ := g.Cached(52.5, 13.4); a == nil || a.Label != "Café" {
		t.Fatalf("address: %+v", a)
	}

	// Switched off: nothing is asked of the service and the status says off.
	g.Configure("none", "", "")
	if s := g.Status(); s.State != "off" {
		t.Fatalf("off: %+v", s)
	}
}

func TestBackoffGrowsAndIsCapped(t *testing.T) {
	old := geoBackoffUnit
	geoBackoffUnit = 20 * time.Second
	defer func() { geoBackoffUnit = old }()
	if backoff(1, 0) != 20*time.Second || backoff(2, 0) != 40*time.Second || backoff(3, 0) != 80*time.Second {
		t.Fatal("doubling")
	}
	if backoff(50, 0) != 15*time.Minute {
		t.Fatalf("cap: %s", backoff(50, 0))
	}
	if backoff(1, 3*time.Minute) != 3*time.Minute {
		t.Fatal("a service that says how long to wait is believed")
	}
}
