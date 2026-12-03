package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestApplyModeOverrides(t *testing.T) {
	day := DaySummary{Entries: []Entry{
		{Kind: "stay", Start: 0, End: 100},
		{Kind: "move", Start: 100, End: 1000, Mode: "cycling", Segments: []Segment{
			{Mode: "walking", Start: 100, End: 200},
			{Mode: "cycling", Start: 200, End: 1000},
		}},
	}}
	// Covers the cycling segment fully, the walking one not at all.
	applyModeOverrides(&day, []ModeOverride{{Start: 200, End: 1000, Mode: "bus"}})
	m := day.Entries[1]
	if m.Segments[0].Mode != "walking" || m.Segments[0].Corrected {
		t.Fatalf("walking segment changed: %+v", m.Segments[0])
	}
	if m.Segments[1].Mode != "bus" || !m.Segments[1].Corrected {
		t.Fatalf("cycling segment not corrected: %+v", m.Segments[1])
	}
	if m.Mode != "bus" {
		t.Fatalf("dominant mode = %q, want bus", m.Mode)
	}
}

func TestModeOverrideStore(t *testing.T) {
	st := newStore(t)
	if err := st.SetModeOverride(1, 100, 200, "train"); err != nil {
		t.Fatal(err)
	}
	if got := st.ModeOverrides(1, 0, 1000); len(got) != 1 || got[0].Mode != "train" {
		t.Fatalf("overrides = %+v", got)
	}
	// Clearing (auto) removes it again.
	st.SetModeOverride(1, 100, 200, "")
	if got := st.ModeOverrides(1, 0, 1000); len(got) != 0 {
		t.Fatalf("not cleared: %+v", got)
	}
}

func TestTracksEndpoint(t *testing.T) {
	st := newStore(t)
	loc := time.UTC
	in, _ := st.NewInserter()
	day := time.Now().UTC().AddDate(0, 0, -3)
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	n := 0
	for _, p := range sampleDay(day) {
		p.Source = "person.test"
		in.Add(p)
		n++
	}
	in.Close()
	st.CreateUser("Test", "person.test", "")
	cfg := &Config{Timeline: defaultTimeline, Loc: loc, DataDir: t.TempDir()}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()
	resp, err := http.Get(fmt.Sprintf("%s/api/tracks?user=1&tz=UTC&from=%d&to=%d", srv.URL, day.Unix(), day.AddDate(0, 0, 1).Unix()))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("tracks: %v %v", err, resp.Status)
	}
	var tracks []TrackLine
	json.NewDecoder(resp.Body).Decode(&tracks)
	resp.Body.Close()
	if len(tracks) == 0 {
		t.Fatal("no tracks for a day with journeys")
	}
	total := 0
	for _, tr := range tracks {
		if len(tr.Coords) < 2 || tr.End <= tr.Start {
			t.Fatalf("bad track %+v", tr)
		}
		total += len(tr.Coords)
	}
	// Journeys only, smoothed: far fewer vertices than raw points.
	if total >= n {
		t.Fatalf("tracks have %d vertices for %d points", total, n)
	}
}
