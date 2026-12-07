package main

import "testing"

func noisePoint(i int, metersNorth, acc float64) Point {
	a := acc
	return Point{TS: 1_700_000_000 + int64(i)*600, Lat: 52.52 + metersNorth/111195, Lon: 13.405, Acc: &a, Source: "person.test"}
}

func hasTS(pts []Point, ts int64) bool {
	for _, p := range pts {
		if p.TS == ts {
			return true
		}
	}
	return false
}

// At home, any fix Home Assistant would still call home stays home; fixes outside it are data, spikes aside.
func TestHideZoneJitterAtHome(t *testing.T) {
	zones := []Zone{{ID: "place:1", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	var pts []Point
	for i := 0; i < 40; i++ {
		pts = append(pts, noisePoint(i, float64(i%3), 10)) // at home, a few metres of wobble, accuracy 10
	}
	jitterInside := noisePoint(10, 60, 60) // 60 m off, poor accuracy: still "home" to Home Assistant
	jitterFar := noisePoint(15, 150, 80)   // 150 m off, inside the zone only because of its accuracy
	goodOutside := noisePoint(20, 140, 20) // outside the zone, and accurate: could be real
	goodNear := noisePoint(22, 40, 8)      // 40 m off but accurate: a walk to the gate
	spike := noisePoint(25, 260, 90)       // just outside, poor, bracketed by home: a spike
	farAway := noisePoint(30, 5000, 90)    // 5 km off: not explained by accuracy, left to the other filter
	pts[10], pts[15], pts[20], pts[22], pts[25], pts[30] = jitterInside, jitterFar, goodOutside, goodNear, spike, farAway

	out := hideZoneJitter(pts, zones)
	// Still inside the place as Home Assistant sees it: you stay there, at the middle of the visit.
	for _, p := range []Point{jitterInside} {
		i := indexOfTS(out, p.TS)
		if i < 0 || out[i].Lat == p.Lat || haversine(out[i].Lat, out[i].Lon, 52.52, 13.405) > 5 {
			t.Errorf("fix %.0f m north with accuracy %.0f (60 m off, accuracy 60) should sit at the middle of the visit", (p.Lat-52.52)*111195, *p.Acc)
		}
	}
	if hasTS(out, spike.TS) {
		t.Errorf("the spike should be hidden")
	}
	for _, p := range []Point{goodOutside, goodNear, jitterFar, farAway} {
		if i := indexOfTS(out, p.TS); i < 0 || out[i].Lat != p.Lat {
			t.Errorf("fix %.0f m north with accuracy %.0f must be kept as it was", (p.Lat-52.52)*111195, *p.Acc)
		}
	}
	if len(out) != len(pts)-1 {
		t.Errorf("hid %d fixes, want 1", len(pts)-len(out))
	}
}

func indexOfTS(pts []Point, ts int64) int {
	for i, p := range pts {
		if p.TS == ts {
			return i
		}
	}
	return -1
}

// A real trip out of the place is never mistaken for jitter.
func TestHideZoneJitterKeepsTrips(t *testing.T) {
	zones := []Zone{{ID: "place:1", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	var pts []Point
	for i := 0; i < 12; i++ {
		pts = append(pts, noisePoint(i, 0, 10))
	}
	for i := 12; i < 16; i++ { // four poor fixes on the way out, getting further away
		pts = append(pts, noisePoint(i, float64(i-11)*400, 60))
	}
	for i := 16; i < 28; i++ {
		pts = append(pts, noisePoint(i, 0, 10))
	}
	if out := hideZoneJitter(pts, zones); len(out) != len(pts) {
		t.Fatalf("a trip lost %d fixes", len(pts)-len(out))
	}
}

// Wandering around a large zone is movement, not jitter, even with middling accuracy.
func TestHideZoneJitterLeavesWalksInsideBigZones(t *testing.T) {
	zones := []Zone{{ID: "place:2", Name: "Park", Lat: 52.52, Lon: 13.405, RadiusM: 600}}
	var pts []Point
	for i := 0; i < 30; i++ {
		pts = append(pts, noisePoint(i, float64(i)*15, 20))
	}
	if out := hideZoneJitter(pts, zones); len(out) != len(pts) {
		t.Fatalf("a walk lost %d fixes", len(pts)-len(out))
	}
}

// With no zones there is nothing to compare with, and nothing is hidden.
func TestHideZoneJitterNeedsAPlace(t *testing.T) {
	var pts []Point
	for i := 0; i < 30; i++ {
		pts = append(pts, noisePoint(i, float64(i%2)*80, 70))
	}
	if out := hideZoneJitter(pts, nil); len(out) != len(pts) {
		t.Fatal("hid points without a zone")
	}
}

// An accurate fix at the edge of a zone is real; a vague one that Home Assistant still calls home is not.
func TestHideZoneJitterAccurateEdgeKept(t *testing.T) {
	zones := []Zone{{ID: "place:1", Name: "Yard", Lat: 52.52, Lon: 13.405, RadiusM: 50}}
	var pts []Point
	for i := 0; i < 30; i++ {
		pts = append(pts, noisePoint(i, float64(i%3), 10))
	}
	edge := noisePoint(12, 48, 2)    // at the edge, accurate
	vague := noisePoint(18, 60, 165) // 60 m off, accuracy 165: home to HA, but it says nothing
	pts[12], pts[18] = edge, vague
	out := hideZoneJitter(pts, zones)
	if i := indexOfTS(out, edge.TS); i < 0 || out[i].Lat != edge.Lat {
		t.Error("the accurate fix at the edge must be kept as it was")
	}
	if i := indexOfTS(out, vague.TS); i >= 0 && out[i].Lat == vague.Lat {
		t.Error("the vague fix should not count")
	}
}

// A passive Home Assistant zone is never where a device is, so it does not hold a visit together.
func TestZoneOfSkipsPassiveZones(t *testing.T) {
	zones := []Zone{{ID: "zone.quiet", Lat: 52.52, Lon: 13.405, RadiusM: 50, Passive: true}, {ID: "zone.home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	if i := zoneOf(noisePoint(0, 0, 10), zones); i != 1 {
		t.Fatalf("zone %d, want the active one (1)", i)
	}
	if i := zoneOf(noisePoint(0, 0, 10), zones[:1]); i != -1 {
		t.Fatal("a passive zone was used")
	}
}

// Held at home only by its accuracy: the dot stays where it was, but is marked, so the map can show it never meant leaving.
func TestZoneJitterMarksFixesHeldByAccuracy(t *testing.T) {
	zones := []Zone{{ID: "zone.home", Name: "Home", Lat: 52.52, Lon: 13.405, RadiusM: 100}}
	var pts []Point
	for i := 0; i < 30; i++ {
		pts = append(pts, noisePoint(i, float64(i%3), 10))
	}
	far := noisePoint(12, 110, 44) // 110 m off, accuracy 44: outside the circle, "home" to Home Assistant
	pts[12] = far
	out, held := zoneJitter(pts, zones)
	i := indexOfTS(out, far.TS)
	if i < 0 || out[i].Lat != far.Lat {
		t.Fatal("the fix must stay where it was")
	}
	if held == nil || held[i] != "Home" {
		t.Fatalf("held by %q, want Home", held[i])
	}
	if h := held[indexOfTS(out, pts[3].TS)]; h != "" {
		t.Fatalf("an ordinary fix at home is marked %q", h)
	}
}
