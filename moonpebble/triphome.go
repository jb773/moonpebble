package main

import (
	"strings"
	"time"
)

// homeTest says whether a stay was at home, for a trip's places and cities: a trip is where you went, so the
// nights at home either side of it are not one of its places, and the home city is not one of its cities.
// Home is a place or zone in the Home group, the HA home zone, a place called Home, or, with none of
// those, the place the person stays most (as Stats decides).
func (s *Server) homeTest(u User, loc *time.Location, from time.Time) func(e Entry) bool {
	named := false
	for _, z := range s.allZones() {
		if z.inGroup("home") || z.ID == "zone.home" || strings.EqualFold(z.Name, "home") {
			named = true
			break
		}
	}
	var lat, lon float64
	inferred := false
	if !named {
		lat, lon, inferred = s.home(u, loc, from)
	}
	return func(e Entry) bool {
		if e.Kind != "stay" {
			return false
		}
		if strings.EqualFold(e.Group, "home") || e.ZoneID == "zone.home" || strings.EqualFold(e.Place, "home") {
			return true
		}
		return inferred && haversine(lat, lon, e.Lat, e.Lon) < 150
	}
}
