# Design: vehicle presence, phase 2

Status: built, 2026-12-09, with the open questions taken at their proposed defaults. Builds on phase 1 (commit `3c83860` on `vehicle-presence`), described
in [vehicle-presence.md](vehicle-presence.md) under *Phase 1, as built*.

## Summary

Phase 1 answers "which vehicle is this person in, and what does that make the journey". Phase 2 takes the
answer everywhere else:

- **2a. On the timeline:** correct a journey's vehicle by hand, see why a journey got its vehicle, and
  optionally say who usually drives what, so the seat is known when two people share a car.
- **2b. In Home Assistant:** a device per vehicle (in use or parked, who has it, where it is or was left,
  how far it went) and events for automations.
- **2c. Cards, stats and a mileage log:** vehicles on the dashboard cards, a per-vehicle breakdown in
  Stats, and a CSV mileage log.

Each step ships on its own, in this order.

## Principles

The phase 1 rule still holds: the user decides, Moonpebble applies.

- Everything new is **per vehicle and optional**: whether it gets a Home Assistant device, whether it fires
  events, and who usually drives it. A bike you only want labelled adds nothing to Home Assistant.
- **Hand corrections beat signals, and signals beat guesses.** A journey's vehicle comes from, in order:
  the user's correction, the signals and rules, filling a gap within the same trip. The seat comes from,
  in order: the correction, the rule's seat, who usually drives, unknown.
- **Nothing new is stored as truth.** Like modes, vehicles stay derived from points, signals, rules and
  corrections, so changing a rule or a correction re-applies everywhere.

---

## 2a. Timeline: corrections, detail, who usually drives

### Correcting a journey's vehicle

In the journey's detail panel, each leg already has a mode picker. A **vehicle picker** goes next to it,
and a journey-level one sits above the legs (it applies to every leg that is not walking, running or
stopped):

- *Detected* (the default: back to what the signals say)
- each vehicle that is not archived, by its *Shown as* text
- *Another vehicle* (a rental, a friend's car: a vehicle, but not one of yours)
- *Not in a vehicle*

A **seat** picker (*Driver*, *Passenger*, *Not sure*) appears once a vehicle is picked.

**Stored** like mode corrections, as a time range per person:

```sql
CREATE TABLE IF NOT EXISTS vehicle_overrides (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL,
  start      INTEGER NOT NULL,
  end        INTEGER NOT NULL,
  vehicle_id INTEGER NOT NULL, -- > 0 a vehicle, 0 not in a vehicle, -1 another vehicle
  role       TEXT    NOT NULL DEFAULT '',
  created    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS vehicle_overrides_user ON vehicle_overrides (user_id, start);
```

`SetVehicleOverride` replaces the corrections inside the range, as `SetModeOverride` does; *Detected*
only clears them. Added to `backupTables` and the restore (people and vehicles remapped as for rules), and
to `DeleteUser`. Deleting a vehicle turns its corrections into *Another vehicle*, so those journeys stay
"in a vehicle".

**Applied** in `userDay`, *before* the mode corrections:

1. `applyVehicleOverrides`: a correction covering at least half of a leg sets its vehicle and seat, and
   marks it `VehicleFrom = "corrected"`. If the vehicle decides the mode (*set*), the leg takes that mode,
   as a detected one would. *Not in a vehicle* clears the leg's vehicle and leaves its mode alone.
2. `applyModeOverrides` as today. One change: correcting the mode clears a vehicle that came from a
   signal (phase 1 behaviour), but **never a corrected one**. A passenger in the Highlander can then also
   have their mode corrected, and keep the car.

**API:** `POST /api/vehicles/override` with `{user, start, end, vehicle: <id> | 0 | -1 | "auto", role}`.
Same permissions as `POST /api/modes` (anyone who can see the person).

### Why a journey has its vehicle

`Segment` gains `VehicleFrom` (`signal`, `fill` or `corrected`) and `VehicleSignal` (the entity and the
value that matched, e.g. `sensor.pixel_8_wifi_connection = DIRECT-Highlander`). The journey row shows the
vehicle's icon and name. The detail panel shows, per leg:

- *Highlander · driver · from `sensor.pixel_8_wifi_connection` = `DIRECT-Highlander`*
- *Highlander · filled in: same trip as the next leg*
- *Highlander · you set this*
- *Gravel bike ignored: 95 km/h is above its 60 km/h* (the `VehicleNote` phase 1 already stores)

Icons: the vehicle's `mdi:` icon is for Home Assistant. The app maps the vehicle's mode to its own
icons (`car`, `bike`, `ship`, `bus`), with `car` for a vehicle that has no mode.

### Who usually drives (optional, per vehicle)

In the vehicle editor, a **People** list: each person can be set to *Usually drives*, *Usually rides* or
*Either* (the default, which changes nothing).

```sql
CREATE TABLE IF NOT EXISTS vehicle_people (
  vehicle_id INTEGER NOT NULL,
  user_id    INTEGER NOT NULL,
  role       TEXT    NOT NULL DEFAULT 'either', -- drives | rides | either
  PRIMARY KEY (vehicle_id, user_id)
);
```

The seat of a leg in a vehicle, in order:

1. a correction's seat;
2. the rule's seat (phase 1);
3. if someone else in the household was in the **same vehicle at the same time** (their presence overlaps
   the leg by half): the person whose signal is strong is the driver; if that does not settle it, the one
   who *usually drives*; if it is still a tie, unknown;
4. alone in it: *usually drives* means driver and *usually rides* means passenger; *either* stays unknown.

Step 3 needs the other people's presence. `vehicleEvidence` also loads the presence, for the same period,
of everyone else with a rule for a vehicle this person was in. With a household's handful of rules this
is cheap.

---

## 2b. Home Assistant: a device per vehicle, and events

### Options per vehicle

Two switches in the vehicle editor, both **on** by default and both up to the user:

- **Home Assistant device:** the entities below.
- **Events:** the three events below.

Columns `ha_device INTEGER NOT NULL DEFAULT 1` and `ha_events INTEGER NOT NULL DEFAULT 1` on `vehicles`
(a migration). An archived vehicle publishes nothing. Its device is removed, as deleting does.

### The device

One device per vehicle, *Moonpebble Highlander* (via the Moonpebble hub), with keys `v<id>_…`:

| Entity | |
|---|---|
| `sensor.moonpebble_vehicle_<v>_status` | `in_use` (someone's signal says they are in it), `parked`, or `unknown` (never seen). Enum |
| `sensor.moonpebble_vehicle_<v>_driver` | the person driving it now. When nobody is in it, the person who drove it last (attribute `since`). Attributes `occupants`, `seat` per occupant |
| `device_tracker.moonpebble_vehicle_<v>` | where it is: the position of whoever is in it (the driver if known) while in use; otherwise where its last journey ended. "Where did I park?" |
| `sensor.moonpebble_vehicle_<v>_distance_today`, `_distance_month` | `total` with `last_reset`, like the person sensors |
| `sensor.moonpebble_vehicle_<v>_distance` | all time, state class `total` (a recomputed day can lower it a little) |
| `sensor.moonpebble_vehicle_<v>_last_used` | timestamp: the end of its last journey, or now while in use |

The slug `<v>` comes from the vehicle's name when it is created, and is then kept (stored as `slug` on
`vehicles`), so renaming a vehicle does not rename its entities. The unique ids use the vehicle id.

**Distance counts the vehicle, not the people in it.** Two people in the same car for the same drive count
it once. Per vehicle, the attributed legs of everyone are merged by time, and overlapping legs count once
(the longer one's distance). Today's and this month's figures come from today's days plus the cached
finished days, as `monthDistance` does for people. The all-time figure adds finished months, each worked
out once and cached until history changes (`historyGen`).

**Where it was left.** The end of the last leg attributed to the vehicle, by anyone. It is found by
walking back through the cached days (up to 60), and kept in memory with the history generation it was
computed from. "In use" overrides it with the occupant's latest fix. A vehicle not used for 60 days keeps
its last known position from settings (`vehicle_last_<id>`, written whenever it changes), so a restart
does not lose it.

**MQTT device tracker.** `mqttPublisher.Publish` gains a `device_tracker` case: discovery with
`json_attributes_topic` and `source_type: gps`, and no state topic. Home Assistant then places it from
the `latitude`, `longitude` and `gps_accuracy` attributes and works out `home` / `not_home` / zone itself.
Without MQTT, the REST fallback sets `device_tracker.moonpebble_vehicle_<v>` with the same attributes. It
shows on maps, but Home Assistant does not treat it as a real tracker (the docs say so).

Removing: when a vehicle is deleted, archived, or its device switch turned off, its entities are
unpublished (MQTT), as phase 1 does for entities a person no longer has.

### Events

| Event | When | Data |
|---|---|---|
| `moonpebble_vehicle_entered` | a person's live presence in the vehicle begins | `person`, `name`, `vehicle_id`, `vehicle` (shown-as text), `kind`, `seat`, `signal`, `value`, `latitude`, `longitude` |
| `moonpebble_vehicle_left` | it ends, and has stayed ended for the flap window (2 minutes) | the above, plus `duration_min` |
| `moonpebble_vehicle_trip_ended` | a journey with this vehicle is finished: the moment `moonpebble_arrived` fires for its destination | the above, plus `from_place`, `to_place`, `distance` (in the user's unit), `distance_m`, `duration_min`, `max_speed`, `started`, `ended`, `mode` |

**No double events from a dropped connection.** The reporter keeps each person's last live vehicle.
`entered` fires on a change to a vehicle. `left` is held back: when the signal ends, the reporter schedules
a check for 2 minutes later (a `Kick` after the flap window) and fires only if the person is still out of
that vehicle. A call that drops CarPlay for 30 seconds fires nothing.

**Trip ended** reuses the arrival in `Reporter.events`: when `moonpebble_arrived` fires, the journey just
before that stay is read from today's day. If it has a vehicle with events on, the event fires with that
journey's figures. Arrival already waits for the minimum stay, so the event comes about 10 minutes after
parking. The docs say so, and say these events are not for opening garage doors.

---

## 2c. Cards, stats and the mileage log

### Dashboard cards

- **Person card:** the trip banner reads *Driving · Highlander* (from `sensor.moonpebble_<p>_vehicle`
  while moving). Timeline rows show the vehicle of each journey (the `v` that timeline items already
  carry).
- **People card:** a small vehicle icon next to anyone in a vehicle.
- **New `custom:moonpebble-vehicle-card`:** a vehicle's icon and name, status, driver or last driver, a map
  pin of where it is (Home Assistant's own map, as the map card uses), and distance today, this month and
  all time. Config: `vehicle: <device_tracker or any of its sensors>`. A visual editor lists the vehicles
  that have a device.
- **The dashboard strategy** adds a *Vehicles* view when at least one vehicle has a device.
- New strings in all five card languages.

### Stats

`Stats` gains `Vehicles []StatsVehicle` for the selected range: per vehicle, distance, moving time,
journeys, and the same split per seat (driver / passenger / unknown). Legs with *Another vehicle* count
under one *Other vehicles* row. It is worked out in `computeStats`, next to the per-mode totals, from the
same days, and goes in the stats cache with them.

The Stats page gets a *Vehicles* table under *How you moved* (only when there is something in it), with
a *Mileage log* download link per row.

### Mileage log

`GET /api/export/mileage.csv?user=&vehicle=&from=&to=&seat=` returns one row per journey (or per leg, when a
journey switched vehicles):

`date, start, end, from, to, distance_<unit>, distance_km, duration_min, vehicle, person, seat, mode, purpose`

- `from` / `to` are the place names, or the addresses, of the stays around the journey.
- `purpose` is empty, for the user to fill in a spreadsheet. Journeys have no notes today; if they get
  them, the note goes here.
- `vehicle` empty means all vehicles; `seat=driver` keeps only the journeys the person drove (what a
  business mileage claim wants).
- Linked from the Stats table, from each vehicle in Settings → Vehicles, and listed on the *Getting your
  data out* page.

---

## Changes by file

| File | 2a | 2b | 2c |
|---|---|---|---|
| `vehicles.go` | overrides, `vehicle_people`, seat resolution, `VehicleFrom` / `VehicleSignal` | `slug`, `ha_device`, `ha_events` columns | |
| `vehicles_api.go` | override endpoint; people in save / list | | |
| new `vehicle_report.go` | | vehicle states, distances, last position, events | |
| `publish.go` | | device tracker in MQTT and REST, vehicle devices, events | |
| `daycache.go` (`userDay`) | apply vehicle overrides before mode overrides | | |
| `modeoverrides.go` | keep corrected vehicles | | |
| `stats.go`, `statscache.go` | | | `Vehicles` |
| `tables.go`, `server.go` | | | mileage CSV, routes |
| `backup.go`, `users.go`, `store.go` | new tables, migrations, cleanup | | |
| `web/app.js` | pickers, leg detail, icon | | |
| `web/vehicles.js` | people list | device and events switches | mileage link |
| `web/views.js` (Stats) | | | vehicles table |
| `web/ha/moonpebble-cards.js` | | | banner, rows, vehicle card, strategy, strings |
| docs: `Vehicles.md`, `Home-Assistant.md`, `Exporting.md` | corrections, seats | device, events | cards, stats, CSV |

## Testing

- A correction sets the vehicle and seat, survives *Recalculate everything*, and beats the signal.
  *Not in a vehicle* clears it, and *Detected* brings the signal back.
- A mode correction clears a signal's vehicle but keeps a corrected one.
- Seat: rule seat, two people in one car (by strong signal, by *usually drives*, and a tie), alone with
  *usually rides*.
- Vehicle distance: two people in one car count once; legs in different cars count separately.
- Where it was left: the end of the last leg, across midnight and across days; while in use, the
  occupant's position.
- Events: entered and left once each for one drive; a 30-second dropout fires nothing; trip ended fires
  once at arrival with the journey's figures; nothing fires for a vehicle with events off.
- MQTT: the device-tracker discovery payload; entities removed on delete, archive and switch-off.
- Stats: per-vehicle totals equal the sum of their legs, and *Another vehicle* lands in *Other vehicles*.
- Mileage CSV: units, `seat=driver`, a journey that switched vehicles splits into two rows, and place names
  with commas are quoted.
- Backup and restore keep corrections and who usually drives.

## Open questions

1. **Shared drives count once** for the vehicle's distance (proposed). Or should a passenger's distance
   also add to the vehicle?
2. **Another vehicle** as a correction (proposed), or only your own vehicles plus *Not in a vehicle*?
3. **Device and events on by default** for new vehicles (proposed), or off until switched on?
4. **The vehicle card's map:** a pin only (proposed), or the last journey's route too?
5. **Mileage log rows:** per journey, split by vehicle (proposed), or per leg always?
