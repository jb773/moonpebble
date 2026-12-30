# Place names

## Correct a visit

Choose the pencil beside a stop, then **Change place**. Typing searches
saved places, Home Assistant zones and the selected person’s previous visits.
**Previously visited** shows the selected person’s visits. **Visit name · all
people** lets you reuse a name typed in another profile’s correction. These
names have no map pin or distance. Choosing one copies only the name. Each
person’s corrections, visit counts and time spent stay separate. Choose **Saved place** to keep a link to a shared place.

An exact name with one saved match selects that place. Choose **Use “…” as
the visit name** for a label without a link. If several saved places have the
same name, use the distance or map to choose the right one.

Stats lists manually saved places and visit names outside the top 20 below
the ranking. Saved places with no visits in the selected period show zero
and do not increase the visited-place total.

With address lookup enabled, the configured service also receives the recorded coordinates and
search text. Photon searches as you type and recognizes common categories
such as café, pharmacy and supermarket. With Nominatim, press **Search online**.
Results depend on the provider’s coverage and may include distant matches.

**Map view** marks the recorded stop in red and shows numbered candidates.
On desktop, the map and place suggestions appear side by side.
Choose a pin or a list item, then save. A saved place or zone stays linked
after a rename. Online listings and typed names only label the selected
visits. You can still search local places and type names offline.

**This visit only** is selected each time. For example, if a café visit
appears as the bakery next door, choose the café and save. The bakery keeps
its name and radius. To undo a correction, choose **Use automatic match** and save.

For repeated mistakes, expand **Apply to other visits** and choose **Also correct nearby visits**. The radius
starts at 75 m (246 ft). Set it between 10 m and 5 km in your display units.
Distance is measured from this stop. The list includes only this person's
visits with the same original place, zone or resolved address. Other manual
corrections and unknown addresses are excluded. Search older dates to load
earlier matches in 60-day batches. Uncheck any genuine bakery visits before
saving. Only checked matches and the original visit change.

To change future matching for everyone, use **Edit saved place** to adjust
the shared radius. Location points are unchanged in either case.

## Automatic names

A stop without a correction gets the first name that fits:

1. A **Home Assistant zone** it is inside (Home, Work, …).
2. A **place** you named with **Save or join place** or in My data → Places. Google Timeline imports add "Home" and "Work", Semantic Location History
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

**Change place** suggests places within 500 metres of the recorded stop, putting frequently visited places first. Type a name to search farther away.

Manage Home Assistant zones directly in Home Assistant. The visit editor hides **Delete place** for zones and for same-named saved places centred inside those zones.
