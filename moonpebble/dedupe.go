package main

// A person can own several sources: live recording, imports, a second phone.
// Where they overlap, the same fix can be stored more than once under
// different sources (the database only refuses a repeat within one source).
// Read-time filtering keeps the data itself untouched: nothing is deleted, so
// deleting one of the imports later still leaves the other copy.
//
// Two fixes from different sources are the same fix when they are no more than
// a second apart and within dupRadiusM of each other.
const (
	dupWindowS = 1
	dupRadiusM = 30.0
)

// dupFilter sees a person's points in time order.
type dupFilter struct {
	recent []Point // kept points within the window
}

// drop reports whether p repeats a point already kept.
func (d *dupFilter) drop(p Point) bool {
	// Forget what is too old to matter.
	i := 0
	for i < len(d.recent) && p.TS-d.recent[i].TS > dupWindowS {
		i++
	}
	d.recent = d.recent[i:]
	for _, q := range d.recent {
		if q.Source != p.Source && haversine(q.Lat, q.Lon, p.Lat, p.Lon) <= dupRadiusM {
			return true
		}
	}
	d.recent = append(d.recent, p)
	return false
}
