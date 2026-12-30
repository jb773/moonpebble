# Settings

The gear in the navbar opens *Settings*, (the parts that apply here):

- **General**: time zone (everyone), date format (several US styles among them), time format, first
  day of the week, distance unit, trip suggestions on or off, and **Appearance**: the typeface and
  *Hide the Moonpebble branding*.
- **Data processing**: visit radius, minimum duration and minimum points, merge gap, GPS noise
  filtering (impossible jumps, inaccurate points and their threshold), minimum minutes in a city for
  Stats, which transport modes may be guessed, track gaps, and a *Recalculate everything* button.
  They apply to the whole install and the whole history at once.
- **Home Assistant**: the connection, importing recorder history, adding the dashboard, what to record,
  publishing sensors, and zones (group them or ignore them). Everything about Home Assistant is on this one page.
- **Services**: address lookup, base map tiles, the default distance unit and the daily-file copy.
  Only administrators can change the Home Assistant and Services settings.
- **Sensors**: what each person's phone sends Home Assistant besides its position (the speed on its
  device tracker and its activity sensor) and what each stored fix ended up carrying, with hints when a
  sensor is missing. Pick a period and a person; the log can be filtered by kind and downloaded as JSON.

The map's *Layers* panel has the look, under the layer tiles: map style including **Custom** with the 17
color themes and per-color pickers, globe view, route colors, base-map layer switches, point-of-interest
categories, live mode, and *Reset to defaults*. *Settings → General → Basemap source* takes your own base
map URL (vector, raster or a style URL) with *Fill gaps with the default basemap*, and the distance unit is
there too. These are remembered by the browser.

The first day of the week, date and time formats, font and other display preferences stay in
this browser across app updates. Use the same site address and browser profile. Clearing site
data or switching between Home Assistant and a direct address can bring back the defaults.

Not here, because the features are out: e-mail digests, language, family sharing,
Immich/PhotoPrism/Teslamate/AirTrail, webhooks, two-factor, API keys, and the fog of war.
