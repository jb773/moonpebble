package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// What the dashboard cards are fed: the timeline sensor's attributes, with the
// week of daily totals the activity card draws, and the hub's numbers. Checked
// through /api/ha/preview, which serves exactly what gets published.
func TestCardData(t *testing.T) {
	st := newStore(t)
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	for _, d := range []time.Time{day.AddDate(0, 0, -1), day} {
		for _, p := range sampleDay(d) {
			in.Add(p)
		}
	}
	in.Close()
	st.CreateUser("Test", "person.test", "#ff0000")

	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc, DistanceUnit: "km"}, st, nil, nil))
	defer srv.Close()
	res, err := http.Get(fmt.Sprintf("%s/api/ha/preview?at=%d&tz=Europe/Berlin", srv.URL, day.Add(12*time.Hour).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Unit   string `json:"unit"`
		States map[string]struct {
			State      string         `json:"state"`
			Attributes map[string]any `json:"attributes"`
		} `json:"states"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Unit != "km" {
		t.Fatalf("unit = %q", out.Unit)
	}

	for _, id := range []string{
		"sensor.moonpebble_test_timeline", "sensor.moonpebble_test_place", "sensor.moonpebble_test_distance_today",
		"binary_sensor.moonpebble_test_moving", "sensor.moonpebble_points", "sensor.moonpebble_people",
	} {
		if _, ok := out.States[id]; !ok {
			t.Errorf("missing entity %s", id)
		}
	}
	tl := out.States["sensor.moonpebble_test_timeline"].Attributes
	// The cards find people by these, not by entity id.
	if tl["moonpebble_user"] == nil || tl["person"] != "person.test" || tl["color"] != "#ff0000" || tl["name"] != "Test" {
		t.Fatalf("identity attributes: %v", tl)
	}
	if entries, _ := tl["entries"].([]any); len(entries) != 3 {
		t.Fatalf("entries = %v", tl["entries"])
	}
	if route, _ := tl["route"].(string); route == "" {
		t.Fatal("no route")
	}

	week, _ := tl["week"].([]any)
	if len(week) != 7 {
		t.Fatalf("week has %d days", len(week))
	}
	field := func(i int, k string) any { return week[i].(map[string]any)[k] }
	if field(6, "d") != "2026-06-01" || field(0, "d") != "2026-05-26" {
		t.Fatalf("week runs %v .. %v", field(0, "d"), field(6, "d"))
	}
	// Yesterday is a finished day with the same shape as the sample day; the days before had no points.
	if field(5, "m").(float64) < 4000 || field(5, "t").(float64) != 2 || field(5, "v").(float64) < 2 {
		t.Fatalf("yesterday: %v", week[5])
	}
	if field(4, "m").(float64) != 0 {
		t.Fatalf("a day with no points: %v", week[4])
	}
	// Today is partial: noon, so the trip home has not happened yet.
	if today, total := field(6, "m").(float64), tl["distance_m"].(float64); today != total || today <= 0 {
		t.Fatalf("today's bar %v vs distance_m %v", today, total)
	}
	if tl["month_m"].(float64) < tl["distance_m"].(float64) {
		t.Fatalf("month %v < day %v", tl["month_m"], tl["distance_m"])
	}

	if got := out.States["sensor.moonpebble_points"].State; got == "" || got == "0" {
		t.Fatalf("points = %q", got)
	}
}

// Dashboard strategy and cards only work if the sensor keeps its identity
// attributes and the lists stay small enough for the recorder.
func TestTimelineAttributesStaySmall(t *testing.T) {
	var entries []Entry
	for i := 0; i < 200; i++ {
		entries = append(entries, Entry{Kind: "stay", Start: int64(i), End: int64(i + 1), Place: "Somewhere"})
	}
	if got := len(timelineItems(entries)); got != 40 {
		t.Fatalf("timeline attribute keeps %d entries, want the newest 40", got)
	}
}
