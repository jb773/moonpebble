# API

Plain JSON, no auth. Relative to the add-on or host root. `user=<id>` selects a person;
`source=` still works for a single source.

| | |
|---|---|
| `GET api/day?date=YYYY-MM-DD&user=1&tz=Area/City` | timeline + track for a day (`geocoding_pending` > 0 means ask again) |
| `GET api/points?from=&to=&user=&max=` | thinned track `[[ts,lat,lon],…]` |
| `GET api/calendar?month=YYYY-MM&user=` | points per day |
| `GET api/users`, `POST api/users`, `PUT/DELETE api/users/<id>` | people (changes need an HA admin) |
| `GET api/me`, `GET api/persons`, `GET api/sources/unassigned` | who is looking; HA persons; unowned data |
| `POST api/import?name=&user=` (body = file) | import any supported format |
| `GET api/imports`, `GET api/formats` | import history; supported formats |
| `GET api/sources`, `DELETE api/sources?source=` | list or delete a source |
| `GET api/export.geojson?user=&source=&from=&to=` | export |
| `GET api/ha/status`, `GET api/ha/zones`, `PUT api/ha/zones/ignored` | the HA icon popover; list zones; choose zones to ignore (admin) |
| `GET/PUT api/settings/processing`, `POST api/settings/recalculate` | Settings → Data processing and time zone (changes: admin) |
| `GET api/export/daily.zip?user=&from=&to=` | zip of one GeoJSON per local day |
| `GET api/backup.zip` | full backup (admin); restore by importing the zip |
| `GET api/export/status`, `POST api/export/run?full=1` | state of the share-folder copy; start a run (admin) |
| `GET api/export.gpx?user=&source=&from=&to=` | the same as a GPX track (new segment after a 30-minute gap) |
| `GET api/export/mileage.csv?user=&vehicle=&seat=&from=&to=` | a CSV with one row per journey in a vehicle; `vehicle` is an id, `other` or empty for all; `seat=driver` or `passenger` |
| `POST api/vehicles/override` | correct a journey's vehicle: `{user, start, end, vehicle: id \| 0 \| -1 \| "auto", role}` (0 = not in a vehicle, -1 = another vehicle, "auto" = back to detected) |
| `GET api/points/table?user=&source=&from=&to=&limit=&offset=` | one page of stored fixes, newest first, with the total |
| `POST api/ha/backfill?days=N` | pull HA recorder history |
| `GET api/zones` | HA zones + your named places |
| `POST api/places` `{name,lat,lon,radius}`, `PATCH/DELETE api/places/place:<id>` | named places |
| `GET api/geocode/search?q=`, `GET api/geocode/nearby?lat=&lon=` | place search; nearby names |
| `GET api/ha/preview?at=<unix>` | the entities Home Assistant would get right now (works without HA; used to develop the cards) |
| `POST api/ha/dashboard` | add the Moonpebble dashboard to HA (admin) |
| `GET api/config`, `GET healthz` | |

```sh
curl -X POST --data-binary @Timeline.json "http://ha:3581/api/import?name=Timeline.json&user=1"
```

**Errors and limits.** A missing or non-numeric `user` is `400`, an unknown one `404`; unknown ids on places, notes, trips and the like are `404`, malformed ones `400`; an unknown `/api/` route is a JSON `404` and a wrong method a JSON `405`. `GET api/tracks` keeps the newest 400 days of a long range and says so with `X-Tracks-Truncated: 1` (and `X-Tracks-From`). Saving a trip that already exists (same person, start and end) returns it with `X-Trip-Existing: 1`. `GET api/day` marks a day with no fixes `no_data: true`. An import result carries `duplicates` (also counted in `skipped`), and a failure the file itself causes carries `no_retry: true`.
