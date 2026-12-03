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
  (amber), with labels and popups.
- **Same bottom dock:** a range statistics pill and the replay dock. Also flash messages,
  a keyboard shortcuts dialog (`?`) and a getting-started dialog.
- **Keyboard:** `T` timeline, `L` layers, `/` search, `C` tools, `S` settings, `R` replay,
  `Space` play/pause, `←`/`→` change day, `Esc` close.

My data pages:

- **Points:** every stored fix in a table, by person, date range and source, newest first, with
  paging, selection, delete (undoable) and a *show this day on the map* button. *Export* takes the
  range out as GeoJSON or GPX.
- **Places:** *Add home*, *Add work* and *Create place* (search an address, pick a result), a
  filter, sorting and *show on map*.
- **Imports:** sortable columns, the dates each import covers, and *show on the map*.
- **Layers → Edit speed color gradient:** your own speeds and colors for speed-colored routes.
- **Navbar:** the logo and a help menu (getting started, shortcuts).
