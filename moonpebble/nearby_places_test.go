package main

import "testing"

func TestNearbyPlaceHits(t *testing.T) {
	hits := []PlaceHit{
		{Kind: "p", Name: "Far", Lat: 1, Visits: 500},
		{Kind: "t", Name: "City", Visits: 200},
		{Kind: "p", Name: "Near", Lat: .001, Visits: 2},
		{Kind: "p", Name: "Frequent", Lat: .004, Visits: 8},
		{Kind: "p", Name: "Closest", Lat: .0001, Visits: 2},
	}
	got := nearbyPlaceHits(hits, 0, 0)
	if len(got) != 3 || got[0].Name != "Frequent" || got[1].Name != "Closest" || got[2].Name != "Near" || hits[0].Name != "Far" {
		t.Fatalf("nearby: %+v", got)
	}
}
