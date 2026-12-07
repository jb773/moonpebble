package main

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Which time zone a place is in, so a stop in Vilnius can say what time it was there. tzgrid.bin is a grid of
// the world, about 3 km a cell, with the zone of each cell run-length packed (1 MB, nothing is looked up online).
// It is built by tools/tzgrid from the CC0 tz-lookup data, itself made from the Timezone Boundary Builder
// boundaries (© OpenStreetMap contributors, ODbL). Within a few kilometers of a border it can be a cell off.

//go:embed tzgrid.bin
var tzGridData []byte

type tzGrid struct {
	step     float64
	cols     int
	rows     int
	names    []string
	rowStart []int32  // index of each row's first run in runEnd, one extra at the end
	runEnd   []uint32 // the column each run ends at (exclusive), cumulative along its row
	runZone  []uint16
}

var (
	tzOnce sync.Once
	tzG    *tzGrid
)

func loadTZGrid() *tzGrid {
	b := tzGridData
	if len(b) < 8 || string(b[:4]) != "TZG1" {
		return nil
	}
	g := &tzGrid{step: float64(binary.LittleEndian.Uint16(b[4:6])) / 10000}
	n := int(binary.LittleEndian.Uint16(b[6:8]))
	o := 8
	for i := 0; i < n; i++ {
		l := int(b[o])
		g.names = append(g.names, string(b[o+1:o+1+l]))
		o += 1 + l
	}
	g.cols, g.rows = int(360/g.step+0.5), int(180/g.step+0.5)
	g.rowStart = make([]int32, 0, g.rows+1)
	for r := 0; r < g.rows; r++ {
		runs := int(binary.LittleEndian.Uint16(b[o:]))
		o += 2
		g.rowStart = append(g.rowStart, int32(len(g.runEnd)))
		col := uint32(0)
		for i := 0; i < runs; i++ {
			col += uint32(binary.LittleEndian.Uint16(b[o:]))
			g.runEnd = append(g.runEnd, col)
			g.runZone = append(g.runZone, binary.LittleEndian.Uint16(b[o+2:]))
			o += 4
		}
	}
	g.rowStart = append(g.rowStart, int32(len(g.runEnd)))
	return g
}

// zoneAt is the IANA name of the time zone at a place, or "" when it is not known.
func zoneAt(lat, lon float64) string {
	tzOnce.Do(func() { tzG = loadTZGrid() })
	g := tzG
	// Written so NaN fails too: every comparison with NaN is false.
	if g == nil || !(lat >= -90 && lat <= 90) || !(lon >= -180 && lon <= 180) {
		return ""
	}
	row := int((90 - lat) / g.step)
	if row >= g.rows {
		row = g.rows - 1
	}
	col := int((lon + 180) / g.step)
	if col >= g.cols {
		col = g.cols - 1
	}
	a, b := int(g.rowStart[row]), int(g.rowStart[row+1])
	i := a + sort.Search(b-a, func(k int) bool { return g.runEnd[a+k] > uint32(col) })
	if i >= b {
		return ""
	}
	return g.names[g.runZone[i]]
}

var zoneLocs sync.Map

// zoneLocation is zoneAt's name as a *time.Location, if the time zone database knows it.
func zoneLocation(name string) *time.Location {
	if name == "" {
		return nil
	}
	if v, ok := zoneLocs.Load(name); ok {
		l, _ := v.(*time.Location)
		return l
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		l = nil
	}
	zoneLocs.Store(name, l)
	return l
}

// annotateZones tells each stop and trip which time zone it was in, when that is not the zone the day is shown
// in. The page works out the local time and how far ahead or behind it is.
func annotateZones(day *DaySummary, home *time.Location) {
	homeName := home.String()
	other := func(lat, lon float64) string {
		if z := zoneAt(lat, lon); z != "" && z != homeName && zoneLocation(z) != nil {
			return z
		}
		return ""
	}
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind == "stay" {
			e.TZ = other(e.Lat, e.Lon)
			continue
		}
		if e.FromIdx < len(day.Track) && e.ToIdx < len(day.Track) {
			a, b := day.Track[e.FromIdx], day.Track[e.ToIdx]
			e.TZ = other(a[1], a[2])
			if end := other(b[1], b[2]); end != e.TZ {
				e.TZEnd = end
				if end == "" {
					e.TZEnd = homeName // arriving back in the day's own zone
				}
			}
		}
	}
}

// GET /api/tz?lat=&lon=
func (s *Server) handleTZ(w http.ResponseWriter, r *http.Request) {
	lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if e1 != nil || e2 != nil {
		httpErr(w, 400, fmt.Errorf("lat and lon required"))
		return
	}
	if !validLatLon(lat, lon) {
		httpErr(w, 400, fmt.Errorf("lat must be between -90 and 90 and lon between -180 and 180"))
		return
	}
	writeJSON(w, map[string]string{"tz": zoneAt(lat, lon)})
}

// POST /api/tz {"cells": [[lat, lon], ...]} -> {"tz": ["America/New_York", ...]}: the same lookup for many
// places at once (the replay scrubber names the zone of each stretch of the day this way).
func (s *Server) handleTZBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cells [][]float64 `json:"cells"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || in.Cells == nil {
		httpErr(w, 400, fmt.Errorf("cells required"))
		return
	}
	if len(in.Cells) > 20000 {
		httpErr(w, 400, fmt.Errorf("too many places at once"))
		return
	}
	out := make([]string, len(in.Cells))
	for i, c := range in.Cells {
		if len(c) != 2 || !validLatLon(c[0], c[1]) {
			httpErr(w, 400, fmt.Errorf("each cell must be [lat, lon] (place %d is not)", i+1))
			return
		}
		out[i] = zoneAt(c[0], c[1])
	}
	writeJSON(w, map[string][]string{"tz": out})
}

// validLatLon reports whether lat/lon are finite and in range (NaN and Inf fail).
func validLatLon(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}
