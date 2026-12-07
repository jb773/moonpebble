package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
)

// The importers Dawarich has, minus photos and cloud services: GeoJSON,
// GPX, KML/KMZ, TCX, CSV, OwnTracks (.rec and JSON), Google Takeout (Records,
// Semantic Location History, and the newer phone Timeline export in both its
// Android and iOS shapes), Polarsteps, Foursquare Swarm, and zip archives of
// any of those. Every reader streams, so memory stays flat on huge exports.

var ErrUnsupported = errors.New("unsupported file format")

// sink collects points (deduplicated by the DB) and place names found in
// an import.
type sink struct {
	st      *Store
	in      *Inserter
	source  string
	skipped int64
	places  []namedPlace
	ranges  []activityRange
	files   int
	formats map[string]bool

	cancel *atomic.Bool

	// Repeated positions (see thinAdd).
	thin    bool
	anchor  *Point // the last position kept
	held    *Point // the latest repeat of it, kept only if it turns out to be the last of the still period
	repeats int64
}

// activityRange: the source says this stretch was e.g. IN_BUS. Applied to
// the stored points after the import, as hints for mode detection.
type activityRange struct {
	from, to int64
	activity string
}

func (k *sink) activity(from, to int64, label string) {
	if label != "" && from > 0 && to >= from {
		k.ranges = append(k.ranges, activityRange{from, to, label})
	}
}

type namedPlace struct {
	name     string
	lat, lon float64
	origin   string
}

// ImportOptions are what the person importing chose.
type ImportOptions struct {
	Thin   bool         // skip positions that repeat the previous one
	Cancel *atomic.Bool // set to stop the import; what it stored is then removed
	Batch  string       // files imported together share a batch, which is how the list groups them
	Dedupe []string     // sources whose fixes are not stored again (the person's own); see Inserter.DedupeAgainst
}

func newSink(st *Store, source string) (*sink, error) {
	in, err := st.NewInserter()
	if err != nil {
		return nil, err
	}
	return &sink{st: st, in: in, source: source, formats: map[string]bool{}}, nil
}

func (k *sink) emit(p Point, ok bool) error {
	if k.cancel != nil && k.cancel.Load() {
		return errImportCanceled
	}
	if !ok || !valid(p) {
		k.skipped++
		return nil
	}
	p.Source = k.source
	if k.thin {
		return k.thinAdd(p)
	}
	return k.in.Add(p)
}

// repeatRadiusM is how close two positions must be for the second to be the same position again. It is
// deliberately tiny: a device that reports the very same spot every 30 seconds adds nothing, but a few
// meters of real movement is still movement.
const repeatRadiusM = 1.0

// thinAdd drops a position that repeats the last one kept. A still period keeps its first and last
// position, so the visit begins and ends at the right times; movement is never thinned. Live recording
// from Home Assistant behaves the same way, as it only reports a position when it changes.
func (k *sink) thinAdd(p Point) error {
	if k.anchor != nil && haversine(k.anchor.Lat, k.anchor.Lon, p.Lat, p.Lon) <= repeatRadiusM {
		if k.held != nil {
			k.repeats++ // the one before it was not the last
		}
		h := p
		k.held = &h
		return nil
	}
	if err := k.flushThin(); err != nil {
		return err
	}
	a := p
	k.anchor = &a
	return k.in.Add(p)
}

// flushThin closes a still period: its last position is kept. Called when the track ends.
func (k *sink) flushThin() error {
	if k.held == nil {
		return nil
	}
	h := *k.held
	k.held = nil
	return k.in.Add(h)
}

func (k *sink) add(p Point) error { return k.emit(p, true) }

func (k *sink) place(name string, lat, lon float64, origin string) {
	name = strings.TrimSpace(name)
	if name == "" || (lat == 0 && lon == 0) {
		return
	}
	k.places = append(k.places, namedPlace{name, lat, lon, origin})
}

func (k *sink) abort() { k.in.Abort() }

func (k *sink) finish() (ImportResult, error) {
	if err := k.flushThin(); err != nil {
		k.in.Abort()
		return ImportResult{}, err
	}
	if err := k.in.Close(); err != nil {
		return ImportResult{}, err
	}
	for _, r := range k.ranges {
		k.st.db.Exec(`UPDATE points SET activity = ? WHERE source = ? AND ts BETWEEN ? AND ? AND activity IS NULL`, r.activity, k.source, r.from, r.to)
	}
	res := ImportResult{Points: k.in.Inserted, Files: k.files, Repeats: k.repeats, Duplicates: k.in.Duplicates}
	res.Seen = k.in.Seen + k.skipped
	res.Skipped = res.Seen - res.Points
	// Names from the export become places, unless something is already
	// named within 75 m (your own names always win).
	for _, p := range k.places {
		if !k.st.PlaceNear(p.lat, p.lon, 75) {
			if _, err := k.st.AddPlaceFrom(p.name, p.lat, p.lon, 75, p.origin); err == nil {
				res.Places++
			}
		}
	}
	var f []string
	for name := range k.formats {
		f = append(f, name)
	}
	res.Format = strings.Join(f, ", ")
	return res, nil
}

// ImportFile detects the format of a file on disk and imports it.
func ImportFile(st *Store, path, name, source string) (ImportResult, error) {
	return ImportFileWith(st, path, name, source, ImportOptions{})
}

func ImportFileWith(st *Store, path, name, source string, opt ImportOptions) (ImportResult, error) {
	k, err := newSink(st, source)
	if err != nil {
		return ImportResult{}, err
	}
	k.thin = opt.Thin
	k.cancel = opt.Cancel
	if err := k.in.DedupeAgainst(opt.Dedupe); err != nil {
		k.abort()
		return ImportResult{}, err
	}
	if err := importPath(k, path, name, 0); err != nil {
		k.abort()
		return ImportResult{}, err
	}
	return k.finish()
}

func importPath(k *sink, path, name string, depth int) error {
	format, err := detectFormat(path, name)
	if err != nil {
		return err
	}
	if format == "zip" {
		if depth > 1 {
			return nil
		}
		return importZip(k, path, depth)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 128<<10)
	skipBOM(r)
	k.files++
	if err := k.flushThin(); err != nil { // a new file is a new track: runs do not carry over
		return err
	}
	k.anchor = nil
	k.formats[format] = true
	switch format {
	case "geojson":
		return importGeoJSON(r, k)
	case "gpx":
		return importGPX(r, k)
	case "kml":
		return importKML(r, k)
	case "tcx":
		return importTCX(r, k)
	case "csv":
		return importCSV(r, k)
	case "owntracks":
		return importOwnTracksRec(r, k)
	case "owntracks-json":
		return importJSONArray(r, func(raw json.RawMessage) error { return owntracksItem(raw, k) })
	case "google-records":
		return importJSONObject(r, map[string]func(json.RawMessage) error{"locations": func(raw json.RawMessage) error { return googleRecord(raw, k) }})
	case "google-semantic":
		return importJSONObject(r, map[string]func(json.RawMessage) error{"timelineObjects": func(raw json.RawMessage) error { return googleSemantic(raw, k) }})
	case "google-timeline":
		return importJSONObject(r, map[string]func(json.RawMessage) error{
			"semanticSegments": func(raw json.RawMessage) error { return googleSegment(raw, k) },
			"rawSignals":       func(raw json.RawMessage) error { return googleRawSignal(raw, k) },
		})
	case "google-timeline-ios":
		return importJSONArray(r, func(raw json.RawMessage) error { return googleIOSItem(raw, k) })
	case "polarsteps":
		return importJSONObject(r, map[string]func(json.RawMessage) error{"locations": func(raw json.RawMessage) error { return polarstepsItem(raw, k) }})
	case "swarm":
		return importJSONObject(r, map[string]func(json.RawMessage) error{"items": func(raw json.RawMessage) error { return swarmItem(raw, k) }})
	}
	return ErrUnsupported
}

func skipBOM(r *bufio.Reader) {
	if b, err := r.Peek(3); err == nil && bytes.Equal(b, []byte{0xEF, 0xBB, 0xBF}) {
		r.Discard(3)
	}
}

// detectFormat goes by extension first, then by sniffing the first 64 KB.
func detectFormat(path, name string) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".gpx":
		return "gpx", nil
	case ".kml":
		return "kml", nil
	case ".kmz", ".zip":
		return "zip", nil
	case ".tcx":
		return "tcx", nil
	case ".csv", ".tsv":
		return "csv", nil
	case ".rec":
		return "owntracks", nil
	case ".fit":
		return "", fmt.Errorf("%s: FIT files are not supported; export GPX instead", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, head)
	head = bytes.TrimLeft(bytes.TrimPrefix(head[:n], []byte{0xEF, 0xBB, 0xBF}), " \t\r\n")
	has := func(s string) bool { return bytes.Contains(head, []byte(s)) }
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return "zip", nil
	case bytes.HasPrefix(head, []byte("<")):
		switch {
		case has("<gpx"):
			return "gpx", nil
		case has("<kml"):
			return "kml", nil
		case has("TrainingCenterDatabase"):
			return "tcx", nil
		}
	case bytes.HasPrefix(head, []byte("[")):
		switch {
		case has(`"timelinePath"`), has(`"visit"`), has(`"activity"`) && has(`"startTime"`):
			return "google-timeline-ios", nil
		case has(`"_type"`):
			return "owntracks-json", nil
		}
	case bytes.HasPrefix(head, []byte("{")):
		switch {
		case has(`"semanticSegments"`), has(`"rawSignals"`):
			return "google-timeline", nil
		case has(`"timelineObjects"`):
			return "google-semantic", nil
		case has(`"locations"`) && has(`"latitudeE7"`):
			return "google-records", nil
		case has(`"locations"`) && has(`"lat"`) && has(`"time"`):
			return "polarsteps", nil
		case has(`"items"`) && has(`"venue"`):
			return "swarm", nil
		case has(`"features"`), has(`"Feature"`):
			return "geojson", nil
		}
	default:
		// OwnTracks recorder files: "<iso time>\t*\t{json}" per line.
		if has("\t") && has(`"_type"`) {
			return "owntracks", nil
		}
		if line := firstLine(head); bytes.Count(line, []byte(","))+bytes.Count(line, []byte(";"))+bytes.Count(line, []byte("\t")) >= 2 {
			l := strings.ToLower(string(line))
			if strings.Contains(l, "lat") {
				return "csv", nil
			}
		}
	}
	if ext == ".geojson" {
		return "geojson", nil
	}
	return "", fmt.Errorf("%s: %w", name, ErrUnsupported)
}

func firstLine(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i]
	}
	return b
}

func importZip(k *sink, path string, depth int) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	imported := 0
	for _, f := range zr.File {
		base := filepath.Base(f.Name)
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX") || strings.HasPrefix(base, ".") {
			continue
		}
		switch strings.ToLower(filepath.Ext(base)) {
		case ".json", ".geojson", ".gpx", ".kml", ".kmz", ".tcx", ".csv", ".tsv", ".rec", ".zip":
		default:
			continue
		}
		tmp, err := extractTemp(f, filepath.Dir(path))
		if err != nil {
			return err
		}
		err = importPath(k, tmp, base, depth+1)
		os.Remove(tmp)
		if err == nil {
			imported++
		} else if !errors.Is(err, ErrUnsupported) {
			// Takeout archives are full of unrelated JSON; only a real
			// parse failure of a location file is worth stopping for.
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if imported == 0 {
		return fmt.Errorf("no location files found in the archive")
	}
	return nil
}

// maxZipEntry caps one extracted file: a small zip that unpacks to terabytes must not fill the disk the
// database lives on. Real location exports are far below it.
var maxZipEntry int64 = 8 << 30

func extractTemp(f *zip.File, dir string) (string, error) {
	if f.UncompressedSize64 > uint64(maxZipEntry) {
		return "", fmt.Errorf("%s is too large to unpack (over %d GB)", f.Name, maxZipEntry>>30)
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	tmp, err := os.CreateTemp(dir, "zip-*"+filepath.Ext(f.Name))
	if err != nil {
		return "", err
	}
	defer tmp.Close()
	// The declared size can lie: the copy itself is capped too.
	n, err := io.Copy(tmp, io.LimitReader(rc, maxZipEntry+1))
	if err == nil && n > maxZipEntry {
		err = fmt.Errorf("%s is too large to unpack (over %d GB)", f.Name, maxZipEntry>>30)
	}
	if err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// ---- JSON streaming helpers ----

// importJSONObject walks a top-level object and streams the array under each
// handled key element by element. Other keys are skipped.
func importJSONObject(r io.Reader, handlers map[string]func(json.RawMessage) error) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if err := expectDelim(dec, '{'); err != nil {
		return err
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := kt.(string)
		h, ok := handlers[key]
		if !ok {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		if err := streamArray(dec, h); err != nil {
			return err
		}
	}
	return nil
}

func importJSONArray(r io.Reader, fn func(json.RawMessage) error) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return streamArray(dec, fn)
}

func streamArray(dec *json.Decoder, fn func(json.RawMessage) error) error {
	if err := expectDelim(dec, '['); err != nil {
		return err
	}
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if err := fn(raw); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func num(v any) (float64, bool) { return toFloat(v) }

func numPtr(v any) *float64 {
	if f, ok := toFloat(v); ok {
		return &f
	}
	return nil
}

// ---- Google ----

func e7(v any) float64 {
	f, _ := toFloat(v)
	return f / 1e7
}

func googleTime(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if ts, ok := parseTime(v); ok {
				return ts
			}
		}
	}
	return 0
}

func googleRecord(raw json.RawMessage, k *sink) error {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return k.emit(Point{}, false)
	}
	p := Point{Lat: e7(m["latitudeE7"]), Lon: e7(m["longitudeE7"]), TS: googleTime(m, "timestamp", "timestampMs")}
	p.Acc, p.Alt = numPtr(m["accuracy"]), numPtr(m["altitude"])
	if v, ok := num(m["velocity"]); ok {
		p.Speed = &v
	}
	// "activity": [{"activity": [{"type": "IN_VEHICLE", "confidence": 80}, …]}]
	if acts, ok := m["activity"].([]any); ok && len(acts) > 0 {
		if a, ok := acts[0].(map[string]any); ok {
			if list, ok := a["activity"].([]any); ok && len(list) > 0 {
				if top, ok := list[0].(map[string]any); ok {
					p.Activity, _ = top["type"].(string)
				}
			}
		}
	}
	return k.add(p)
}

func googleSemantic(raw json.RawMessage, k *sink) error {
	var obj map[string]map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	if pv, ok := obj["placeVisit"]; ok {
		loc, _ := pv["location"].(map[string]any)
		dur, _ := pv["duration"].(map[string]any)
		if loc == nil || dur == nil {
			return nil
		}
		lat, lon := e7(loc["latitudeE7"]), e7(loc["longitudeE7"])
		if lat == 0 && lon == 0 {
			lat, lon = e7(pv["centerLatE7"]), e7(pv["centerLngE7"])
		}
		for _, ts := range []int64{googleTime(dur, "startTimestamp", "startTimestampMs"), googleTime(dur, "endTimestamp", "endTimestampMs")} {
			if err := k.add(Point{TS: ts, Lat: lat, Lon: lon}); err != nil {
				return err
			}
		}
		name, _ := loc["name"].(string)
		switch st, _ := loc["semanticType"].(string); st {
		case "TYPE_HOME":
			name = firstNonEmpty(name, "Home")
		case "TYPE_WORK":
			name = firstNonEmpty(name, "Work")
		}
		k.place(name, lat, lon, "google")
	}
	if as, ok := obj["activitySegment"]; ok {
		dur, _ := as["duration"].(map[string]any)
		if dur == nil {
			return nil
		}
		start, _ := as["startLocation"].(map[string]any)
		end, _ := as["endLocation"].(map[string]any)
		if t, _ := as["activityType"].(string); t != "" {
			k.activity(googleTime(dur, "startTimestamp", "startTimestampMs"), googleTime(dur, "endTimestamp", "endTimestampMs"), t)
		}
		if start != nil {
			k.add(Point{TS: googleTime(dur, "startTimestamp", "startTimestampMs"), Lat: e7(start["latitudeE7"]), Lon: e7(start["longitudeE7"])})
		}
		if path, ok := as["simplifiedRawPath"].(map[string]any); ok {
			pts, _ := path["points"].([]any)
			for _, x := range pts {
				m, _ := x.(map[string]any)
				if m == nil {
					continue
				}
				p := Point{TS: googleTime(m, "timestamp", "timestampMs"), Lat: e7(m["latE7"]), Lon: e7(m["lngE7"])}
				p.Acc = numPtr(m["accuracyMeters"])
				if err := k.add(p); err != nil {
					return err
				}
			}
		}
		if end != nil {
			return k.add(Point{TS: googleTime(dur, "endTimestamp", "endTimestampMs"), Lat: e7(end["latitudeE7"]), Lon: e7(end["longitudeE7"])})
		}
	}
	return nil
}

// parseLatLng reads Google's "52.5°, 13.4°" and "geo:52.5,13.4".
func parseLatLng(s string) (float64, float64, bool) {
	s = strings.NewReplacer("geo:", "", "°", "", " ", "").Replace(s)
	parts := strings.Split(s, ",")
	if len(parts) < 2 {
		return 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(parts[0], 64)
	lon, e2 := strconv.ParseFloat(parts[1], 64)
	return lat, lon, e1 == nil && e2 == nil
}

func semanticName(t string) string {
	switch strings.ToUpper(t) {
	case "HOME", "INFERRED_HOME":
		return "Home"
	case "WORK", "INFERRED_WORK":
		return "Work"
	}
	return ""
}

func googleSegment(raw json.RawMessage, k *sink) error {
	var seg struct {
		StartTime    string `json:"startTime"`
		EndTime      string `json:"endTime"`
		TimelinePath []struct {
			Point string `json:"point"`
			Time  string `json:"time"`
		} `json:"timelinePath"`
		Visit *struct {
			TopCandidate struct {
				SemanticType  string `json:"semanticType"`
				PlaceLocation struct {
					LatLng string `json:"latLng"`
				} `json:"placeLocation"`
			} `json:"topCandidate"`
		} `json:"visit"`
		Activity *struct {
			Start struct {
				LatLng string `json:"latLng"`
			} `json:"start"`
			End struct {
				LatLng string `json:"latLng"`
			} `json:"end"`
			TopCandidate struct {
				Type string `json:"type"`
			} `json:"topCandidate"`
		} `json:"activity"`
	}
	if json.Unmarshal(raw, &seg) != nil {
		return k.emit(Point{}, false)
	}
	t0, _ := parseTime(seg.StartTime)
	t1, _ := parseTime(seg.EndTime)
	for _, tp := range seg.TimelinePath {
		lat, lon, ok := parseLatLng(tp.Point)
		ts, _ := parseTime(tp.Time)
		if err := k.emit(Point{TS: ts, Lat: lat, Lon: lon}, ok); err != nil {
			return err
		}
	}
	if seg.Visit != nil {
		lat, lon, ok := parseLatLng(seg.Visit.TopCandidate.PlaceLocation.LatLng)
		if ok {
			k.add(Point{TS: t0, Lat: lat, Lon: lon})
			k.add(Point{TS: t1, Lat: lat, Lon: lon})
			k.place(semanticName(seg.Visit.TopCandidate.SemanticType), lat, lon, "google")
		}
	}
	if seg.Activity != nil {
		k.activity(t0, t1, seg.Activity.TopCandidate.Type)
		if lat, lon, ok := parseLatLng(seg.Activity.Start.LatLng); ok {
			k.add(Point{TS: t0, Lat: lat, Lon: lon})
		}
		if lat, lon, ok := parseLatLng(seg.Activity.End.LatLng); ok {
			k.add(Point{TS: t1, Lat: lat, Lon: lon})
		}
	}
	return nil
}

func googleRawSignal(raw json.RawMessage, k *sink) error {
	var sig struct {
		Position *struct {
			LatLng    string   `json:"LatLng"`
			Timestamp string   `json:"timestamp"`
			Accuracy  *float64 `json:"accuracyMeters"`
			Altitude  *float64 `json:"altitudeMeters"`
			Speed     *float64 `json:"speedMetersPerSecond"`
		} `json:"position"`
	}
	if json.Unmarshal(raw, &sig) != nil || sig.Position == nil {
		return nil // wifi scans and activity records carry no position
	}
	lat, lon, ok := parseLatLng(sig.Position.LatLng)
	ts, _ := parseTime(sig.Position.Timestamp)
	return k.emit(Point{TS: ts, Lat: lat, Lon: lon, Acc: sig.Position.Accuracy, Alt: sig.Position.Altitude, Speed: sig.Position.Speed}, ok)
}

// The iOS export: an array of visits, activities and paths with "geo:" points.
func googleIOSItem(raw json.RawMessage, k *sink) error {
	var it struct {
		StartTime string `json:"startTime"`
		EndTime   string `json:"endTime"`
		Visit     *struct {
			TopCandidate struct {
				PlaceLocation string `json:"placeLocation"`
				SemanticType  string `json:"semanticType"`
			} `json:"topCandidate"`
		} `json:"visit"`
		Activity *struct {
			Start        string `json:"start"`
			End          string `json:"end"`
			TopCandidate struct {
				Type string `json:"type"`
			} `json:"topCandidate"`
		} `json:"activity"`
		TimelinePath []struct {
			Point  string `json:"point"`
			Offset any    `json:"durationMinutesOffsetFromStartTime"`
		} `json:"timelinePath"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return k.emit(Point{}, false)
	}
	t0, _ := parseTime(it.StartTime)
	t1, _ := parseTime(it.EndTime)
	if it.Visit != nil {
		if lat, lon, ok := parseLatLng(it.Visit.TopCandidate.PlaceLocation); ok {
			k.add(Point{TS: t0, Lat: lat, Lon: lon})
			k.add(Point{TS: t1, Lat: lat, Lon: lon})
			k.place(semanticName(it.Visit.TopCandidate.SemanticType), lat, lon, "google")
		}
	}
	if it.Activity != nil {
		k.activity(t0, t1, it.Activity.TopCandidate.Type)
		if lat, lon, ok := parseLatLng(it.Activity.Start); ok {
			k.add(Point{TS: t0, Lat: lat, Lon: lon})
		}
		if lat, lon, ok := parseLatLng(it.Activity.End); ok {
			k.add(Point{TS: t1, Lat: lat, Lon: lon})
		}
	}
	for _, tp := range it.TimelinePath {
		lat, lon, ok := parseLatLng(tp.Point)
		off, _ := toFloat(tp.Offset)
		if err := k.emit(Point{TS: t0 + int64(off*60), Lat: lat, Lon: lon}, ok && t0 > 0); err != nil {
			return err
		}
	}
	return nil
}

// ---- OwnTracks ----

func owntracksItem(raw json.RawMessage, k *sink) error {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return k.emit(Point{}, false)
	}
	if t, _ := m["_type"].(string); t != "" && t != "location" {
		return nil
	}
	lat, _ := num(m["lat"])
	lon, _ := num(m["lon"])
	ts, _ := parseTime(m["tst"])
	p := Point{TS: ts, Lat: lat, Lon: lon, Acc: numPtr(m["acc"]), Alt: numPtr(m["alt"]), Batt: numPtr(m["batt"])}
	if v, ok := num(m["vel"]); ok {
		v /= 3.6 // OwnTracks reports km/h
		p.Speed = &v
	}
	return k.add(p)
}

func importOwnTracksRec(r io.Reader, k *sink) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Bytes()
		i := bytes.IndexByte(line, '{')
		if i < 0 {
			continue
		}
		if err := owntracksItem(json.RawMessage(line[i:]), k); err != nil {
			return err
		}
	}
	return sc.Err()
}

// ---- Polarsteps, Swarm ----

func polarstepsItem(raw json.RawMessage, k *sink) error {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return k.emit(Point{}, false)
	}
	lat, _ := num(m["lat"])
	lon, _ := num(m["lon"])
	ts, _ := parseTime(m["time"])
	return k.add(Point{TS: ts, Lat: lat, Lon: lon})
}

func swarmItem(raw json.RawMessage, k *sink) error {
	var it struct {
		CreatedAt any `json:"createdAt"`
		Venue     struct {
			Name     string `json:"name"`
			Location struct {
				Lat any `json:"lat"`
				Lng any `json:"lng"`
			} `json:"location"`
		} `json:"venue"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return k.emit(Point{}, false)
	}
	lat, _ := num(it.Venue.Location.Lat)
	lon, _ := num(it.Venue.Location.Lng)
	ts, _ := parseTime(it.CreatedAt)
	k.place(it.Venue.Name, lat, lon, "swarm")
	return k.add(Point{TS: ts, Lat: lat, Lon: lon})
}

// ---- XML: GPX, KML, TCX ----

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func importGPX(r io.Reader, k *sink) error {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	var cur *Point
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			text.Reset()
			switch t.Name.Local {
			case "trkpt", "rtept", "wpt":
				lat, e1 := strconv.ParseFloat(attr(t, "lat"), 64)
				lon, e2 := strconv.ParseFloat(attr(t, "lon"), 64)
				if e1 == nil && e2 == nil {
					cur = &Point{Lat: lat, Lon: lon}
				}
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if cur == nil {
				continue
			}
			v := strings.TrimSpace(text.String())
			switch t.Name.Local {
			case "time":
				cur.TS, _ = parseTime(v)
			case "ele":
				cur.Alt = numPtr(v)
			case "speed":
				cur.Speed = numPtr(v)
			case "hdop":
				cur.Acc = numPtr(v)
			case "trkpt", "rtept", "wpt":
				if err := k.emit(*cur, cur.TS > 0); err != nil {
					return err
				}
				cur = nil
			}
		}
	}
}

func importTCX(r io.Reader, k *sink) error {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	var cur *Point
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			text.Reset()
			if t.Name.Local == "Trackpoint" {
				cur = &Point{}
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if cur == nil {
				continue
			}
			v := strings.TrimSpace(text.String())
			switch t.Name.Local {
			case "Time":
				cur.TS, _ = parseTime(v)
			case "LatitudeDegrees":
				cur.Lat, _ = strconv.ParseFloat(v, 64)
			case "LongitudeDegrees":
				cur.Lon, _ = strconv.ParseFloat(v, 64)
			case "AltitudeMeters":
				cur.Alt = numPtr(v)
			case "Trackpoint":
				if err := k.emit(*cur, cur.TS > 0 && (cur.Lat != 0 || cur.Lon != 0)); err != nil {
					return err
				}
				cur = nil
			}
		}
	}
}

// KML: Placemarks with a Point and a TimeStamp, and gx:Track elements
// (Google's old Location History KML) with paired <when>/<gx:coord>.
func importKML(r io.Reader, k *sink) error {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	var text strings.Builder
	inTrack := false
	var whens []int64
	var coords [][3]float64
	var pmWhen int64
	var pmCoord string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			text.Reset()
			switch t.Name.Local {
			case "Track":
				inTrack, whens, coords = true, nil, nil
			case "Placemark":
				pmWhen, pmCoord = 0, ""
			}
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			v := strings.TrimSpace(text.String())
			switch t.Name.Local {
			case "when":
				ts, _ := parseTime(v)
				if inTrack {
					whens = append(whens, ts)
				} else {
					pmWhen = ts
				}
			case "begin":
				if !inTrack && pmWhen == 0 {
					pmWhen, _ = parseTime(v)
				}
			case "coord":
				f := strings.Fields(v)
				if len(f) >= 2 {
					lon, _ := strconv.ParseFloat(f[0], 64)
					lat, _ := strconv.ParseFloat(f[1], 64)
					var alt float64
					if len(f) > 2 {
						alt, _ = strconv.ParseFloat(f[2], 64)
					}
					coords = append(coords, [3]float64{lat, lon, alt})
				}
			case "coordinates":
				pmCoord = v
			case "Track":
				inTrack = false
				for i := 0; i < len(whens) && i < len(coords); i++ {
					alt := coords[i][2]
					if err := k.add(Point{TS: whens[i], Lat: coords[i][0], Lon: coords[i][1], Alt: &alt}); err != nil {
						return err
					}
				}
			case "Placemark":
				// A single timestamped point; lines without times carry no history.
				fields := strings.Fields(pmCoord)
				if len(fields) != 1 || pmWhen == 0 {
					continue
				}
				if f := strings.Split(fields[0], ","); len(f) >= 2 {
					lon, _ := strconv.ParseFloat(f[0], 64)
					lat, _ := strconv.ParseFloat(f[1], 64)
					if err := k.add(Point{TS: pmWhen, Lat: lat, Lon: lon}); err != nil {
						return err
					}
				}
			}
		}
	}
}

// ---- CSV ----

var csvAliases = map[string][]string{
	"lat":   {"lat", "latitude", "latitude_degrees", "y", "latitudee7"},
	"lon":   {"lon", "lng", "long", "longitude", "longitude_degrees", "x", "longitudee7"},
	"time":  {"timestamp", "time", "datetime", "date_time", "date", "when", "created_at", "recorded_at", "fixtime", "tst", "utc"},
	"alt":   {"altitude", "alt", "ele", "elevation"},
	"acc":   {"accuracy", "acc", "horizontal_accuracy", "hdop"},
	"speed": {"speed", "velocity", "vel", "speed_mps"},
	"batt":  {"battery", "batt", "battery_level"},
}

func importCSV(r io.Reader, k *sink) error {
	br := bufio.NewReader(r)
	head, _ := br.Peek(4096)
	line := string(firstLine(head))
	delim := ','
	best := strings.Count(line, ",")
	for _, d := range []rune{';', '\t', '|'} {
		if c := strings.Count(line, string(d)); c > best {
			best, delim = c, d
		}
	}
	cr := csv.NewReader(br)
	cr.Comma = delim
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	header, err := cr.Read()
	if err != nil {
		return err
	}
	col := map[string]int{}
	e7cols := map[string]bool{}
	for i, h := range header {
		h = strings.ToLower(strings.Trim(strings.TrimSpace(h), `"`))
		for field, names := range csvAliases {
			for _, n := range names {
				if h == n {
					if _, seen := col[field]; !seen {
						col[field] = i
						e7cols[field] = strings.HasSuffix(h, "e7")
					}
				}
			}
		}
	}
	if _, ok := col["lat"]; !ok {
		return fmt.Errorf("CSV needs latitude and longitude columns (found: %s)", strings.Join(header, ", "))
	}
	if _, ok := col["lon"]; !ok {
		return fmt.Errorf("CSV needs a longitude column")
	}
	if _, ok := col["time"]; !ok {
		return fmt.Errorf("CSV needs a timestamp column")
	}
	get := func(rec []string, field string) string {
		if i, ok := col[field]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			k.skipped++
			continue
		}
		lat, e1 := strconv.ParseFloat(strings.ReplaceAll(get(rec, "lat"), ",", "."), 64)
		lon, e2 := strconv.ParseFloat(strings.ReplaceAll(get(rec, "lon"), ",", "."), 64)
		if e7cols["lat"] {
			lat /= 1e7
			lon /= 1e7
		}
		ts, ok := parseTime(get(rec, "time"))
		p := Point{TS: ts, Lat: lat, Lon: lon, Alt: numPtr(get(rec, "alt")), Acc: numPtr(get(rec, "acc")), Speed: numPtr(get(rec, "speed")), Batt: numPtr(get(rec, "batt"))}
		if err := k.emit(p, ok && e1 == nil && e2 == nil); err != nil {
			return err
		}
	}
}

// supportedFormats is shown on the import page.
var supportedFormats = []string{
	"GeoJSON (incl. Dawarich and Overland exports)", "GPX", "KML / KMZ", "TCX", "CSV",
	"OwnTracks (.rec, JSON)", "Google Takeout Records.json", "Google Semantic Location History",
	"Google Timeline (Android & iOS export)", "Polarsteps", "Foursquare Swarm", "ZIP of any of these",
}
