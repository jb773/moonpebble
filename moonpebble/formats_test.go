package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, name, body string) string {
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImportFormats(t *testing.T) {
	cases := []struct {
		name, file, body string
		points, places   int64
		format           string
	}{
		{"gpx", "ride.gpx", `<?xml version="1.0"?><gpx version="1.1"><trk><trkseg>
			<trkpt lat="52.5" lon="13.4"><ele>34</ele><time>2024-05-01T10:00:00Z</time></trkpt>
			<trkpt lat="52.51" lon="13.41"><time>2024-05-01T10:01:00Z</time></trkpt>
			<trkpt lat="52.52" lon="13.42"></trkpt></trkseg></trk></gpx>`, 2, 0, "gpx"},
		{"kml track", "history.kml", `<kml xmlns:gx="http://www.google.com/kml/ext/2.2"><Document><Placemark><gx:Track>
			<when>2014-01-01T10:00:00Z</when><when>2014-01-01T10:05:00Z</when>
			<gx:coord>13.4 52.5 10</gx:coord><gx:coord>13.41 52.51 11</gx:coord></gx:Track></Placemark>
			<Placemark><TimeStamp><when>2014-01-02T08:00:00Z</when></TimeStamp><Point><coordinates>13.5,52.6,0</coordinates></Point></Placemark></Document></kml>`, 3, 0, "kml"},
		{"tcx", "run.tcx", `<TrainingCenterDatabase><Activities><Activity><Lap><Track>
			<Trackpoint><Time>2024-05-01T10:00:00Z</Time><Position><LatitudeDegrees>52.5</LatitudeDegrees><LongitudeDegrees>13.4</LongitudeDegrees></Position><AltitudeMeters>30</AltitudeMeters></Trackpoint>
			<Trackpoint><Time>2024-05-01T10:00:10Z</Time></Trackpoint>
			</Track></Lap></Activity></Activities></TrainingCenterDatabase>`, 1, 0, "tcx"},
		{"csv semicolon", "points.csv", "Latitude;Longitude;Time;Altitude\n52.5;13.4;2024-05-01 10:00:00;40\n52,51;13,41;1714557700;41\nbad;row;x;y\n", 2, 0, "csv"},
		{"owntracks rec", "2024-05.rec", "2024-05-01T10:00:00Z\t*                 \t{\"_type\":\"location\",\"lat\":52.5,\"lon\":13.4,\"tst\":1714557600,\"vel\":36,\"acc\":5}\n" +
			"2024-05-01T10:00:00Z\tlwt\t{\"_type\":\"lwt\"}\n", 1, 0, "owntracks"},
		{"google records", "Records.json", `{"locations":[{"latitudeE7":525000000,"longitudeE7":134000000,"accuracy":20,"timestamp":"2022-01-01T10:00:00.000Z"},{"latitudeE7":525100000,"longitudeE7":134100000,"timestampMs":"1641031260000"}]}`, 2, 0, "google-records"},
		{"google semantic", "2020_JANUARY.json", `{"timelineObjects":[
			{"placeVisit":{"location":{"latitudeE7":525200000,"longitudeE7":134050000,"name":"Café Lumen"},"duration":{"startTimestamp":"2020-01-01T09:00:00Z","endTimestamp":"2020-01-01T10:00:00Z"}}},
			{"activitySegment":{"startLocation":{"latitudeE7":525200000,"longitudeE7":134050000},"endLocation":{"latitudeE7":525400000,"longitudeE7":133600000},
			 "duration":{"startTimestampMs":"1577872800000","endTimestampMs":"1577874000000"},"simplifiedRawPath":{"points":[{"latE7":525300000,"lngE7":133800000,"timestampMs":"1577873400000"}]}}}]}`, 4, 1, "google-semantic"}, // visit end == trip start: one point
		{"google timeline android", "Timeline.json", `{"semanticSegments":[
			{"startTime":"2024-03-01T08:00:00.000+01:00","endTime":"2024-03-01T09:00:00.000+01:00","timelinePath":[{"point":"52.5°, 13.4°","time":"2024-03-01T08:10:00.000+01:00"}]},
			{"startTime":"2024-03-01T09:00:00.000+01:00","endTime":"2024-03-01T17:00:00.000+01:00","visit":{"topCandidate":{"semanticType":"WORK","placeLocation":{"latLng":"52.54°, 13.36°"}}}}],
			"rawSignals":[{"position":{"LatLng":"52.55°, 13.37°","timestamp":"2024-03-01T18:00:00.000+01:00","accuracyMeters":12}},{"wifiScan":{}}],
			"userLocationProfile":{"frequentPlaces":[]}}`, 4, 1, "google-timeline"},
		{"google timeline ios", "location-history.json", `[{"startTime":"2024-03-02T08:00:00.000+01:00","endTime":"2024-03-02T10:00:00.000+01:00","visit":{"topCandidate":{"placeLocation":"geo:52.520000,13.405000","semanticType":"Home"}}},
			{"startTime":"2024-03-02T10:00:00.000+01:00","endTime":"2024-03-02T11:00:00.000+01:00","timelinePath":[{"point":"geo:52.53,13.39","durationMinutesOffsetFromStartTime":"5"}]}]`, 3, 1, "google-timeline-ios"},
		{"polarsteps", "locations.json", `{"locations":[{"lat":48.1,"lon":11.5,"time":1700000000.5},{"lat":48.2,"lon":11.6,"time":1700000600}]}`, 2, 0, "polarsteps"},
		{"swarm", "checkins.json", `{"count":1,"items":[{"createdAt":1600000000,"venue":{"name":"Bäckerei","location":{"lat":52.49,"lng":13.42}}}]}`, 1, 1, "swarm"},
		{"geojson", "export.json", `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"Point","coordinates":[13.4,52.5]},"properties":{"timestamp":1700000000}}]}`, 1, 0, "geojson"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newStore(t)
			res, err := ImportFile(st, writeFile(t, c.file, c.body), c.file, "import:x")
			if err != nil {
				t.Fatal(err)
			}
			if res.Points != c.points || res.Places != c.places || res.Format != c.format {
				t.Fatalf("got %+v, want %d points, %d places, format %s", res, c.points, c.places, c.format)
			}
		})
	}
}

func TestImportZipAndUnsupported(t *testing.T) {
	st := newStore(t)
	zp := filepath.Join(t.TempDir(), "takeout.zip")
	f, _ := os.Create(zp)
	zw := zip.NewWriter(f)
	add := func(name, body string) {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	add("Takeout/Location History/Records.json", `{"locations":[{"latitudeE7":525000000,"longitudeE7":134000000,"timestamp":"2022-01-01T10:00:00Z"}]}`)
	add("Takeout/Location History/Settings.json", `{"deviceSettings":[]}`)
	add("Takeout/archive_browser.html", `<html></html>`)
	add("Takeout/track.gpx", `<gpx><trk><trkseg><trkpt lat="1" lon="2"><time>2022-01-02T00:00:00Z</time></trkpt></trkseg></trk></gpx>`)
	zw.Close()
	f.Close()
	res, err := ImportFile(st, zp, "takeout.zip", "import:z")
	if err != nil {
		t.Fatal(err)
	}
	if res.Points != 2 || res.Files != 2 {
		t.Fatalf("zip: %+v", res)
	}
	if _, err := ImportFile(st, writeFile(t, "notes.txt", "hello"), "notes.txt", "x"); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected unsupported error, got %v", err)
	}
}

func TestImportedPlacesDoNotOverrideYours(t *testing.T) {
	st := newStore(t)
	st.AddPlace("My office", 52.54, 13.36, 75)
	body := `{"semanticSegments":[{"startTime":"2024-03-01T09:00:00Z","endTime":"2024-03-01T17:00:00Z","visit":{"topCandidate":{"semanticType":"WORK","placeLocation":{"latLng":"52.5401°, 13.3601°"}}}}]}`
	res, err := ImportFile(st, writeFile(t, "Timeline.json", body), "Timeline.json", "x")
	if err != nil || res.Places != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAddressLabels(t *testing.T) {
	poi := fromPhoton(map[string]any{"name": "Café Lumen", "street": "Torstraße", "housenumber": "12", "city": "Berlin", "country": "Germany", "osm_key": "amenity", "osm_value": "cafe"})
	if poi.Label != "Café Lumen" || poi.Secondary != "Torstraße 12, Berlin" {
		t.Fatalf("poi: %+v", poi)
	}
	house := fromPhoton(map[string]any{"street": "Torstraße", "housenumber": "12", "city": "Berlin", "country": "Germany", "type": "house"})
	if house.Label != "Torstraße 12" || house.Secondary != "Berlin, Germany" {
		t.Fatalf("house: %+v", house)
	}
	nom := fromNominatim(nominatimResult{Name: "", Address: map[string]string{"road": "Rue de Rivoli", "house_number": "99", "city": "Paris", "country": "France"}})
	if nom.Label != "99 Rue de Rivoli" { // French numbers come first
		t.Fatalf("nominatim: %+v", nom)
	}
	if gridKey(52.52001, 13.40499) != gridKey(52.52012, 13.40511) {
		t.Fatal("nearby stops should share a cache cell")
	}
}

func TestUsersAndSources(t *testing.T) {
	st := newStore(t)
	st.SyncPersons([]Person{{Entity: "person.ana", Name: "Ana", HAUserID: "u1"}, {Entity: "person.ben", Name: "Ben"}})
	us, _ := st.Users()
	if len(us) != 2 || us[0].Name != "Ana" || us[0].HAUserID != "u1" {
		t.Fatalf("seeded users: %+v", us)
	}
	// Seeding happens once: a deleted user stays deleted.
	st.DeleteUser(us[1].ID)
	st.SyncPersons([]Person{{Entity: "person.ana", Name: "Ana", HAUserID: "u1"}, {Entity: "person.ben", Name: "Ben"}})
	if us, _ = st.Users(); len(us) != 1 {
		t.Fatalf("deleted user came back: %+v", us)
	}
	st.AssignSource(us[0].ID, "import:old-phone")
	u, _ := st.User(us[0].ID)
	if got := strings.Join(u.AllSources(), ","); got != "person.ana,import:old-phone" {
		t.Fatalf("sources = %s", got)
	}
	if _, err := st.CreateUser("Ana 2", "person.ana", ""); err == nil {
		t.Fatal("a person can only belong to one user")
	}
}
