# Design: vehicle presence

Status: phase 1 built, 2026-12-07 (not released). Phases 2 and 3 are still a design.

## Summary

Moonpebble learns which vehicle someone is in from signals Home Assistant already has: the phone's
Bluetooth connections, the Wi-Fi network it is on, Android Auto, or any entity the user points at. The
user sets up their vehicles and says which signal means which vehicle. Moonpebble then:

- reports, live, whether each person is in a vehicle and which one (make, model, description);
- uses that as strong evidence in transport-mode detection, so a car crawling through traffic is driving,
  not cycling, and a bike ride is cycling even at car-like speeds downhill;
- tags every journey with its vehicle, so the timeline, stats and Home Assistant all know "drove the
  Highlander 12 mi" rather than only "driving";
- gives each vehicle its own Home Assistant device: who has it, where it was last parked, how far it went.

Moonpebble decides nothing about what a signal means. The user maps signals to vehicles; Moonpebble only
applies the mapping, with the timing and physics checks described below.

## Phase 1, as built

Code: `vehicles.go` (model, storage, matching, presence, attribution), `vehicles_api.go` (API and dry
run), `web/vehicles.js` (Settings → Vehicles), tests in `vehicles_test.go`. Where it differs from the
rest of this document, this section wins.

- **The user chooses what a vehicle does to a journey**, per vehicle (`influence`):
  - *set*: moving while connected is the vehicle's mode, whatever the speed suggests;
  - *prefer*: a strong lean in mode detection, which the speed can still overrule;
  - *label*: the mode is left alone; the journey only gets the vehicle.

  A vehicle with no mode can only label.
- **Kinds are presets, not rules.** Picking a kind fills in a mode and an icon the user has not chosen
  themselves. No kind has a built-in speed limit. *Ignore it above* is an optional per-vehicle number
  (the average speed of a leg) that the user sets, for example for a bike that rides on a car rack.
- **Matching is generic:** any entity, its state or any attribute, matched by *is*, *contains*, *matches
  the pattern* (regex) or *is on*. List attributes such as the Bluetooth sensor's connected devices
  match on any entry. Every rule has its own person, strength, seat, lag, grace and ignore zones.
- **Two vehicles at once:** a strong signal wins, then the one covering more of the leg, then the most
  recent. There is no built-in "car beats bike" rule. Marking the Android Auto connection strong gives
  the same result, and the user decides that.
- **Seat** comes only from the rule (*driver*, *passenger* or either). There is no household inference
  yet (*usually drives*, two people in one car).
- **Ignore zones** only affect the live "in a vehicle" status. Journeys are only ever stretches of
  movement, so a signal heard at home never reaches one anyway. There is no automatic "parked for
  10 minutes" switch-off.
- **Home Assistant:** `sensor.moonpebble_<p>_vehicle` and `binary_sensor.moonpebble_<p>_in_vehicle`,
  published once at least one vehicle exists. `moving` and the timeline entity carry `vehicle`, and
  timeline trips carry `v`. With MQTT, entities that are no longer published are removed.
- **The app:** Settings → Vehicles. It lists entities from the person's phone first, shows current
  values, and shows the values recorded over the last 10 days with how much of that time was spent
  moving. *Try it on the last 10 days* lays the rules over the saved journeys. Journeys show the
  vehicle's name in the timeline. Vehicle signals appear in the Sensors log.
- **History:** saving a rule on a new entity reads that entity's recorder history (10 days), and
  *Import recorder history* also reads every watched entity.
- **A manual mode correction** to another mode clears that leg's vehicle. Vehicle corrections are
  phase 2.
- **Deferred:** the boat-on-a-trailer water mask, vehicle devices, events, vehicle corrections, cards,
  stats, suggestions, ride-along and transit signals.

## Goals

- Set up in a few minutes from the app, without YAML, using sensors HA already has.
- Make transport-mode detection better, never worse: a wrong or stale signal must not turn a walk into a
  drive or a flight into a bike ride.
- Apply to history, not just to new fixes: a vehicle set up today also tags the last ten days (HA's
  recorder), and a rule changed later re-tags everything it touched.
- Publish the result to HA as entities and events that are easy to automate.

## Non-goals

- Reading the car itself (OBD, manufacturer cloud APIs). Where a car integration exists in HA its entities
  can be used as signals, but Moonpebble talks only to HA.
- Proving who is driving. Moonpebble can say who is probably driving and is honest when it cannot tell
  (see *Driver or passenger*).
- Fuel, charging or cost tracking (possible later, out of scope here).

## What Home Assistant gives us

Everything comes through the companion app's sensors or entities the user already has. These are what
people will actually pick, with the catches that shape the design:

| Signal | Platform | Entity (typical) | Catches |
|---|---|---|---|
| Bluetooth connection | Android | `sensor.<phone>_bluetooth_connection`, attribute *connected paired devices* | Strong. One sensor, many devices: match one entry in a list attribute, not the state (the state is a count). Connects in the driveway and stays connected a few metres away. |
| Android Auto | Android | `binary_sensor.<phone>_android_auto` (verify name) | Strong, but says "a car", not which one. Pair with another signal or use when there is only one car. |
| Car name | Android (Android Auto) | `sensor.<phone>_car_name`, manufacturer and model year in attributes | Names the car outright, but only while the HA app is opened on the car screen, and it may be empty on some cars. |
| Wi-Fi network name | Android, iOS | `sensor.<phone>_wifi_connection` / `sensor.<phone>_ssid` | Wireless Android Auto and wireless CarPlay run over the car's Wi-Fi, so the phone joins the car's network. On Android this changes almost instantly, because that connection *is* the Android Auto session: a strong signal. Wired Android Auto and wired CarPlay never touch Wi-Fi, so those users need Bluetooth, the Android Auto sensor or a helper instead. Names are not unique (two cars of one brand, a neighbour's hotspot). On iOS it only refreshes when the app runs in the background; the lag is not measured yet. |
| Wi-Fi access point | Android, iOS | `sensor.<phone>_wifi_bssid` / `sensor.<phone>_bssid` | Unique per car, so preferred over the name when both exist. Same lag as the name. |
| A helper the user drives | any | `input_boolean`, `input_select`, `input_text` | The way in for iOS CarPlay, which has no companion-app sensor: a Shortcuts automation "When CarPlay connects" sets `input_select.jb_vehicle` to "Highlander". Also anything else the user can automate. |
| A car integration | any | the car's `binary_sensor` (ignition, in use) or `device_tracker` | Belongs to the car, not to a person. Needs the person worked out by position (phase 3). |
| Motorcycle intercom, bike computer, e-bike | Android | an entry in the Bluetooth list | Same as Bluetooth, but the device may move between vehicles (one helmet, two bikes). The user decides. |
| Transit Wi-Fi | any | the Wi-Fi sensors | Train, coach and in-flight networks say how someone travels without naming a vehicle of theirs (see *Transit signals*). |

The main path, and the author's own setup, is **wireless Android Auto on Android**: the Wi-Fi network
or access point sensor names the car the moment Android Auto starts. Bluetooth is the fallback for
wired Android Auto and for cars without it.

iOS has no Bluetooth sensor and no CarPlay sensor in the companion app, so on iOS the choices are the
Wi-Fi sensors (wireless CarPlay) or a Shortcuts automation into a helper. Until someone measures how fast
the iOS Wi-Fi sensor follows CarPlay, the setup screen offers both on an iPhone, Shortcuts first, since it
fires on the connection itself.

## Concepts

- **Vehicle**: something a person travels in or on. Kind, display details, and the mode it implies.
- **Signal rule**: "when *entity* (attribute) *matches value*, *person* is in *vehicle*". A vehicle can
  have several rules (one per person's phone, or BT and Wi-Fi for the same car).
- **Raw signal**: a stored state change of an entity some rule uses. Kept like points are, so rules can be
  re-applied to history.
- **Presence interval**: a stretch of time a person was in a vehicle, worked out from raw signals and
  rules. Derived, never stored as truth; recomputed when rules change.
- **Attribution**: the vehicle given to a journey segment, from presence intervals, ride-along inference
  or the user's correction.

### Vehicle kinds

Presets only: the kind fills in the mode below unless the user picked one. Speed limits are never
filled in; the user sets one if they want it (see *Physics checks*).

| Kind | Mode it suggests |
|---|---|
| Car, SUV, truck, van, RV | `driving` |
| Motorcycle, moped, scooter | `motorcycle` |
| Bicycle, e-bike, e-scooter | `cycling` |
| Boat | `boat` |
| Something else | none (the user picks one, or the vehicle only labels) |

A kind whose mode is switched off under *Settings → Processing* can still be set up; its journeys then
get the vehicle but the mode detection leaves the mode alone. Say so on the vehicle form.

## Data model

New tables (add to `backupTables` in `backup.go` and to the migrations in `store.go`):

```sql
CREATE TABLE vehicles (
  id        INTEGER PRIMARY KEY,
  name      TEXT NOT NULL,            -- nickname, "Highlander"
  kind      TEXT NOT NULL,            -- car | truck | motorcycle | bicycle | ebike | boat | other ...
  mode      TEXT NOT NULL,            -- from the kind, or chosen for "other"
  make      TEXT NOT NULL DEFAULT '',
  model     TEXT NOT NULL DEFAULT '',
  year      INTEGER,
  color     TEXT NOT NULL DEFAULT '',
  display   TEXT NOT NULL DEFAULT '', -- template, "{year} {make} {model}"; empty = name
  icon      TEXT NOT NULL DEFAULT '', -- mdi:car-estate
  picture   TEXT NOT NULL DEFAULT '',
  ha_device TEXT NOT NULL DEFAULT '', -- linked HA device registry id, if any
  max_kmh   REAL,                     -- overrides the kind's limit
  archived  INTEGER NOT NULL DEFAULT 0, -- sold: keeps history, stops matching
  created   INTEGER NOT NULL
);

CREATE TABLE vehicle_rules (
  id         INTEGER PRIMARY KEY,
  vehicle_id INTEGER NOT NULL,
  user_id    INTEGER,                 -- person; NULL = whoever owns the entity's phone
  entity     TEXT NOT NULL,
  attribute  TEXT NOT NULL DEFAULT '', -- '' = the state
  match      TEXT NOT NULL,           -- equals | contains | on | regex
  value      TEXT NOT NULL DEFAULT '',
  strength   TEXT NOT NULL DEFAULT 'normal', -- strong | normal
  role       TEXT NOT NULL DEFAULT '', -- '' | driver | passenger: what this signal says about the seat
  lag_s      INTEGER,                 -- connect lag; NULL = default for the signal type
  grace_s    INTEGER,                 -- disconnect grace; NULL = default
  ignore_zones TEXT NOT NULL DEFAULT '', -- zone ids where the signal does not count while stationary
  enabled    INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE vehicle_signals (        -- raw state changes of entities some rule uses; not pruned
  id     INTEGER PRIMARY KEY,
  ts     INTEGER NOT NULL,
  entity TEXT NOT NULL,
  state  TEXT NOT NULL,
  attrs  TEXT NOT NULL DEFAULT ''    -- only the attributes rules can read (see Privacy)
);
CREATE INDEX vehicle_signals_entity ON vehicle_signals (entity, ts);

CREATE TABLE vehicle_overrides (      -- corrections, like mode_overrides
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL,
  start      INTEGER NOT NULL,
  end        INTEGER NOT NULL,
  vehicle_id INTEGER NOT NULL,        -- 0 = "not in a vehicle"
  role       TEXT NOT NULL DEFAULT '',
  created    INTEGER NOT NULL
);

CREATE TABLE vehicle_people (          -- who usually drives what
  vehicle_id INTEGER NOT NULL,
  user_id    INTEGER NOT NULL,
  role       TEXT NOT NULL DEFAULT 'either', -- drives | rides | either
  PRIMARY KEY (vehicle_id, user_id)
);
```

Points stay as they are: no vehicle column. Vehicles are derived like modes are, so a changed rule
re-applies cleanly. `Segment` gains `Vehicle int64`, `VehicleRole string` and `VehicleFrom string`
(`signal` | `ride_along` | `corrected`); a move `Entry` gains the vehicle of its longest attributed
segment.

## Getting the signals

### Live

`HA.listen` drops any websocket message without `"latitude"` or `_activity"` before parsing it. Add a
third pass: the message's `entity_id` is in the set of watched entities (every enabled rule's entity),
read with a cheap `bytes.Index` before the full unmarshal. Then, next to `noteHint`, a
`noteVehicleSignal(id, state)`:

1. Stores the change in `vehicle_signals` if the state or a readable attribute differs from the last one.
2. Logs it to `sensor_log` with a new kind `vehicle` (the rule it matched or stopped matching), so the
   existing *Sensors* diagnostics page shows vehicle signals beside speed and activity.
3. Updates the live presence for the person and calls `Reporter.Kick()`: the car connecting is often the
   first sign of a departure, minutes before the first moving fix.

The watched set is rebuilt when rules change, and the current state of each new entity is read from
`/api/states` so presence is right immediately, not on the next change.

### History

When a rule is added (or its entity changes), pull that entity's recorder history for the same window
`Backfill` uses, into `vehicle_signals`. *Import recorder history* also pulls every watched entity. Then
invalidate the days touched (`invalidateHistory()` and `Reporter.HistoryChanged()`), as a processing
change does now.

Imports (Google, GPX, OwnTracks) carry no vehicle signals. Their journeys only get a vehicle by
correction or ride-along.

## From signals to presence intervals

Per person and rule, walk the raw signals in time order:

1. **Match.** A state matches or not. `contains` on a list attribute (the Bluetooth sensor) looks for the
   entry; matching is case-insensitive. Bluetooth entries should match on the device address, which is
   stable, while the UI shows the name, which the phone lets the user rename.
2. **Open and close.** Matching opens an interval, not matching closes it. `unavailable` and `unknown`
   close it too, flagged *uncertain* (the phone went quiet, not "left the car").
3. **Bridge flaps.** Gaps under 2 minutes between intervals of the same vehicle are closed: Bluetooth
   drops for a few seconds, CarPlay reconnects after a call.
4. **Pad for lag.** Signals trail reality. Android Auto and CarPlay take 20–60 s to start after the car
   does, the iOS Wi-Fi sensor may take longer, and Bluetooth stays up after the engine stops. Each
   interval is stretched back by the connect lag and forward by the disconnect grace, but only into
   moving time: padding never eats into a stay. Defaults: Bluetooth / Android Auto 90 s and 60 s, Wi-Fi on
   Android 60 s and 60 s (it changes with the session itself), Wi-Fi on iOS 300 s and 120 s until
   measured, helpers 60 s and 60 s. Overridable per rule.
5. **Union per vehicle.** Several rules for the same vehicle and person merge into one interval set.
6. **Stationary does not count by itself.** A signal while stationary for more than 10 minutes says
   "sitting in the car", not travel, and inside a rule's ignore zones it says nothing at all (the car's
   hotspot reaches the kitchen, the bike computer pairs on its charger). It still counts the moment
   movement starts.

### Two vehicles at once

The same person matching two vehicles at one time (car and bike computer both connected, two cars in
the garage): a `strong` rule beats a `normal` one; then the vehicle whose interval covers more of the
moving segment; then the most recently connected. Every such conflict is logged to `sensor_log`, and the
vehicle settings show how often it happened in the last 30 days, which is how the user learns a rule is
too loose.

## Mode detection

This is where the feature pays off for driving versus cycling, and where a bad signal could do the most
damage, so the evidence is strong but bounded.

**How it enters.** `DetectSegments` gains the person's presence intervals for the trip. While building
windows, each window covered by a presence interval for a vehicle of mode *M* carries a vehicle hint,
kept apart from the phone's activity hint. In `emissions`:

- *M* gets a large boost (well above `hintBoost`: the user said so, the phone did not guess).
- The other wheeled modes (`cycling`, `driving`, `motorcycle`, `bus`, `boat`) get a penalty. Confusion
  between these is the problem being solved: a car in traffic scored as cycling, a fast descent scored as
  driving.
- `stationary` is untouched: being connected never makes someone move.
- `walking` and `running` get a small penalty for a `strong` rule (a head-unit session such as CarPlay or
  Android Auto) and none for a normal one, since Bluetooth reaches across a car park.

`vehicleContinuity` and `bikeHinted` already reason about "cycling next to a drive"; with a vehicle hint
present those passes defer to it.

### Physics checks

A vehicle signal can be true and the mode still different. The rule (decided): when the evidence
strongly says the signal is wrong, discard it for that stretch and let plain detection decide. No review
prompt, no asking. The feature is mostly about cars, and a car signal is almost never wrong in this way.
A discarded stretch is logged to `sensor_log` as *carried*, with the reason, and the journey's details
show one quiet line ("Bicycle signal ignored: 95 km/h") so a puzzling result can be explained.

- **Bike on a car rack, motorcycle on a trailer.** The phone stays on the bike computer on the motorway.
  If the user set *Ignore it above* for the bike, a leg (or a detection window) faster than that drops
  the bike. If the car's own signal is also there and marked strong, the car wins. A rack drive at town
  speeds with neither stays cycling, and is left for the user to correct.
- **Boat on a trailer (deferred, an edge case).** Boats do not go on land, so a water mask embedded like
  `tzgrid.bin` could drop a boat signal over land. Not built; *Ignore it above* covers fast tows.
- **Flying.** No road vehicle hint survives flying speeds. A car stays paired on the shuttle bus to the
  airport, then the phone is in the air: the flight must stay a flight.
- **Car on a ferry or car train.** The car is genuinely present and the mode is genuinely `boat` or
  `train`. Detection cannot tell this well; the vehicle stays, the mode follows the speed profile, and the
  correction tool fixes the rest. Called out here so nobody tries to be clever about it.

## Attribution to journeys

After detection, each moving segment gets a vehicle if a presence interval of that vehicle covers at
least half of it (or all of it, for segments under a minute) and the segment's mode fits the vehicle's
mode. Within one trip, short uncovered segments of the same mode next to an attributed one get the same
vehicle: CarPlay connecting at the first junction does not mean the first minute was in a different car.

Corrections then apply, the same way `applyModeOverrides` does: a `vehicle_overrides` range sets the
vehicle (and the mode from its kind) on segments it covers by at least half, and `vehicle_id = 0` clears
it. A mode correction to a non-wheeled mode clears the vehicle for that segment.

### Driver or passenger

Travel mode is how someone travels; `driving` stays the mode for a passenger, as it is today. The seat
is reported separately as `role`: `driver`, `passenger` or `unknown`.

- A rule can say what it implies (`role` on the rule), e.g. a helper set by the driver's own Shortcut.
- With two household members in the same vehicle at overlapping times, the one with the `strong` signal
  is the driver; failing that, the one set to *usually drives* that vehicle; failing that, `unknown`.
  CarPlay connects one phone at a time but a passenger's phone may hold Bluetooth audio, so presence alone
  never decides the seat.
- One person alone in a vehicle is the driver when they *usually drive* or *either* it, `unknown` when
  they usually ride (a child's phone paired to the family car is not driving it).

### Ride-along (built)

Each vehicle enables GPS matching by default. A nullable preference on each
vehicle/person pair overrides that default for the person receiving the inferred
assignment. Filter ineligible vehicles before resolving conflicting matches.
These settings leave direct evidence available to other riders. Vehicle and person
deletion and backup ID remapping use the existing vehicle and vehicle_people rows.

After corrections, compare unassigned driving legs with independently attributed drives on
the same local day. Only load a peer's timeline when a signal or vehicle correction overlaps.
Use the cleaned tracks before simplification and never chain inferences. Shared sources,
archived vehicles and conflicting vehicle matches are excluded.

Both legs must cover at least 1 km and overlap for at least three minutes and
80% of the longer leg. Normally, starts and ends must be within two minutes.
Compare every 15 seconds, interpolating
gaps up to 65 seconds. Require 80% of samples within 35 m, half within 18 m, and at least
500 m displacement between close matches. Missing samples count against the match.

For sparse tracking, allow up to eight minutes of difference at either end only
when the overlap lasts at least ten minutes, both drives cover at least 5 km and
the shorter distance is at least 80% of the longer one. One track must have at
least three times as many fixes as the other, with the sparse track averaging
at most one fix per 75 seconds. Compare actual sparse fixes against the denser
track, counting each minute with observations once. Require at least seven
observed minutes, 80% within 125 m and 20 seconds, three within 35 m and five
seconds spanning at least 1 km, and one within 18 m at the recorded time.
Matches must cover both outer fifths of the drive with no gap over 40% of
the overlap. Never interpolate across long gaps in either track.

Set `VehicleFrom = ride_along` and apply the vehicle's seat rules with the matching people
present. A known driver implies passenger when automatic guessing is enabled and no explicit
rule applies. Keep uncertain seats unknown. This inference leaves modes, live presence and
stored points unchanged.

### Transit signals (phase 3)

The same rule machinery without a vehicle of your own: a Wi-Fi name pattern mapped straight to a mode
(`Amtrak*` → train, a coach operator's network → bus, in-flight Wi-Fi → flying). Gives train and bus
detection the evidence it lacks today, with an optional label shown on the journey. User-defined, with a
few examples offered in the form, never matched by default.

## Live status

`PersonStatus` gains `Vehicle`, `VehicleRole`, `VehicleSince` and `InVehicle`.

- `InVehicle` turns on when a presence interval opens, before any movement, as long as the person is not
  stationary inside one of the rule's ignore zones. It turns off when the interval closes (no padding:
  live status reports what the signal says now), or after 10 stationary minutes in a vehicle that is not
  moving.
- `Moving` and `Mode` stay movement-driven. While `InVehicle` is on and the person moves, `Mode` comes
  from the vehicle unless the physics checks reject it.

## Home Assistant

### Person entities (new)

| Entity | |
|---|---|
| `sensor.moonpebble_<p>_vehicle` | The vehicle's display text, or `none`. Attributes `vehicle_id`, `name`, `kind`, `make`, `model`, `year`, `color`, `role`, `since`, `signal` (the entity and matched value), `from` (`signal` / `ride_along` / `corrected`). |
| `binary_sensor.moonpebble_<p>_in_vehicle` | On while in a vehicle, moving or not. Attribute `vehicle`. |

`travel_mode` is unchanged in shape; it just gets better. The `moving` binary sensor gains a `vehicle`
attribute.

### Vehicle device (new)

One MQTT device per vehicle, "Moonpebble Highlander", so vehicles can be put in areas and used in
long-term statistics:

| Entity | |
|---|---|
| `sensor.moonpebble_vehicle_<v>_status` | `in_use` / `parked` / `unknown` |
| `sensor.moonpebble_vehicle_<v>_driver` | who is driving, or who last drove it. Attribute `occupants` |
| `device_tracker.moonpebble_vehicle_<v>` | where it is: the occupant's position while in use, else where it was left (the end of the last attributed trip). "Where did I park?" with no hardware in the car. MQTT only; without MQTT, a sensor with `latitude`/`longitude` attributes. |
| `sensor.moonpebble_vehicle_<v>_distance_today`, `_month` | `total` with `last_reset`, as the person sensors do |
| `sensor.moonpebble_vehicle_<v>_distance` | all-time, state class `total` (not `total_increasing`: a recompute can lower it a little, for the reason given in `personEntities`) |
| `sensor.moonpebble_vehicle_<v>_last_used` | timestamp |

The all-time distance is the useful one for automations: an oil-change or tyre-rotation reminder for a
car with no connected services.

### Events (new)

- `moonpebble_vehicle_entered` / `moonpebble_vehicle_left`: live, on the presence interval opening and
  closing (after flap bridging, so a call does not fire it twice). Data: `person`, `name`, `vehicle_id`,
  `vehicle`, `kind`, `role`, `signal`, `latitude`, `longitude`.
- `moonpebble_vehicle_trip_ended`: once a journey with a vehicle is finished (when the next stay counts,
  the same moment `moonpebble_arrived` fires). Data: the above plus `from_place`, `to_place`,
  `distance` (in the user's unit), `duration_min`, `max_speed`, `started`, `ended`.

Say plainly in the docs that these are not for opening garage doors: `entered` is as fast as the
phone's sensor and no faster, and HA's own Bluetooth triggers do that job already.

### Timeline sensor and cards

Move entries in the `timeline` sensor gain `vehicle` (name, icon, kind) and `role`. The person card's
trip banner and timeline read "Driving the Highlander", the people card shows a vehicle icon. A small
`custom:moonpebble-vehicle-card` (phase 2): picture, status, driver, map pin of where it is, distance
today and this month. New strings go into all five card languages.

## The app

### Settings → Vehicles (admins)

A list of vehicles and, for each, a form:

1. **What it is.** Name, kind, make, model, year, colour, picture, icon, display template with a live
   preview. *Link a Home Assistant device* fills make, model and picture from the device registry when a
   car integration has the car (read with `CallWS("config/device_registry/list")`).
2. **Who uses it.** People with *usually drives* / *usually rides* / *either*.
3. **How Moonpebble knows.** Add a signal: pick the person, then an entity from that person's phone
   (narrowed to Bluetooth, Wi-Fi, Android Auto, car name and helpers, with *Show all entities* for the
   rest). A tick box, *This is how the phone connects to Android Auto or CarPlay*, makes the rule
   `strong`. The form shows the entity's value now and its distinct values over the last ten days, each with
   how long it held and how much of that was spent moving; clicking one makes it the match. For the
   Bluetooth list each device is a chip. Advanced: match type, strength, seat, lag, grace, ignore zones.
4. **Try it.** *Test against the last 10 days* runs the rules over stored history without saving and
   lists the journeys they would tag, the ones they would change from cycling to driving, conflicts, and
   carried stretches. This is the check that the rule means what the user thinks.

An iPhone gets a note under step 3: no Bluetooth or CarPlay sensor on iOS; use the Wi-Fi sensors for
wireless CarPlay, or a Shortcuts automation into a helper, with the steps.

### Suggestions (phase 3)

From the stored and recorder history of each phone's Bluetooth, Wi-Fi and car-name sensors, rank values
by how much of their connected time was spent in detected driving or cycling, and how many journeys they
covered: "*Ford SYNC* was connected during 14 journeys, 92% of its time moving at driving speeds. Add as
a vehicle?" Also catches the rental car and the second car nobody set up.

### Timeline and journeys

A journey shows its vehicle beside the mode ("Highlander · 12.4 mi · 24 min"), the seat when known, and
why (the signal, ride-along, or corrected). The mode picker on a segment gains a vehicle picker with the
household's vehicles, *Not in a vehicle* and *Some other vehicle*.

### Stats

A *Vehicles* breakdown: distance, time and journeys per vehicle, by month and by person. A mileage log
export (CSV: date, start and end place, distance, duration, vehicle, driver, the journey's note) under
*Exporting*, for business mileage.

## Privacy

- Only entities some rule uses are listened to and stored; other sensors pass through as today.
- For the Bluetooth sensor, store only the *connected* devices attribute, not the full paired list.
- Deleting the last rule on an entity offers to delete its stored signals.
- No license plates: there is no plate field anywhere (decided). A vehicle is described by make, model,
  year, colour and nickname only.
- Vehicles and their signal rules are configured by admins only (decided), as people are. Everyone who can open Moonpebble already sees
  everyone; vehicles do not change that.
- Deleting a person deletes their overrides and their rules (`DeleteUser`); deleting a vehicle keeps its
  history's mode but drops the vehicle from it.

## Edge cases

| Situation | What happens |
|---|---|
| Connected in the driveway for five minutes before leaving | Stationary at Home: `in_vehicle` turns on, `moving` stays off, the stay at Home ends when movement does. |
| Sitting in the parked car at a park | `in_vehicle` on, mode `stationary`; after 10 minutes `in_vehicle` turns off. |
| Car's hotspot reaches the house | Ignore zone *Home* on the rule; nothing happens until the car moves. |
| CarPlay connects a minute into the drive | Connect lag plus same-trip fill gives the whole drive the car. |
| Bluetooth drops during a call | Bridged under 2 minutes; no events. |
| Bike computer on a car rack | Car signal present: the car wins. Over 60 km/h sustained: bike hint dropped either way, logged as *carried*. |
| Boat on a trailer | Fixes over land: boat hint dropped, driving. |
| Wired Android Auto or CarPlay | No Wi-Fi change; the form points to Bluetooth, the Android Auto sensor or a helper. |
| Same helmet on two motorcycles | One rule can only name one vehicle; the user picks, or uses a second signal to tell them apart. |
| Two cars, one Wi-Fi name | Use the access point (BSSID) or Bluetooth; the form warns when a Wi-Fi name matched more than one vehicle in the test. |
| Both partners in the car, both connected | One driver by strength, then *usually drives*; else `unknown`. |
| Phone dies mid-drive | `unavailable` closes the interval as *uncertain*; the journey keeps the vehicle for what was covered and same-trip fill covers the rest. |
| Car sold | Archive the vehicle: history keeps it, nothing new matches, the HA device goes away. |
| Rental car | Not set up: driving with no vehicle, as today. Suggestions offer it. |
| Car on a ferry | Vehicle kept, mode follows speed; corrected by hand if wrong. |
| Recorder keeps fewer than ten days | History goes as far back as the recorder does, and the form says how far. |

## Changes by file

- `store.go`: tables and migrations. `backup.go`: add the new tables to `backupTables` and restore.
- New `vehicles.go`: types, store methods, rules, presence intervals, attribution, handlers.
- `ha.go`: watched-entity prefilter, `noteVehicleSignal`, history pull for watched entities.
- `sensors.go`: `vehicle` log kind.
- `modes.go`, `plausible.go`: vehicle hints in windows and emissions; physics checks; continuity defers.
- New `watergrid.go` and `watergrid.bin` (with a builder under `tools/`, like the time zone grid): the
  land/water test for boat hints.
- `segments.go`, `timeline.go`, `dayread.go`: segment and entry vehicle fields; overrides applied.
- `status.go`, `publish.go`: person fields and entities, vehicle devices, events.
- `stats.go`, `tables.go`: per-vehicle stats and mileage export.
- `users.go`: cleanup on delete.
- `web/settings.js` (Vehicles page), `web/app.js` (timeline, picker), `web/ha/moonpebble-cards.js`,
  `translations/en.yaml`.
- Docs: a *Vehicles* wiki page; the entity and event tables in `Home-Assistant.md`.

## Phases

1. **Core (built).** Vehicles, rules, raw signals, history pull, presence intervals, vehicle hints in
   mode detection with the user's speed limit, attribution, the two person entities, the Settings page
   with live values and *Try it on the last 10 days*, and the vehicle name in the timeline.
2. **Everywhere else.** Timeline display and vehicle corrections, vehicle devices (status, driver,
   location, distance), events, cards, stats and mileage export.
3. **Smarter.** Suggestions, ride-along, transit signals, linking a car integration's own tracker to
   find who is in it.

## Testing

Table tests in the style of the existing `qa_*_test.go`, with recorded fix sequences plus signal
sequences:

- stop-and-go drive scored cycling today → driving with the car connected;
- fast descent on a bike with the bike computer connected stays cycling;
- bike on a rack at motorway speed → driving, no vehicle, *carried*; with the car connected → the car;
- flight after a paired shuttle stays flying;
- CarPlay late connect, Bluetooth flap, phone going unavailable mid-trip;
- connected while parked at Home, hotspot with an ignore zone, sitting in a parked car;
- two people in one car, by strength and by *usually drives*;
- a rule edited after the fact re-tags old days and invalidates the cache;
- backup and restore keep vehicles, rules, signals and overrides.

## Decisions

- **Who configures:** admins only, as with people.
- **Main signal path:** wireless Android Auto's Wi-Fi connection on Android, which changes almost
  instantly. Wired connections use Bluetooth, the Android Auto sensor or a helper.
- **Implausible signals:** dropped for the stretch when they break a limit the user set (the vehicle's
  *Ignore it above* speed). No review prompt; the leg carries a `vehicle_note` saying why.
- **Flexible, not rigid:** the user decides what each signal means and what a vehicle does to a journey
  (set, prefer or label). Kinds only suggest a mode, and Moonpebble adds no limits of its own.
- **Boat on a trailer:** deferred as an edge case.
- **License plates:** none. No field, nothing published.

## Open questions

1. How fast does the iOS Wi-Fi sensor follow wireless CarPlay? Needs someone with an iPhone to measure;
   until then iOS defaults to the Shortcuts route and a 300 s lag on Wi-Fi rules.
2. Event names: `moonpebble_vehicle_entered` / `_left` / `_trip_ended` as proposed, unless shorter names
   are wanted.
