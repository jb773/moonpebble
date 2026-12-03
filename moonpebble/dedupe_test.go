package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOverlappingSourcesAreCountedOnce(t *testing.T) {
	st := newStore(t)
	t0 := int64(1_700_000_000)
	in, _ := st.NewInserter()
	for i := 0; i < 10; i++ {
		lat, lon := 52.5+float64(i)*0.001, 13.4
		// The same fixes, live and imported (twice, as two files), a second apart in one case.
		in.Add(Point{TS: t0 + int64(i*60), Lat: lat, Lon: lon, Source: "person.sam"})
		in.Add(Point{TS: t0 + int64(i*60), Lat: lat, Lon: lon, Source: "import:a"})
		in.Add(Point{TS: t0 + int64(i*60) + 1, Lat: lat + 0.00005, Lon: lon, Source: "import:b"})
	}
	// An unrelated point from a second phone, far from the first at the same moment: not a repeat.
	in.Add(Point{TS: t0, Lat: 48.1, Lon: 11.5, Source: "import:phone2"})
	in.Close()

	sources := []string{"person.sam", "import:a", "import:b", "import:phone2"}
	var got []Point
	st.Points(sources, t0-10, t0+10_000, func(p Point) { got = append(got, p) })
	if len(got) != 11 {
		t.Fatalf("%d points, want 10 fixes + 1 distinct", len(got))
	}
	for _, p := range got {
		if p.Source == "import:a" || p.Source == "import:b" {
			t.Fatalf("a copy was kept over the live fix: %+v", p)
		}
	}

	// Nothing is deleted: the raw data is all there, and so is each copy on its own.
	var raw int
	st.FullPoints(nil, 0, 1<<40, func(Point) error { raw++; return nil })
	if raw != 31 {
		t.Fatalf("raw rows %d, want 31", raw)
	}
	var onlyImport int
	st.Points([]string{"import:a"}, 0, 1<<40, func(Point) { onlyImport++ })
	if onlyImport != 10 {
		t.Fatalf("one source on its own has %d, want 10", onlyImport)
	}
	// And different people at the same place and second are not each other's duplicates.
	var all int
	st.Points(nil, 0, 1<<40, func(Point) { all++ })
	if all != 31 {
		t.Fatalf("everyone view dropped points: %d", all)
	}
}

func TestAddressStyles(t *testing.T) {
	us := (&Address{Street: "Main Street", Housenumber: "123", City: "Springfield", State: "Illinois", Country: "United States", CountryCode: "us"}).finish()
	if us.Label != "123 Main Street" || us.Secondary != "Springfield, Illinois" {
		t.Fatalf("US: %q / %q", us.Label, us.Secondary)
	}
	de := (&Address{Street: "Torstraße", Housenumber: "12", City: "Berlin", Country: "Germany", CountryCode: "de"}).finish()
	if de.Label != "Torstraße 12" || de.Secondary != "Berlin, Germany" {
		t.Fatalf("DE: %q / %q", de.Label, de.Secondary)
	}
	// Cached before country codes were stored: the country name decides.
	old := (&Address{Street: "Main Street", Housenumber: "123", City: "Springfield", Country: "United States"}).finish()
	if old.Label != "123 Main Street" {
		t.Fatalf("old US entry: %q", old.Label)
	}
	oldDE := (&Address{Street: "Torstraße", Housenumber: "12", City: "Berlin", Country: "Germany"}).finish()
	if oldDE.Label != "Torstraße 12" {
		t.Fatalf("old DE entry: %q", oldDE.Label)
	}
	// A venue keeps its name, with the US-style street under it.
	cafe := (&Address{Name: "Café Lumen", Street: "Elm Street", Housenumber: "9", City: "Austin", State: "Texas", Country: "United States", CountryCode: "us"}).finish()
	if cafe.Label != "Café Lumen" || cafe.Secondary != "9 Elm Street, Austin" {
		t.Fatalf("venue: %q / %q", cafe.Label, cafe.Secondary)
	}
	// No country known: the US way.
	if u := (&Address{Street: "Oak Avenue", Housenumber: "5", City: "Somewhere"}).finish(); u.Label != "5 Oak Avenue" {
		t.Fatalf("unknown country: %q", u.Label)
	}
}

func TestImportSaysWhereItWent(t *testing.T) {
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "", "#ff0000")
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir()}, st, nil, nil)
	f := writeTemp(t, "2025-03.geojson", `{"type":"FeatureCollection","features":[
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1741000000}},
	 {"type":"Feature","geometry":{"type":"Point","coordinates":[13.41,52.51]},"properties":{"timestamp":1741003600}}]}`)
	res, err := s.importFile(f, "2025-03.geojson", "1", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.UserID != uid || res.UserName != "Sam" || res.First != 1741000000 || res.Last != 1741003600 {
		t.Fatalf("where: %+v", res)
	}
	// Left unassigned, it says so.
	f2 := writeTemp(t, "other.geojson", `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"timestamp":1741100000}}]}`)
	res2, _ := s.importFile(f2, "other.geojson", "", "")
	if res2.UserID != 0 || res2.Points != 1 {
		t.Fatalf("unassigned: %+v", res2)
	}
}

func writeTemp(t *testing.T, name, body string) string {
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}
