# Home Assistant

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
| `custom:moonpebble-person-card` | One person. A status ring on their picture (green at a place, pulsing while traveling, gray when silent), where they are and since when, battery, and a live trip banner. Today's distance / visits / trips / moving time (or this month). A **day bar** of where the hours went, their route on HA's map, and the day's timeline with the current stop marked *now*. Tapping the header opens the person's more-info. |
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
