package main

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSensorLogFromHomeAssistant(t *testing.T) {
	st := newStore(t)
	h := &HA{st: st}
	now := time.Now().Truncate(time.Second)
	tracker := haState{Attributes: map[string]any{"speed": 12.0, "course": 90.0, "latitude": 1.0, "gps_accuracy": 4.0}, LastUpdated: now}

	// Before Moonpebble knows whose phone it is, a tracker update is a hint but not logged.
	h.noteHint("device_tracker.pixel_8", tracker)
	n := 0
	st.SensorEvents(nil, 0, 1<<40, 0, func(SensorEvent) { n++ })
	if n != 0 {
		t.Fatalf("unlinked tracker logged %d events", n)
	}

	person := haState{EntityID: "person.ana", Attributes: map[string]any{"source": "device_tracker.pixel_8", "latitude": 1.0, "longitude": 2.0, "gps_accuracy": 5.0}, LastUpdated: now}
	h.hintMu.Lock()
	h.notePersonSource("person.ana", person)
	h.hintMu.Unlock()
	h.noteHint("device_tracker.pixel_8", tracker)
	h.noteHint("sensor.pixel_8_detected_activity", haState{State: "in_vehicle", Attributes: map[string]any{"confidence": 80.0}, LastUpdated: now})
	h.noteHint("sensor.galaxy_detected_activity", haState{State: "still", LastUpdated: now}) // someone else's, or misnamed

	p, _ := pointFromState(person)
	p.Source = "person.ana"
	h.enrich(&p, person)
	h.logSensor(h.fixEvent(p, person))

	var got []SensorEvent
	st.SensorEvents([]string{"person.ana"}, 0, 1<<40, 0, func(e SensorEvent) { got = append(got, e) })
	if len(got) != 3 {
		t.Fatalf("want speed, activity, fix for person.ana, got %+v", got)
	}
	if got[0].Kind != sensorSpeed || got[0].Value == nil || *got[0].Value != 12 || got[0].Attrs["course"] != 90.0 || got[0].Attrs["latitude"] != nil {
		t.Errorf("speed event: %+v", got[0])
	}
	if got[1].Kind != sensorActivity || got[1].Text != "in_vehicle" || got[1].Attrs["confidence"] != 80.0 {
		t.Errorf("activity event: %+v", got[1])
	}
	if f := got[2]; f.Kind != sensorFix || f.Value == nil || *f.Value != 12 || f.Text != "in_vehicle" || f.Attrs["speed_age_s"] != 0.0 {
		t.Errorf("fix event: %+v", f)
	}
	// The other activity sensor is logged, unlinked, so the page can show it was heard.
	all := 0
	st.SensorEvents(nil, 0, 1<<40, 0, func(SensorEvent) { all++ })
	if all != 4 {
		t.Errorf("want 4 events in all, got %d", all)
	}
	persons, devices := h.SensorSnapshot()
	if len(persons) != 1 || persons[0].Activity != "in_vehicle" || persons[0].Speed == nil || persons[0].ActivitySensor != "sensor.pixel_8_detected_activity" {
		t.Errorf("snapshot persons: %+v", persons)
	}
	if len(devices) != 3 {
		t.Errorf("snapshot devices: %+v", devices)
	}

	// A fix with no matching activity sensor says why.
	h2 := &HA{st: st}
	e := h2.fixEvent(Point{TS: now.Unix(), Source: "person.bo"}, haState{Attributes: map[string]any{"source": "device_tracker.bo_phone"}})
	if e.Attrs["activity_note"] != "no activity sensor named after bo_phone" || e.Attrs["speed_note"] == nil {
		t.Errorf("missing-sensor notes: %+v", e.Attrs)
	}
}

func TestSensorEventsLimitKeepsNewest(t *testing.T) {
	st := newStore(t)
	for i := int64(0); i < 10; i++ {
		st.AddSensorEvent(SensorEvent{TS: 1000 + i, Person: "person.ana", Entity: "device_tracker.x", Kind: sensorSpeed})
	}
	var ts []int64
	st.SensorEvents([]string{"person.ana"}, 0, 1<<40, 3, func(e SensorEvent) { ts = append(ts, e.TS) })
	if len(ts) != 3 || ts[0] != 1007 || ts[2] != 1009 {
		t.Fatalf("got %v", ts)
	}
	n := 0
	st.SensorEvents([]string{}, 0, 1<<40, 0, func(SensorEvent) { n++ })
	if n != 0 {
		t.Fatalf("empty person list matched %d", n)
	}
}

func TestExportCarriesActivityAndSensorLog(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, Geocoder: "none", DistanceUnit: "km", TileURL: defaultTiles}
	s := newServer(cfg, st, nil, NewGeocoder(cfg, st))
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	uid, err := st.CreateUser("Ana", "person.ana", "#000")
	if err != nil {
		t.Fatal(err)
	}
	v := 12.0
	st.InsertOne(Point{Source: "person.ana", TS: 1_700_000_000, Lat: 1, Lon: 2, Speed: &v, Activity: "in_vehicle"})
	st.AddSensorEvent(SensorEvent{TS: 1_700_000_000, Person: "person.ana", Entity: "device_tracker.x", Kind: sensorSpeed, Value: &v})
	st.AddSensorEvent(SensorEvent{TS: 1_700_000_000, Person: "person.bo", Entity: "device_tracker.y", Kind: sensorSpeed, Value: &v})

	body := string(get(t, srv.URL+"/api/export.geojson?user="+strconv.FormatInt(uid, 10)))
	var doc struct {
		Features []struct {
			Properties map[string]any `json:"properties"`
		} `json:"features"`
		Log []SensorEvent `json:"moonpebble_sensor_log"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(doc.Features) != 1 || doc.Features[0].Properties["activity"] != "in_vehicle" {
		t.Errorf("activity missing from export: %s", body)
	}
	if len(doc.Log) != 1 || doc.Log[0].Person != "person.ana" {
		t.Errorf("sensor log: %+v", doc.Log)
	}
	// Moonpebble reads its own export back, sensor log and all.
	st2 := newStore(t)
	if res, err := ImportGeoJSON(st2, strings.NewReader(body), "import:back"); err != nil || res.Points != 1 {
		t.Fatalf("re-import: %+v %v", res, err)
	}

	var page struct {
		Users  []sensorUser  `json:"users"`
		Events []SensorEvent `json:"events"`
	}
	if err := json.Unmarshal(get(t, srv.URL+"/api/sensors?from=0&to=1900000000"), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Users) != 1 || page.Users[0].Fixes != 1 || page.Users[0].WithActivity != 1 || page.Users[0].SpeedEvents != 1 || len(page.Events) != 1 {
		t.Errorf("sensors page: %+v", page)
	}
}
