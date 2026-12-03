package main

import "testing"

func TestRankPlaceHits(t *testing.T) {
	hits := []PlaceHit{
		{Kind: "p", Name: "Hellweg Gym", Visits: 3},
		{Kind: "p", Name: "Gym", Visits: 40},
		{Kind: "p", Name: "Gymnasium Ost", Visits: 90},
		{Kind: "p", Name: "Old Gym Cafe", Visits: 7},
		{Kind: "p", Name: "Library", Visits: 200},
		{Kind: "g", Name: "Gym Group", Visits: 43},
		{Kind: "t", Name: "Gymnich", Sub: "Germany", Visits: 1},
		{Kind: "p", Name: "Cafe", Sub: "Gym Buddies", Visits: 2},
	}
	got := rankPlaceHits(hits, " gym ", 10)
	var names []string
	for _, h := range got {
		names = append(names, h.Name)
	}
	// Names that start with the text first (most visited first), then words that do, then inside a word, then the group.
	want := []string{"Gymnasium Ost", "Gym Group", "Gym", "Gymnich", "Old Gym Cafe", "Hellweg Gym", "Cafe"}
	if len(names) != len(want) {
		t.Fatalf("got %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v, want %v", names, want)
		}
	}
	if len(rankPlaceHits(hits, "   ", 10)) != 0 {
		t.Fatal("blank text must find nothing")
	}
}

func TestRankPlaceHitsLimitsWideKinds(t *testing.T) {
	var hits []PlaceHit
	for i := 0; i < 8; i++ {
		hits = append(hits, PlaceHit{Kind: "t", Name: "Berlin " + string(rune('A'+i)), Visits: 10})
	}
	hits = append(hits, PlaceHit{Kind: "p", Name: "Berlin Cafe", Visits: 1})
	got := rankPlaceHits(hits, "berlin", 12)
	cities, places := 0, 0
	for _, h := range got {
		if h.Kind == "t" {
			cities++
		} else {
			places++
		}
	}
	if cities != 4 || places != 1 {
		t.Fatalf("cities %d places %d, want 4 and 1", cities, places)
	}
}
