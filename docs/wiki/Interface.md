# Interface

The map and timeline:

- **Same styling:** the dark and light themes, the navbar, and the
  date bar (start, end, Search, Today, Last 7 days, Last month).
- **Same map:** MapLibre GL 6.16 with Protomaps styles and default vector
  tiles. Routes are drawn in indigo with a white casing.
- **Same controls:** the icon rail at the left opens Timeline, Layers and Search in a panel
  beside it, so the rail never moves. *Tools* (Edit points, Create place, Replay, Zoom to data,
  Import, Shortcuts) is a menu that flies out from the rail, and Replay has its own button. Layer tiles show
  Animated previews on hover.
- **Same timeline panel:**
  - Left side: the calendar heatmap, the Filter section, visit search and place tags.
  - The day itself: header, VISITS / TRACKS / DISTANCE / MOVING rollup, mode chips and
    the moving-vs-stationary bar.
  - Visit rows and journey legs on a rail. Legs grow with their duration and expand to a
    track card.
- **Visits on the map:** circles color-coded as named (green), address (blue) or unknown
  (amber), with labels and popups. They are the *Visits* layer tile, off by default (the timeline already
  lists the stops); turn it on in Layers, and editing points always shows them. A place visited several times
  in the period is labeled once.
- **Same bottom dock:** a range statistics pill and the replay dock. Also flash messages,
  a keyboard shortcuts dialog (`?`) and a getting-started dialog.
- **Keyboard:** `T` timeline, `L` layers, `/` search, `C` tools, `S` settings, `R` replay,
  `Space` play/pause, `←`/`→` change day, `Delete` delete the selected points while editing, `Esc` close
  (an open menu first, then the panel). `?` opens the shortcuts on every page; the rest work on the map.
  A focused button, link or checkbox keeps `Space` and `Enter` for itself.
- **Phones:** the date bar at the top has back and forward arrows beside the date, and **Now**. The
  timeline is a pull-up sheet in two heights: half (the stops, with the map above) and full. Full takes
  over the screen under the top bar, carrying the same date bar, a chevron to fold back to half, and the
  day's tools (select, note, add a place). Tap a stop to select it, then the pencil on it to edit;
  when editing points, drag a point with a finger to move it. Map attribution folds
  into the ⓘ, which tucks behind the half timeline.
- **Computers:** one layout: the Replay bar runs along the foot of the map, always, beside the side card.

My data pages:

- **Points:** every stored fix in a table, by person, date range and source, newest first, with
  paging, selection, delete (undoable) and a *show this day on the map* button. *Export* takes the
  range out as GeoJSON or GPX.
- **Places:** *Add home*, *Add work* and *Create place* (search an address, pick a result), a
  filter, sorting and *show on map*.
- **Vehicle stats** shows monthly mileage and a journey log for the selected person. Select a month
  on the chart to filter the log, then select a journey to open its timeline.
- **Imports:** sortable columns, the dates each import covers, and *show on the map*.
- **Layers → Edit speed color gradient:** your own speeds and colors for speed-colored routes.
- **Navbar:** the logo and a help menu (getting started, shortcuts).

## Correcting the map

Choose **Tools → Create place**, then tap the location. **Cancel** or **Esc** stops placement. You can also tap a GPS point and choose **Add place here**. In a visit’s **Change place → Map view**, select a numbered pin or tap an empty spot to create a shared place. Saving the place creates it immediately. Save the visit to link it. A manual place assignment confirms the visit automatically.

Choose **Tools → Edit points**. Hover over a dot to see its time or the number of overlapping points. Tap a stack to choose a point by date, time (including seconds) and ID. If you drag a stack, choose which point to move before confirming. Drag a dot to preview a move, then choose **Save point** to apply it or **Cancel** to discard it. Tap a dot to edit coordinates and the date and time in your device’s time zone. A timestamp must be unique for its source. Moving a point across midnight can move it to another day. Use **Undo** to revert a change.

Original fixes from point edits and deletions remain in the local database and full backups beyond the undo history. Ordinary track exports use the edited history.
