# Imports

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
| GeoJSON | Moonpebble or Dawarich export, Overland, anything with timestamped points |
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

Everything streams, so multi-GB Takeouts are fine. **Importing the same file again is safe:** a position
is skipped when the person already has a fix at the same second from any of their sources and
within 30 m of it. The import history then shows the new row as *0 points, N already there*, and
nothing is stored twice. A file with no positions in it fails with *no positions found in this file*,
without a Retry button, since trying again cannot help.
