package main

import (
	"bufio"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// The Points page and the range exports: browsing raw fixes in a table and
// taking them out as GeoJSON or GPX.

// PointsPage returns one page of fixes in [from, to), newest first, and how
// many there are in all.
func (s *Store) PointsPage(sources []string, from, to int64, limit, offset int) ([]Point, int, error) {
	cq, cargs := sourceFilter(`SELECT COUNT(*) FROM points WHERE ts >= ? AND ts < ?`, []any{from, to}, sources)
	var total int
	if err := s.rdb.QueryRow(cq, cargs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q, args := sourceFilter(`SELECT id, source, ts, lat, lon, alt, acc, speed, batt FROM points WHERE ts >= ? AND ts < ?`, []any{from, to}, sources)
	q += ` ORDER BY ts DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var p Point
		var alt, acc, speed, batt sql.NullFloat64
		if err := rows.Scan(&p.ID, &p.Source, &p.TS, &p.Lat, &p.Lon, &alt, &acc, &speed, &batt); err != nil {
			return nil, 0, err
		}
		p.Alt, p.Acc, p.Speed, p.Batt = nf(alt), nf(acc), nf(speed), nf(batt)
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// rangeSources is the sources a request means: a person's, narrowed to one of
// theirs by ?source=, or a single ?source= on its own.
func (s *Server) rangeSources(r *http.Request) []string {
	src := s.sources(r)
	one := r.URL.Query().Get("source")
	if one == "" {
		return src
	}
	if src == nil {
		return []string{one}
	}
	for _, have := range src {
		if have == one {
			return []string{one}
		}
	}
	return []string{}
}

func rangeParams(r *http.Request) (from, to int64) {
	q := r.URL.Query()
	from, _ = strconv.ParseInt(q.Get("from"), 10, 64)
	to, err := strconv.ParseInt(q.Get("to"), 10, 64)
	if err != nil || to == 0 {
		to = time.Now().Unix() + 1
	}
	return from, to
}

func (s *Server) handlePointsTable(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := rangeParams(r)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	pts, total, err := s.st.PointsPage(s.rangeSources(r), from, to, limit, offset)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	rows := make([]map[string]any, 0, len(pts))
	for _, p := range pts {
		row := map[string]any{"id": p.ID, "ts": p.TS, "lat": p.Lat, "lon": p.Lon, "source": p.Source}
		for k, v := range map[string]*float64{"alt": p.Alt, "acc": p.Acc, "speed": p.Speed, "batt": p.Batt} {
			if v != nil {
				row[k] = *v
			}
		}
		rows = append(rows, row)
	}
	writeJSON(w, map[string]any{"total": total, "limit": limit, "offset": offset, "points": rows})
}

// gpxGap starts a new track segment: a gap this long is not a line to draw.
const gpxGap = 30 * 60

func (s *Server) handleExportGPX(w http.ResponseWriter, r *http.Request) {
	from, to := rangeParams(r)
	w.Header().Set("Content-Type", "application/gpx+xml")
	w.Header().Set("Content-Disposition", `attachment; filename="moonpebble-export.gpx"`)
	bw := bufio.NewWriterSize(w, 64<<10)
	defer bw.Flush()
	bw.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<gpx version="1.1" creator="Moonpebble" xmlns="http://www.topografix.com/GPX/1/1">` + "\n" +
		`<trk><name>Moonpebble</name>` + "\n")
	var last int64
	open := false
	s.st.FullPoints(s.rangeSources(r), from, to, func(p Point) error {
		if !open || p.TS-last > gpxGap {
			if open {
				bw.WriteString("</trkseg>\n")
			}
			bw.WriteString("<trkseg>\n")
			open = true
		}
		last = p.TS
		fmt.Fprintf(bw, `<trkpt lat="%.7f" lon="%.7f">`, p.Lat, p.Lon)
		if p.Alt != nil {
			fmt.Fprintf(bw, `<ele>%.1f</ele>`, *p.Alt)
		}
		bw.WriteString(`<time>` + time.Unix(p.TS, 0).UTC().Format(time.RFC3339) + `</time></trkpt>` + "\n")
		return nil
	})
	if open {
		bw.WriteString("</trkseg>\n")
	}
	bw.WriteString("</trk>\n</gpx>\n")
}
