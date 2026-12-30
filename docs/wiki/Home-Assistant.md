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

Moonpebble has its own **Home Assistant integration** (no MQTT broker needed). It gives you:

- One **device per person** ("Moonpebble Ana") plus a **Moonpebble hub** device.
- Unique ids, so you can rename the entities, assign them to areas and use them in the
  energy-style long-term statistics.

**As an add-on** you do nothing: Moonpebble copies the integration into `custom_components/moonpebble/` in
Home Assistant's config folder and, once Home Assistant has loaded it, adds it under *Settings → Devices &
services*. The first time, **restart Home Assistant once** (the status under *Settings → Home Assistant* says
so). After a Moonpebble update that changes the integration, restart again.

**Standalone (Docker):** mount Home Assistant's config folder into the container and set `HA_CONFIG_DIR` to it
(see `docker-compose.yml`), or copy `custom_components/moonpebble` from the repository (`moonpebble/web/ha/`) into
your config folder by hand. Restart Home Assistant, then add **Moonpebble** under *Settings → Devices &
services* and enter the address Home Assistant can reach Moonpebble on, for example `http://192.168.1.20:3581`.
(With `MOONPEBBLE_URL` set, Moonpebble adds it for you.) Port 3581 must be reachable from Home Assistant.

The integration asks Moonpebble for its entities (a long poll, so changes arrive within a moment). If Moonpebble is
down the entities show as unavailable. Without the integration installed, the same entity ids are set as plain
REST states: those have no device, and after an HA restart they come back on the next update, within 5 minutes.

**Coming from the MQTT version?** Nothing to do: on first start the integration takes over the old entities
(same ids, names, areas and history), clears the old MQTT discovery messages, and removes the empty MQTT devices.
You can then remove the Mosquitto broker if nothing else uses it.

| Entity | |
|---|---|
| `sensor.moonpebble_<p>_place` | where they are, by Moonpebble's names: zone, your place, or street address; "Traveling" while moving. Attributes `kind`, `zone`, `group`, `since`, coordinates |
| `sensor.moonpebble_<p>_place_since` | arrival time (timestamp) |
| `binary_sensor.moonpebble_<p>_moving` | on a trip right now |
| `sensor.moonpebble_<p>_travel_mode` | `stationary` / `walking` / `cycling` / `driving` / `flying` (enum) |
| `sensor.moonpebble_<p>_vehicle` | the vehicle they are in by its signal, or `none`. Attributes `vehicle_id`, `name`, `kind`, `mode`, `make`, `model`, `year`, `color`, `role`, `since`, `signal`, `value`, `strong`, `moving`. Only once a [vehicle](Vehicles.md) is set up |
| `binary_sensor.moonpebble_<p>_in_vehicle` | in a vehicle right now, moving or not. Only once a vehicle is set up |
| `sensor.moonpebble_<p>_distance_today`, `_distance_month` | distance (`total_increasing`, km or mi) |
| `sensor.moonpebble_<p>_visits_today`, `_trips_today`, `_moving_time_today` | today's counts |
| `sensor.moonpebble_<p>_last_seen` | last location fix |
| `sensor.moonpebble_<p>_timeline` | today's visits and route, plus the last 7 days' totals, for the cards (diagnostic) |
| `sensor.moonpebble_points`, `_people`, `_places`, `_last_import`, `_geocoder_queue` | hub diagnostics |
| `button.moonpebble_import_history`, `button.moonpebble_refresh` | pull 10 days of recorder history; recompute now (needs the integration) |

`<p>` is the HA person's id (`person.ana` → `ana`), or the name for people not linked to
HA. Values update within 30 seconds of a new fix, and every 5 minutes otherwise.

### Home and away automations

Use the **Place** sensor's `zone` attribute to check whether someone is home, even if
you renamed Home. For example, a Home Assistant template condition for Ana is
`{{ is_state_attr('sensor.moonpebble_ana_place', 'zone', 'zone.home') }}`.
For a departure trigger, listen for `moonpebble_departed` with
`event_data: { person: person.ana, zone: zone.home }`. Use `moonpebble_arrived`
with the same filters for the return. An unavailable sensor alone doesn't mean someone left.

With GPS noise filtering enabled, Moonpebble keeps an established stay through one
imprecise reading outside the stay if its accuracy circle still reaches the zone or
saved place. This applies when accuracy is worse than 30 m and speed is missing
or below 1 m/s. A second reading outside the stay can confirm a departure. A clear
reading farther away, movement at 1 m/s or faster, or a fix matching another place
can report it immediately. If the phone stops reporting, confirmation can be delayed.

The person card uses Moonpebble's zone and arrival time. Tap the status line
to see Place history, including named stops and Traveling. This works even
if you rename the Place or Timeline entity. If the card can't find Place,
check that the person's Moonpebble Place sensor is enabled and available.
Home Assistant's own `person` history and the raw GPS
readings remain independent.

### Recorder

The timeline sensor's attributes change all day. If you don't want them in the recorder
database:

```yaml
recorder:
  exclude:
    entity_globs:
      - sensor.moonpebble_*_timeline
```

### Vehicles

Each [vehicle](Vehicles.md) gets a **device** of its own ("Moonpebble Highlander") through the integration. Switch it
off per vehicle in *Settings → Vehicles → In Home Assistant*, and its entities are removed from Home
Assistant (archiving or deleting the vehicle does the same). The object ids use the vehicle's name when it was
created, so renaming it later does not change them.

| Entity | |
|---|---|
| `sensor.moonpebble_vehicle_<v>_status` | `in_use` (once it is moving, or has been connected long enough: see [When it counts as in use](Vehicles.md#when-it-counts-as-in-use)), `parked` or `unknown`. Attributes: the occupants with their seats, `since`, and where the position comes from |
| `sensor.moonpebble_vehicle_<v>_driver` | who drives it now, or who drove it last; `unknown` when it is not known |
| `device_tracker.moonpebble_vehicle_<v>` | where it is: the occupant's position while it is in use, otherwise where its last journey ended. Shows on HA's map and in zones |
| `sensor.moonpebble_vehicle_<v>_distance_today`, `_distance_month`, `_distance` | distance driven (`total`, km or mi). Two people in one car count once; legs in different vehicles count separately |
| `sensor.moonpebble_vehicle_<v>_last_used` | when it last arrived somewhere (timestamp) |

Every one of them carries `vehicle_id` and `metric`, which is how the cards find them under any name.
With the integration the tracker is a real device tracker; **without it** it is written as a plain state and HA
keeps it only until the next restart, like the rest of the REST entities, so it may not appear in HA's zones.
A vehicle only has a position once one of its journeys has been seen (Moonpebble looks back up to 60 days).

### Events

`moonpebble_arrived` and `moonpebble_departed` fire when someone's place changes. The data
holds `person`, `name`, `place`, `kind` (`zone`/`place`/`address`/`unknown`), `zone`,
`group`, `arrived`, `latitude` and `longitude`; departures also carry `duration_min`.

Unlike zone triggers, these work for every place you name, or any street address, without
creating HA zones. A stop counts once it has lasted the minimum stay (10 minutes by
default), and `arrived` carries the real arrival time.

Trigger on a whole group instead of one place with `event_data: { group: Work }`: both offices
fire it, and `place` says which.

**Vehicle events** fire for vehicles with *Events for automations* on:

- `moonpebble_vehicle_entered`: a person got in. Fires once the connection counts as a drive (it is moving, or has held for the vehicle's *When it counts as in use* time), not for a brief connection.
- `moonpebble_vehicle_left`: they got out. Fires only after the signal has stayed gone for 2 minutes, so a
  phone call that drops CarPlay for 30 seconds fires nothing.
- `moonpebble_vehicle_trip_ended`: a journey in the vehicle ended. It fires about when `moonpebble_arrived` does,
  once the person has stayed at the destination for the minimum stay (10 minutes by default), and carries the
  journey's figures.

All three carry `person`, `name`, `vehicle`, `vehicle_id`, `kind`, `seat`, `signal`, `value`, `latitude` and
`longitude`. `trip_ended` adds `from_place`, `to_place`, `distance` (in your unit, with `unit`), `distance_m`,
`duration_min`, `max_speed`, `started`, `ended` and `mode`. Moonpebble learns who is already in a vehicle the first time
it looks, and fires nothing for that.

These are not a garage door: they follow a phone's signal and the stay at the destination, so expect them a
few minutes after the fact for arrivals. Use the zone or the Wi-Fi for anything that must happen the moment
you reach the driveway.

```yaml
triggers:
  - trigger: event
    event_type: moonpebble_vehicle_trip_ended
    event_data: { vehicle: Highlander }
actions:
  - action: notify.mobile_app_phone
    data: { message: "{{ trigger.event.data.name }} drove {{ trigger.event.data.distance }} {{ trigger.event.data.unit }} to {{ trigger.event.data.to_place }}" }
```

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
  dashboard's *Add card → Moonpebble*. Tap a person card header, *Open timeline*, or a person in the People or Day card to open the
  person and day shown on the card through the sidebar or the add-on's own page. This leaves your saved
  person selection unchanged. Tapping an address opens history for the sensor supplying it when available.

Use either or both. The sidebar alone is enough if you only want the app.

### Dashboard cards

The add-on copies `moonpebble-cards.js` into `config/www/moonpebble/` and registers it as
a dashboard resource. The cards then appear under *Add card → Moonpebble*, each with a
visual editor. They use Home Assistant's own `ha-card`, icons, map and theme variables, so
they look native in light and dark themes, and they follow HA's language (English, German,
French, Spanish, Dutch), 12/24-hour clock, time zone and units.

| Card | Shows |
|---|---|
| `custom:moonpebble-person-card` | One person. A status ring on their picture (green at a place, pulsing while traveling, gray when silent), where they are and since when, battery, and a live trip banner that names the vehicle (*Driving · Highlander*), and the vehicle of each journey in the timeline. Today's distance / visits / trips / moving time (or this month). A **day bar** of where the hours went, their route on HA's map, and the day's timeline with the current stop marked *now*. The header opens that person's timeline. Set the tap action to `more-info` to open Home Assistant's person details instead. |
| `custom:moonpebble-people-card` | Everyone at a glance, as a list (with a tiny route) or a grid: who is where, since when, how far today, a small vehicle icon beside anyone in one, and a home / away summary. |
| `custom:moonpebble-day-card` | The household's day as 24-hour strips, like HA's history graphs: where each person was and when, with a marker for now. Hover or tab through a block for place, times and duration. |
| `custom:moonpebble-activity-card` | Distance, time moving, visits or trips per day, for 7, 14 or 30 days, with totals and daily averages. Beyond 7 days it asks HA's long-term statistics for the distance sensors. |
| `custom:moonpebble-map-card` | Everyone's routes today on one map, colored per person, with stops, a legend that toggles people on and off, and a button that fits everything. |
| `custom:moonpebble-vehicle-card` | One vehicle: its icon and name, in use or parked, who is driving (or drove it last), where it is or was left, a pin on HA's map, and distance today, this month and all time. Choose the vehicle in the visual editor (it lists the vehicles that have a device), or set `vehicle:` to its device tracker or any of its sensors. |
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
