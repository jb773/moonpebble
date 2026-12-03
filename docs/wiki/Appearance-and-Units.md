# Appearance and units

**Theme.** *Settings → General → Appearance → Theme* is *Match Home Assistant* (the default), *Light* or
*Dark*. Opened from Home Assistant's sidebar, Moonpebble reads the colors Home Assistant has applied to its
own page and follows it live: switch Home Assistant between light and dark, or let a theme change with the
time of day, and Moonpebble changes with it. If it isn't open inside Home Assistant (a direct link on port
3581, say), it follows your system's light or dark setting. *Map follows the theme* (on by default) also
switches the map between its Light and Dark styles; a Custom style is left alone. The button in the navbar cycles
Match Home Assistant (split sun and moon), Light (sun) and Dark (moon).

**Typeface.** The same card offers ten typefaces: Figtree (the default), Inter, Roboto (the one Home
Assistant itself uses), the system font, Manrope, DM Sans, Plus Jakarta Sans, Outfit, IBM Plex Sans and
Atkinson Hyperlegible (designed for readability). The files are bundled (`web/fonts`, SIL Open Font
License), so nothing comes from the internet, and the browser only downloads the one in use. It is a
per-browser choice.

*Hide the Moonpebble branding* (an administrator's switch, for everyone) removes the logo, the name and the
version number, and renames the browser tab to "Location history", so the page looks like part of
Home Assistant. The map's own credit for OpenStreetMap and Protomaps stays, because their licenses require it.

## Units

Miles or kilometers is one choice and it applies everywhere, whatever country the data is from:
distances, speeds (mph or km/h, including the speed colors and their legend), short lengths
(feet or meters for place radii, GPS accuracy, altitude and the visit radius), the map scale, the
Home Assistant sensors and the dashboard cards. The default is **Automatic**: Home Assistant's own
unit system, or, if it isn't reachable, miles in US time zones and kilometers elsewhere. Pick
Kilometers or Miles for everyone in *Settings → Services*, or for one browser in
*Settings → General*. The speed gradient keeps a separate set of stops for each unit, so the
mph defaults are round (10, 20, 40, 60, 120) and switching never turns 30 km/h into 30 mph.
Addresses are the opposite: they are written the way the country they are in writes them.
