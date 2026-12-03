# Moonpebble

A small location-history app for Home Assistant: a **map**, a **daily timeline**,
**places and addresses**, and **imports** from Google, GPX, OwnTracks and more. It is a
derived from [Dawarich](https://github.com/Freika/dawarich) (AGPL-3.0), rebuilt
for one household on a LAN. The interface is a port of Dawarich's own.

| | Dawarich (upstream) | Moonpebble |
|---|---|---|
| Containers | app (Rails + Sidekiq), PostGIS, Redis | 1 |
| Runtime | Ruby on Rails, Node assets, Postgres/PostGIS, Redis | one static Go binary (~15 MB) + SQLite file |
| Memory | app container limit 4 GB by default, plus PostGIS and Redis | ~25–60 MB (measured on Windows); the map renders in your browser |
| Accounts | Devise logins, API keys, families, sharing | none: Home Assistant's login. People are profiles linked to HA persons |
| Location source | OwnTracks, Overland, mobile apps, API keys | Home Assistant `person.*` / `device_tracker.*` directly |
| Place names | reverse geocoding (Photon, Nominatim, Geoapify, LocationIQ) | HA zones → your named places → Photon or Nominatim (public or self-hosted) |

## What's in, what's out

**In:**
- The map: routes (optionally speed-colored), points, heatmap, places and zones, five
  basemap styles, globe view, base-map layer switches, a custom basemap URL, and place
  search.
- The day timeline: visits and trips with distance, speed and a guessed mode, a calendar
  heatmap, filters, and a "Which place is this?" naming tool with nearby suggestions.
- Reverse geocoding.
- Replay.
- Imports:
  - GeoJSON, GPX, KML/KMZ, TCX and CSV
  - OwnTracks (`.rec` and JSON)
  - Google Takeout: Records.json and Semantic Location History
  - The newer Google Timeline phone export (Android and iOS)
  - Polarsteps and Foursquare Swarm
  - Zips of any of these
- A watched import folder and a GeoJSON export.

**Out:**
- Photos (Immich/PhotoPrism), sharing and family links, subscriptions and cloud.
- Insights, achievements and digests, posters and video. (A lighter *Stats* and *Trips* are in; see below.)
- Free-form tags (place *groups* do that job), areas (they are places), privacy zones, and geofence webhooks (the
  arrived/departed events for Home Assistant automations replace them; see below).
- The fog of war, hexagon, scratch and flight layers.
- Dawarich's full anomaly filter, which flags points in the database. A lighter version is in: stray points and
  inaccurate readings are hidden, never flagged or deleted by themselves (see *Stray points* below).
- The mobile app API and the OwnTracks/Overland/Traccar live endpoints (HA is the
  tracker).
- Sidekiq, Redis and PostGIS. FIT files are not supported (export GPX instead).

## Timeline, trips and stats

**Local time when traveling.** Days are cut in your own time zone, but a stop (or a trip's start and end) in a place
where the clock is different also says what time it was there and how far ahead or behind that is, in the same
clock style as everything else: "1:00 AM" with "8:00 AM local · 7 h ahead" under it. A flight shows when it left
and when it arrived there. Map popups show it too. It works from a built-in grid of the world's time zones
(about 3 km a cell, 1 MB, nothing looked up online), so a place within a few kilometers of a zone border can be
a cell off: in my check of a few hundred thousand random places in Europe, 1 in 750 had a different clock, in
North America 1 in 1,700. Daylight saving is handled for the day it happened. Turn it off in *Settings → General
→ Date and time*. The grid is built by `tools/tzgrid` from tz-lookup (CC0), which is built from the Timezone
Boundary Builder data (© OpenStreetMap contributors, ODbL).

**Stray points.** A phone sometimes reports one position from somewhere it has never been: one point in another
country between two at home. A point is a stray when getting to it, or from it to the next one, is faster than a
plane could, while going straight from the point before it to the point after it is not. Strays are left out of
the map, the timeline, the calendar and the numbers (each source, such as a phone and an import, is judged on its
own, so two devices in two places are not mistaken for one that teleports). Nothing is deleted. *My data →
Points → Find stray points* lists them for a person and a date range ("7,820 km from where it was 7 h earlier"),
with a button to delete them for good, which can be undone. The map's edit tool still shows every point, strays
included, and can delete them too. *Settings → Data processing → GPS noise filtering* turns the hiding off. A real
journey is never a stray: a flight, a day trip with one fix away, and a move that stays are all kept.

**Trips with nothing recorded in between.** A phone that is off, or in a plane, says nothing between two
places. That is still a trip: two stops in different places with no fix between them get a trip with the
distance between them, a mode worked out from how long it must have taken (a flight from New York to Amsterdam
is a flight of about 5,800 km and seven hours, not a stay at the airport until two minutes before landing), and it
counts in the day's distance, in Stats and in the modes. The stop before it ends early enough to have made the
journey. Two fixes in the same place, hours apart, are not a trip.

**The calendar's shading** (Less to More) follows how much you moved, not how many points there are:
the distance between places, with each trip counting as one more kilometer, so a day of errands outweighs one
straight line and a day pottering around the house stays at the lightest shade. Roughly: under 1 km is the
lightest, then 5, 20 and 60 km. Days with nothing recorded have no shade.

- **Transport modes**, ported from Dawarich's detector:
  - Walking, running, cycling, driving, bus, train, boat, motorcycle and flying.
  - A trip can be split into parts (walk → train → walk), each drawn in its own color.
  - Activity labels from Google and Overland imports are used as hints; "in a vehicle" for most of a stretch rules
    out walking and cycling at bike speeds. A trip's top speed is never shown below its average, even when the
    phone recorded nothing for stretches of it.
  - Patchy service (a train through tunnels: a burst of fixes, minutes of nothing, a burst kilometres on) is
    read by how far the position moved, not by the bursts. A stretch never gets a mode that can't do its average
    speed (no walking at 28 mph), ground covered with nothing recorded is counted, and a trip is named for the
    mode that fits how far it went. Trips are worked out when shown, so old data is corrected without re-importing.
- **Visit review**, as in Dawarich:
  - Stops start as *suggested* unless a zone or one of your places names them.
  - Confirm one, all, or a selection; decline ("not a visit": it folds into the trip
    around it); or merge visits.
  - Decisions are stored as time ranges, so they survive new data arriving, and every
    one can be undone.
- **Data editing:** turn on *Layers → Edit points*.
  - Drag a point to move it, click it to delete it, or Shift-drag a box to select
    several.
  - A trip's details can delete its points.
  - The edit history panel undoes any change.
- **Trips:** name a stretch of days and see its route, places, countries, how you moved
  and a day-by-day summary. Each trip card shows its route on the map. Trips are grouped by year
  and month (the month they started in) by default; switch to *By year* or *All* above the list.
  Moonpebble suggests trips from runs of days spent more than 80 km (50 mi) from home.
  Suggestions have a tick box, a name you can change in place (with other suggested names to pick from), a
  picture of the route, and a *Map* button that shows the trip with its stops named, so you can place a town
  you do not remember. Add the ticked ones together; *Undo* takes them back.
- **Stats:** all time by default, with a tab per year to look closer:
  - Distance by year (by month inside a year) and calendars of active days.
  - How you moved and where your time went.
  - Top places, countries and cities, and records.
- **Place pages:** click a place, a group such as Work, a country or a city (on Stats, or the chart icon on
  a timeline visit) for its own page:
  - Visits, time, average and longest stay, first and latest visit, and visits a week.
  - A chart over time (by day, month or year as the range allows) with the years named beneath it,
    a year-by-year table, a weekday-and-hour heatmap and a weekday breakdown.
  - Every visit, newest first. Groups and countries break down into their places; countries into cities.
  - Countries and cities list each trip or stay as a run of days, to open on its own.
  - The range follows you from Stats. Click a bar to zoom in, use *Zoom out*, pick years, or enter dates.
- **Replay**, ported from Dawarich:
  - A tab per day over one scrubber, with point-density bars.
  - Follow-the-marker, and 1×–10× speed.
  - Beside the time, the clock where the marker is when that is another time zone ("6:00 AM local · 6 h ahead").

- **On a phone:** the top bar becomes two rows (logo and buttons, then the pages as tabs), a trip's map sits above
  its details on one scrolling page, tables scroll sideways inside their card, and pages never scroll sideways as a whole.
  Buttons are larger on touch screens and fields don't make iOS zoom in.

## People

Moonpebble has a single shared view. **Anyone who can open Home Assistant can open
Moonpebble and see everyone.**

- **People are profiles, not accounts.** Each one links a Home Assistant person (whose
  phone is then recorded) with any imported files.
- **On first start, every HA person becomes a person here.** After that, an admin adds,
  edits and removes people under *My data → People*. Admin means a Home Assistant
  administrator; the add-on asks HA.
- **The user menu (top right) switches whose history you see.** It starts on *you*: when
  you open Moonpebble from the HA sidebar, HA tells it which HA user you are.
- **Imports are filed under a person.** Data nobody owns shows up as *Unassigned data*, so
  an admin can hand it out.

## Place names

A stop on the timeline gets the first name that fits:

1. A **Home Assistant zone** it is inside (Home, Work, …).
2. A **place** you named: use ✎ on a visit and pick one of the nearby suggestions, or
   type your own. Google Timeline imports add "Home" and "Work", Semantic Location History
   adds the venue names Google knew, and Swarm adds your check-in venues.
3. An **address** from the geocoder, written the way the country does it: "123 Main Street" and
   "Springfield, Illinois" in the US (house number first, state instead of country), "Torstraße 12"
   and "Berlin, Germany" in Germany. Venues keep their name: "Café Lumen · 9 Elm Street, Austin".

If addresses seem stuck, *Settings → Services → Address lookup* says how it is going: working, waiting (the service
asked for a pause, a free public service does this when it is busy), or not working, with the reason and when
it tries again, and a **Try again now** button. The timeline says the same instead of "Looking up address…"
forever, and keeps asking for as long as addresses are arriving. After failures it waits longer each time (20
seconds, doubling, up to 15 minutes) instead of hammering the service.

Addresses come from [Photon](https://photon.komoot.io) by default; Nominatim is the other
option, and you can point either at your own instance. Lookups happen in the background
at most once a second and are cached forever in the local database, so a place is only
looked up once. Only the coordinates of stops are sent. Turn address lookup off in *Settings → Services* to keep
everything local.

## Imports

Drop files on *My data → Imports*. Several at once is fine, and each gets its own
progress bar. You can also copy them into the watched folder: `/share/moonpebble` in the
add-on (reachable over HA's Samba share), or `WATCH_DIR` standalone. Each person has a
folder there, named in lower case with hyphens and no spaces (`/share/moonpebble/ana/takeout.zip`,
`/share/moonpebble/sam-smith/`); files dropped in it are filed under that person. Finished files move to `imported/`; failures go to `failed/` with a
`.error` note.

| Format | Where it comes from |
|---|---|
| Google Timeline (`Timeline.json`, `location-history.json`) | Phone: Settings → Location → Timeline → Export |
| Google Takeout (`Records.json`, `Semantic Location History/…`) | takeout.google.com; import the whole zip |
| GeoJSON | Dawarich export, Overland, anything with timestamped points |
| GPX, TCX, KML/KMZ | Strava, Garmin, Komoot, Google Earth / old Location History KML |
| OwnTracks `.rec` / JSON | OwnTracks Recorder |
| CSV | any file with latitude, longitude and timestamp columns (`,` `;` or tab) |
| Polarsteps `locations.json`, Swarm `checkins.json` | the services' data downloads |

**Years of history in one go:** put the daily files in one zip (any folder layout, any mix of
formats) and drop it, or use *choose a folder* on the Imports page. A zip is read file by
file, so three years of daily GeoJSON is a single import. In the list, files that arrived
from one drop or one folder pick show as one batch ("412 files"); a second drop, even a minute later, is a second batch that you can show on the map, give to a person or
delete in one click.

When an import finishes it says whose history it went into, which dates it covers and how
many points were new, with a **View on the map** button. (An import is only on someone's map
once it belongs to a person, and the map shows one person and one date range at a time, so
data from 2025 will not show while you are looking at 2026.) *Show on the map* in the list
switches to the owner and those dates and offers **Back**.

**Big files.** Home Assistant's proxy refuses a single request above some size ("413 Content Too Large"), so the
page sends each file in pieces of 4 MB (smaller if one is refused), and the app puts them back together and
imports in the background. Progress is shown while it uploads; a piece that fails on the network is tried again;
the largest file is 4 GB. Every file in the list has **Cancel** (a waiting one just leaves, an uploading one is
thrown away, one being imported is stopped and what it had stored is removed, so nothing is left half done), a
failed one has **Retry**, and **✕** and **Clear finished** tidy the list. **Cancel all pending** stops everything.

**Repeated positions.** A tracker that writes a position every 30 seconds records 2,880 points a day
sitting still. By default the importer leaves out a position that is the same as the one before (within
1 m): a still period keeps its first and last position, so the visit starts and ends at the right
times, and movement is never thinned, even a few meters of it. That is how live recording from Home
Assistant already behaves, as it only reports a position when it changes. Untick *Skip repeated
positions* in the importer to keep everything, or set the default in *Settings → Services → Importing*
(it also applies to the import folder). To redo an old import, delete it and import it again.

**No double counting.** If the same fix is stored under two of a person's sources (an import
over live recording, a file imported twice, the same track from two exports), it is used once:
two points less than a second apart and within 30 m of each other count as one, and live
recording wins. Nothing is deleted, so removing an import later never leaves a hole. Different
people at the same spot are never merged.

Everything streams, so multi-GB Takeouts are fine. Points already stored (same source
and second) are skipped, so importing again is safe.

## Settings

The gear in the navbar opens *Settings*, laid out like Dawarich's (the parts that apply here):

- **General**: time zone (everyone), date format (several US styles among them), time format, first
  day of the week, distance unit, trip suggestions on or off, and **Appearance**: the typeface and
  *Hide the Moonpebble branding*.
- **Data processing**: visit radius, minimum duration and minimum points, merge gap, GPS noise
  filtering (impossible jumps, inaccurate points and their threshold), minimum minutes in a city for
  Stats, which transport modes may be guessed, track gaps, and a *Recalculate everything* button.
  They apply to the whole install and the whole history at once.
- **Home Assistant**: the connection, importing recorder history, adding the dashboard, what to record,
  publishing sensors, and zones (group them or ignore them). Everything about Home Assistant is on this one page.
- **Services**: address lookup, base map tiles, the default distance unit and the daily-file copy.
  Only administrators can change the Home Assistant and Services settings.

The map's *Layers* panel has the look, under the layer tiles: map style including **Custom** with the 17
color themes and per-color pickers, globe view, route colors, base-map layer switches, point-of-interest
categories, live mode, and *Reset to defaults*. *Settings → General → Basemap source* takes your own base
map URL (vector, raster or a style URL) with *Fill gaps with the default basemap*, and the distance unit is
there too. These are remembered by the browser.

Not here, because the features are out: e-mail digests, language, family sharing,
Immich/PhotoPrism/Teslamate/AirTrail, webhooks, two-factor, API keys, and the fog of war.

## Theme, typeface and branding

**Theme.** *Settings → General → Appearance → Theme* is *Match Home Assistant* (the default), *Light* or
*Dark*. Opened from Home Assistant's sidebar, Moonpebble reads the colors Home Assistant has applied to its
own page and follows it live: switch Home Assistant between light and dark, or let a theme change with the
time of day, and Moonpebble changes with it. If it isn't open inside Home Assistant (a direct link on port
3581, say), it follows your system's light or dark setting. *Map follows the theme* (on by default) also
switches the map between its Light and Dark styles; a Custom style is left alone. The button in the navbar cycles
Match Home Assistant (split sun and moon), Light (sun) and Dark (moon).

**Typeface.** The same card offers ten typefaces: Figtree (the default), Inter, Roboto (the one Home
Assistant itself uses), the system font, Manrope, DM Sans, Plus Jakarta Sans, Outfit, IBM Plex Sans and
Atkinson Hyperlegible (designed for readability). The files are bundled (`web/fonts`, SIL Open Font
License), so nothing comes from the internet, and the browser only downloads the one in use. It is a
per-browser choice.

*Hide the Moonpebble branding* (an administrator's switch, for everyone) removes the logo, the name and the
version number, and renames the browser tab to "Location history", so the page looks like part of
Home Assistant. The map's own credit for OpenStreetMap and Protomaps stays, because their licenses require it.

## Units

Miles or kilometers is one choice and it applies everywhere, whatever country the data is from:
distances, speeds (mph or km/h, including the speed colors and their legend), short lengths
(feet or meters for place radii, GPS accuracy, altitude and the visit radius), the map scale, the
Home Assistant sensors and the dashboard cards. The default is **Automatic**: Home Assistant's own
unit system, or, if it isn't reachable, miles in US time zones and kilometers elsewhere. Pick
Kilometers or Miles for everyone in *Settings → Services*, or for one browser in
*Settings → General*. The speed gradient keeps a separate set of stops for each unit, so the
mph defaults are round (10, 20, 40, 60, 120) and switching never turns 30 km/h into 30 mph.
Addresses are the opposite: they are written the way the country they are in writes them.

## Ignoring a zone

A zone you only use for Home Assistant itself (a wide "Home Expanded" area for automations) can be
switched off in *Settings → Home Assistant*, in *My data → Places*, or from the Home Assistant icon in
the navbar. Moonpebble then acts as if it did not exist: it never names a place or shapes a visit.
Positions are still recorded, and nothing changes in Home Assistant.

## The Home Assistant icon

The icon in the navbar lights up while Moonpebble is connected. Click it for the connection (how long it
has been up, live fixes received, last fix, how sensors are published), each recorded person and when
they were last seen, and the zones with a switch to ignore them, plus *Import recorder history* and a
link to Settings.

## Naming places

From Stats (the pencil on *Top places*), the timeline's ✎ on a visit, and My data → Places, one dialog
names a spot, edits a saved place (name and radius) or says **"this is the same place as…"**: an
address that keeps showing up next to your home can be added to Home under its name, or Home can be
widened to cover it. Either way stats and the timeline count it as one place.

## Notes

A few words about a visit, a day or a place:

- **A visit**: the ✎ on a visit has **Add note** ("Lunch with Anna"). It shows under the visit. The note belongs to
  that stop and finds it again even if the stop is redrawn a little (it needs at least half the stop in common).
- **A day**: the note button in the day's header. It shows at the top of the day.
- **A place**: **Place note** in a visit's ✎, or the Note box when you edit a place ("gate code 4471"). It shows,
  slightly faded, on every visit there, whoever it is.

Notes are searched by the timeline's search box, listed under *My data → Notes* (searchable, with edit, delete and
show on the map), and included in a backup. One note for each; saving it empty removes it. Notes are not
private between people in the household, like everything else.

## Place groups

Several places can count together while each keeps its own name and its own visits. Give each of
two offices its own name ("Downtown office", "Lakeview office") and put both in the group **Work**;
give two homes ("Flat", "Cabin") the group **Home**. Then:

- **Stats** has *At work* next to *At home* in the time shares (Home and Work are the two special
  groups), and a *Places by group* card: the group's total, with each place's visits and time under
  it. *Top places* still lists every place on its own.
- **The timeline** shows each visit under its own name, with the group as a small tag.
- **Home Assistant** gets the group on the place sensor (`group` attribute) and in the arrived and
  departed events, so an automation can mean "got to work" whichever office it was.

Groups are shown in several places, in their own color:

- **The timeline** has a chip for each group in the day (or period) at the top of the left panel; click one or more
  to show only the visits in those groups. Named places are chips there too.
- **The map** draws places in their group's color, and *Layers → Places* has a switch for each group to show or hide it.
- **My data → Places** has a chip for each group, with the number of places in it: click one to see just those
  places, and (administrators) **Rename group**, which merges two groups if the new name already exists (rename
  "Office" to "Work" and the offices join the Work group), or **Take places out of this group**.

Set the group in the place dialog (the pencil on a visit, in Top places, or under My data → Places;
the Places table has a Group column you can search). Home Assistant zones are grouped in
*Settings → Home Assistant → Zones*, and Home Assistant's own home zone is in Home already. The
name of a group is free text; capitals don't matter ("work" and "Work" are one group).
If you only want one name for both ("Work" everywhere), the dialog's *same place as…* does that too.

## Getting your data out

Your history is never locked in. *My data → Export* has:

- **Daily files**: a zip with one GeoJSON per local day (`2026/2026-05-31.geojson`), for one
  person or everyone, for any date range.
- **One GeoJSON file** or **GPX** for a range.
- **Full backup** (administrators): every point as monthly GeoJSON files plus
  `moonpebble-backup.json` with people, places, imports, reviews, mode changes, trips and
  settings. Drop the zip on *Imports* to restore. On a fresh install it brings everything back
  exactly; on one with data it adds missing points and anything whose id is free, and never
  overwrites or deletes.
- **A copy in the share folder**: the add-on keeps one GeoJSON file per person per day
  in `/share/moonpebble/export/<name>/<year>/` (over Samba: `share/moonpebble/export`),
  refreshed hourly, written atomically so a reader never sees half a day. The first run
  writes all history; later runs rewrite the last few days. Turn it off in
  *Settings → Services → Folders*, or set `EXPORT_DIR` standalone.
  *Update now* and *Rewrite everything* are on the Export page.

Every file Moonpebble writes is read straight back by its importer.

## Interface

A port of Dawarich's map and timeline:

- **Same styling:** the dark and light "dawarich" DaisyUI themes, the navbar, and the
  date bar (start, end, Search, Today, Last 7 days, Last month).
- **Same map:** MapLibre GL 6.16 with Dawarich's Protomaps styles and default vector
  tiles. Routes are drawn in Dawarich's indigo with a white casing.
- **Same controls:** the icon rail at the left opens Timeline, Layers and Search in a panel
  beside it, so the rail never moves. *Tools* (Edit points, Create place, Replay, Zoom to data,
  Import, Shortcuts) is a menu that flies out from the rail, and Replay has its own button. Layer tiles show
  Dawarich's animated previews on hover.
- **Same timeline panel:**
  - Left side: the calendar heatmap, the Filter section, visit search and place tags.
  - The day itself: header, VISITS / TRACKS / DISTANCE / MOVING rollup, mode chips and
    the moving-vs-stationary bar.
  - Visit rows and journey legs on a rail. Legs grow with their duration and expand to a
    track card.
- **Visits on the map:** circles color-coded as named (green), address (blue) or unknown
  (amber), with labels and popups.
- **Same bottom dock:** a range statistics pill and the replay dock. Also flash messages,
  a keyboard shortcuts dialog (`?`) and a getting-started dialog.
- **Keyboard:** `T` timeline, `L` layers, `/` search, `C` tools, `S` settings, `R` replay,
  `Space` play/pause, `←`/`→` change day, `Esc` close.

My data pages, as in Dawarich:

- **Points:** every stored fix in a table, by person, date range and source, newest first, with
  paging, selection, delete (undoable) and a *show this day on the map* button. *Export* takes the
  range out as GeoJSON or GPX.
- **Places:** *Add home*, *Add work* and *Create place* (search an address, pick a result), a
  filter, sorting and *show on map*.
- **Imports:** sortable columns, the dates each import covers, and *show on the map*.
- **Layers → Edit speed color gradient:** your own speeds and colors for speed-colored routes.
- **Navbar:** the logo and a help menu (getting started, shortcuts).

## Home Assistant integration

Inputs from Home Assistant:

- **Sidebar panel via ingress:** HA's login, and HA tells Moonpebble who is looking.
  Admin rights come from HA.
- **Live recording:** Moonpebble subscribes to HA's websocket and records `person.*`
  entities (or the entities you list). Everyone linked to a Moonpebble person is always
  recorded.
- **People come from HA persons**, linked to their HA logins.
- **Zones name your places**, and they reload when you edit them in HA.
- **Recorder backfill:** under *Settings → Home Assistant*, or with a button entity.
- **HA's time zone** is used, so "a day" means the same thing everywhere.
- **The watched import folder** sits in HA's `share`, so you can fill it over Samba.

### Entities

With the **Mosquitto broker** add-on installed, Moonpebble finds it through the
Supervisor (or `MQTT_URL` standalone). It then publishes **MQTT-discovery entities**:

- One **device per person** ("Moonpebble Ana") plus a **Moonpebble hub** device.
- Unique ids, so you can rename the entities, assign them to areas and use them in the
  energy-style long-term statistics.

Without MQTT, the same entity ids are set as plain REST states. Those have no device, and
after an HA restart they come back on the next update, within 5 minutes.

| Entity | |
|---|---|
| `sensor.moonpebble_<p>_place` | where they are, by Moonpebble's names: zone, your place, or street address; "Traveling" while moving. Attributes `kind`, `zone`, `group`, `since`, coordinates |
| `sensor.moonpebble_<p>_address` | the street address of where they are, `unknown` while they move; its history is the addresses they have been at |
| `sensor.moonpebble_<p>_place_since` | arrival time (timestamp) |
| `binary_sensor.moonpebble_<p>_moving` | on a trip right now |
| `sensor.moonpebble_<p>_travel_mode` | `stationary` / `walking` / `cycling` / `driving` / `flying` (enum) |
| `sensor.moonpebble_<p>_distance_today`, `_distance_month` | distance (`total_increasing`, km or mi) |
| `sensor.moonpebble_<p>_visits_today`, `_trips_today`, `_moving_time_today` | today's counts |
| `sensor.moonpebble_<p>_last_seen` | last location fix |
| `sensor.moonpebble_<p>_timeline` | today's visits and route, plus the last 7 days' totals, for the cards (diagnostic) |
| `sensor.moonpebble_points`, `_people`, `_places`, `_last_import`, `_geocoder_queue` | hub diagnostics |
| `button.moonpebble_import_history`, `button.moonpebble_refresh` | pull 10 days of recorder history; recompute now (MQTT only) |

`<p>` is the HA person's id (`person.ana` → `ana`), or the name for people not linked to
HA. Values update within 30 seconds of a new fix, and every 5 minutes otherwise.

The timeline sensor's attributes change all day. If you don't want them in the recorder
database:

```yaml
recorder:
  exclude:
    entity_globs:
      - sensor.moonpebble_*_timeline
```

### Events

`moonpebble_arrived` and `moonpebble_departed` fire when someone's place changes. The data
holds `person`, `name`, `place`, `kind` (`zone`/`place`/`address`/`unknown`), `zone`,
`group`, `arrived`, `latitude` and `longitude`; departures also carry `duration_min`.

Unlike zone triggers, these work for every place you name, or any street address, without
creating HA zones. A stop counts once it has lasted the minimum stay (10 minutes by
default), and `arrived` carries the real arrival time.

Trigger on a whole group instead of one place with `event_data: { group: Work }`: both offices
fire it, and `place` says which.

```yaml
triggers:
  - trigger: event
    event_type: moonpebble_arrived
    event_data: { person: person.ana, place: Gym }
actions:
  - action: notify.mobile_app_phone
    data: { message: "{{ trigger.event.data.name }} got to the gym" }
```

### The sidebar and the dashboard

Moonpebble has two places in Home Assistant, and they do different jobs:

- **The sidebar** holds the whole app: the map, timeline, places, stats and settings. It is the add-on's
  *Show in sidebar* switch; *Settings → Home Assistant → In the sidebar* shows whether it is on and flips it,
  so there is nothing to look for on another page.
- **A dashboard** holds glanceable cards: where everyone is, today's numbers, a map. *Settings → Home
  Assistant → On a dashboard → Add a Moonpebble dashboard* builds one, or add single cards from any
  dashboard's *Add card → Moonpebble*. Each person card has an *Open timeline* button that opens the app, in
  the sidebar if it is shown there and through the add-on's own page if not.

Use either or both. The sidebar alone is enough if you only want the app.

### Dashboard cards

The add-on copies `moonpebble-cards.js` into `config/www/moonpebble/` and registers it as
a dashboard resource. The cards then appear under *Add card → Moonpebble*, each with a
visual editor. They use Home Assistant's own `ha-card`, icons, map and theme variables, so
they look native in light and dark themes, and they follow HA's language (English, German,
French, Spanish, Dutch), 12/24-hour clock, time zone and units.

| Card | Shows |
|---|---|
| `custom:moonpebble-person-card` | One person. A status ring on their picture (green at a place, pulsing while traveling, gray when silent), where they are and since when, how far from home (large, top right, while away), battery, and a live trip banner. Optionally the street address, live coordinates, a maps link, extra entity rows, and today's distance / visits / trips / moving time (`show_stats: true`). A **day bar** of where the hours went, their route on HA's map, and the day's timeline with the current stop marked *now*. Tapping the header opens the person's more-info. |
| `custom:moonpebble-people-card` | Everyone at a glance, as a list (with a tiny route) or a grid: who is where, since when, how far today, and a home / away summary. |
| `custom:moonpebble-day-card` | The household's day as 24-hour strips, like HA's history graphs: where each person was and when, with a marker for now. Hover or tab through a block for place, times and duration. |
| `custom:moonpebble-activity-card` | Distance, time moving, visits or trips per day, for 7, 14 or 30 days, with totals and daily averages. Beyond 7 days it asks HA's long-term statistics for the distance sensors. |
| `custom:moonpebble-map-card` | Everyone's routes today on one map, colored per person, with stops, a legend that toggles people on and off, and a button that fits everything. |
| `custom:moonpebble-status-card` | How Moonpebble is doing: points stored, people, named places, last import, addresses waiting, who has gone quiet, and refresh / import-history buttons. |

```yaml
type: custom:moonpebble-person-card
person: person.ana          # or entity: sensor.moonpebble_ana_timeline
show_map: false             # also show_day, show_timeline, show_stats, stats: [distance, month, ...]
```

A "where is Ana right now" card: the street address, live coordinates with their accuracy,
how far from home, a link to open the spot in a maps app, any other entities as rows, and a
map that follows her with a button to center on her again.

```yaml
type: custom:moonpebble-person-card
person: person.ana
show_location: true                    # address, coordinates, maps link
map_link: google                       # or apple, osm, none
address_entity: sensor.ana_phone_geocoded_location   # optional; Moonpebble's own address otherwise
entities:                              # optional extra rows, as on an entities card
  - sensor.ana_phone_wifi_connection
  - entity: sensor.ana_phone_battery_level
    name: Phone battery
map_focus: location                    # follow her (default: route, fits today's route)
map_zoom: 15
show_day: false
show_timeline: false
```

Battery and Wi-Fi sit in a band under her name beside how far she is from home, and only when there
is something to show. Name the sensors, or leave them out:

```yaml
type: custom:moonpebble-person-card
person: person.ana
battery_entity: sensor.ana_phone_battery_level   # optional; her tracked phone's battery otherwise
wifi_entity: sensor.ana_phone_wifi_connection    # optional; no Wi-Fi cell when left out
picture: /local/ana.jpg                          # optional; her Home Assistant person picture otherwise
```

Tapping the place name or the address on the card opens that sensor's history (`_place`, `_address`).

Her picture is the one on her Home Assistant person (or her tracker). The Moonpebble web app wears it too.

Moonpebble's own address is the place she is at, looked up once it has been still there;
while she is moving there is none, since it would be out of date at once.

```yaml
type: custom:moonpebble-activity-card
metric: moving              # distance | moving | visits | trips
days: 14
entities: [person.ana]      # empty = everyone
```

People are found by what a sensor says it is, not by its entity id, so renamed entities keep
working, and any Moonpebble entity or a `person.*` entity can stand in for the timeline sensor.

**A whole dashboard in one click.** *Settings → Home Assistant → Add a Moonpebble dashboard*
creates a dashboard (in HA's sidebar) that builds itself from the cards: an overview, a page per
person, and a system page. It follows people as you add or rename them. Or add it yourself to any
dashboard in YAML:

```yaml
strategy:
  type: custom:moonpebble
```

Two cases need a manual step:

- **HA had no `www` folder before:** restart HA once.
- **Dashboards in YAML mode:** add `/local/moonpebble/moonpebble-cards.js` as a module
  resource yourself.

*Settings → Home Assistant* shows which of these applies.

## Install

### As a Home Assistant add-on (recommended)

**Local add-on (no GitHub needed):**
1. Copy the `moonpebble/` folder to `/addons/moonpebble/` on your HA host, using the
   Samba share or the SSH add-on.
2. Go to **Settings → Add-ons → Add-on Store**, open **⋮ → Check for updates**, and find
   **Moonpebble** under *Local add-ons*.
3. Install it. HA builds the image from source on the box, which takes a few minutes on a
   Pi. Start it, open it from the add-on's page (**Open web UI**), then use *Settings → Home Assistant → Show in the
   sidebar* (or the add-on page's own **Show in sidebar** switch, which is the same thing).

**As a repository:** push this folder to GitHub, set the URL in `repository.yaml`, then
add the repo URL under **Add-on Store → ⋮ → Repositories**.

**There is nothing to set in the add-on's Configuration tab.** Everything is in the app,
under *Settings* (the gear): *Home Assistant* has what to record, publishing sensors, zones and the
dashboard; *Services* has address lookup (Photon, Nominatim or off, your own server, language, and a test
button), base map tiles, the default distance unit and the daily-file copy; *Data processing* has the
visit and noise rules. These apply to everyone and only administrators can change them.
An add-on updated from an older version keeps the options it had: they are carried over the
first time it starts.

The direct port (3581) is closed by default. Open it in the add-on's *Network* section
if you want to reach the UI without going through HA. It has no login, and everyone
reaching it that way is treated as an admin.

### Standalone Docker

```sh
HA_TOKEN=<long-lived token> docker compose up -d --build
```

Edit `HA_URL` in `docker-compose.yml`. Create the token in HA under **Profile → Security
→ Long-lived access tokens**. Environment variables give the starting values (Settings overrides them):
`GEOCODER`, `GEOCODER_URL`, `GEOCODER_LANGUAGE`, `DISTANCE_UNIT`, `TILE_URL`,
`TRACKED_ENTITIES`, `WATCH_DIR`, `STAY_RADIUS_M`, `STAY_MIN_MINUTES`, `TZ`, plus
`MQTT_URL` (`mqtt://user:pass@host:1883`) for MQTT entities and `HA_CONFIG_DIR` to have
the cards copied into HA's config folder.

## API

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

## Development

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

- **`web/vendor`:** MapLibre GL 6.16.0 (BSD-3, the version Dawarich pins).
- **`web/styles`:** Dawarich's Protomaps basemap styles.
- **`web/previews`:** Dawarich's layer preview animations.
- **`web/icons.js`:** Lucide icons (ISC).

The upstream source is cloned into `upstream/` for reference and is git-ignored.

## License

AGPL-3.0, the same as Dawarich. See `LICENSE`. Time zone boundaries: Timezone Boundary Builder via tz-lookup, ODbL, © OpenStreetMap contributors. Map data: © OpenStreetMap contributors, tiles by Protomaps.
