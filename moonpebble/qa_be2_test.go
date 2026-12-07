package main

import (
	"math"
	"testing"
	"time"
)

// Regression tests for the QA pass of 2026-12-06 (days, stops, moves, speeds, modes, places, trips).

// stillDay is a stay at (lat, lon) from start to end with a fix every step seconds.
func stillAt(start, end, step int64, lat, lon float64) []Point {
	var out []Point
	for t := start; t <= end; t += step {
		out = append(out, Point{TS: t, Lat: lat, Lon: lon})
	}
	return out
}

// repeatedDrive is a drive at about 100 km/h north, a fix every 27 s, where an import wrote each position again
// 24 s after it (the next real fix 3 s later): QA #4.
func repeatedDrive(start int64, n int, lat0, lon0 float64) []Point {
	var out []Point
	const dLat = 0.0067 // ~745 m: 27 s at 99 km/h
	for i := 0; i < n; i++ {
		p := Point{TS: start + int64(i)*27, Lat: lat0 + float64(i)*dLat, Lon: lon0}
		out = append(out, p)
		c := p
		c.TS += 24
		c.Source = "import:x"
		out = append(out, c)
	}
	return out
}

func buildTestDay(pts []Point, seed *Point, day time.Time) DaySummary {
	return BuildDay(pts, seed, day.Unix(), day.Add(24*time.Hour).Unix(), day.Add(48*time.Hour).Unix(), defaultTimeline, nil)
}

func TestRepeatedFixesDoNotInflateSpeeds(t *testing.T) {
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	t0 := day.Add(10 * time.Hour).Unix()
	var pts []Point
	pts = append(pts, stillAt(t0-3600, t0, 60, 35.0, -80.9)...)
	drive := repeatedDrive(t0+27, 60, 35.0, -80.9) // 27 minutes, ~44 km
	pts = append(pts, drive...)
	last := drive[len(drive)-1]
	pts = append(pts, stillAt(last.TS+60, last.TS+3600, 60, last.Lat, last.Lon)...)
	d := buildTestDay(pts, nil, day)
	mv := moves(d)
	if len(mv) != 1 {
		t.Fatalf("want one drive, got %d moves", len(mv))
	}
	m := mv[0]
	if m.MaxKmh > 130 || m.MaxKmh < 80 {
		t.Fatalf("max %.1f km/h for a drive at ~100 km/h (was ~1,000 measured from the copies)", m.MaxKmh)
	}
	if m.Mode == "flying" || m.Mode == "walking" || m.Mode == "cycling" {
		t.Fatalf("mode %s, segments %+v", m.Mode, m.Segments)
	}
	for _, s := range m.Segments {
		if s.MaxKmh > 130 {
			t.Fatalf("segment max %.1f km/h", s.MaxKmh)
		}
	}
	// The per-step speeds the map should colour with.
	for i, v := range stepSpeedsKmh(drive) {
		if v > 130 {
			t.Fatalf("step %d: %.0f km/h", i, v)
		}
	}
}

// The segments of a move add up to its distance, so the day's chips, the trip's "How you moved" and Stats
// account for every metre (QA #6).
func TestSegmentsAddUpToTheMoveDistance(t *testing.T) {
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	t0 := day.Add(10 * time.Hour).Unix()
	var pts []Point
	pts = append(pts, stillAt(t0-3600, t0, 60, 35.0, -80.9)...)
	drive := repeatedDrive(t0+27, 40, 35.0, -80.9)
	// a silent stretch in the middle of the drive (a tunnel): 4 minutes, ~6 km
	gapStart := drive[len(drive)-1]
	more := repeatedDrive(gapStart.TS+240, 40, gapStart.Lat+0.054, -80.9)
	pts = append(append(pts, drive...), more...)
	last := more[len(more)-1]
	pts = append(pts, stillAt(last.TS+60, last.TS+3600, 60, last.Lat, last.Lon)...)
	d := buildTestDay(pts, nil, day)
	for _, m := range moves(d) {
		sum := 0.0
		for _, s := range m.Segments {
			if s.Mode == "stationary" && s.DistanceM > 0 {
				t.Fatalf("stationary segment with %v m", s.DistanceM)
			}
			sum += s.DistanceM
		}
		if math.Abs(sum-m.DistanceM) > float64(len(m.Segments)) {
			t.Fatalf("segments add up to %.0f m, the move is %.0f m", sum, m.DistanceM)
		}
	}
}

// A 1 km hop after a quiet spell is not a flight, and it gets time to happen (QA #5).
func TestShortHopAfterSilenceIsNotAFlight(t *testing.T) {
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	t0 := day.Add(19 * time.Hour).Unix()
	pts := stillAt(t0, t0+1200, 27, 35.5019, -82.5988)
	lastReal := pts[len(pts)-1]
	copy1 := lastReal
	copy1.TS += 1000 // the import writes the same position again a quarter of an hour later
	pts = append(pts, copy1)
	pts = append(pts, stillAt(copy1.TS+9, copy1.TS+3600, 30, 35.4976, -82.6090)...) // 1.0 km away, 9 s later
	d := buildTestDay(pts, nil, day)
	mv := moves(d)
	if len(mv) != 1 {
		t.Fatalf("want one move, got %d", len(mv))
	}
	m := mv[0]
	if m.Mode == "flying" || m.End-m.Start < 60 {
		t.Fatalf("hop: mode %s, %d s", m.Mode, m.End-m.Start)
	}
	for _, s := range m.Segments {
		if s.Mode == "flying" {
			t.Fatalf("a flying segment of %.0f m", s.DistanceM)
		}
	}
	// And a short "flight" read from the windows becomes a ground mode.
	segs := finishSegments([]Point{{TS: 0, Lat: 35, Lon: -80}, {TS: 100, Lat: 35.009, Lon: -80}}, []Segment{{Mode: "flying", Start: 0, End: 100, DistanceM: 1000}}, 0, 100)
	if segs[0].Mode == "flying" {
		t.Fatalf("1 km flight kept: %+v", segs)
	}
}

// One drive is one leg: a minute at a light or a sliver the windows misread does not cut it (QA #19).
func TestOneDriveIsOneLeg(t *testing.T) {
	track := []Point{{TS: 0, Lat: 35, Lon: -80}, {TS: 600, Lat: 35.1, Lon: -80}, {TS: 660, Lat: 35.1, Lon: -80}, {TS: 700, Lat: 35.1005, Lon: -80}, {TS: 1300, Lat: 35.2, Lon: -80}}
	segs := []Segment{
		{Mode: "driving", Start: 0, End: 600},
		{Mode: "stationary", Start: 600, End: 660},
		{Mode: "cycling", Start: 660, End: 700},
		{Mode: "driving", Start: 700, End: 1300},
	}
	out := finishSegments(track, segs, 0, 1300)
	if len(out) != 1 || out[0].Mode != "driving" || out[0].Start != 0 || out[0].End != 1300 {
		t.Fatalf("want one driving leg, got %+v", out)
	}
	// A real stop (longer than stopGapS with nothing recorded) still separates two legs.
	out = finishSegments([]Point{{TS: 0, Lat: 35, Lon: -80}, {TS: 600, Lat: 35.1, Lon: -80}, {TS: 1500, Lat: 35.1, Lon: -80}, {TS: 2100, Lat: 35.2, Lon: -80}},
		[]Segment{{Mode: "driving", Start: 0, End: 600}, {Mode: "driving", Start: 1500, End: 2100}}, 0, 2100)
	if len(out) != 2 {
		t.Fatalf("a 15-minute stop should keep two legs: %+v", out)
	}
}

// The first move after a night at home starts when it starts, not at midnight (QA #31).
func TestFirstMoveAfterALongStayStartsWhenItDoes(t *testing.T) {
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	seed := &Point{TS: day.Unix() - 3600, Lat: 35.0, Lon: -80.9}
	t0 := day.Add(8*time.Hour + 34*time.Minute).Unix()
	pts := trackAt(t0, 30, 60, 35.003, -80.9, 0.0067*30/27, 0) // ~100 km/h for 30 minutes
	last := pts[len(pts)-1]
	pts = append(pts, stillAt(last.TS+60, last.TS+3600, 60, last.Lat, last.Lon)...)
	d := buildTestDay(pts, seed, day)
	mv := moves(d)
	if len(mv) == 0 {
		t.Fatal("no move")
	}
	m := mv[0]
	if m.Start < t0-300 {
		t.Fatalf("move starts %d s before the first fix away", t0-m.Start)
	}
	for _, s := range m.Segments {
		if s.Start < m.Start {
			t.Fatalf("segment starts before the move: %+v", s)
		}
	}
	if m.Mode == "walking" || m.Mode == "flying" || len(m.Segments) == 0 || m.Segments[0].Mode == "walking" {
		t.Fatalf("mode %s (avg %.1f, max %.1f) %+v", m.Mode, m.AvgKmh, m.MaxKmh, m.Segments)
	}
}

// A day with no fixes says so; its stay is carried over from the last fix before it (QA #34).
func TestDayWithoutFixesIsMarked(t *testing.T) {
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	seed := &Point{TS: day.Unix() - 3600, Lat: 35.0, Lon: -80.9}
	d := buildTestDay(nil, seed, day)
	if !d.NoData || len(d.Entries) != 1 || !d.Entries[0].Carried {
		t.Fatalf("no_data %v, entries %+v", d.NoData, d.Entries)
	}
	d = buildTestDay(stillAt(day.Unix()+3600, day.Unix()+7200, 60, 35.0, -80.9), seed, day)
	if d.NoData || len(d.Entries) != 1 || d.Entries[0].Carried {
		t.Fatalf("a day with its own fixes: no_data %v, entries %+v", d.NoData, d.Entries)
	}
}

// The stray finder blames the fix that is really wrong, and measures it from the last good one (QA #10). A
// position written again before a fix that is impossible from it is not the stray; the impossible fix is.
func TestStrayFinderBlamesTheRealOutlier(t *testing.T) {
	base := ts("2026-11-22T19:00:00Z")
	pts := []Point{
		{TS: base, Lat: 35.0, Lon: -80.77},
		{TS: base + 30, Lat: 35.0, Lon: -80.77},
		{TS: base + 213, Lat: 35.0, Lon: -80.77},  // the same spot again
		{TS: base + 215, Lat: 35.45, Lon: -80.77}, // 50 km away 2 s later: the stray
		{TS: base + 245, Lat: 35.0, Lon: -80.77},
		{TS: base + 275, Lat: 35.0, Lon: -80.77},
		{TS: base + 305, Lat: 35.0001, Lon: -80.77},
	}
	var got []stray
	f := newStrayFilter(func(Point) {}, func(p, near Point) {
		got = append(got, stray{TS: p.TS, AwayM: haversine(p.Lat, p.Lon, near.Lat, near.Lon), GapS: p.TS - near.TS})
	})
	for _, p := range pts {
		f.push(p)
	}
	f.flush()
	if len(got) != 1 || got[0].TS != base+215 || got[0].AwayM < 40000 || got[0].GapS != 2 {
		t.Fatalf("strays %+v", got)
	}

	// An import that writes the last position again, then the drive goes on: nothing is a stray.
	var drive []Point
	for i := 0; i < 8; i++ {
		p := Point{TS: base + int64(i)*600, Lat: 35 + float64(i)*0.1, Lon: -80.77}
		c := p
		c.TS += 590 // written again 10 s before the next real fix, 11 km on
		drive = append(drive, p, c)
	}
	if kept := dropGlitches(drive); len(kept) != len(drive) {
		t.Fatalf("a stale copy made %d real fixes strays", len(drive)-len(kept))
	}
}

// A stray that is a day's last fix is left out of that day and does not open the next one (backend H3).
func TestStrayAtTheEndOfADayIsHidden(t *testing.T) {
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	u, _ := st.User(uid)
	loc := time.UTC
	day1 := time.Date(2026, 7, 1, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	home := [2]float64{35.0, -80.9}
	for _, p := range stillAt(day1.Unix()+3600, day1.Unix()+23*3600+40*60, 300, home[0], home[1]) {
		p.Source = "person.sam"
		in.Add(p)
	}
	in.Add(Point{Source: "person.sam", TS: day1.Unix() + 23*3600 + 50*60, Lat: 40.4, Lon: -3.7}) // Madrid
	for _, p := range stillAt(day1.Unix()+86400+600, day1.Unix()+86400+3*3600, 300, home[0], home[1]) {
		p.Source = "person.sam"
		in.Add(p)
	}
	in.Close()
	for _, d := range []time.Time{day1, day1.AddDate(0, 0, 1)} {
		day := buildDayFor(st, u.AllSources(), d, loc, defaultTimeline, nil, nil)
		if day.DistanceM > 1000 {
			t.Fatalf("%s: %.0f m (the stray counted)", d.Format("2006-01-02"), day.DistanceM)
		}
		for _, p := range day.Track {
			if p[1] > 39 {
				t.Fatalf("%s: the stray is on the map", d.Format("2006-01-02"))
			}
		}
	}
}

// dataDays puts each fix on its own local date across a DST change (backend M4), and home() samples whole days
// so it never caches half a day (M3).
func TestDataDaysAcrossDST(t *testing.T) {
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	u, _ := st.User(uid)
	ny, _ := time.LoadLocation("America/New_York")
	s := newServer(&Config{Timeline: defaultTimeline, Loc: ny}, st, nil, nil)
	in, _ := st.NewInserter()
	d := time.Date(2026, 7, 10, 0, 10, 0, 0, ny)
	for i := 0; i < 5; i++ {
		in.Add(Point{Source: "person.sam", TS: d.Unix() + int64(i)*600, Lat: 35, Lon: -80.9})
	}
	in.Close()
	days := s.dataDays(*u, time.Date(2026, 1, 1, 0, 0, 0, 0, ny), time.Date(2027, 1, 1, 0, 0, 0, 0, ny), ny)
	if len(days) != 1 || days[0].Format("2006-01-02") != "2026-07-10" {
		t.Fatalf("days %v", days)
	}
}

func TestPassiveZonesNameNoStay(t *testing.T) {
	zones := []Zone{{ID: "zone.watch", Name: "Watch", Lat: 35, Lon: -80, RadiusM: 500, Passive: true}}
	if z := matchZone(35, -80, zones); z != nil {
		t.Fatalf("named after passive zone %s", z.Name)
	}
}

func TestAddressesAreTidied(t *testing.T) {
	lt := (&Address{Street: "Neries g.", Housenumber: "11", City: "Vilnius", Country: "Lietuva", CountryCode: "lt"}).finish()
	if lt.Country != "Lithuania" {
		t.Fatalf("country %q", lt.Country)
	}
	// Photon with only a county: not a city.
	c := fromPhoton(map[string]any{"street": "Main Street", "housenumber": "5", "county": "Towns", "state": "Georgia", "country": "United States", "countrycode": "US"})
	if c.City != "" || c.County != "Towns" || c.Secondary != "Towns County, Georgia" {
		t.Fatalf("county-only address: %+v", c)
	}
	town := fromPhoton(map[string]any{"street": "Main Street", "city": "Hiawassee", "county": "Towns", "countrycode": "US"})
	if town.City != "Hiawassee" {
		t.Fatalf("city %q", town.City)
	}
	// Stored before the county had its own field.
	old := (&Address{Street: "Main Street", City: "West Chicago Township", CountryCode: "us"}).finish()
	if old.City != "" {
		t.Fatalf("township kept as a city: %+v", old)
	}
	// The nearest parking sign is not the place.
	p := fromPhoton(map[string]any{"name": "Handicapped Parking Only", "street": "Hiawassee Street", "housenumber": "12", "city": "Asheville", "countrycode": "US", "osm_key": "amenity", "osm_value": "parking_space"})
	if p.Label != "12 Hiawassee Street" {
		t.Fatalf("label %q", p.Label)
	}
	cafe := fromPhoton(map[string]any{"name": "Café Lumen", "street": "Elm Street", "city": "Austin", "countrycode": "US", "osm_key": "amenity", "osm_value": "cafe"})
	if cafe.Label != "Café Lumen" {
		t.Fatalf("venue label %q", cafe.Label)
	}
}

// A night away counts as one visit in search and on the trip page, as on the place page (QA #8).
func TestOvernightStayIsOneVisitInSearchAndTrips(t *testing.T) {
	st := newStore(t)
	uid, _ := st.CreateUser("Sam", "person.sam", "#ff0000")
	u, _ := st.User(uid)
	loc := time.UTC
	s := newServer(&Config{Timeline: defaultTimeline, Loc: loc}, st, nil, nil)
	st.AddPlace("Airbnb", 35.6, -82.5, 100)
	st.AddPlace("Home", 35.0, -80.9, 100)
	day1 := time.Date(2026, 11, 27, 0, 0, 0, 0, loc)
	in, _ := st.NewInserter()
	add := func(pts []Point) {
		for _, p := range pts {
			p.Source = "person.sam"
			in.Add(p)
		}
	}
	add(stillAt(day1.Unix()+600, day1.Unix()+8*3600, 300, 35.0, -80.9))
	add(trackAt(day1.Unix()+8*3600+300, 60, 120, 35.0, -80.9, 0.005, 0.0033)) // the drive up
	add(stillAt(day1.Unix()+12*3600, day1.Unix()+86400+10*3600, 600, 35.6, -82.5))
	in.Close()
	// trackAt ends near (35.6, -82.5): make sure the stay is named
	n := 0
	for _, h := range s.placeIndex(*u) {
		if h.Kind == "p" && h.Name == "Airbnb" {
			n = h.Visits
		}
	}
	if n != 1 {
		t.Fatalf("search counts %d visits to Airbnb, want 1", n)
	}
	res, err := st.db.Exec(`INSERT INTO trips (user_id, name, start, end, notes, created) VALUES (?,?,?,?,?,?)`, uid, "Away", day1.Unix(), day1.Unix()+2*86400-1, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	tr, _ := st.Trip(id)
	_, _, places := s.summarize(*tr, true)
	for _, p := range places {
		if p.Name == "Home" {
			t.Fatalf("home is one of the trip's places")
		}
		if p.Name == "Airbnb" && p.Visits != 1 {
			t.Fatalf("trip counts %d visits to Airbnb", p.Visits)
		}
	}
}

// A US address stored before counties had their own field is answered from the cache and asked again in the
// background, so a county filed as the city ("Mecklenburg") is corrected (QA #18).
func TestOldUSAddressesAreLookedUpAgain(t *testing.T) {
	st := newStore(t)
	g := NewGeocoder(&Config{Geocoder: "photon", GeocoderURL: "http://127.0.0.1:9"}, st)
	st.db.Exec(`INSERT INTO geocache (key, data, fetched) VALUES (?,?,?)`, gridKey(35.1, -80.8),
		`{"street":"Elm Lane","housenumber":"5","city":"Mecklenburg","state":"NC","country":"United States","cc":"us","label":"5 Elm Lane"}`, time.Now().Unix())
	a, pending := g.Cached(35.1, -80.8)
	if a == nil || pending || a.Label != "5 Elm Lane" {
		t.Fatalf("cached answer %+v pending %v", a, pending)
	}
	if g.Pending() != 1 {
		t.Fatalf("not queued for a fresh lookup")
	}
	st.db.Exec(`INSERT INTO geocache (key, data, fetched) VALUES (?,?,?)`, gridKey(54.7, 25.3),
		`{"street":"Neries g.","housenumber":"11","city":"Vilnius","country":"Lietuva","cc":"lt","label":"Neries g. 11"}`, time.Now().Unix())
	if a, _ := g.Cached(54.7, 25.3); a == nil || a.Country != "Lithuania" || g.Pending() != 1 {
		t.Fatalf("%+v, pending %d", a, g.Pending())
	}
}
