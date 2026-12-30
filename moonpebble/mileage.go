package main

import (
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The mileage log (docs/design/vehicle-presence-phase-2.md, 2c): one row per journey in a vehicle, or per stretch of
// it when the journey switched vehicles, as a CSV for a spreadsheet, a tax return or a business mileage claim.

type mileageRow struct {
	Start     int64   `json:"start"`
	End       int64   `json:"end"`
	From      string  `json:"from"`
	To        string  `json:"to"`
	DistanceM float64 `json:"distance_m"`
	Vehicle   string  `json:"-"`
	VehicleID int64   `json:"-"`
	Seat      string  `json:"seat"`
	Mode      string  `json:"mode"`
	RideAlong bool    `json:"ride_along,omitempty"`
}

// mileageFilter says which rows a log keeps.
type mileageFilter struct {
	Vehicle  int64 // the vehicle (-1: another vehicle); ignored unless One
	One      bool  // only Vehicle; false: every vehicle
	Seat     string
	From, To int64
}

// placeLabel is where a stop was, as a log wants it: the place's name or its address, empty when neither is known.
func placeLabel(e Entry, address func(lat, lon float64) string) string {
	if name, kind := placeName(e); kind != "unknown" {
		return name
	}
	if address != nil {
		return address(e.Lat, e.Lon)
	}
	return ""
}

// mileageRowsOfDay is the rows one day contributes. A journey's legs in a vehicle are grouped by vehicle and seat in
// the order they happened: a journey in one vehicle is one row (its walking at either end is not the vehicle's
// distance), and one that changed vehicle is a row per stretch.
func mileageRowsOfDay(day DaySummary, cat *vehicleCatalog, f mileageFilter, address func(lat, lon float64) string) []mileageRow {
	var out []mileageRow
	for i, e := range day.Entries {
		if e.Kind != "move" {
			continue
		}
		type group struct {
			vehicle   int64
			role      string
			start     int64
			end       int64
			dist      float64
			rideAlong bool
			modeTime  map[string]int64
		}
		var gs []*group
		for _, sg := range e.Segments {
			if sg.Vehicle == 0 || sg.Mode == "stationary" {
				continue
			}
			if n := len(gs); n > 0 && gs[n-1].vehicle == sg.Vehicle && gs[n-1].role == sg.VehicleRole {
				g := gs[n-1]
				g.end, g.dist = max(g.end, sg.End), g.dist+sg.DistanceM
				g.rideAlong = g.rideAlong || sg.VehicleFrom == "ride_along"
				g.modeTime[sg.Mode] += sg.End - sg.Start
				continue
			}
			gs = append(gs, &group{rideAlong: sg.VehicleFrom == "ride_along", vehicle: sg.Vehicle, role: sg.VehicleRole, start: sg.Start, end: sg.End, dist: sg.DistanceM,
				modeTime: map[string]int64{sg.Mode: sg.End - sg.Start}})
		}
		for gi, g := range gs {
			if f.One && g.vehicle != f.Vehicle || f.Seat != "" && g.role != f.Seat {
				continue
			}
			if g.start < f.From || f.To > 0 && g.start >= f.To {
				continue
			}
			r := mileageRow{Start: g.start, End: g.end, DistanceM: g.dist, VehicleID: g.vehicle, Seat: g.role, RideAlong: g.rideAlong}
			if g.vehicle == otherVehicleID {
				r.Vehicle = otherVehicleName
			} else if v, ok := cat.vehicles[g.vehicle]; ok {
				r.Vehicle = v.DisplayText()
			}
			best := int64(-1)
			for m, d := range g.modeTime {
				if d > best || d == best && m < r.Mode {
					r.Mode, best = m, d
				}
			}
			if gi == 0 && i > 0 && day.Entries[i-1].Kind == "stay" {
				r.From = placeLabel(day.Entries[i-1], address)
			}
			if gi == len(gs)-1 && i+1 < len(day.Entries) && day.Entries[i+1].Kind == "stay" {
				r.To = placeLabel(day.Entries[i+1], address)
			}
			out = append(out, r)
		}
	}
	return out
}

// csvText keeps a spreadsheet from running a cell as a formula: text that starts like one gets a quote in front.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// writeMileageCSV writes the log. The distance comes in the person's unit and, when that is not it, in km.
func writeMileageCSV(w *csv.Writer, rows []mileageRow, person, unit string, loc *time.Location) {
	div := 1000.0
	if unit == "mi" {
		div = 1609.344
	}
	head := []string{"date", "start", "end", "from", "to"}
	if unit == "mi" {
		head = append(head, "distance_mi")
	}
	head = append(head, "distance_km", "duration_min", "vehicle", "person", "seat", "mode", "purpose")
	w.Write(head)
	for _, r := range rows {
		s, e := time.Unix(r.Start, 0).In(loc), time.Unix(r.End, 0).In(loc)
		rec := []string{s.Format("2006-01-02"), s.Format("15:04"), e.Format("15:04"), csvText(r.From), csvText(r.To)}
		if unit == "mi" {
			rec = append(rec, strconv.FormatFloat(math.Round(r.DistanceM/div*100)/100, 'f', 2, 64))
		}
		seat := r.Seat
		if seat == "" {
			seat = "unknown"
		}
		rec = append(rec, strconv.FormatFloat(math.Round(r.DistanceM/10)/100, 'f', 2, 64), strconv.FormatInt(int64(math.Round(float64(r.End-r.Start)/60)), 10),
			csvText(r.Vehicle), csvText(person), seat, r.Mode, "")
		w.Write(rec)
	}
	w.Flush()
}

// mileageTime reads a from / to: a Unix time, or a date (YYYY-MM-DD) in the page's time zone.
func mileageTime(raw string, loc *time.Location, endOfDay bool) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n, nil
	}
	d, err := time.ParseInLocation("2006-01-02", raw, loc)
	if err != nil {
		return 0, fmt.Errorf("%q is not a date (YYYY-MM-DD) or a Unix time", raw)
	}
	if endOfDay {
		d = d.AddDate(0, 0, 1)
	}
	return d.Unix(), nil
}

func (s *Server) handleExportMileage(w http.ResponseWriter, r *http.Request) {
	s.serveMileage(w, r, true)
}

func (s *Server) handleMileage(w http.ResponseWriter, r *http.Request) {
	s.serveMileage(w, r, false)
}

func (s *Server) serveMileage(w http.ResponseWriter, r *http.Request, export bool) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("user required"))
		return
	}
	q := r.URL.Query()
	loc := s.loc(r)
	f := mileageFilter{Seat: q.Get("seat")}
	switch f.Seat {
	case "", "driver", "passenger":
	default:
		httpErr(w, 400, fmt.Errorf("seat must be driver or passenger"))
		return
	}
	switch v := q.Get("vehicle"); v {
	case "", "all":
	case "other":
		f.One, f.Vehicle = true, otherVehicleID
	default:
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id == 0 {
			httpErr(w, 400, fmt.Errorf("vehicle must be a vehicle's id, other, or empty for all"))
			return
		}
		f.One, f.Vehicle = true, id
	}
	if !export {
		year, err := strconv.Atoi(q.Get("year"))
		if !f.One || err != nil || year < 1971 || year > 9999 {
			httpErr(w, 400, fmt.Errorf("vehicle and year required"))
			return
		}
		q.Set("from", fmt.Sprintf("%04d-01-01", year))
		q.Set("to", fmt.Sprintf("%04d-12-31", year))
	}
	var err error
	if f.From, err = mileageTime(q.Get("from"), loc, false); err != nil {
		httpErr(w, 400, err)
		return
	}
	if f.To, err = mileageTime(q.Get("to"), loc, true); err != nil {
		httpErr(w, 400, err)
		return
	}
	lo, hi := s.st.Bounds(u.AllSources())
	if hi == 0 {
		lo, hi = time.Now().Unix(), time.Now().Unix()
	}
	from, to := time.Unix(max(f.From, lo), 0).In(loc), time.Unix(hi+1, 0).In(loc)
	if f.To > 0 && f.To < to.Unix() {
		to = time.Unix(f.To, 0).In(loc)
	}
	zones := s.allZones()
	cat := s.st.vehicleCat()
	address := func(lat, lon float64) string {
		if a, _ := s.geo.Cached(lat, lon); a != nil {
			return a.Full()
		}
		return ""
	}
	rows := []mileageRow{}
	for _, d := range s.dataDays(*u, from, to, loc) {
		if r.Context().Err() != nil {
			return
		}
		day := cachedUserDay(s.st, *u, d, loc, s.cfg.Timeline, zones)
		rows = append(rows, mileageRowsOfDay(day, cat, f, address)...)
	}
	if !export {
		writeJSON(w, rows)
		return
	}
	unit := "km"
	if s.cfg.DistanceUnit == "mi" {
		unit = "mi"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="moonpebble-mileage.csv"`)
	w.Write([]byte("\xEF\xBB\xBF")) // so a spreadsheet reads the place names as UTF-8
	writeMileageCSV(csv.NewWriter(w), rows, u.Name, unit, loc)
}
