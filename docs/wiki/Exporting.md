# Getting your data out

Your history is never locked in. *My data → Export* has:

- **Daily files**: a zip with one GeoJSON per local day (`2026/2026-05-31.geojson`), for one
  person or everyone, for any date range.
- **One GeoJSON file** or **GPX** for a range.
- **Mileage log**: a CSV with one row per journey in a vehicle (date, places, distance, vehicle, seat),
  for one person. Pick the vehicle (all, one, or *Another vehicle*) and whether to keep only the
  journeys they drove. See [Vehicles](Vehicles.md#mileage-log).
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
