package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// GeoJSON import. Streams FeatureCollections feature-by-feature so a
// multi-gigabyte export never has to sit in memory. Accepts Point,
// LineString and MultiLineString geometries, with the same loose property
// names Dawarich/OwnTracks/Overland exports use.

var aliases = map[string][]string{
	"timestamp": {"timestamp", "time", "date", "datetime", "when", "created_at", "recorded_at", "fixtime", "tst"},
	"altitude":  {"altitude", "alt", "ele", "elevation", "height", "z"},
	"speed":     {"speed", "velocity", "vel", "speed_mps", "speed_kmh"},
	"accuracy":  {"accuracy", "acc", "horizontal_accuracy", "hdop", "precision"},
	"battery":   {"battery", "batt", "bat", "battery_level", "bs"},
}

type feature struct {
	Type       string          `json:"type"`
	Geometry   *geometry       `json:"geometry"`
	Properties map[string]any  `json:"properties"`
	Features   json.RawMessage `json:"features"` // only for non-streamed fallback
}

type geometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

type ImportResult struct {
	Points  int64  `json:"points"`
	Skipped int64  `json:"skipped"`
	Seen    int64  `json:"seen"`
	Places  int64  `json:"places"`
	Format  string `json:"format"`
	Files   int    `json:"files"`
	Repeats int64  `json:"repeats"` // positions skipped because they repeated the previous one
	// Positions this person already had (an earlier import of the same data, or live recording), not stored
	// again. They are part of Skipped too.
	Duplicates int64 `json:"duplicates"`
}

// ImportGeoJSON reads r and inserts every timestamped position under source.
func ImportGeoJSON(st *Store, r io.Reader, source string) (ImportResult, error) {
	k, err := newSink(st, source)
	if err != nil {
		return ImportResult{}, err
	}
	if err := importGeoJSON(r, k); err != nil {
		k.abort()
		return ImportResult{}, err
	}
	res, err := k.finish()
	res.Format = "geojson"
	return res, err
}

func importGeoJSON(r io.Reader, k *sink) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return streamTop(dec, k.emit)
}

// streamTop walks the top-level object. "features" is streamed; for a bare
// Feature, geometry + properties are collected and handled at the end.
func streamTop(dec *json.Decoder, emit func(Point, bool) error) error {
	t, err := dec.Token()
	if err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return errors.New("expected a GeoJSON object")
	}
	var single feature
	sawFeatures := false
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := kt.(string)
		switch key {
		case "features":
			sawFeatures = true
			if err := expectDelim(dec, '['); err != nil {
				return err
			}
			for dec.More() {
				var f feature
				if err := dec.Decode(&f); err != nil {
					return fmt.Errorf("bad feature: %w", err)
				}
				if err := emitFeature(f, emit); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // ']'
				return err
			}
		case "geometry":
			if err := dec.Decode(&single.Geometry); err != nil {
				return err
			}
		case "properties":
			if err := dec.Decode(&single.Properties); err != nil {
				return err
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
		}
	}
	if !sawFeatures && single.Geometry != nil {
		return emitFeature(single, emit)
	}
	if !sawFeatures && single.Geometry == nil {
		return errors.New("no features found (expected a FeatureCollection or Feature)")
	}
	return nil
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := t.(json.Delim); !ok || d != want {
		return fmt.Errorf("expected %q", want)
	}
	return nil
}

func emitFeature(f feature, emit func(Point, bool) error) error {
	if f.Geometry == nil {
		return emit(Point{}, false)
	}
	props := lowerKeys(f.Properties)
	switch f.Geometry.Type {
	case "Point":
		var c []json.Number
		if json.Unmarshal(f.Geometry.Coordinates, &c) != nil || len(c) < 2 {
			return emit(Point{}, false)
		}
		p, ok := coordPoint(c)
		if !ok {
			return emit(Point{}, false)
		}
		if ts, ok := propTime(props); ok {
			p.TS = ts
		}
		if p.TS == 0 {
			return emit(Point{}, false)
		}
		if v, ok := propNum(props, "altitude"); ok {
			p.Alt = &v
		}
		if v, ok := propNum(props, "accuracy"); ok {
			p.Acc = &v
		}
		if v, key, ok := propNumKey(props, "speed"); ok {
			if key == "speed_kmh" {
				v /= 3.6
			}
			p.Speed = &v
		}
		if v, ok := propNum(props, "battery"); ok {
			if v > 0 && v <= 1 {
				v *= 100
			}
			p.Batt = &v
		}
		// Overland "motion": ["driving", …], or a plain activity label.
		if m, ok := props["motion"].([]any); ok && len(m) > 0 {
			p.Activity, _ = m[0].(string)
		} else if a, ok := props["activity"].(string); ok {
			p.Activity = a
		} else if a, ok := props["activity_type"].(string); ok {
			p.Activity = a
		}
		return emit(p, valid(p))
	case "LineString":
		var line [][]json.Number
		if json.Unmarshal(f.Geometry.Coordinates, &line) != nil {
			return emit(Point{}, false)
		}
		return emitLine(line, props, emit)
	case "MultiLineString":
		var lines [][][]json.Number
		if json.Unmarshal(f.Geometry.Coordinates, &lines) != nil {
			return emit(Point{}, false)
		}
		for _, line := range lines {
			if err := emitLine(line, props, emit); err != nil {
				return err
			}
		}
		return nil
	}
	return emit(Point{}, false)
}

// emitLine handles LineStrings whose timestamps live either in the 4th
// coordinate or in a parallel "coordTimes"/"times" property (GPX converters).
func emitLine(line [][]json.Number, props map[string]any, emit func(Point, bool) error) error {
	var times []any
	for _, k := range []string{"coordtimes", "times", "timestamps"} {
		if t, ok := props[k].([]any); ok && len(t) == len(line) {
			times = t
			break
		}
	}
	for i, c := range line {
		p, ok := coordPoint(c)
		if !ok {
			if err := emit(Point{}, false); err != nil {
				return err
			}
			continue
		}
		if times != nil {
			p.TS, _ = parseTime(times[i])
		}
		if p.TS == 0 && len(c) >= 4 {
			p.TS, _ = parseTime(c[3])
		}
		if err := emit(p, valid(p) && p.TS > 0); err != nil {
			return err
		}
	}
	return nil
}

func coordPoint(c []json.Number) (Point, bool) {
	if len(c) < 2 {
		return Point{}, false
	}
	lon, e1 := c[0].Float64()
	lat, e2 := c[1].Float64()
	if e1 != nil || e2 != nil {
		return Point{}, false
	}
	p := Point{Lat: lat, Lon: lon}
	if len(c) >= 3 {
		if a, err := c[2].Float64(); err == nil {
			p.Alt = &a
		}
	}
	if len(c) >= 4 {
		p.TS, _ = parseTime(c[3])
	}
	return p, true
}

func valid(p Point) bool {
	return p.TS > 0 && p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180 &&
		!(p.Lat == 0 && p.Lon == 0) && !math.IsNaN(p.Lat) && !math.IsNaN(p.Lon) &&
		finitePtr(p.Alt) && finitePtr(p.Acc) && finitePtr(p.Speed) && finitePtr(p.Batt)
}

// finitePtr: an optional number is absent or a real number (an Inf would break every JSON answer).
func finitePtr(v *float64) bool {
	return v == nil || (!math.IsNaN(*v) && !math.IsInf(*v, 0))
}

func lowerKeys(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = v
	}
	return out
}

func propNum(props map[string]any, field string) (float64, bool) {
	v, _, ok := propNumKey(props, field)
	return v, ok
}

func propNumKey(props map[string]any, field string) (float64, string, bool) {
	for _, k := range aliases[field] {
		if raw, ok := props[k]; ok && raw != nil {
			if f, ok := toFloat(raw); ok {
				return f, k, true
			}
		}
	}
	return 0, "", false
}

func propTime(props map[string]any) (int64, bool) {
	for _, k := range aliases["timestamp"] {
		if raw, ok := props[k]; ok && raw != nil {
			if ts, ok := parseTime(raw); ok {
				return ts, true
			}
		}
	}
	return 0, false
}

// toFloat reads a number from JSON, or from a string; "NaN", "Inf" and friends are not numbers here.
func toFloat(v any) (float64, bool) {
	var f float64
	var err error
	switch x := v.(type) {
	case json.Number:
		f, err = x.Float64()
	case float64:
		f = x
	case string:
		f, err = strconv.ParseFloat(strings.TrimSpace(x), 64)
	default:
		return 0, false
	}
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

var timeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05Z0700",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04:05 MST",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

// parseTime accepts unix seconds, unix milliseconds, or common date strings.
func parseTime(v any) (int64, bool) {
	if f, ok := toFloat(v); ok {
		if f > 1e11 { // milliseconds
			f /= 1000
		}
		if f < 1e8 { // before 1973: not a plausible fix
			return 0, false
		}
		return int64(f), true
	}
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	s = strings.TrimSpace(s)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}
