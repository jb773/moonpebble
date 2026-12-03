# Development

```sh
cd moonpebble
go test ./...
go run . -data ../data -listen 127.0.0.1:3581
HA_URL=http://homeassistant.local:8123 HA_TOKEN=... go run .
```

Layout:

| File | What it holds |
|---|---|
| `store.go` | SQLite |
| `users.go` | people and who's looking |
| `importer.go`, `formats.go` | the importers |
| `geocode.go` | Photon and Nominatim, cache, search |
| `timeline.go` | stay and trip detection |
| `ha.go` | websocket, zones, admins, backfill |
| `status.go`, `publish.go` | people's status; MQTT/REST entities and events |
| `cards.go`, `web/ha/` | dashboard cards and their installer |
| `tools/tzgrid/` (repo root) | builds `moonpebble/tzgrid.bin`, the time zone grid: `npm install && node make.mjs`; `node check.mjs` compares it with the source data |
| `tools/web-tests/` (repo root) | tests for the page's formatting code: `node --test tools/web-tests/*.test.mjs` |
| `tools/cards-dev/` (repo root, outside the add-on) | a fake Home Assistant page for developing the cards against real data (`npm install && node make.mjs`, then serve the repo root) |
| `watch.go` | the watched folder |
| `backup.go` | daily-file export, full backup and restore, the share-folder copy |
| `server.go` | HTTP |
| `web/` | plain JS modules embedded in the binary, no build step: `app.js` map + timeline, `data.js` My data, `util.js` helpers |

Vendored front-end assets:

- **`web/vendor`:** MapLibre GL 6.16.0 (BSD-3).
- **`web/styles`:** Protomaps basemap styles, from Dawarich (AGPL-3.0).
- **`web/previews`:** Layer preview animations, from Dawarich (AGPL-3.0).
- **`web/icons.js`:** Lucide icons (ISC).

The upstream source is cloned into `upstream/` for reference and is git-ignored.
