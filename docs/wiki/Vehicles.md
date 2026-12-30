# Vehicles

Tell Moonpebble which vehicles you travel in, and which Home Assistant signal means you are in each
one. Moonpebble then reports who is in which vehicle, tags each journey with it, and uses it to tell
driving from cycling. Set it up under *Settings → Vehicles* (Home Assistant administrators).

Each vehicle is a card showing whether anyone is in it, how it is detected and how the driver is decided.
*Edit* opens a window with four tabs: **Vehicle** (name, kind, make, model), **Detection** (the signals, and what
they do to a journey), **Drivers** (who is driving) and **Home Assistant** (its device, events and when it counts
as in use). Each signal and each driver rule opens in a small window of its own, so the lists stay short. The ⋮ menu
on a card has the mileage log and *Delete*.

## What counts as a signal

Any entity Home Assistant has. The usual ones come from the companion app:

| Phone | Signal | Entity |
|---|---|---|
| Android, wireless Android Auto | the car's Wi-Fi network, which the phone joins the moment Android Auto starts | `sensor.<phone>_wifi_connection` or `sensor.<phone>_wifi_bssid` |
| Android | a Bluetooth device being connected | `sensor.<phone>_bluetooth_connection`, read `connected_paired_devices` |
| Android | Android Auto running, or the car's name | the companion app's Android Auto and car sensors |
| iPhone, wireless CarPlay | the car's Wi-Fi network | `sensor.<phone>_ssid` or `sensor.<phone>_bssid` |
| Any | a helper an automation sets, for example an iOS Shortcut "When CarPlay connects" | `input_boolean`, `input_select`, `input_text` |

Wired Android Auto and wired CarPlay never change the Wi-Fi network: use Bluetooth, the Android Auto
sensor or a helper instead. The iPhone companion app has no Bluetooth or CarPlay sensor.

## Setting one up

1. **The vehicle.** Give it a name, and optionally a kind, make, model, year, colour and icon. *Shown as*
   decides how it reads everywhere, for example `{year} {make} {model}`. The kind only suggests a mode
   and an icon; change them if you like.
2. **The mode it means, and what that does to a journey:**
   - *Decides the mode*: moving while connected counts as this mode, whatever the speed suggests.
   - *Leans toward this mode*: mode detection leans strongly toward it, but the speed can still overrule
     it.
   - *Only labels the journey*: the mode is left to detection; the journey just says which vehicle.
3. **Ignore it above** (optional): a speed (the average of a leg) above which this vehicle is set aside.
   Useful for a bike whose computer stays connected on a car rack.
4. **Signals.** For each one, pick whose phone it is, the entity, and what to read: its state, or one
   of its attributes. Then say which value means this vehicle (*is*, *contains*, *matches the pattern*
   or *is on*). *Show values from the last 10 days* lists what the entity said and how much of that
   time the person was moving; the value that held while moving is usually the one you want. Click it
   to use it.
   - *This is how the phone connects to Android Auto or CarPlay* marks the signal as strong: it wins
     over a weaker signal for another vehicle, and pushes harder against walking.
   - *Seat* says whether this signal means the driver, a passenger, or either.
   - *Timing and places*: how late the signal says "connected" (lag) and how long it lingers after you
     leave (grace), plus places where it should not count while you are stopped there (the car's hotspot
     reaching the house).
5. **Check them against the last 10 days** (on the Detection tab) before saving. It shows every time the signals said someone was in
   the vehicle, and which journeys would get it or change mode.

Saving reads the last 10 days of the new signals from Home Assistant's recorder, so recent history gets
the vehicle too. Changing a rule later re-applies it to everything it touched.

## Who drives it

A phone says who is in a vehicle, not who is driving it, and every household differs: a car only one person
drives, one a grandparent without Home Assistant drives, a shared car where whoever's phone joined Android Auto
is at the wheel, a school run on weekday mornings. So Moonpebble lets you write the rules, per vehicle, under
the *Drivers* tab. For each leg, the seat is the first of these that says something:

1. a seat you set by hand on the journey;
2. the signal's own *Seat* (driver, passenger or either);
3. **your rules**, top to bottom, the first that fits;
4. Moonpebble's own guess, if you have it on: the person whose phone has the strong connection (Android Auto,
   CarPlay) drives; failing that, whoever *usually drives* it; alone in it, *usually the driver* or *usually a
   passenger*;
5. otherwise the seat stays not known, which is fine: the journey still counts for the vehicle.

A rule reads like a sentence: *When [anyone / a person] is [with or without others, alone, with someone, with
Ben, without Ben] and their phone is on [any connection, the strong connection, not the strong connection], then
they are [the driver, a passenger, not known]*, optionally only on some days or hours (a "to" earlier than the
"from" runs over midnight; the time is when the journey started, in your time zone). *Not known* stops there: no
later rule and no guess.

*Common setups* (a button on the Drivers tab) writes the rules for you:

| Household | Rules |
|---|---|
| **Only Ana drives the car** | Ana, any company: the driver. Anyone: a passenger. Ben is a passenger even when he is alone in it. |
| **Someone without Home Assistant drives it** (a grandparent, a teenager) | Anyone: a passenger. Nobody Moonpebble tracks is recorded as driving it. |
| **A car two people share, nearly always Ana at the wheel when together** | The *A shared car* setup: Ana is *usually the driver*, and anyone alone in it is the driver. Together, the guess decides: if only Ben's phone is on Android Auto or CarPlay, Ben is driving; if neither or both are, Ana is. If Ben's phone connects whether or not he is driving, set *Who usually drives it decides first*, and Ana drives whenever they are together. |
| **Shared car, Android Auto in the driver's phone** | No rules: the guess does it. |
| **Ana drives when alone; with Ben it depends** | Ana, alone: the driver. Leave the rest to the guess, or add *Ana, with Ben, strong connection: the driver*. |
| **Weekday school run is Ben's** | Ben, Monday to Friday, 07:00 to 09:00: the driver. |

*When two or more people are in it and no rule fits* picks which comes first in the guess: the strong connection and then who usually drives it (the default), or the other way round.

Turn *When no rule fits, guess* off and the rules are all there is: what they leave open stays not known. *Usually
the driver / a passenger* per person is a softer hint that only the guess uses.

On a journey, each leg's *why* line says which of these decided its seat (for example "the seat comes from your
rule 2"), so a rule that does not do what you meant is easy to find.

## Shared rides

Go to **Settings → Vehicles → Edit → Detection → GPS passenger detection**. Set the
default for this vehicle, then choose **Default**, **On** or **Off** for each person.
Existing vehicles start with detection on. To use it only for selected passengers,
turn the default off and choose **On** for those people. Select **Save** to apply
the changes to past and future drives.

**Off** prevents GPS matching from assigning that person to this vehicle. Their own
phone connections and corrections still count and can help identify other riders.
The *Drivers* tab controls how Moonpebble decides who drove once it knows who was
in the vehicle.

If one person's phone connects to a car and another phone doesn't, Moonpebble can still
recognize a shared drive. It compares driving legs of at least 1 km with at least three minutes
of overlap. The phones must stay close at the same times for most of the drive.
If one phone reports only every few minutes, Moonpebble can still recognize a drive
of at least 5 km with ten minutes of overlap. It checks recorded positions along
the route, including near the start and end. A shared destination alone is insufficient.

One person
must already have a known vehicle from a signal or a correction. If two eligible vehicles match,
Moonpebble leaves the vehicle unassigned.

A matching driver is evidence that the other person rode as a passenger. Your seat rules,
strong connections and usual drivers still matter. If the evidence is inconclusive the seat
stays unknown. Turning off automatic seat guesses still allows a vehicle match.

Look for **Likely shared ride** in the journey log. Closely following cars can sometimes
look alike. Correct the vehicle or seat on the timeline if needed. The match only affects
journey history and its reports. It doesn't turn on a live connection sensor.

## When it counts as in use

A phone can join the car's Wi-Fi in the driveway, or someone can sit in the car with the engine off. Until the
vehicle is **moving**, or the connection has held for the time you pick (default 3 minutes), it does not count as
being in it: the vehicle is not *in use* in Home Assistant, no `moonpebble_vehicle_entered` fires, and the person's
vehicle sensor says `none`. Pick it per vehicle on the *Home Assistant* tab, under *When it counts as in use*: as soon as it connects, after 1,
3, 5 or 15 minutes (or moving), or only once it is moving. A drive that did happen is never lost: journeys need
movement, so they still get their vehicle either way.

## Words

The **mode** is the vehicle (*Car*, next to *Bus* and *Train*), whoever sits where. What someone *did* depends on
the seat: in a car the driver **drove** (*Driving* while it is under way) and a passenger **rode along**
(*Riding*). When the seat is not known it reads as the driver, as it always has. In the CSV, `seat` is
`driver`, `passenger` or empty, and `mode` stays `driving`.

## Assign a vehicle to a trip

Open a saved trip and choose **Set vehicle for drives**. Pick a vehicle and
your seat. The count includes only segments marked as driving inside the
trip, even when a journey includes several modes. For multi-day trips the
same home departure and return times apply as on the trip map.

Existing manual corrections are skipped unless you check **Replace existing
manual corrections**. Apply once to the recorded drives. Changing the trip's
dates or deleting it later leaves those corrections in place. You can still
change any leg on the timeline or choose *Detected* to clear its correction.

## Correcting a journey

On a journey in the timeline, the vehicle is a link beside the mode. Click it to say what it was:

- one of your vehicles (and the seat: driver or passenger),
- *Another vehicle*, for a friend's car or a taxi that is not worth setting up,
- *Not in a vehicle*,
- *Detected*, to go back to what the signals said.

A journey that switched vehicles shows each leg separately, so you can correct one leg. Correcting the
whole journey applies to all of it. Each leg has a *Why this vehicle* line: which signal said so, what it
said, whether it was a strong one, and whether a seat came from a signal, from the others in the car or
from who usually drives.

A correction belongs to the person, is kept when you *Recalculate everything*, and beats any signal.
Correcting a journey's mode by hand to a different mode removes a vehicle that came from a signal, but
keeps one you set by hand.

## What you get

- Journeys in the timeline show the vehicle beside the mode, and the seat.
- In Home Assistant, a device per vehicle with its status, driver, location, distances and last use, and
  events when someone gets in, gets out or finishes a trip. Each can be switched off per vehicle
  (*In Home Assistant* in the editor). See [Home Assistant](Home-Assistant.md#vehicles).
- Also in Home Assistant, per person: `sensor.moonpebble_<p>_vehicle` (the vehicle, or `none`, with make,
  model, year, colour, seat, since when, and which signal said so) and
  `binary_sensor.moonpebble_<p>_in_vehicle`.
- Dashboard cards: the trip banner reads *Driving · Highlander* (or *Riding · Highlander* for a passenger), the
  people card shows who is in a vehicle, and there is a vehicle card (see [Home Assistant](Home-Assistant.md#dashboard-cards)).
- On *Stats*, a *Vehicles* table under *How you moved*: distance, time moving and journeys per vehicle,
  and as driver or passenger. Journeys in *Another vehicle* count together under *Other vehicles*.
- A **mileage log**: a CSV with one row per journey in a vehicle, for a spreadsheet or a business mileage
  claim. See below.
- *Settings → Sensors* logs every change of a signal and whether it matched.

## Vehicle stats

Open **My data → Vehicle stats** and choose a vehicle. You can also select **View stats** in
*Settings → Vehicles* or a vehicle name in *Stats → Vehicles*.
The report follows the person selected in Moonpebble. Choose a year, select a month or **Full year**,
and filter by driver or passenger. All seats includes journeys where the seat is unknown.
When opening from My data, All time or Settings, the report starts with the year of that person's latest point.

The report shows distance, time, active days, and average and longest leg distances.
A change of vehicle or seat splits a journey into legs, so the leg count can exceed the journey
count on Stats. Select a leg to open that day on the timeline. **Download CSV** uses the same filters.

## Mileage log

A CSV of journeys in vehicles, one row each (a journey that switched vehicles gives one row per vehicle):

`date, start, end, from, to, distance_<unit>, distance_km, duration_min, vehicle, person, seat, mode, purpose`

`from` and `to` are the names (or addresses) of the places either side of the journey. `purpose` is empty,
for you to fill in. Distances are in your unit, and in kilometres as well. Text that a spreadsheet could
mistake for a formula is made safe, and the file opens correctly in Excel, accents included.

Get it from:

- *Stats → Vehicles*, with a *Mileage log* link on each row (for the dates on the page),
- the vehicle's card in *Settings → Vehicles* (all of it),
- *My data → Export*, where you pick the person, the vehicle, the seat and the dates,
- or `GET /api/export/mileage.csv?user=&vehicle=&seat=&from=&to=`. `vehicle` is an id, `other` or empty
  for all; `seat=driver` keeps only the journeys the person drove, which is what a mileage claim wants.

Archiving a vehicle keeps it on past journeys and stops detecting it. Deleting one turns its journeys
into *Another vehicle*.
