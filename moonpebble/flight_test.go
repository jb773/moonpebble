package main

import (
	"testing"
	"time"
)

func daysOf(t *testing.T, pts []Point, loc *time.Location, first time.Time, n int) []DaySummary {
	st := newStore(t)
	in, _ := st.NewInserter()
	for _, p := range pts {
		p.Source = "person.sam"
		in.Add(p)
	}
	in.Close()
	var out []DaySummary
	for d := 0; d < n; d++ {
		out = append(out, buildDayFor(st, []string{"person.sam"}, first.AddDate(0, 0, d), loc, defaultTimeline, nil, nil))
	}
	return out
}

func moves(d DaySummary) []Entry {
	var out []Entry
	for _, e := range d.Entries {
		if e.Kind == "move" {
			out = append(out, e)
		}
	}
	return out
}

// New York to Amsterdam with the phone off in the air: the only fixes are at either end, a day apart in the
// phone's clock. That is still a flight, with its miles.
func TestAFlightWithNoFixesInTheAirIsStillAFlight(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	jfk := [2]float64{40.6413, -73.7781}
	ams := [2]float64{52.3105, 4.7683}
	day := time.Date(2026, 6, 10, 0, 0, 0, 0, loc)
	at := func(h int, p [2]float64) Point {
		return Point{TS: day.Add(time.Duration(h) * time.Hour).Unix(), Lat: p[0], Lon: p[1]}
	}
	ds := daysOf(t, []Point{at(16, jfk), at(17, jfk), at(18, jfk), at(32, ams), at(33, ams)}, loc, day, 2)

	var all []Entry
	var km float64
	for _, d := range ds {
		all = append(all, moves(d)...)
		km += d.DistanceM / 1000
	}
	if len(all) != 1 {
		t.Fatalf("want one flight, got %d moves: %+v", len(all), ds)
	}
	f := all[0]
	if f.Mode != "flying" || f.DistanceM < 5500_000/1000 || f.DistanceM > 6200_000/1000*1000 {
		t.Fatalf("flight: %+v", f)
	}
	if km < 5500 || km > 6200 {
		t.Fatalf("distance %.0f km, want about 5,860", km)
	}
	// It does not claim the person sat at the airport until two minutes before landing.
	if hours := float64(f.End-f.Start) / 3600; hours < 5 || hours > 12 {
		t.Fatalf("the flight took %.1f hours", hours)
	}
	if f.AvgKmh < 500 || f.AvgKmh > 1100 {
		t.Fatalf("average speed %.0f km/h", f.AvgKmh)
	}
}

// Home Assistant only reports a position when it changes, and a phone may say nothing for a while: a
// trip between two fixes is still a trip.
func TestSilentTripsBetweenTwoFixesStillCount(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, loc)
	home := [2]float64{52.5200, 13.4050}
	work := [2]float64{52.6300, 13.2500} // about 13 km
	at := func(h, m int, p [2]float64) Point {
		return Point{TS: day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Unix(), Lat: p[0], Lon: p[1]}
	}
	d := daysOf(t, []Point{at(7, 0, home), at(9, 40, work), at(18, 0, home), at(20, 0, home)}, loc, day, 1)[0]
	if mv := moves(d); len(mv) != 2 || mv[0].DistanceM < 14000 || mv[0].DistanceM > 18000 || mv[0].Mode != "driving" {
		t.Fatalf("two trips expected: %+v", d.Entries)
	}
	// The stay at home ends in time to make the drive, not a minute before the next fix.
	if stay := d.Entries[0]; time.Unix(stay.End, 0).In(loc).Hour() > 9 || time.Unix(stay.End, 0).In(loc).Hour() < 9 {
		t.Fatalf("home until %s", time.Unix(stay.End, 0).In(loc))
	}
}

// Two fixes hours apart in the same place are not a trip, whatever the GPS did in between.
func TestSamePlaceHoursApartIsNotATrip(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, loc)
	at := func(h int, lat float64) Point {
		return Point{TS: day.Add(time.Duration(h) * time.Hour).Unix(), Lat: lat, Lon: 13.405}
	}
	d := daysOf(t, []Point{at(8, 52.5200), at(14, 52.52018), at(20, 52.5200)}, loc, day, 1)[0]
	if mv := moves(d); len(mv) != 0 || d.DistanceM > 100 {
		t.Fatalf("a trip from nothing: %.0f m, %+v", d.DistanceM, d.Entries)
	}
}
