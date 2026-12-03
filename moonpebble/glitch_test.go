package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func ts(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

// Exactly what was imported: Vilnius, one point in North Carolina, Vilnius again.
func userGlitch() []Point {
	return []Point{
		{TS: ts("2026-07-03T20:59:21Z"), Lon: 25.2891156, Lat: 54.6757763},
		{TS: ts("2026-07-03T20:59:51Z"), Lon: 25.2891156, Lat: 54.6757763},
		{TS: ts("2026-07-03T21:00:21Z"), Lon: 25.2891156, Lat: 54.6757763},
		{TS: ts("2026-07-04T04:47:50Z"), Lon: -80.83691255198431, Lat: 35.020026293736876}, // the stray
		{TS: ts("2026-07-04T05:07:20Z"), Lon: 25.288937, Lat: 54.6758332},
		{TS: ts("2026-07-04T05:07:50Z"), Lon: 25.288937, Lat: 54.6758332},
		{TS: ts("2026-07-04T05:08:20Z"), Lon: 25.288937, Lat: 54.6758332},
		{TS: ts("2026-07-04T05:08:50Z"), Lon: 25.288937, Lat: 54.6758332},
	}
}

func TestOneStrayPointIsDroppedAndTheGoodOnesAfterItStay(t *testing.T) {
	got := dropGlitches(userGlitch())
	if len(got) != 7 {
		t.Fatalf("kept %d of 8 points", len(got))
	}
	for _, p := range got {
		if p.Lon < 0 {
			t.Fatalf("the point in North Carolina is still there: %+v", p)
		}
	}
	// In particular, the points right after it (the old filter threw those away instead).
	if got[3].TS != ts("2026-07-04T05:07:20Z") {
		t.Fatalf("the first point back in Vilnius was lost: %v", got[3].TS)
	}
}

func TestRealJourneysAreNotStrays(t *testing.T) {
	loc := func(h int, lat, lon float64) Point {
		return Point{TS: 1_700_000_000 + int64(h)*3600, Lat: lat, Lon: lon}
	}
	// Home, a flight out, a few fixes there, and a flight back: every jump is something a plane can do.
	trip := []Point{loc(0, 40.64, -73.78), loc(1, 40.64, -73.78), loc(9, 52.31, 4.77), loc(10, 52.31, 4.77), loc(30, 52.37, 4.9), loc(40, 52.31, 4.77), loc(49, 40.64, -73.78)}
	if got := dropGlitches(trip); len(got) != len(trip) {
		t.Fatalf("a real trip lost %d points", len(trip)-len(got))
	}
	// Home, one fix in Paris six hours later, home again twelve hours after: a day trip with one fix.
	day := []Point{loc(0, 52.52, 13.40), loc(6, 48.86, 2.35), loc(18, 52.52, 13.40), loc(19, 52.52, 13.40), loc(20, 52.52, 13.40), loc(21, 52.52, 13.40)}
	if got := dropGlitches(day); len(got) != len(day) {
		t.Fatalf("a day trip with one fix lost %d points", len(day)-len(got))
	}
	// A new place that stays: nothing after matches the old one, so the move is believed.
	moved := []Point{loc(0, 52.52, 13.40), {TS: 1_700_000_060, Lat: -33.9, Lon: 151.2}, {TS: 1_700_000_120, Lat: -33.9, Lon: 151.2}, {TS: 1_700_000_180, Lat: -33.9, Lon: 151.2}, {TS: 1_700_000_240, Lat: -33.9, Lon: 151.2}, {TS: 1_700_000_300, Lat: -33.9, Lon: 151.2}}
	if got := dropGlitches(moved); len(got) != len(moved) {
		t.Fatalf("a relocation was thrown away: %d of %d", len(got), len(moved))
	}
	// Two stray fixes in a row.
	two := []Point{loc(0, 52.52, 13.40), {TS: 1_700_000_100, Lat: 35.0, Lon: -80.8}, {TS: 1_700_000_130, Lat: 35.0, Lon: -80.8}, {TS: 1_700_000_160, Lat: 52.52, Lon: 13.40}, {TS: 1_700_000_190, Lat: 52.52, Lon: 13.40}, {TS: 1_700_000_220, Lat: 52.52, Lon: 13.40}}
	if got := dropGlitches(two); len(got) != 4 {
		t.Fatalf("two strays in a row: kept %d of 6", len(got))
	}
}

// A phone at home and a car tracker elsewhere are two tracks, not one track that keeps teleporting.
func TestTwoSourcesAreTwoTracks(t *testing.T) {
	var pts []Point
	for i := 0; i < 20; i++ {
		pts = append(pts, Point{TS: 1_700_000_000 + int64(i*60), Lat: 52.52, Lon: 13.40, Source: "person.sam"})
		pts = append(pts, Point{TS: 1_700_000_030 + int64(i*60), Lat: 48.14, Lon: 11.58, Source: "device_tracker.car"})
	}
	got := dropGlitches(pts)
	if len(got) != len(pts) {
		t.Fatalf("lost %d of %d points", len(pts)-len(got), len(pts))
	}
	for i := 1; i < len(got); i++ {
		if got[i].TS < got[i-1].TS {
			t.Fatalf("out of order at %d", i)
		}
	}
}

func TestMapShowsNoStrayButTheEditToolAndTheListDo(t *testing.T) {
	loc, _ := time.LoadLocation("UTC")
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	in, _ := st.NewInserter()
	for _, p := range userGlitch() {
		p.Source = "person.sam"
		in.Add(p)
	}
	in.Close()
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil))
	defer srv.Close()
	q := fmt.Sprintf("from=%d&to=%d&user=%d", ts("2026-07-03T00:00:00Z"), ts("2026-07-05T00:00:00Z"), uid)

	var shown [][]float64
	json.Unmarshal(get(t, srv.URL+"/api/points?"+q), &shown)
	if len(shown) != 7 {
		t.Fatalf("map shows %d points, want 7", len(shown))
	}
	var edit [][]float64
	json.Unmarshal(get(t, srv.URL+"/api/points?ids=1&"+q), &edit)
	if len(edit) != 8 {
		t.Fatalf("the edit tool shows %d points, it must show all 8 so the stray can be deleted", len(edit))
	}

	var out struct {
		Total  int     `json:"total"`
		Strays []stray `json:"strays"`
	}
	json.Unmarshal(get(t, srv.URL+"/api/points/strays?"+q), &out)
	if out.Total != 1 || len(out.Strays) != 1 {
		t.Fatalf("strays: %+v", out)
	}
	s := out.Strays[0]
	if s.AwayM < 7_000_000 || s.AwayM > 8_000_000 || s.GapS != ts("2026-07-04T04:47:50Z")-ts("2026-07-03T21:00:21Z") || s.ID == 0 {
		t.Fatalf("stray: %+v", s)
	}

	// Deleting it, as the page does, leaves the other seven, and can be undone.
	body, _ := json.Marshal(map[string]any{"ids": []int64{s.ID}})
	res, err := http.Post(srv.URL+"/api/points/delete", "application/json", bytes.NewReader(body))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("delete: %v %v", res, err)
	}
	var del struct {
		Edit    int64 `json:"edit"`
		Deleted int   `json:"deleted"`
	}
	json.NewDecoder(res.Body).Decode(&del)
	res.Body.Close()
	json.Unmarshal(get(t, srv.URL+"/api/points?ids=1&"+q), &edit)
	if del.Deleted != 1 || len(edit) != 7 {
		t.Fatalf("after deleting: %d deleted, %d points left", del.Deleted, len(edit))
	}
	if r2, err := http.Post(fmt.Sprintf("%s/api/edits/%d/undo", srv.URL, del.Edit), "application/json", nil); err != nil || r2.StatusCode != 200 {
		t.Fatalf("undo: %v %v", r2, err)
	}
	json.Unmarshal(get(t, srv.URL+"/api/points?ids=1&"+q), &edit)
	if len(edit) != 8 {
		t.Fatalf("after undo: %d points", len(edit))
	}
	// The filter's switch: off, the map shows everything.
	glitchOn.Store(false)
	defer glitchOn.Store(true)
	json.Unmarshal(get(t, srv.URL+"/api/points?"+q), &shown)
	if len(shown) != 8 {
		t.Fatalf("with the filter off the map shows %d, want 8", len(shown))
	}
}

func TestTimelineIgnoresTheStray(t *testing.T) {
	day := time.Date(2026, 7, 4, 0, 0, 0, 0, time.UTC)
	pts := userGlitch()
	d := BuildDay(pts[3:], &pts[2], day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(24*time.Hour).Unix(), defaultTimeline, nil)
	for _, e := range d.Entries {
		if e.Lon < 0 {
			t.Fatalf("a visit in North Carolina: %+v", e)
		}
	}
	if d.DistanceM > 1000 {
		t.Fatalf("distance %.0f m", d.DistanceM)
	}
}
