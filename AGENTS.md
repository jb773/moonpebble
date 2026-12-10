# AGENTS.md

Notes for an AI agent (or a new human) picking up Moonpebble. Read this first; the wiki in `docs/wiki/` is the
user-facing documentation and `docs/design/` holds design notes for larger features.

## What this is

Moonpebble is a lightweight location-history app for **Home Assistant**, written in Go. It records the `person.*`
entities HA already tracks, detects visits and journeys, guesses the travel mode, and serves a map, timeline, places,
trips and stats. It runs as an HA add-on (behind HA's ingress, no login of its own) or standalone in Docker.
It started as a rewrite of Dawarich (AGPL-3.0) and keeps Dawarich's look; the license is AGPL-3.0.

- **One static Go binary + one SQLite file** (`modernc.org/sqlite`, pure Go, no CGO). No build step for the front end.
- **The front end is plain ES modules** in `moonpebble/web/`, embedded into the binary with `//go:embed web`. No
  bundler, no framework, no npm install for the app. Styling is Tailwind-compatible DaisyUI classes plus our own CSS.
- Memory budget is small (25-60 MB). Don't add heavy dependencies or per-request full-history scans.

## Repository layout

```
moonpebble/            the Go module (module name "moonpebble"; this is also the HA add-on folder)
  *.go, *_test.go      all backend code, one package (main), flat
  web/                 the single-page UI, embedded in the binary
  web/ha/              Home Assistant dashboard cards (moonpebble-cards.js) and their installer
  translations/en.yaml add-on translations
  config.yaml          HA add-on manifest (version lives here too)
  Dockerfile           builds the add-on image AND the standalone image
  tzgrid.bin           time-zone lookup grid (generated, see tools/tzgrid)
docs/wiki/             user documentation (published as the GitHub wiki)
docs/design/           design notes (vehicle presence phases 1 and 2)
docs/screenshots/      README images (light theme only is published)
docker-compose.yml     standalone Docker setup
repository.yaml        HA add-on repository descriptor
data/                  local dev data (git-ignored)
upstream/              a clone of Dawarich for reference (git-ignored)
tools/ qa/ .claude/    local-only, git-ignored: release wizard, demo data, web tests, QA notes, launch configs
```

`tools/`, `qa/`, `.claude/`, `data/`, `upstream/` and any `*.db` are in `.gitignore` and must stay out of the repo.
**Never commit personal data**: databases, location history, `options.json`, tokens.

### Backend files (all `moonpebble/*.go`)

| Area | Files |
|---|---|
| Entry, config, env vars | `main.go` (version string lives here), `appsettings.go` (Settings overrides on top of env) |
| Storage | `store.go` (schema, the `migrations` list, queries), `users.go` (people), `backup.go` (export, backup, restore), `daycache.go`, `statscache.go` |
| HTTP | `server.go` (routes), `apiguard.go` (checks every `/api/` request; resolves `?user=`), `swr.go` |
| Home Assistant | `ha.go` (websocket, zones, admins, backfill), `hastatus.go`, `status.go` (live per-person status), `publish.go` (MQTT/REST entities and events), `sensors.go`, `cards.go` |
| Timeline engine | `timeline.go` (stays and trips), `segments.go`, `modes.go` (travel-mode guess), `speed*.go`, `glitch.go`/`noise.go`/`plausible.go` (stray points), `trips.go`, `triphome.go`, `stats.go`, `tzgrid.go` |
| Places | `place.go`, `placesearch.go`, `geocode.go`, `addrnorm.go`, `reviews.go`, `notes.go` |
| Import / export | `importer.go`, `formats.go`, `uploads.go`, `dedupe.go`, `tables.go`, `tracks.go` |
| Vehicles | see "Vehicle presence" below |

Tests sit next to the code (`*_test.go`), same package. Helpers: `newStore(t)` (temp SQLite store) in `app_test.go`;
for HTTP tests use `httptest.NewServer(NewServer(cfg, st, nil, nil))`.

### Front end (`moonpebble/web/`)

`index.html` + `app.js` (map and timeline, the app shell), `data.js` (My data pages), `views.js` (Trips, Stats),
`settings.js` (Settings tabs), `vehicles.js` (Settings -> Vehicles), `placepage.js`, `placeedit.js`, `notes.js`,
`replay.js`, `theme.js`, `util.js` (shared helpers: `api`, `esc`, `icon`, `toast`, `MODES`, formatters, state `S`),
`icons.js` (Lucide icon paths; use only names that exist there), CSS in `app.css`, `components.css`, `fork.css`
(our additions: put new rules here), `pages.css`. Vendored: `vendor/` (MapLibre), `dw/` (Dawarich CSS), `styles/`,
`previews/`, `basemap/`.

Conventions:
- **Relative URLs only** (`api("api/vehicles")`, never `"/api/..."`): the app is served under HA's ingress path.
- Build HTML with template strings and always `esc()` user text. Icons: `icon("name", "w-4")`.
- Dialogs are native `<dialog class="modal">` with `showModal()`. **Toasts render beneath an open modal**, so errors
  inside a dialog must be shown inline (see `dlgError` in `vehicles.js`).
- Dropdown menus use `<details class="dropdown">` (the app closes them on outside click).
- Machine ids stay stable (mode `driving`, CSV `seat`/`mode`, entity attributes); only labels and wording change.

## Build, run, test

Requirements: Go 1.27+ (see `go.mod`), Node 24 for the JS checks. Docker is only needed to build images.

```sh
cd moonpebble
go build ./...
go vet ./...
go test ./...                       # ~20 s, the whole backend suite; run it before every hand-off
go test -run 'Seat|Vehicle' ./...   # a subset

# from the repo root:
node --test tools/web-tests/*.test.mjs                  # front-end formatting/theme tests (local tools/ folder)
node --check --input-type=module < moonpebble/web/vehicles.js   # syntax check one JS file (repeat per edited file)
```

Run the app (it listens on 3581 by default):

```sh
cd moonpebble
go run . -data ../data -listen 127.0.0.1:3581
HA_URL=http://homeassistant.local:8123 HA_TOKEN=... go run . -data ../data     # with a real Home Assistant
```

- **`WEB_DIR=<path to moonpebble/web>`** serves the UI from disk instead of the embedded copy, so JS/CSS edits show
  on reload without rebuilding. Without it the page is the embedded copy from the last build. The browser caches
  static files; hard-reload (or `fetch(file, {cache:"reload"})`) after editing.
- `GEOCODER=none` stops outbound address lookups during development.
- Environment variables (set starting values; Settings overrides them): `HA_URL`, `HA_TOKEN`, `TRACKED_ENTITIES`,
  `PUBLISH_SENSORS`, `TZ`, `GEOCODER` (photon|nominatim|none), `GEOCODER_URL`, `GEOCODER_LANGUAGE`, `WATCH_DIR`,
  `EXPORT_DIR`, `DISTANCE_UNIT`, `STAY_RADIUS_M`, `STAY_MIN_MINUTES`, `DATA_DIR`, `LISTEN`. Inside the add-on,
  `SUPERVISOR_TOKEN` supplies HA access.
- Flags: `-data <dir>`, `-listen <addr>`.

### Dev servers and live data

`.claude/launch.json` (local, git-ignored) defines preview servers: `moonpebble-dev` serves the maintainer's **live**
data folder, and the `*-qa` configs serve throwaway folders. **Never point an experiment, test run or schema change at
the live data folder.** For UI checks, start a server on a scratch data dir (`-data <empty dir>`), seed it through the
API or the importers, and use a different port.

### Docker, add-on and release

- `docker compose up -d --build` (needs `HA_TOKEN`) builds `moonpebble/Dockerfile` for standalone use. The same
  Dockerfile is the HA add-on image (`CGO_ENABLED=0`, `FROM scratch`, ~15 MB).
- The version string is in **four places**: `moonpebble/main.go` (`version`), `moonpebble/config.yaml`,
  `moonpebble/Dockerfile` (`io.hass.version` label) and `const VERSION` in `moonpebble/web/ha/moonpebble-cards.js`.
  Keep them equal.
- Releases go through the local wizard `tools/release.ps1` (`-DryRun` rehearses). It bumps versions, runs tests,
  squashes local commits into one release commit (with a backup branch) and only pushes on an explicit yes.
  Agents should not run it, push, tag or publish unless the user asks.
- `tools/tzgrid` regenerates `tzgrid.bin` (`npm install && node make.mjs`, `node check.mjs`); `tools/demo` builds the
  made-up demo data and README screenshots; `tools/cards-dev` is a fake HA page for developing the dashboard cards.

## Architecture notes worth knowing

- **Points are the source of truth.** Visits, journeys, modes, vehicles and seats are *derived* when a day is read
  (`dayread.go`, `timeline.go`, `daycache.go`), not stored per journey. User corrections (mode, vehicle, seat) are the
  only stored overrides (`modeoverrides.go`, `vehicle_overrides.go`). Changing a rule re-applies to history on the next read.
- **Schema changes:** add `CREATE TABLE IF NOT EXISTS` statements to the schema constants, and `ALTER TABLE ... ADD
  COLUMN` lines to the `migrations` list in `store.go` (they run on every open and tolerate "already exists"). New
  tables that hold user data also go into `backupTables` and the restore code in `backup.go`, and must be cleaned up when
  a person is deleted (`users.go`).
- **Who can change what:** reads are open to anyone who can open HA; writes need an HA administrator (`admin` flag
  from the ingress headers). `apiguard.go` validates query parameters before handlers run.
- **Home Assistant output:** per-person sensors, a hub, per-vehicle devices, events (`moonpebble_*`) and the dashboard
  cards in `web/ha/` (installed into HA's `www/moonpebble/`). The cards are one JS file with their own i18n strings
  (en, de, fr, es, nl): add a string to all five.

## Vehicle presence (the most recent feature)

Design: `docs/design/vehicle-presence.md` (phase 1, as built) and `vehicle-presence-phase-2.md`; user docs
`docs/wiki/Vehicles.md`. Code: `vehicles.go` (model, storage, matching, presence, attribution, `vehicleInUse`),
`vehicles_api.go` (API, dry-run test, `readVehicle`), `vehicle_seats.go` (driver rules), `vehicle_overrides.go`
(hand corrections), `vehicle_report.go` (HA device/events, Stats table), `mileage.go` (CSV). UI: `web/vehicles.js`.
Tests: `vehicles_phase2_test.go`, `vehicle_seats_test.go`, `vehicle_report_test.go`, `vehicle_stats_test.go`.

- A **vehicle** has signals (HA entity + attribute + match + value, per person), a mode and an *influence* (`set` /
  `prefer` / `label`), optional "ignore above" speed, and HA options (device, events).
- **Seat (driver or passenger)** order of authority: a hand correction, the signal's own seat, the vehicle's **seat
  rules** (first match wins; conditions: person, company alone/together/with/without, strong or weak signal, days, hours),
  then the built-in guess (strong connection first, or "usually drives" first if `usual_first`; off with
  `no_seat_guess`), else not known. `Segment.VehicleSeatWhy` records which step decided (`signal`, `rule:N`, `strong`,
  `usually`, `alone`, `unsure`, `off`).
- **"Counts as in use"** (`confirm_s`: 0 immediate, N seconds, -1 only while moving; default 180) debounces a stationary
  connection before it shows as in use, fires events or sets the person's vehicle sensor. Journeys are unaffected.
- **Wording:** the mode label is "Car" (a category); the verb follows the seat (`modeFor` in `util.js`): "drove" for
  the driver or unknown, "rode along" for a passenger.
- **Settings UI** (`vehicles.js`): a list of cards; Edit opens one dialog with tabs (Vehicle, Detection, Drivers,
  Home Assistant); each signal, each driver rule, "Common setups" and the history check open their own small dialog.

## Working agreements

- **Make it user-guided and flexible**: the user decides what a signal means and what counts; presets may suggest but
  never impose hard-coded rules. Prefer a per-item option over a fixed threshold. Skip machinery for rare edge cases
  unless asked.
- Keep docs in step: user-facing changes update `docs/wiki/*.md` (and `API.md` for endpoints); design changes update
  `docs/design/`.
- Write plain, friendly UI text. Don't write "drove" where "driving" is meant (and vice versa); see the wording notes above.
- **Line endings:** the repo stores LF (`.gitattributes`: `* text=auto eol=lf`), but some working-copy files on the
  maintainer's Windows machine are CRLF (`web/fork.css`, `web/app.js`, some wiki pages). Preserve whatever a file
  already uses when you patch it; git normalises on commit. A scripted replace that matches `\n` will silently miss in
  a CRLF file, so match both or check first.
- Don't commit, push, tag or open PRs unless asked. When you commit, follow the existing short imperative style
  (`Vehicle presence, phase 1`); commits made by an AI end with the `Co-Authored-By` trailer the session specifies.
- Branches: `main` is released work; feature work is on branches. Vehicle presence (phases 1 and 2, driver rules and
  the settings redesign) is on `vehicle-presence`, committed as version 0.6.0 and not yet merged into `main`.
- Before handing work back: `go vet ./... && go test ./...`, `node --check` each edited JS file, and for UI changes
  look at it in a browser on a scratch data dir (desktop and phone width).

## Known gaps

- The settings dialogs, journey wording and HA cards from the latest vehicle work were checked in a browser for the
  Settings screens only; the timeline wording and the dashboard cards in a real Home Assistant have not been re-checked.
- `README.md` "Development" and `docs/wiki/Development.md` are shorter than this file; this file is the fuller guide.
