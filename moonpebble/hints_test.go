package main

import (
	"testing"
	"time"
)

func TestEnrichFromDeviceHints(t *testing.T) {
	h := &HA{}
	now := time.Now()
	h.noteHint("device_tracker.pixel_8", haState{Attributes: map[string]any{"speed": 12.0, "latitude": 1.0}, LastUpdated: now})
	h.noteHint("sensor.pixel_8_activity", haState{State: "Automotive", LastUpdated: now})
	p := Point{TS: now.Unix()}
	h.enrich(&p, haState{Attributes: map[string]any{"source": "device_tracker.pixel_8"}})
	if p.Speed == nil || *p.Speed != 12 || p.Activity != "Automotive" {
		t.Fatalf("got speed=%v activity=%q", p.Speed, p.Activity)
	}
	// Stale speed is ignored; unknown activity is not stored.
	h.noteHint("sensor.pixel_8_activity", haState{State: "unknown", LastUpdated: now})
	q := Point{TS: now.Unix() + 1000}
	h.enrich(&q, haState{Attributes: map[string]any{"source": "device_tracker.pixel_8"}})
	if q.Speed != nil || q.Activity != "" {
		t.Fatalf("stale/unknown hints leaked: %v %q", q.Speed, q.Activity)
	}
}

func TestSustainedMaxIgnoresSpike(t *testing.T) {
	mk := func(ts int64, kmh float64) mrow { return mrow{ts: ts, speed: kmh / 3.6, speedValid: true} }
	spike := []mrow{mk(0, 10), mk(10, 80), mk(20, 10), mk(30, 12)}
	if v := sustainedMaxKmh(spike, 0, 30); v > 13 {
		t.Fatalf("spike counted: %v", v)
	}
	held := []mrow{mk(0, 10), mk(10, 50), mk(20, 52), mk(30, 10)}
	if v := sustainedMaxKmh(held, 0, 30); v < 49 {
		t.Fatalf("held speed missed: %v", v)
	}
}

func TestSpeedUnitSettings(t *testing.T) {
	// 20 moving fixes 100 m apart every 10 s = 10 m/s; stored as km/h that reads 36.
	mk := func(v float64) []mrow {
		rows := make([]mrow, 30)
		for i := range rows {
			x := v
			rows[i] = mrow{velocity: &x, hasPrev: i > 0, dt: 10, dist: 100}
		}
		return rows
	}
	if name, _, ok := unitForRatio(func() float64 { r, _ := speedRatio(mk(36)); return r }()); !ok || name != "km/h" {
		t.Fatalf("km/h not detected: %q", name)
	}
	defer liveSpeedCfg.Store(nil)
	liveSpeedCfg.Store(&speedCfg{source: speedAuto, storedScale: speedUnits["mph"], activityHint: true})
	rows := mk(22.37)
	calibrateSpeeds(rows)
	if v := *rows[1].velocity; v < 9.9 || v > 10.1 {
		t.Fatalf("explicit mph not applied: %v", v)
	}
	liveSpeedCfg.Store(&speedCfg{source: speedDerived, activityHint: false})
	rows = mk(10)
	calibrateSpeeds(rows)
	if rows[1].velocity != nil || hintOf("WALKING") != "" {
		t.Fatal("derived/no-hint not honoured")
	}
}
