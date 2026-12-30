# API

Plain JSON, no auth. Relative to the add-on or host root. `user=<id>` selects a person;
`source=` still works for a single source.

In `GET api/day`, a move can include `estimated: true` when its departure was inferred or a stale
repeat was excluded. With `time_uncertain: true`, the timestamps cannot support a plausible speed.
The inferred mode is `unknown`, journey speed fields are omitted and segment speeds are zero.
Clients should avoid computing speed from the distance and timestamps in this case.

For an inferred overnight flight, the departure day's move and track can end after midnight
at the next day's first usable fix. The arrival day can include `flight_until` (Unix seconds)
for a continuation notice. The notice adds no entry or distance. Count the flight once
using the departure day's move.

| | |
|---|---|
| `GET api/day?date=YYYY-MM-DD&user=1&tz=Area/City` | timeline + track for a day (`geocoding_pending` > 0 means ask again) |
| `GET api/points?from=&to=&user=&max=` | thinned track `[[ts,lat,lon],…]` |
| `GET api/places/search?user=1&q=park` | Up to 12 history matches. Replace `q` with `lat` and `lon` for places within 500 metres, ordered by visit count then distance. |
| `GET api/calendar?month=YYYY-MM&user=` | points per day |
| `PUT api/incognito?user=<id>` | Send `{"enabled":true}` or `false` in the enabled field as that person or an admin. GET users includes `incognito`. |
| `PATCH api/points/<id>` | Correct `lat` and `lon` together, `ts` (Unix seconds), or both. Returns the undo edit ID. |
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
| `GET api/mileage?user=&vehicle=&year=&seat=&tz=` | JSON mileage legs for one person, vehicle (id or `other`) and calendar year. Optional seat filter (`driver` or `passenger`) and time zone. Each leg has Unix seconds `start` and `end`, place labels `from` and `to`, `distance_m`, `seat` and `mode`. `ride_along` is true when a leg includes an inferred shared ride. |
| `GET api/export/mileage.csv?user=&vehicle=&seat=&from=&to=` | a CSV with one row per journey in a vehicle; `vehicle` is an id, `other` or empty for all; `seat=driver` or `passenger` |
| `GET api/trips/{id}` | `trip.start` and `trip.end` use effective home-to-home times. `selected` holds the original saved trip. Lists and suggestions also return effective times. Multi-day suggestions include `selected_start` and `selected_end` for saving the original date range. |
| `POST api/trips/{id}/vehicle?user=ID` | Preview or correct all driving segments in the saved trip. |
| `GET api/stats?user=ID&year=all` | `places` lists the top 20 visited places. Full and details responses can include `other_places` for additional manually named stops and saved places, including those with zero visits. |
| `GET api/visits/place-names` | Distinct visit correction labels across profiles, without coordinates, profile identifiers or visit history. Saved places remain in `api/zones`. |
| `POST api/visits/place?user=ID&tz=ZONE` | Preview, apply or undo visit place corrections. Corrected stays in `api/day` have `place_corrected: true`. |
| `GET api/vehicles`, `POST api/vehicles`, `PUT api/vehicles/{id}` | Vehicle settings. `no_ride_along` defaults to false. Each entry in `people` can include `user_id`, `role` and an optional `ride_along` boolean. True or false overrides the GPS passenger detection default for that person. Omit it or send null to inherit. |
| `POST api/vehicles/override` | correct a journey's vehicle: `{user, start, end, vehicle: id \| 0 \| -1 \| "auto", role}` (0 = not in a vehicle, -1 = another vehicle, "auto" = back to detected) |
| `GET api/points/table?user=&source=&from=&to=&limit=&offset=` | one page of stored fixes, newest first, with the total |
| `POST api/ha/backfill?days=N` | pull HA recorder history |
| `GET api/zones` | HA zones + your named places |
| `POST api/places` `{name,lat,lon,radius}`, `PATCH/DELETE api/places/place:<id>` | named places |
| `GET api/geocode/search?q=`, `GET api/geocode/nearby?lat=&lon=&q=` | Map search and provider-only nearby results. Omit `q` for suggestions or pass text to search near the supplied coordinates. Disabled lookup returns an empty list. |
| `GET api/ha/preview?at=<unix>` | the entities Home Assistant would get right now (works without HA; used to develop the cards) |
| `POST api/ha/dashboard` | add the Moonpebble dashboard to HA (admin) |
| `GET api/config`, `GET healthz` | |

```sh
curl -X POST --data-binary @Timeline.json "http://ha:3581/api/import?name=Timeline.json&user=1"
```

**Errors and limits.** A missing or non-numeric `user` is `400`, an unknown one `404`; unknown ids on places, notes, trips and the like are `404`, malformed ones `400`; an unknown `/api/` route is a JSON `404` and a wrong method a JSON `405`. `GET api/tracks` keeps the newest 400 days of a long range and says so with `X-Tracks-Truncated: 1` (and `X-Tracks-From`). Saving a trip that already exists (same person, start and end) returns it with `X-Trip-Existing: 1`. `GET api/day` marks a day with no fixes `no_data: true`. An import result carries `duplicates` (also counted in `skipped`), and a failure the file itself causes carries `no_retry: true`.

## Preview and save corrections

Both endpoints accept JSON. Omit `preview` to read a preview without writing.
Send the returned `preview` string to save. A stale preview returns HTTP 409.
Refresh and review the selection before retrying. A successful save returns
`changed`, the count of updated segments or visits.

- **Trip vehicle** — send `{}` for the person, times, current names, compatible
  `choices`, total `count` and `manual` count. Save with
  `{"preview":"…","vehicle":4,"role":"driver","replace":false}`. Role can
  be `driver`, `passenger` or empty. Set `replace` to true to include manual
  corrections.
- **Visit place** — send the stay's Unix `start` in seconds and the same
  time zone used to read the day. Omit `radius` for one visit. A radius
  of 10–5000 meters requests additional `matches`. Send the returned
  nonzero `before` value with the original request for the next 60 days of
  older visits. Save with the same start and radius, the preview string,
  either `target` (a zone or saved place ID) or `label` (custom text), and
  `include` containing only the additional selected visits' `{start,end,key}`
  fields. For undo use a single-visit preview and send `undo: true`.
