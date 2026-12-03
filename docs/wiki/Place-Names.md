# Place names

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

## Naming places

From Stats (the pencil on *Top places*), the timeline's ✎ on a visit, and My data → Places, one dialog
names a spot, edits a saved place (name and radius) or says **"this is the same place as…"**: an
address that keeps showing up next to your home can be added to Home under its name, or Home can be
widened to cover it. Either way stats and the timeline count it as one place.
