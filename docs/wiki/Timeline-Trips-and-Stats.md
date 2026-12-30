# Timeline, trips and stats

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

**Estimated journeys.** A phone can repeat a cached position when it reconnects. If the next fix
would require faster-than-aircraft travel, Moonpebble checks earlier copies of the same position
from that source. When an earlier fix makes the journey plausible, the timeline uses it to estimate
departure. The original readings remain available. An approximate start (≈) and **Est.** duration
indicate inferred timing, including departures inferred during a reporting gap. These times can
include waiting or taxiing. If the journey still requires an impossible speed, **Time uncertain**
appears instead. The distance remains in the day total, with no inferred speed or travel mode.

**Flights across midnight.** When GPS fixes on either side of midnight support a flight,
the departure day shows the whole estimated flight and its distance. The next day shows
“Flight continued from yesterday” with the estimated arrival time. Trips and Stats count
the distance once, on the departure day. Time shares split the moving time at midnight.
Repeated GPS positions in the air can also appear as one flight when the route and overall
speed support continuous travel. Its distance follows the recorded path, including turns.

**The calendar's shading** (Less to More) follows how much you moved, not how many points there are:
the distance between places, with each trip counting as one more kilometer, so a day of errands outweighs one
straight line and a day pottering around the house stays at the lightest shade. Roughly: under 1 km is the
lightest, then 5, 20 and 60 km. Days with nothing recorded have no shade.

- **Transport modes**:
  - Walking, running, cycling, driving, bus, train, boat, motorcycle and flying.
  - A trip can be split into parts (walk → train → walk), each drawn in its own color.
  - Activity labels from Google and Overland imports are used as hints; "in a vehicle" for most of a stretch rules
    out walking and cycling at bike speeds. A trip's top speed is never shown below its average, even when the
    phone recorded nothing for stretches of it.
  - Patchy service (a train through tunnels: a burst of fixes, minutes of nothing, a burst kilometres on) is
    read by how far the position moved, not by the bursts. A stretch never gets a mode that can't do its average
    speed (no walking at 28 mph), ground covered with nothing recorded is counted, and a trip is named for the
    mode that fits how far it went. Trips are worked out when shown, so old data is corrected without re-importing.
- **Visit review**:
  - Stops start as *suggested* unless a zone or one of your places names them.
  - A stop needs the minimum stay (10 minutes by default). A phone that reports only every few minutes (Home
    Assistant sends a position when it changes) gives a 10-minute stop two or three fixes, so a stop seen by at
    least two fixes more than 90 seconds apart counts from 4 minutes. A red light never makes two reports that far
    apart; a stop at the shop does.
  - A fast "cycling" leg that starts or ends at a stop of up to 90 minutes next to a drive is the same car, unless
    the phone said it was on a bike.
  - Tap a stop to locate it on the map. Choose the pencil beside it to edit. Use **Change place** to [correct one visit or review nearby matches](Place-Names.md#correct-a-visit).
  - The visit menu opens as a bottom sheet on a phone and a dialog on desktop. It groups place, note and review actions together. Use the chart icon beside the place name to open place stats. The three-dot **Day actions** menu beside the date lets you select visits, write a day note or add a place on the map.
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
  - Multi-day trips run from the last departure from home on the first day to the
    first return home on the last day. Morning errands before leaving and drives
    after you get back stay in your timeline and out of the trip. Moonpebble uses
    your home zone, places named Home or in the Home group, or its estimate of
    where you usually stay. If a departure or return is missing, the selected
    boundary on that side stays in effect. Single-day trips keep their selected times.
  - Open a saved trip and choose **Set vehicle for drives** under *How you moved*
    to [assign a vehicle](Vehicles.md#assign-a-vehicle-to-a-trip).
- **Stats:** per year:
  - Distance by month and a calendar of active days.
  - How you moved and where your time went.
  - Top places, countries and cities, and records.
- **Replay**:
  - A tab per day over one scrubber, with point-density bars.
  - Follow-the-marker, and 1×–10× speed.
  - Beside the time, the clock where the marker is when that is another time zone ("6:00 AM local · 6 h ahead").

- **On a phone:** the top bar becomes two rows (logo and buttons, then the pages as tabs), a trip's map sits above
  its details on one scrolling page, tables scroll sideways inside their card, and pages never scroll sideways as a whole.
  Buttons are larger on touch screens and fields don't make iOS zoom in.

- **Top speed:** the best speed held over two stretches from the positions, or the speed the phone itself reported (at two fixes in a row, or alone on a sparse track). Phones that deliver positions late can put two fixes 5 km apart 70 seconds apart; that is not a speed, so a reported reading outranks it.
