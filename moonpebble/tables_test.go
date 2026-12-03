package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPointsTableAndGPX(t *testing.T) {
	st := newStore(t)
	in, _ := st.NewInserter()
	// 120 fixes a minute apart from one source, then a long gap, then 30 more from another.
	for i := 0; i < 120; i++ {
		in.Add(Point{TS: 1_700_000_000 + int64(i*60), Lat: 52.5 + float64(i)*1e-4, Lon: 13.4, Source: "person.a"})
	}
	for i := 0; i < 30; i++ {
		in.Add(Point{TS: 1_700_100_000 + int64(i*60), Lat: 48.1, Lon: 11.5, Source: "import:b"})
	}
	in.Close()
	st.CreateUser("A", "person.a", "")
	srv := httptest.NewServer(NewServer(&Config{Timeline: defaultTimeline, Loc: nil}, st, nil, nil))
	defer srv.Close()

	get := func(path string) []byte {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return b
	}
	type page struct {
		Total  int              `json:"total"`
		Limit  int              `json:"limit"`
		Offset int              `json:"offset"`
		Points []map[string]any `json:"points"`
	}
	read := func(path string) page {
		var p page
		if err := json.Unmarshal(get(path), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	all := read("/api/points/table?limit=50")
	if all.Total != 150 || len(all.Points) != 50 {
		t.Fatalf("all: total=%d rows=%d", all.Total, len(all.Points))
	}
	// Newest first: the other source's last fix.
	if all.Points[0]["source"] != "import:b" || all.Points[0]["ts"].(float64) < all.Points[1]["ts"].(float64) {
		t.Fatalf("not newest first: %v %v", all.Points[0], all.Points[1])
	}
	third := read("/api/points/table?limit=50&offset=100")
	if len(third.Points) != 50 || third.Offset != 100 {
		t.Fatalf("third page: %d rows offset %d", len(third.Points), third.Offset)
	}
	// A person's sources, narrowed to one source, and the range.
	if p := read("/api/points/table?user=1"); p.Total != 120 {
		t.Fatalf("user 1: %d", p.Total)
	}
	if p := read("/api/points/table?source=import:b"); p.Total != 30 {
		t.Fatalf("source b: %d", p.Total)
	}
	if p := read("/api/points/table?user=1&source=import:b"); p.Total != 0 {
		t.Fatalf("someone else's source through a person: %d", p.Total)
	}
	if p := read(fmt.Sprintf("/api/points/table?from=%d&to=%d", 1_700_000_000, 1_700_000_000+10*60)); p.Total != 10 {
		t.Fatalf("range: %d", p.Total)
	}
	if p := read("/api/points/table?limit=100000"); p.Limit != 50 {
		t.Fatalf("limit not capped: %d", p.Limit)
	}

	gpx := string(get("/api/export.gpx"))
	if !strings.HasPrefix(gpx, `<?xml`) || strings.Count(gpx, "<trkpt ") != 150 {
		t.Fatalf("gpx has %d points", strings.Count(gpx, "<trkpt "))
	}
	// 120 fixes, a long gap, 30 more: two segments.
	if n := strings.Count(gpx, "<trkseg>"); n != 2 || strings.Count(gpx, "</trkseg>") != 2 {
		t.Fatalf("gpx segments: %d", n)
	}
	if !strings.Contains(gpx, `<time>2023-11-14T22:13:20Z</time>`) {
		t.Fatalf("gpx time missing:\n%s", gpx[:400])
	}
	if one := string(get("/api/export.gpx?source=import:b")); strings.Count(one, "<trkpt ") != 30 {
		t.Fatalf("gpx for one source: %d", strings.Count(one, "<trkpt "))
	}
}

// The imports list shows when each import's points happened, so a row can open the map there.
func TestImportsCarryTheirRange(t *testing.T) {
	st := newStore(t)
	in, _ := st.NewInserter()
	for i := 0; i < 3; i++ {
		in.Add(Point{TS: 1_700_000_000 + int64(i*3600), Lat: 1, Lon: 1, Source: "import:x"})
	}
	in.Close()
	st.RecordImport(ImportInfo{Name: "x.gpx", Source: "import:x", Created: 1, Points: 3, Format: "gpx"})
	st.RecordImport(ImportInfo{Name: "gone.gpx", Source: "import:gone", Created: 2})
	imps, err := st.Imports()
	if err != nil || len(imps) != 2 {
		t.Fatalf("imports: %v %v", imps, err)
	}
	if imps[0].Name != "gone.gpx" || imps[0].First != 0 || imps[0].Last != 0 {
		t.Fatalf("an import whose points are gone: %+v", imps[0])
	}
	if imps[1].First != 1_700_000_000 || imps[1].Last != 1_700_007_200 {
		t.Fatalf("range: %+v", imps[1])
	}
}
