// Moonpebble UI: a port of Dawarich's MapLibre map + timeline to plain JS.
// No build step. Every URL is relative so it works under HA ingress.
import * as maplibregl from "./vendor/maplibre-gl.mjs"
import {
  $, $$, esc, api, store, storageError, toast, PREF_DEFAULTS, icon, S, currentUser, userParam, fmt, setupFormatters,
  hm, ymdOf, utcDate, addDays, durShort, dist, speed, unit, toLocalInput, dayBounds, zonedDate, hmInput, minutesOfDay, attempt, pointSpeed, loader, avatar, haversine,
  applyChrome, localChip, localNote, groupColor, MODES, mode, modeFor, modeVar, modeColor, isMi, speedUnit, kmhToUnit, len, altitude, lenFromM, lenToM,
} from "./util.js"
import { initHAStatus, paintHAIcon } from "./hastatus.js"
import { changeVisit } from "./corrections.js"
import { openPlaceEditor } from "./placeedit.js"
import { renderData } from "./data.js"
import { createReplay } from "./replay.js"
import { renderTrips, renderStats, leaveViews } from "./views.js"
import { renderPlace } from "./placepage.js"
import { renderSettingsPage } from "./settings.js"
import { vehicleChoices } from "./vehicles.js"
import { noteDialog } from "./notes.js"
import { initTheme, setThemeMode, themeMode, DARK } from "./theme.js"
import { getMapStyle, POI_GROUPS } from "./basemap/style_manager.js"
import { loadThemeTokens, extendTokens } from "./basemap/theme_loader.js"
import AirDatepicker from "./vendor/air-datepicker.js"

// ---------------------------------------------------------------- map state
const DEFAULT_SETTINGS = { width: 3, opacity: 1, splitMin: 60, splitMidnight: false, color: "#6366f1", speedColors: false, speedStops: null, speedStopsMi: null, groupsOff: [], globe: false, tiles: "", tilesFallback: false, poiOff: [], customTheme: null, live: true, basemap: {} }
const DEFAULT_LAYERS = { routes: true, points: false, heatmap: true, visits: false, places: true }
if (!store.get("layers_v6", false)) {
  store.set("layers", { ...store.get("layers", {}), heatmap: true })
  store.set("layers_v6", true)
}
// The Visits switch used to do nothing outside point editing, so it was on for everyone. Now that it draws the
// day's stops, it starts off, and the map looks as it did until it is switched on.
if (!store.get("layers_v7", false)) {
  store.set("layers", { ...store.get("layers", {}), visits: false })
  store.set("layers_v7", true)
}
Object.assign(S, {
  start: null,
  end: null,
  points: [], // [[ts, lat, lon], ...] for the period
  tracks: null, // [{start, end, mode, coords, lead_ts?}] journeys of the period (api/tracks)
  panel: null,
  day: null, // "YYYY-MM-DD" selected in the timeline
  calMonth: null,
  dayData: null,
  zones: [],
  selectedVisit: null,
  selecting: false, // timeline selection mode (merge / bulk review)
  editing: false, // map point editing
  selectedPoints: new Set(),
  style: store.get("style", "light"),
  layers: { ...DEFAULT_LAYERS, ...store.get("layers", {}) },
  settings: { ...DEFAULT_SETTINGS, ...store.get("settings", {}) },
})

const visitStatus = (e) => e.status || (e.place ? "confirmed" : "suggested")
const visitKind = (e) => (e.place ? "named" : e.address ? "address" : "unknown")
const visitName = (e) => e.place || e.address?.label || "Unknown place"

// ---------------------------------------------------------------- basemap
const TILE_ATTRIBUTION = '<a href="https://github.com/protomaps/basemaps">Protomaps</a> © <a href="https://openstreetmap.org">OpenStreetMap</a>'
const STYLES = ["light", "dark", "white", "black", "grayscale"]
// Which style layers each "base map layers" switch controls (from Dawarich).
const TILE_LAYER_CATEGORIES = {
  roads: ["roads_runway", "roads_taxiway", "roads_tunnels_other_casing", "roads_tunnels_minor_casing", "roads_tunnels_link_casing", "roads_tunnels_major_casing", "roads_tunnels_highway_casing", "roads_tunnels_other", "roads_tunnels_minor", "roads_tunnels_link", "roads_tunnels_major", "roads_tunnels_highway", "roads_pier", "roads_minor_service_casing", "roads_minor_casing", "roads_link_casing", "roads_major_casing_late", "roads_highway_casing_late", "roads_other", "roads_link", "roads_minor_service", "roads_minor", "roads_major_casing_early", "roads_major", "roads_highway_casing_early", "roads_highway", "roads_bridges_other_casing", "roads_bridges_link_casing", "roads_bridges_minor_casing", "roads_bridges_major_casing", "roads_bridges_other", "roads_bridges_minor", "roads_bridges_link", "roads_bridges_major", "roads_bridges_highway_casing", "roads_bridges_highway", "roads_oneway"],
  road_labels: ["roads_labels_minor", "roads_labels_major", "roads_shields"],
  rail: ["roads_rail"],
  buildings: ["buildings"],
  address_labels: ["address_label"],
  pois: ["pois"],
  place_labels: ["places_subplace", "places_region", "places_locality", "places_country"],
  water_labels: ["water_waterway_label", "water_label_ocean", "water_label_lakes"],
  water: ["water", "water_stream", "water_river"],
  landuse: ["landuse_park", "landuse_urban_green", "landuse_hospital", "landuse_industrial", "landuse_school", "landuse_beach", "landuse_zoo", "landuse_aerodrome", "landuse_runway", "landuse_pedestrian", "landuse_pier"],
  boundaries: ["boundaries_country", "boundaries"],
}
const BASEMAP_LABELS = [
  ["roads", "Roads", "Streets, highways and paths"], ["road_labels", "Road labels", "Street names and route shields"],
  ["rail", "Railways", "Train tracks and rail lines"], ["buildings", "Buildings", "Building footprints"],
  ["address_labels", "Address labels", "Building numbers at high zoom"], ["pois", "Points of interest", "Shops, cafés, stations…"],
  ["place_labels", "Place names", "Cities, neighborhoods, regions, countries"], ["water_labels", "Water labels", "Ocean, lake and river names"],
  ["water", "Water", "Oceans, lakes, rivers and streams"], ["landuse", "Land use", "Parks, schools, hospitals, airports"],
  ["boundaries", "Boundaries", "Country and administrative borders"],
]

let map, scaleCtl
const styleCache = {}
const tileURL = () => S.settings.tiles || S.cfg.tile_url

// The style comes from the same builder Dawarich uses: the built-in styles, a
// custom color theme, your own tiles (vector, raster or a style URL), the
// default basemap behind them, and the layer and point-of-interest switches.
async function buildStyle(name) {
  const st = S.settings
  const hidden = Object.entries(st.basemap).filter(([, v]) => v === false).map(([k]) => k)
  if (name === "custom" && !st.customTheme) name = "light"
  return getMapStyle(name, {
    vectorTilesUrl: tileURL(), defaultTilesUrl: S.cfg.tile_url, tilesFallback: st.tilesFallback,
    hiddenTileCategories: hidden, disabledPoiGroups: st.poiOff || [], customTheme: st.customTheme,
  })
}
// Whether the basemap is dark decides the map's label and control colors.
function styleIsDark(name = S.style) {
  if (name === "custom") {
    const bg = S.settings.customTheme?.tokens?.bg || "#ffffff"
    const n = parseInt(bg.slice(1), 16)
    return (0.299 * (n >> 16) + 0.587 * ((n >> 8) & 255) + 0.114 * (n & 255)) < 110
  }
  return name === "dark" || name === "black"
}

async function initMap() {
  map = new maplibregl.Map({
    container: "map",
    style: await buildStyle(S.style),
    center: [10, 50],
    zoom: 3,
    attributionControl: false,
  })
  map.addControl(new maplibregl.NavigationControl({ visualizePitch: true }), "top-right")
  scaleCtl = new maplibregl.ScaleControl({ unit: unitForScale() })
  map.addControl(scaleCtl, "bottom-left")
  map.addControl(new maplibregl.AttributionControl({ compact: true }), "bottom-right")
  map.on("style.load", () => {
    if (S.settings.globe) map.setProjection?.({ type: "globe" })
    addAppLayers()
  })
  await new Promise((res) => map.once("load", res))
  $("#map").classList.toggle("map-dark", styleIsDark())
  // The attribution starts folded on a phone: open, it covers the map (and the replay marker) at the bottom.
  // (MapLibre opens it when it first goes compact, once the map has settled, so it is folded after that.)
  if (matchMedia("(max-width: 768px)").matches) map.once("idle", () => { const a = $("#map .maplibregl-ctrl-attrib"); a?.classList.remove("maplibregl-compact-show"); a?.removeAttribute("open") })
}
// Everything on the map side that shows a length or a speed, after the unit changed.
function unitChanged() {
  scaleCtl?.setUnit(unitForScale())
  updateRangeStats()
  if (S.dayData) renderDay(S.dayData)
  const legend = $("#speed-legend")
  if (legend) legend.innerHTML = speedLegend()
  const rows = $("#speed-rows")
  if (rows) rows.innerHTML = speedRows()
  if (S.settings.speedColors) drawPeriod(false)
}
document.addEventListener("unit:changed", unitChanged)
// Settings → General holds the custom basemap source; the style reloads from it.
document.addEventListener("map:basemap", (e) => { if (saveSettings(e.detail)) toast("Saved", "success"); reloadStyle() })
const unitForScale = () => ((S.unit || S.cfg.distance_unit) === "mi" ? "imperial" : "metric")

async function reloadStyle(name) {
  if (name !== undefined) {
    S.style = name
    if (!store.set("style", name)) storageError()
  } else name = S.style
  map.setStyle(await buildStyle(name), { diff: false })
  $("#map").classList.toggle("map-dark", styleIsDark(name))
}

const EMPTY = { type: "FeatureCollection", features: [] }
const HEATMAP_PAINT = {
  "heatmap-weight": 0.2,
  "heatmap-intensity": ["interpolate", ["linear"], ["zoom"], 0, 0.5, 10, 1, 15, 1.5, 20, 2, 22, 2],
  "heatmap-color": ["interpolate", ["linear"], ["heatmap-density"], 0, "rgba(0,0,255,0)", 0.4, "rgb(0,0,255)", 0.6, "rgb(0,255,255)", 0.7, "rgb(0,255,0)", 0.8, "rgb(255,255,0)", 1, "rgb(255,0,0)"],
  "heatmap-radius": ["interpolate", ["exponential", 1.5], ["zoom"], 10, 8, 13, 15, 15, 25, 20, 50],
  "heatmap-opacity": ["interpolate", ["linear"], ["zoom"], 0, 0.3, 10, 0.6, 15, 0.6],
}
function addAppLayers() {
  const st = S.settings
  ;["places", "routes", "speed-routes", "points", "leg-hover", "seg-hl", "leg-points", "visits", "replay", "replay-trail", "search-hit", "drag-point", "now"].forEach((id) => {
    if (!map.getSource(id)) map.addSource(id, { type: "geojson", data: EMPTY })
  })
  if (!map.getSource("sel")) map.addSource("sel", { type: "geojson", data: EMPTY, lineMetrics: true })
  const round = { "line-cap": "round", "line-join": "round" }
  map.addLayer({ id: "places-fill", type: "fill", source: "places", paint: { "fill-color": ["get", "color"], "fill-opacity": 0.1 } })
  map.addLayer({ id: "places-line", type: "line", source: "places", paint: { "line-color": ["get", "color"], "line-width": 1.5, "line-opacity": 0.7, "line-dasharray": [2, 2] } })
  map.addLayer({
    id: "places-label", type: "symbol", source: "places", minzoom: 12,
    layout: { "text-field": ["get", "name"], "text-font": ["Noto Sans Medium"], "text-size": 11, "text-offset": [0, 0], "text-allow-overlap": false },
    paint: { "text-color": ["get", "color"], "text-halo-color": "#ffffff", "text-halo-width": 1.5 },
  })
  // Tracks in one color, 3 px, as Dawarich's tracks-mvt layer.
  map.addLayer({ id: "routes", type: "line", source: "routes", layout: round, paint: { "line-color": st.color, "line-width": st.width, "line-opacity": st.opacity } })
  map.addLayer({ id: "speed-routes", type: "line", source: "speed-routes", layout: round, paint: { "line-color": ["get", "color"], "line-width": st.width, "line-opacity": st.opacity } })
  // Heatmap over the tracks, as Dawarich's points layer (heatmap_layer.js).
  map.addLayer({ id: "heatmap", type: "heatmap", source: "points", paint: HEATMAP_PAINT })
  // The stretch in focus while the rest is dimmed (row hover, a day of a period).
  map.addLayer({ id: "leg-hover", type: "line", source: "leg-hover", layout: round, paint: { "line-color": st.color, "line-width": st.width, "line-opacity": 1 } })
  // A selected track: white border and a flowing gradient (tracks_layer.js).
  map.addLayer({ id: "sel-border", type: "line", source: "sel", layout: round, paint: { "line-color": "#ffffff", "line-width": 10, "line-opacity": 0.9 } })
  map.addLayer({ id: "sel-flow", type: "line", source: "sel", layout: round, paint: { "line-width": 6, "line-gradient": ["interpolate", ["linear"], ["line-progress"], 0, st.color, 1, st.color] } })
  map.addLayer({ id: "seg-hl", type: "line", source: "seg-hl", layout: round, paint: { "line-color": ["get", "color"], "line-width": 6 } })
  map.addLayer({ id: "leg-points", type: "circle", source: "leg-points", paint: { "circle-radius": 4, "circle-color": "#ffffff", "circle-stroke-color": st.color, "circle-stroke-width": 2 } })
  map.addLayer({
    id: "points", type: "circle", source: "points",
    paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 8, 2, 16, 5], "circle-color": pointColor(), "circle-stroke-color": ["case", ["==", ["get", "held"], ""], "#fff", "#64748b"], "circle-stroke-width": 1 },
  })
  map.addLayer({ id: "points-selected", type: "circle", source: "points", filter: ["in", ["get", "id"], ["literal", []]], paint: { "circle-radius": ["interpolate", ["linear"], ["zoom"], 8, 4, 16, 8], "circle-color": "#ef4444", "circle-stroke-color": "#fff", "circle-stroke-width": 2 } })
  map.addLayer({ id: "drag-point", type: "circle", source: "drag-point", paint: { "circle-radius": 8, "circle-color": "#f59e0b", "circle-stroke-color": "#fff", "circle-stroke-width": 3 } })
  map.addLayer({ id: "replay-trail", type: "line", source: "replay-trail", layout: round, paint: { "line-color": "#f97316", "line-width": st.width + 1 } })
  map.addLayer({ id: "visits-halo", type: "circle", source: "visits", filter: ["==", ["get", "idx"], -1], paint: { "circle-radius": 20, "circle-color": "transparent", "circle-stroke-color": "#22c55e", "circle-stroke-width": 4, "circle-stroke-opacity": 0.4 } })
  map.addLayer({ id: "visits", type: "circle", source: "visits", paint: { "circle-radius": 12, "circle-color": visitMarkerColor(), "circle-stroke-width": 2, "circle-stroke-color": "#ffffff", "circle-opacity": 0.9 } })
  map.addLayer({ id: "search-hit", type: "circle", source: "search-hit", paint: { "circle-radius": 9, "circle-color": "#ef4444", "circle-stroke-color": "#fff", "circle-stroke-width": 3 } })
  // Replay marker: orange with a soft pulse ring (replay_marker_layer.js).
  map.addLayer({ id: "replay-pulse", type: "circle", source: "replay", paint: { "circle-color": "#f97316", "circle-radius": ["interpolate", ["linear"], ["zoom"], 0, 10, 20, 50], "circle-opacity": 0.3 } })
  map.addLayer({ id: "replay", type: "circle", source: "replay", paint: { "circle-color": "#f97316", "circle-radius": ["interpolate", ["linear"], ["zoom"], 0, 8, 20, 24], "circle-stroke-width": 3, "circle-stroke-color": "#ffffff" } })
  // "You are here": the newest fix, blue so it is never mistaken for the orange replay marker.
  map.addLayer({ id: "now-pulse", type: "circle", source: "now", paint: { "circle-color": "#3b82f6", "circle-radius": ["interpolate", ["linear"], ["zoom"], 0, 12, 20, 40], "circle-opacity": 0.25 } })
  map.addLayer({ id: "now", type: "circle", source: "now", paint: { "circle-color": "#3b82f6", "circle-radius": ["interpolate", ["linear"], ["zoom"], 0, 6, 20, 14], "circle-stroke-width": 3, "circle-stroke-color": "#ffffff" } })
  drawPlaces()
  drawPeriod(false)
  drawDayOnMap(false)
  applyLayerVisibility()
  drawLive()
  replay.redraw() // a new style starts with empty sources: the replay marker is put back
}

// One neutral color for every visit (marker_theme.js's --visit-marker).
const visitMarkerColor = () => getComputedStyle(document.documentElement).getPropertyValue("--visit-marker").trim() || "#38bdf8"
function setData(id, data) { map?.getSource(id)?.setData(data) }

function applyLayerVisibility() {
  if (!map?.getLayer("routes")) return
  const L = S.layers, sc = S.settings.speedColors
  const vis = (id, on) => map.getLayer(id) && map.setLayoutProperty(id, "visibility", on ? "visible" : "none")
  vis("routes", L.routes && !sc); vis("leg-hover", L.routes); vis("speed-routes", L.routes && sc)
  vis("points", L.points || S.editing); vis("points-selected", S.editing); vis("heatmap", L.heatmap)
  vis("visits", L.visits || S.editing); vis("visits-halo", L.visits || S.editing)
  ;["places-fill", "places-line", "places-label"].forEach((id) => vis(id, L.places))
  // A label hidden as a repeat of a nearby one with the same name stays hidden.
  labels.forEach((m) => (m.getElement().style.display = (L.visits || S.editing) && !m.getElement().dataset.dup ? "" : "none"))
}

function applyRouteStyle() {
  if (!map?.getLayer("routes")) return
  const st = S.settings
  map.setPaintProperty("routes", "line-color", st.color)
  ;["routes", "speed-routes"].forEach((id) => {
    map.setPaintProperty(id, "line-width", st.width)
    map.setPaintProperty(id, "line-opacity", st.opacity)
  })
  map.setPaintProperty("leg-hover", "line-color", st.color)
  map.setPaintProperty("leg-hover", "line-width", st.width)
  map.setPaintProperty("points", "circle-color", pointColor())
}
// A dot Home Assistant counts as at a place only because its accuracy reaches it is drawn pale: it never meant leaving.
function pointColor() { return ["case", ["==", ["get", "held"], ""], S.settings.color, "#cbd5e1"] }

function circlePolygon(lat, lon, r, n = 48) {
  const coords = []
  for (let i = 0; i <= n; i++) {
    const a = (i / n) * 2 * Math.PI
    coords.push([lon + (r / (111320 * Math.cos((lat * Math.PI) / 180))) * Math.sin(a), lat + (r / 111320) * Math.cos(a)])
  }
  return coords
}
function drawPlaces() {
  setData("places", {
    type: "FeatureCollection",
    features: S.zones.filter((z) => !(z.group && (S.settings.groupsOff || []).includes(z.group.toLowerCase()))).map((z) => ({
      type: "Feature",
      properties: { name: z.name, group: z.group || "", color: z.group ? groupColor(z.group) : z.id.startsWith("place:") ? "#16a34a" : "#d97706" },
      geometry: { type: "Polygon", coordinates: [circlePolygon(z.lat, z.lon, Math.max(z.radius, 25))] },
    })),
  })
}

// Split the period's points into route lines at time/space gaps.
function segments(pts) {
  const out = []
  let cur = []
  const gap = S.settings.splitMin * 60
  for (let i = 0; i < pts.length; i++) {
    const p = pts[i]
    if (i > 0) {
      const a = pts[i - 1]
      if (p[0] - a[0] > gap || haversine(a, p) > 100000 || (S.settings.splitMidnight && fmt.ymd.format(a[0] * 1000) !== fmt.ymd.format(p[0] * 1000))) {
        if (cur.length > 1) out.push(cur)
        cur = []
      }
    }
    cur.push(p)
  }
  if (cur.length > 1) out.push(cur)
  return out
}
// Speed gradient, as Dawarich's speed-colored tracks: slow green → fast red.
const DEFAULT_SPEED_STOPS = [[0, "#22c55e"], [15, "#84cc16"], [30, "#eab308"], [60, "#f97316"], [100, "#ef4444"], [200, "#a855f7"]]
// The same gradient in round miles per hour, so the legend reads 10, 20, 40, 60 and not 9, 19, 37, 62.
const DEFAULT_SPEED_STOPS_MI = [[0, "#22c55e"], [10, "#84cc16"], [20, "#eab308"], [40, "#f97316"], [60, "#ef4444"], [120, "#a855f7"]]
// "Edit speed color gradient", as in Dawarich: the stops are the user's own, in the unit in use
// (kept separately for km/h and mph, so switching units never turns 30 km/h into 30 mph).
const speedKey = () => (isMi() ? "speedStopsMi" : "speedStops")
const speedStops = () => {
  const s = S.settings[speedKey()]
  return Array.isArray(s) && s.length >= 2 ? [...s].sort((a, b) => a[0] - b[0]) : isMi() ? DEFAULT_SPEED_STOPS_MI : DEFAULT_SPEED_STOPS
}
function speedColor(kmh) {
  const stops = speedStops()
  const v0 = kmhToUnit(kmh)
  let c = stops[0][1]
  for (const [v, col] of stops) if (v0 >= v) c = col
  return c
}
// Journeys only, smoothed (api/tracks): a stop's GPS jitter is no line.
// Until the tracks arrive, or without them, the raw points are joined.
function routeLines() {
  if (S.tracks) return S.tracks.map((t) => t.coords)
  return segments(S.points).map((c) => c.map((p) => [p[2], p[1]]))
}
function inJourney(ts) {
  if (!S.tracks) return true
  let lo = 0, hi = S.tracks.length - 1
  while (lo <= hi) {
    const m = (lo + hi) >> 1, t = S.tracks[m]
    // lead_ts: the last fix at the place it left from, when the stay was extended through a silence.
    if (ts < (t.lead_ts || t.start)) hi = m - 1
    else if (ts > t.end) lo = m + 1
    else return true
  }
  return false
}
function drawPeriod(fit) {
  if (!map?.getSource("routes")) return
  setData("routes", { type: "FeatureCollection", features: routeLines().filter((c) => c.length > 1).map((c) => ({ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: c } })) })
  if (S.settings.speedColors) {
    const feats = []
    const segs = segments(S.points.filter((p) => inJourney(p[0])))
    for (const seg of segs) {
      // Merge consecutive steps of the same color into one line.
      let cur = null
      for (let i = 1; i < seg.length; i++) {
        const a = seg[i - 1], b = seg[i]
        const col = speedColor(pointSpeed(seg, i))
        if (!cur || cur.properties.color !== col) {
          cur = { type: "Feature", properties: { color: col }, geometry: { type: "LineString", coordinates: [[a[2], a[1]]] } }
          feats.push(cur)
        }
        cur.geometry.coordinates.push([b[2], b[1]])
      }
    }
    setData("speed-routes", { type: "FeatureCollection", features: feats })
  } else setData("speed-routes", EMPTY)
  setData("points", {
    type: "FeatureCollection",
    features: S.points.map((p) => ({ type: "Feature", properties: { ts: p[0], id: p[3] ?? 0, acc: p[4] ?? null, held: p[5] ?? "" }, geometry: { type: "Point", coordinates: [p[2], p[1]] } })),
  })
  if (fit) fitToPoints(S.points)
}
// While a fit is under way the map's padding is left alone: a padding change (the seekbar changes height when the
// playhead is put away) is an easeTo of its own, and it cut the fit short, leaving the camera zoomed in where it was.
// The padding the layout wants is applied once the fit has landed.
let fitting = false, fitDone = 0
// Where the last fit left the camera, and what it fitted: collapsing the phone's timeline refits to it, but only while the
// map is still as the fit left it (not after a zoom to a stop, a pan, or the playhead).
let lastFit = null, activeFit = null
function fitToPoints(pts, padding = 60, duration = 600) {
  if (!pts?.length || !map) return
  const b = new maplibregl.LngLatBounds()
  pts.forEach((p) => b.extend([p[2], p[1]]))
  map.stop()
  activeFit = pts
  fitting = true
  clearTimeout(fitDone)
  const land = () => {
    map.off("moveend", land)
    clearTimeout(fitDone)
    fitting = false
    activeFit = null
    lastFit = { pts, z: map.getZoom(), c: map.getCenter() }
    applyInset()
  }
  fitDone = setTimeout(land, duration + 200) // moveend may not come if the camera is already there
  map.fitBounds(b, { padding, maxZoom: 15, duration })
  if (!map.isMoving()) return land()
  map.once("moveend", land) // after the call: starting the fit ends any move already running, and that must not count
}

// ---------------------------------------------------------------- badge + stats
function progress(text, done = false) {
  const el = $("#progress")
  $("#progress-text").textContent = text
  el.classList.add("visible")
  el.classList.toggle("complete", done)
  clearTimeout(progress.t)
  if (done) progress.t = setTimeout(() => el.classList.remove("visible"), 1200)
}

const pathLength = (c) => { let m = 0; for (let k = 1; k < c.length; k++) m += haversine([0, c[k - 1][1], c[k - 1][0]], [0, c[k][1], c[k][0]]); return m }
// How far the period went: the timeline's own figure for whole days (what the day header and the calendar say), else
// the journeys' length. Never the raw points joined up: a day at home would read a kilometre of GPS jitter.
function periodDistance() {
  const days = periodDayList(400)
  const whole = days.length && Math.abs(S.start - dayBounds(days[0])[0]) < 1000 && Math.abs(S.end - dayBounds(days.at(-1))[1]) < 2000
  if (whole) {
    const got = days.map((d) => (S.dayData?.date === d ? S.dayData : rangeDays.get(d) || dayCacheC.get(dayKey(d))))
    if (got.every((d) => d && !d.error)) return got.reduce((t, d) => t + (d.distance_m || 0), 0)
  }
  if (S.tracks) return S.tracks.reduce((t, x) => t + pathLength(x.coords || []), 0)
  return null
}
function updateRangeStats() {
  // "1,750 points · 63.2 km", as Dawarich's range statistics.
  const d = S.points.length ? periodDistance() : null
  $("#range-stats-text").textContent = S.points.length
    ? `${S.points.length.toLocaleString()} points${d !== null ? ` · ${dist(d)}` : ""}`
    : "No points"
  $("#replay-totals").textContent = $("#range-stats-text").textContent // the bar says it while nothing is picked
  const empty = $("#empty-state")
  const u = currentUser()
  if (!S.points.length && u?.last) {
    empty.classList.remove("hidden")
    $("#empty-text").textContent = "No data in this period"
    $("#empty-action").textContent = `Jump to latest data · ${fmt.short.format(new Date(u.last * 1000))}`
    empty.onclick = () => selectDay(ymdOf(new Date(u.last * 1000)), true)
  } else if (!S.points.length) {
    empty.classList.remove("hidden")
    $("#empty-text").textContent = "Nothing recorded yet"
    $("#empty-action").textContent = "Get started"
    empty.onclick = () => $("#getting-started").showModal()
  } else empty.classList.add("hidden")
}

// ---------------------------------------------------------------- period
// The map's period, as Dawarich's period picker: a button naming the period
// with a calendar (Air Datepicker) behind it, and arrows that step a day.
// First click on the calendar is the start, the second the end; clicking
// away after one click takes that single day.
const atNoon = (day) => new Date(`${day}T12:00:00`)
const periodFirstDay = () => ymdOf(S.start)
const periodLastDay = () => ymdOf(S.end)
const periodIsDay = () => periodFirstDay() === periodLastDay()
function periodDayList(max = 31) {
  const out = []
  for (let d = periodFirstDay(); d <= periodLastDay() && out.length < 400; d = addDays(d, 1)) out.push(d)
  return out.slice(-max)
}
function setPeriod(start, end) {
  S.start = start
  S.end = end
  showPeriodLabel()
}
function showPeriodLabel() {
  const [a, b] = [periodFirstDay(), periodLastDay()].map(atNoon)
  const f = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" })
  $("#period-label").textContent = f.formatRange ? f.formatRange(a, b) : `${f.format(a)} – ${f.format(b)}`
  const tip = (n) => new Intl.DateTimeFormat(undefined, { weekday: "short", month: "short", day: "numeric" }).format(atNoon(addDays(periodFirstDay(), n)))
  $("#period-prev").title = tip(-1)
  $("#period-next").title = tip(1)
  $("#period-next").disabled = periodLastDay() >= todayYmd()
  $("#replay-day-prev").title = $("#period-prev").title
  $("#replay-day-next").title = $("#period-next").title
  $("#replay-day-next").disabled = $("#period-next").disabled
  $("#period-now").classList.toggle("map-period__button--on", periodIsDay() && periodFirstDay() === todayYmd())
  if (picker) picker.update({ maxDate: new Date() })
}

let periodReq = 0
// refresh: the live update of the same period. It keeps the replay where it is (a paused or scrubbed playhead, the
// stop picked in the list) instead of setting it up afresh.
async function loadPeriod(fit = true, { refresh = false } = {}) {
  const req = ++periodReq
  document.documentElement.dataset.range = periodIsDay() ? "0" : "1"
  if (S.editing) progress("Loading points…") // the count is for editing points; otherwise only a failure is worth a toast
  // A long period takes a while: say so when it does, rather than leaving the last one on screen as if nothing happened.
  let slowShown = false
  const slow = refresh || S.editing ? 0 : setTimeout(() => { if (req === periodReq) { slowShown = true; progress("Loading…") } }, 700)
  const from = Math.floor(S.start / 1000), to = Math.floor(S.end / 1000) + 1
  try {
    const [pts, tracks] = await Promise.all([
      api("api/points?" + new URLSearchParams({ from, to, max: 60000, ...userParam(), ...(S.editing ? { ids: 1 } : {}) })),
      S.userId ? api("api/tracks?" + new URLSearchParams({ from, to, tz: S.tz, ...userParam() })).catch(() => null) : null,
    ])
    if (req !== periodReq) return
    clearTimeout(slow)
    S.points = pts
    S.tracks = tracks
    drawPeriod(fit)
    updateRangeStats()
    if ($("#replay-dock").classList.contains("open")) refresh ? replay.refresh() : replay.setup()
    if (S.editing) progress(`${pts.length.toLocaleString()} points loaded`, true)
    else if (slowShown) $("#progress").classList.remove("visible")
  } catch (e) {
    clearTimeout(slow)
    if (req === periodReq) progress("Failed: " + e.message, true)
  }
}
// The address bar follows the map's period, so a reload or a shared link opens the same day.
function syncHash() {
  if ($("#page-map").hidden) return
  const want = periodIsDay() ? `#map/day/${periodFirstDay()}` : "#map"
  if (location.hash !== want && (location.hash === "" || location.hash.startsWith("#map"))) history.replaceState(null, "", want)
}

// A new period from the picker, the arrows or a preset.
const todayYmd = () => ymdOf(new Date())
function applyPeriod(start, end) {
  // Days that have not happened yet have nothing to show, so the period never reaches past now.
  const [t0, t1] = dayBounds(todayYmd())
  if (start > t1) [start, end] = [t0, t1]
  else if (end > t1) end = t1
  setPeriod(start, end)
  syncHash()
  if (S.panel === "timeline") {
    if (periodIsDay()) return selectDay(periodFirstDay(), true)
    S.day = null
    return showRange(true)
  }
  loadPeriod()
}
function quickRange(kind) {
  const today = ymdOf(new Date())
  if (kind === "today") return applyPeriod(...dayBounds(today))
  if (kind === "7") return applyPeriod(dayBounds(addDays(today, -6))[0], dayBounds(today)[1])
  // The same date a month ago, or the last day of that month when it is shorter (31 March → 28 February).
  const [y, m, d] = today.split("-").map(Number)
  const py = m === 1 ? y - 1 : y, pm = m === 1 ? 12 : m - 1
  const from = `${py}-${String(pm).padStart(2, "0")}-${String(Math.min(d, new Date(Date.UTC(py, pm, 0)).getUTCDate())).padStart(2, "0")}`
  applyPeriod(dayBounds(from)[0], dayBounds(today)[1])
}
// A wall-clock time of the period's start or end: [hour, minute].
const clockOf = (date) => { const m = minutesOfDay(date.getTime() / 1000); return [Math.floor(m / 60), m % 60] }
const ymdParts = (day) => day.split("-").map(Number)
// The period moved by whole calendar days, keeping its times of day. (Adding 24 hours drifts off midnight on the
// days the clocks change, and the period then reads "Mar 8 – 9".)
function shiftPeriod(dir) {
  if (S.panel === "timeline" && S.day && !periodIsDay()) return stepRangeDay(dir)
  const first = periodFirstDay(), last = periodLastDay()
  const a = addDays(first, dir), b = addDays(last, dir)
  const wholeStart = Math.abs(S.start - dayBounds(first)[0]) < 1000
  const wholeEnd = Math.abs(S.end - dayBounds(last)[1]) < 2000
  const [sh, sm] = clockOf(S.start), [eh, em] = clockOf(S.end)
  applyPeriod(wholeStart ? dayBounds(a)[0] : zonedDate(...ymdParts(a), sh, sm, 0), wholeEnd ? dayBounds(b)[1] : zonedDate(...ymdParts(b), eh, em, 59))
}

// -- the calendar
let picker = null, pickerPending = null, pickerShown = [], pickerSyncing = false
const calDays = {}, calMonths = new Set()
function refreshWeek() {
  if (!picker) return
  const locale = calLocale()
  picker.update({ locale, firstDay: locale.firstDay })
}
document.addEventListener("week:changed", refreshWeek)
window.addEventListener("storage", (event) => {
  if (event.key !== "bc.prefs" || event.storageArea !== localStorage) return
  const prefs = store.get("prefs", null)
  if (!prefs) return
  const previous = S.prefs
  S.prefs = { ...PREF_DEFAULTS, ...prefs }
  if (previous.week !== S.prefs.week) refreshWeek()
  setupFormatters()
  applyChrome()
  $("#settings-body")?.dispatchEvent(new Event("prefs:refresh"))
})
function calLocale() {
  const names = (opts, n, at) => Array.from({ length: n }, (_, i) => new Intl.DateTimeFormat(undefined, opts).format(at(i)))
  const weekday = (i) => new Date(2023, 0, 1 + i)
  const month = (i) => new Date(2023, i, 1)
  return {
    days: names({ weekday: "long" }, 7, weekday), daysShort: names({ weekday: "short" }, 7, weekday),
    daysMin: names({ weekday: "narrow" }, 7, weekday), months: names({ month: "long" }, 12, month),
    monthsShort: names({ month: "short" }, 12, month), today: "", clear: "", dateFormat: "yyyy-MM-dd", timeFormat: "HH:mm", firstDay: S.prefs.week === "sunday" ? 0 : 1,
  }
}
const isoLocal = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`
function cellOptions(day) {
  if (!day) return undefined
  return { classes: [`heat-${day.heat || 0}`, day.review ? "-noted-" : ""].join(" ").trim() }
}
function buildPicker() {
  if (picker) return
  picker = new AirDatepicker("#period-calendar", {
    inline: true,
    range: true,
    toggleSelected: ({ date }) => { if (!pickerPending) queueMicrotask(() => picked([date])); return false },
    locale: calLocale(),
    firstDay: S.prefs.week === "sunday" ? 0 : 1,
    maxDate: new Date(),
    onRenderCell: ({ date, cellType }) => (cellType === "day" ? cellOptions(calDays[isoLocal(date)]) : undefined),
    onChangeViewDate: ({ month, year }) => loadCalMonth(new Date(year, month, 1)),
    onSelect: ({ date }) => picked([].concat(date || [])),
  })
  loadCalMonth(picker.viewDate)
}
function forgetCalendar() {
  for (const k of Object.keys(calDays)) delete calDays[k]
  calMonths.clear()
  if (picker) loadCalMonth(picker.viewDate)
}
async function loadCalMonth(viewDate) {
  const month = `${viewDate.getFullYear()}-${String(viewDate.getMonth() + 1).padStart(2, "0")}`
  const key = `${S.userId}|${month}`
  if (calMonths.has(key)) return
  calMonths.add(key)
  const days = await api("api/calendar?" + new URLSearchParams({ month, tz: S.tz, ...userParam() })).catch(() => null)
  if (!calMonths.has(key)) return // the person changed (or the calendar was reset) while this was out
  if (!days) return calMonths.delete(key)
  // The server shades each day by how much was moved (distance and trips), not by how many points there are.
  for (const [d, c] of Object.entries(days)) calDays[d] = { heat: c.h ?? 0 }
  paintCells()
}
function paintCells() {
  for (const cell of $$("#period-calendar .air-datepicker-cell.-day-")) {
    const { year, month, date } = cell.dataset
    const o = cellOptions(calDays[`${year}-${String(Number(month) + 1).padStart(2, "0")}-${String(date).padStart(2, "0")}`])
    cell.classList.remove("heat-0", "heat-1", "heat-2", "heat-3", "heat-4", "heat-5", "-noted-")
    if (o) cell.classList.add(...o.classes.split(" "))
  }
}
// The first click shows that day straight away; a second click, before the calendar closes, makes the days between
// them the period.
function picked(dates) {
  if (pickerSyncing || !dates.length) return
  if (pickerPending) {
    const from = pickerPending
    pickerPending = null
    pickApply(from, dates.at(-1))
    $("#period-picker").open = false
    return
  }
  const clicked = dates.find((d) => !pickerShown.includes(isoLocal(d))) || dates[0]
  pickSelect([clicked])
  pickerPending = clicked
  pickApply(clicked, clicked, true)
}
function pickSelect(dates) {
  pickerSyncing = true
  picker.clear({ silent: true })
  picker.selectDate(dates, { silent: true })
  pickerSyncing = false
}
function pickApply(from, to, keepPending = false) {
  if (!keepPending) pickerPending = null
  const [first, last] = [isoLocal(from), isoLocal(to)].sort()
  const [sh, sm] = ($("#period-start-time").value || "00:00").split(":").map(Number)
  const [eh, em] = ($("#period-end-time").value || "23:59").split(":").map(Number)
  // The times are in the display time zone, like the days (the browser may be somewhere else).
  const a = sh || sm ? zonedDate(...ymdParts(first), sh, sm, 0) : dayBounds(first)[0]
  const b = eh === 23 && em === 59 ? dayBounds(last)[1] : zonedDate(...ymdParts(last), eh, em, 59)
  applyPeriod(a, b)
}
function syncPicker() {
  $("#period-start-time").value = hmInput(S.start)
  $("#period-end-time").value = hmInput(S.end)
  if (!picker) return
  pickerPending = null
  pickerShown = [periodFirstDay(), periodLastDay()]
  pickSelect(pickerShown.map(atNoon))
  picker.setViewDate(atNoon(pickerShown[1]))
}
function bindPeriod() {
  const pop = $("#period-picker")
  pop.addEventListener("toggle", () => {
    if (pop.open) { buildPicker(); syncPicker() }
    else pickerPending = null // the day of a single click is already showing
  })
  document.addEventListener("click", (e) => { if (pop.open && !e.composedPath().includes(pop)) pop.open = false })
  const timeChanged = () => pickApply(atNoon(periodFirstDay()), atNoon(periodLastDay()))
  $("#period-start-time").onchange = timeChanged
  $("#period-end-time").onchange = timeChanged
  $$("[data-quick]").forEach((b) => (b.onclick = () => { pop.open = false; quickRange(b.dataset.quick) }))
  $("#period-prev").onclick = () => shiftPeriod(-1)
  $("#period-next").onclick = () => shiftPeriod(1)
  $("#period-now").onclick = goNow
}

// -- the current position
// The newest fix of the person on screen, drawn as a blue dot; the button beside the period jumps to it.
async function refreshLive() {
  await loadUsers()
  const u = currentUser()
  S.live = null
  if (u?.last) {
    const pts = await api("api/points?" + new URLSearchParams({ from: u.last - 1, to: u.last + 1, max: 5, ...userParam() })).catch(() => null)
    const p = pts?.at(-1)
    if (p && S.userId === u.id) S.live = { ts: p[0], lat: p[1], lon: p[2] }
  }
  drawLive()
}
function drawLive() {
  // A fix older than a few hours says where they were, not where they are.
  const fresh = S.live && Date.now() / 1000 - S.live.ts < 3 * 3600
  setData("now", fresh ? { type: "FeatureCollection", features: [{ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [S.live.lon, S.live.lat] } }] } : EMPTY)
  const b = $("#period-now")
  b.title = S.live ? `Go to today and the current position (${fresh ? "seen" : "last seen"} ${fmt.short.format(new Date(S.live.ts * 1000))})` : "Jump to today"
}
async function goNow() {
  const here = todayYmd()
  const wasHere = S.day === here && S.panel === "timeline" && periodIsDay()
  if (!wasHere) await selectDay(here, false)
  else replay.overview()
  clearTimeout(fitTimer) // a fit queued by the period being left would pull the camera back
  if (!map) return
  map.stop()
  // Today as a whole, with where you are now in it; with nothing recorded yet today, just where you are.
  const track = S.dayData?.track?.length ? S.dayData.track : S.points.filter((p) => ymdOf(new Date(p[0] * 1000)) === here)
  const fresh = S.live && Date.now() / 1000 - S.live.ts < 3 * 3600
  if (track.length) fitToPoints(fresh ? [...track, [S.live.ts, S.live.lat, S.live.lon]] : track, 60, 800)
  else if (S.live) map.flyTo({ center: [S.live.lon, S.live.lat], zoom: Math.max(map.getZoom(), 15), duration: 700 })
}

// ---------------------------------------------------------------- the replay bar and the timeline list
// The bar at the foot of the map says where in the day you are. This is what that does to the stops on the map and
// the rows of the list: the stop or journey under the playhead lights up in both, and the list scrolls to it.
let seekRow = null // "day|idx" of the row last lit
function onReplayEntry(hit) {
  const key = hit ? `${hit.day}|${hit.idx}` : null
  if (key === seekRow) return
  seekRow = key
  $$("#timeline-feed-frame .seek-hl").forEach((r) => r.classList.remove("seek-hl"))
  // Only the day the timeline shows has rows and stops to light.
  const here = hit && S.panel === "timeline" && S.dayData?.date === hit.day
  if (!here) { if (map?.getLayer("routes")) entryUnhover(); return }
  entryHover({ dataset: { idx: hit.idx } })
  const row = $(`#timeline-feed-frame [data-idx="${hit.idx}"]`)
  row?.classList.add("seek-hl")
  if (row && hit.source !== "quiet") scrollListTo(row, hit.source === "scrub")
}
function scrollListTo(row, instant) {
  const main = $(".timeline-main")
  const top = row.getBoundingClientRect().top - main.getBoundingClientRect().top + main.scrollTop - main.clientHeight * 0.2
  main.scrollTo({ top: Math.max(0, top), behavior: instant ? "instant" : "smooth" })
}
// What the list is showing, as a band on the strip: the first to the last row in view.
let winRaf = 0
function syncListWindow() {
  cancelAnimationFrame(winRaf)
  winRaf = requestAnimationFrame(() => {
    const main = $(".timeline-main")
    if (S.panel !== "timeline" || !main) return replay.showWindow(null)
    const box = main.getBoundingClientRect()
    const rows = [...main.querySelectorAll("[data-idx][data-started-at]")].filter((r) => { const b = r.getBoundingClientRect(); return b.height && b.bottom > box.top + 2 && b.top < box.bottom - 2 })
    if (!rows.length) return replay.showWindow(null)
    replay.showWindow(Math.min(...rows.map((r) => Number(r.dataset.startedAt))), Math.max(...rows.map((r) => Number(r.dataset.endedAt))))
  })
}
document.addEventListener("replay:strip", syncListWindow)
// Scrolling the list by hand moves the playhead to the first stop or journey in view.
let seekScrollRaf = 0, listHandUntil = 0
function bindSeekScroll() {
  const main = $(".timeline-main")
  // Only a hand on the list counts, so the list's own scrolling for the bar never moves the playhead back.
  const hand = () => { listHandUntil = performance.now() + 700 }
  for (const ev of ["wheel", "touchstart", "touchmove", "pointerdown", "keydown"]) main.addEventListener(ev, hand, { passive: true })
  main.addEventListener("scroll", syncListWindow, { passive: true })
  window.addEventListener("resize", syncListWindow)
  main.addEventListener("scroll", () => {
    if (performance.now() > listHandUntil || replay.scrubbing || seekScrollRaf) return
    seekScrollRaf = requestAnimationFrame(() => {
      seekScrollRaf = 0
      // The same line the bar scrolls a row to, a fifth of the way down.
      const box = main.getBoundingClientRect(), edge = box.top + main.clientHeight * 0.2 - 4
      const row = [...main.querySelectorAll("[data-idx][data-started-at]")].find((r) => r.getBoundingClientRect().bottom > edge)
      if (row) replay.follow(Number(row.dataset.startedAt))
    })
  }, { passive: true })
}

// ---------------------------------------------------------------- panel
// The icon rail doubles as the tab strip; the panel opens beside it, and the timeline is the wider one.
const PANEL_TITLES = { timeline: "Timeline", layers: "Layers", search: "Search" }
let fitRange = false // the next period opened on the timeline frames the map on it (a trip)
function openPanel(tab, toggle = true) {
  toolsMenu(false)
  hidePreview()
  if (S.panel === tab && toggle) return closePanel()
  if (tab !== "search") clearSearchHit()
  const leavingTimeline = S.panel === "timeline" && tab !== "timeline"
  S.panel = tab
  if (leavingTimeline) leaveTimeline()
  $("#panel").classList.add("open")
  $("#panel").inert = false
  $("#map").classList.add("panel-open")
  $("#panel").classList.toggle("timeline-expanded", tab === "timeline")
  $("#map").classList.toggle("panel-timeline-expanded", tab === "timeline")
  applyTlLayout()
  $("#panel-title").textContent = PANEL_TITLES[tab]
  $$(".tab-content").forEach((t) => t.classList.toggle("active", t.dataset.tab === tab))
  $$(".map-button-cluster__btn[data-tab]").forEach((b) => {
    b.classList.toggle("map-button-cluster__btn--active", b.dataset.tab === tab)
    b.setAttribute("aria-expanded", b.dataset.tab === tab)
  })
  resizeAfterSlide()
  if (tab === "timeline") {
    if (periodIsDay()) selectDay(periodFirstDay(), true)
    else { const fit = fitRange; fitRange = false; showRange(fit) }
  }
  if (tab === "layers") renderLayers()
  if (tab === "search") setTimeout(() => $("#place-search").focus(), 50)
}
// The timeline is a light companion to the map, not a page over it. Desktop: a narrow side panel that
// widens on request. Phone: the Replay strip is always there, and the timeline pulls up out of it to half
// the screen or all of it (or is closed again, back to the strip). "full" is the whole panel with search, tags and day statistics, as before.
const phoneQuery = matchMedia("(max-width: 768px)")
// The sheet UI (bare seekbar, controls in the timeline, a pull tab) is the phone's. A computer has one layout: the
// Replay bar along the foot of the map, always, beside the side card.
const sheetUi = () => phoneQuery.matches
const barAlways = () => true
function applyUiMode() {
  const h = document.documentElement
  h.classList.toggle("sheet-ui", sheetUi())
  h.dataset.dl = phoneQuery.matches ? "phone" : "classic"
  h.dataset.bar = "always"
  h.dataset.range = periodIsDay() ? "0" : "1"
}
const halfFrac = () => parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--half")) || 0.46
// On a phone, "closed" is the strip alone; the side card on a desktop has no half height.
const tlLevels = () => (phoneQuery.matches ? ["half", "full"] : ["full"])
// Desktop can reveal timeline filters and summaries with the search button.
const toolsOn = () => store.get("tltools", "off") === "on"
function toggleTools() { store.set("tltools", toolsOn() ? "off" : "on"); applyTlLayout() }
function tlLevel() {
  const key = sheetUi() ? "tlsheet" : "tlsize"
  const v = store.get(key, null)
  return tlLevels().includes(v) ? v : tlLevels()[0]
}
function setTlLevel(level) {
  // The day's tools (select, note, add a place) are for the full timeline: leaving it ends a selection.
  if (sheetUi() && level !== "full" && S.selecting) setSelecting(false)
  store.set(sheetUi() ? "tlsheet" : "tlsize", level)
  applyTlLayout()
}
// How much of the map the sheet covers, so the camera centres on what is left in view.
function sheetHeight(level) {
  return level === "half" ? Math.round(innerHeight * halfFrac()) : 0
}
// Which of the card's three shapes is showing: the strip alone ("mini"), half, or full. Styles hang on it.
function syncSheetState(live) {
  document.documentElement.dataset.range = periodIsDay() ? "0" : "1"
  const wrap = $("#map-wrap")
  const state = live || (sheetUi() && S.panel === "timeline" ? tlLevel() : "mini")
  if (wrap.dataset.sheet !== state) wrap.dataset.sheet = state
  // Back, forward, speed and the rest sit in the readout above the strip; on a phone, which has no room there, at the top of the timeline.
  const acts = $(".replay-action-controls"), home = $(".replay-controls-row"), host = $("#sheet-controls")
  if (phoneQuery.matches ? acts.parentElement !== host : acts.parentElement !== home) {
    if (phoneQuery.matches) host.prepend(acts)
    else home.insertBefore(acts, $("#replay-tl-btn"))
  }
  const btn = $("#replay-tl-btn")
  btn.setAttribute("aria-pressed", S.panel === "timeline")
  const level = live || (S.panel === "timeline" ? tlLevel() : "")
  const open = !!level && level !== "mini"
  const size = $("#seek-size")
  size.innerHTML = icon(level === "full" ? "chevron-down" : "chevron-up")
  size.title = size.ariaLabel = level === "full" ? "Back to half height" : "Expand to full height"
  // The bar's toggle is the timeline's icon; its small arrow says what pressing it does.
  const tl = $("#seek-tl")
  tl.innerHTML = icon("calendar-clock") + icon(open ? "chevron-down" : "chevron-up", "seek-badge")
  tl.setAttribute("aria-pressed", open)
  tl.title = tl.ariaLabel = open ? "Hide the timeline" : "Show the timeline"
  placeTab()
}
// The pull tab rides the top edge of the unit (seekbar, plus the timeline when it is up): --unit-h is that edge's height.
function placeTab() {
  if (!sheetUi()) return
  const wrap = $("#map-wrap"), panel = $("#panel")
  const open = wrap.dataset.sheet !== "mini" && panel.classList.contains("open")
  wrap.style.setProperty("--unit-h", `${$("#replay-dock").offsetHeight + (open ? panel.offsetHeight - 1 : 0)}px`)
}
function applyTlLayout() {
  const on = S.panel === "timeline"
  const level = on ? tlLevel() : ""
  const sheet = on && sheetUi()
  $("#panel").dataset.tl = level
  $("#map").dataset.tl = level
  $("#panel").classList.toggle("tl-sheet", sheet)
  $("#panel").style.removeProperty("--sheet-h")
  const btn = $("#panel-size")
  btn.hidden = !on
  $("#panel").dataset.tools = toolsOn() ? "on" : "off"
  if (on) {
    if (phoneQuery.matches) {
      const more = level !== tlLevels().at(-1)
      btn.innerHTML = icon(more ? "maximize-2" : "minimize-2", "w-4 h-4")
      btn.title = btn.ariaLabel = more ? "Expand to full height" : "Back to half height"
    } else {
      btn.innerHTML = icon("search", "w-4 h-4")
      btn.title = btn.ariaLabel = toolsOn() ? "Hide timeline tools" : "Show timeline tools"
      btn.setAttribute("aria-pressed", toolsOn())
    }
  }
  // On a phone the full timeline owns the screen and this button hands half of it back to the map; elsewhere it closes the panel.
  const close = $("#panel-close")
  const fullSheet = sheet && level === "full"
  close.innerHTML = icon(sheet ? "chevron-down" : "x")
  close.title = close.ariaLabel = fullSheet ? "Back to half height" : sheet ? "Collapse the timeline" : "Close panel"
  syncSheetState()
  const covered = sheet && level !== "full" ? sheetHeight(level) : 0
  // The Replay card sits on the sheet's top edge, so the map is covered by both.
  document.documentElement.style.setProperty("--sheet-bottom", `${covered}px`)
  fitMapInset()
  syncListWindow()
  resizeAfterSlide()
}
// The timeline went back down to the seekbar: if the map was showing the whole day (or period), it grows to fill the
// room the sheet gave back, the inverse of what opening the sheet does.
function refitAfterCollapse() {
  // A closing sheet can interrupt its own overview animation. Finish
  // changing the inset before measuring bounds for the larger viewport.
  if (activeFit) {
    const pts = activeFit
    map.stop()
    return scheduleFit(pts)
  }
  const f = lastFit
  if (!f || !map) return
  const a = map.project(f.c), b = map.project(map.getCenter())
  if (Math.abs(map.getZoom() - f.z) > 0.03 || Math.hypot(a.x - b.x, a.y - b.y) > 4) return
  scheduleFit(f.pts)
}
// The part of the map the sheet and the Replay bar cover at the bottom, so the camera centres on what is left.
function fitMapInset() {
  const sheet = parseFloat(document.documentElement.style.getPropertyValue("--sheet-bottom")) || 0
  if (sheetDragging) return
  const ui = sheetUi()
  const barUp = $("#replay-dock").classList.contains("open")
  const dock = ui && sheet >= 0 ? $("#replay-dock").offsetHeight + dockOff() + 8 : 0
  const classicBar = !ui && barUp ? $("#replay-dock").offsetHeight + dockOff() + 8 : 0
  const sheetPart = S.panel !== "timeline" ? 0 : sheet
  const covered = !ui ? 0 : S.panel === "timeline" && tlLevel() === "full" ? 0 : sheetPart + dock
  document.documentElement.style.setProperty("--covered-bottom", `${covered}px`)
  // On a desktop the card floats over the left of the map, so the camera keeps what is left in view.
  const wrap = $("#map-wrap")
  const left = !ui ? (S.panel ? 12 + 54 + (parseFloat(getComputedStyle(wrap).getPropertyValue("--panel-w")) || 480) + 8 : 0) : 0
  setMapInset(ui ? covered : classicBar, left)
}
let sheetDragging = false
const dockOff = () => parseFloat(getComputedStyle($("#map-wrap")).getPropertyValue("--dock-off")) || 22 // how far the floating seekbar sits above the screen's bottom edge
// Back to the view a day opens on: the playhead is put away and the map shows all of the day (or period) again.
function fullDay() {
  replay.overview()
  selectVisit(-1, false)
  clearSelection()
  clearTimeout(fitTimer) // a fit queued by opening a day must not land after this one
  map?.stop()
  const dayView = S.panel === "timeline" && S.dayData && periodIsDay()
  if (dayView) drawDayOnMap(false)
  // The whole day's track, else the period's points. Fitted once the layout has settled (the seekbar changes height
  // as the playhead goes away), so the camera does not land first and get moved after.
  const pts = dayView && S.dayData.track?.length ? S.dayData.track : S.points
  if (pts?.length) scheduleFit(pts)
}
function bindReplayLift() {
  const dock = $("#replay-dock")
  new MutationObserver(() => requestAnimationFrame(fitMapInset)).observe(dock, { attributes: true, attributeFilter: ["class"] })
  // The card's height (it grows with the controls) is what the full-height state leaves room for at the top.
  new ResizeObserver(() => {
    document.documentElement.style.setProperty("--dock-h", `${dock.offsetHeight}px`)
    requestAnimationFrame(fitMapInset)
  }).observe(dock)
  $("#replay-tl-btn").onclick = () => {
    if (sheetUi() && S.panel !== "timeline") store.set("tlsheet", "half")
    openPanel("timeline")
  }
  $("#replay-tl-icon").innerHTML = icon("chevron-up", "w-4 h-4")
  // the day arrows on the seekbar (a phone has no room for them in the top bar): back and forward a day, as the arrows there do
  $("#replay-day-prev").innerHTML = icon("chevron-left", "w-4 h-4")
  $("#replay-day-next").innerHTML = icon("chevron-right", "w-4 h-4")
  $("#replay-overview").innerHTML = `${icon("scan", "w-3.5 h-3.5")}<span class="ov-day">Full day</span><span class="ov-period">Full period</span>`
  $("#replay-overview").onclick = fullDay
  $("#replay-day-prev").onclick = () => shiftPeriod(-1)
  $("#replay-day-next").onclick = () => shiftPeriod(1)
  // the same buttons at the end of the seekbar on a phone
  $("#seek-tl").onclick = $("#replay-tl-btn").onclick
  $("#seek-size").onclick = cycleTl
  syncSheetState()
  bindSeekPill()
  // A phone has no room for the clock in the seekbar's header: it rides beside the day, and above the open timeline.
  const clock = $("#replay-time-display")
  new MutationObserver(() => { $("#replay-day-clock").textContent = $("#sheet-clock").textContent = clock.textContent }).observe(clock, { childList: true, characterData: true, subtree: true })
  const ro = new ResizeObserver(placeTab)
  ro.observe($("#panel"))
  ro.observe($("#replay-dock"))
}
// While the seekbar is held, a pill above it says the time and where the playhead is; it fades a moment after letting go.
function bindSeekPill() {
  const pill = $("#seek-pill"), scrub = $("#replay-scrubber")
  let hide = 0, raf = 0
  const paint = () => {
    raf = 0
    pill.firstElementChild.textContent = $("#replay-time-display").textContent
    pill.lastElementChild.textContent = $("#replay-what").textContent
  }
  // above the whole unit: the open timeline's top edge when it is up, else the seekbar's; in full height the pill rides
  // just inside the top, over the list
  const place = () => {
    const wrap = $("#map-wrap").getBoundingClientRect(), panel = $("#panel")
    // (on a computer the card stands above the seekbar's left end only, so the pill stays just over the seekbar)
    const open = phoneQuery.matches && $("#map-wrap").dataset.sheet !== "mini" && panel.classList.contains("open")
    const top = (open ? panel : $("#replay-dock")).getBoundingClientRect().top
    pill.style.bottom = `${Math.min(wrap.bottom - top + 34, wrap.height - 60)}px`
    // it follows the playhead along the strip
    // (from the scrubber's value, not the playhead's box: that is hidden while the seekbar rests)
    const sr = scrub.getBoundingClientRect(), half = (pill.offsetWidth || 160) / 2 + 10
    const x = sr.left + 2 + Math.min(1, Math.max(0, Number(scrub.value) / (Number(scrub.max) || 1))) * (sr.width - 4)
    pill.style.left = `${Math.min(Math.max(x - wrap.left, half), wrap.width - half)}px`
  }
  const show = () => {
    clearTimeout(hide)
    place()
    pill.classList.add("on")
    if (!raf) raf = requestAnimationFrame(paint)
  }
  const later = () => { clearTimeout(hide); hide = setTimeout(() => pill.classList.remove("on"), 2500) }
  // A pointer holds the pill up until it lets go; the keyboard has no letting go, so the pill fades after each step.
  let held = false
  scrub.addEventListener("pointerdown", () => { held = true; show() })
  scrub.addEventListener("input", () => { show(); if (!held) later() })
  scrub.addEventListener("pointerup", () => { held = false; later() })
  scrub.addEventListener("pointercancel", () => { held = false; later() })
}
let wantInset = null
function setMapInset(bottom, left = 0) {
  wantInset = { bottom, left }
  if (!fitting) applyInset()
}
function applyInset(duration = 300) {
  if (!map || !wantInset) return
  const { bottom, left } = wantInset
  const pad = map.getPadding()
  if (Math.abs(pad.bottom - bottom) > 1 || Math.abs(pad.left - left) > 1) map.easeTo({ padding: { top: 0, left, right: 0, bottom }, duration })
}
function cycleTl() {
  const levels = tlLevels()
  const i = levels.indexOf(tlLevel())
  setTlLevel(levels[(i + 1) % levels.length])
}
// Pulling the grip, the header, or any bare part of the Replay card moves the whole card; letting go snaps to
// closed (the strip alone), half or full, by where it is and how fast it was going. A tap on the grip steps up.
function bindSheetDrag() {
  const panel = $("#panel"), wrap = $("#map-wrap"), root = document.documentElement
  const dockEl = $("#replay-dock")
  const SKIP = "button, input, a, .replay-scrubber-wrapper, .replay-day-segments, [data-href]"
  let d = null
  const dockH = () => dockEl.offsetHeight
  const fullH = () => wrap.clientHeight - dockH() - dockOff() - (parseFloat(getComputedStyle(wrap).getPropertyValue("--top-gap")) || 34)
  function begin(e) {
    // the timeline button doubles as a pull tab: a tap toggles (its own click), a drag moves the sheet
    const tab = e.currentTarget.id === "pull-tab"
    if (!sheetUi() || (!tab && e.target.closest(SKIP)) || (S.panel && S.panel !== "timeline")) return
    if (!tab && S.panel === "timeline" && tlLevel() === "full") return // the full timeline owns the screen: there is nothing to pull
    const closed = S.panel !== "timeline"
    d = { id: e.pointerId, el: e.currentTarget, y0: e.clientY, ly: e.clientY, lt: e.timeStamp, vy: 0, moved: false, closed, grip: !!e.target.closest("#dock-grip"), h0: closed ? 0 : panel.getBoundingClientRect().height }
    d.tab = tab
    d.el.setPointerCapture(e.pointerId)
  }
  function start() {
    d.moved = true
    sheetDragging = true
    wrap.classList.add("sheet-dragging")
    panel.classList.add("dragging")
    if (d.closed) {
      store.set("tlsheet", "half")
      panel.style.setProperty("--sheet-h", "0px")
      openPanel("timeline", false)
      panel.style.setProperty("--sheet-h", "0px")
    }
  }
  function move(e) {
    if (!d || e.pointerId !== d.id) return
    const dy = d.y0 - e.clientY, dt = e.timeStamp - d.lt
    if (dt > 0) { d.vy = 0.6 * ((d.ly - e.clientY) / dt) + 0.4 * d.vy; d.ly = e.clientY; d.lt = e.timeStamp }
    if (!d.moved) { if (Math.abs(dy) < (d.tab ? 12 : 6)) return; start() } // a finger tapping a button wobbles: the tab needs a real pull
    const H = Math.max(0, Math.min(fullH(), d.h0 + dy))
    panel.style.setProperty("--sheet-h", `${H}px`)
    root.style.setProperty("--sheet-bottom", `${H}px`)
    syncSheetState(H < 28 ? "mini" : "half") // "full" is a different layout, taken up only once the finger lets go
    placeTab()
  }
  function end(e) {
    if (!d || e.pointerId !== d.id) return
    const t = d
    d = null
    if (!t.moved) { if (t.tab) return e.type === "pointercancel" ? undefined : tapTab(e); if (t.grip) return t.closed ? (store.set("tlsheet", "half"), openPanel("timeline", false)) : cycleTl(); if (t.el === $("#panel-header") && !e.target.closest("button")) cycleTl(); return }
    const H = parseFloat(panel.style.getPropertyValue("--sheet-h")) || 0
    const full = fullH()
    const snaps = [["mini", 0], ...(tlLevels().includes("half") ? [["half", sheetHeight("half")]] : []), ["full", full]]
    let i = snaps.reduce((a, s, k) => (Math.abs(s[1] - H) < Math.abs(snaps[a][1] - H) ? k : a), 0)
    // A quick flick goes on to the next stop in its direction, if it has not already passed it.
    if (t.vy > 0.5 && snaps[i][1] < H + 20) i = Math.min(snaps.length - 1, i + 1)
    else if (t.vy < -0.5 && snaps[i][1] > H - 20) i = Math.max(0, i - 1)
    sheetDragging = false
    wrap.classList.remove("sheet-dragging")
    panel.classList.remove("dragging")
    const [level] = snaps[i]
    if (level === "mini") { panel.style.removeProperty("--sheet-h"); closePanel() }
    else setTlLevel(level)
    syncSheetState()
    fitMapInset()
  }
  // A tap on one of the tab's buttons is handled here, on the pointer: the click that follows a captured pointer lands on
  // different elements in different browsers (and on some, on the button as well, which undid the tap). Keyboard clicks pass.
  let tapAt = -1e9
  const tapTab = (e) => {
    const b = document.elementFromPoint(e.clientX, e.clientY)?.closest("#pull-tab button")
    if (!b || b.disabled) return
    tapAt = performance.now()
    b.onclick?.()
  }
  $("#pull-tab").addEventListener("click", (e) => { if (e.detail > 0 && performance.now() - tapAt < 800) { e.stopPropagation(); e.preventDefault() } }, true)
  for (const el of [$("#panel-header"), $("#dock-grip"), $("#replay-panel"), $("#pull-tab")]) {
    el.addEventListener("pointerdown", begin)
    el.addEventListener("pointermove", move)
    el.addEventListener("pointerup", end)
    el.addEventListener("pointercancel", end)
  }
}
// Tools is a menu that flies out beside the rail, level with its button, rather than a panel.
function toolsMenu(open = $("#tools-pop").hidden) {
  const pop = $("#tools-pop"), btn = $("#btn-tools")
  if (open === !pop.hidden) return
  if (open) {
    const edit = $("#tool-edit b")
    edit.textContent = S.editing ? "Stop editing points" : "Edit points"
    const wrap = $("#map-wrap").getBoundingClientRect(), b = btn.getBoundingClientRect()
    pop.hidden = false
    pop.style.left = `${b.right - wrap.left + 10}px`
    pop.style.top = `${Math.max(8, Math.min(b.top - wrap.top - 6, wrap.height - pop.offsetHeight - 8))}px`
    pop.querySelector("button").focus({ preventScroll: true })
  } else pop.hidden = true
  btn.classList.toggle("map-button-cluster__btn--active", open)
  btn.setAttribute("aria-expanded", open)
}
function bindTools() {
  $("#btn-tools").onclick = (e) => { e.stopPropagation(); toolsMenu() }
  // Choosing anything closes the menu; so does clicking away.
  $("#tools-pop").addEventListener("click", (e) => { if (e.target.closest("button")) toolsMenu(false) })
  document.addEventListener("click", (e) => { if (!e.target.closest("#tools-pop, #btn-tools")) toolsMenu(false) })
  $("#tools-pop").addEventListener("keydown", (e) => {
    const items = [...$$("#tools-pop button")], i = items.indexOf(document.activeElement)
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length].focus() }
    else if (e.key === "Escape") { e.stopPropagation(); toolsMenu(false); $("#btn-tools").focus() }
    else if (e.key === "Tab") toolsMenu(false)
  })
}
function closePanel() {
  const wasTimeline = S.panel === "timeline", tab = S.panel
  const hadFocus = $("#panel").contains(document.activeElement)
  hidePreview()
  S.panel = null
  fitMapInset()
  syncListWindow()
  document.documentElement.style.setProperty("--sheet-bottom", "0px")
  syncSheetState()
  $("#panel").classList.remove("open", "timeline-expanded")
  $("#panel").inert = true
  $("#map").classList.remove("panel-open", "panel-timeline-expanded")
  $$(".map-button-cluster__btn[data-tab]").forEach((b) => { b.classList.remove("map-button-cluster__btn--active"); b.setAttribute("aria-expanded", "false") })
  resizeAfterSlide()
  if (wasTimeline) leaveTimeline()
  if (wasTimeline && sheetUi()) refitAfterCollapse()
  // Focus was inside the panel, which is now inert: it goes back to the button that opens it, not to the page.
  if (hadFocus) {
    const back = [$(`.map-button-cluster__btn[data-tab="${tab}"]`), $("#seek-tl")].find((b) => b && b.offsetParent)
    back?.focus({ preventScroll: true })
  }
}
function leaveTimeline() {
  S.dayData = null
  clearSelection()
  drawDayOnMap(false)
}
// The map container animates its width (0.3 s); keep the canvas in step.
let slideUntil = 0
function resizeAfterSlide() {
  const t0 = performance.now()
  slideUntil = t0 + 320
  const step = () => { map?.resize(); if (performance.now() < slideUntil) requestAnimationFrame(step) }
  requestAnimationFrame(step)
}

// ---------------------------------------------------------------- timeline
// A port of Dawarich's timeline feed (map/timeline_feeds/*.html.erb and
// timeline_feed_controller.js): one day, or a period read like a diary.
let geocodeRetry = 0
const frame = () => $("#timeline-feed-frame")
async function selectDay(day, fit) {
  if (day > todayYmd()) day = todayYmd()
  S.day = day
  S.selectedVisit = null
  geocodeRetry = 0
  clearTimeout(geocodeTimer)
  const who = S.userId
  rangeReq++ // a diary still loading for the period being left must not paint over this day
  // The period first: opening the panel on a multi-day period would start its diary instead.
  if (!periodIsDay() || periodFirstDay() !== day) setPeriod(...dayBounds(day))
  syncHash()
  document.documentElement.dataset.range = "0"
  if (S.panel !== "timeline") openPanel("timeline", false)
  if ($("#period-picker").open && !pickerPending) syncPicker() // (a first click on the calendar waits for a second)
  // The current day stays on screen, dimmed, while the next loads
  // (Turbo's [busy] frame); an empty panel gets the spinner instead.
  frame().toggleAttribute("busy", true)
  const cached = dayCacheC.get(dayKey(day))
  if (cached) showDay(cached, fit)
  const [, data] = await Promise.all([loadPeriod(false), fetchDay(day, true)])
  if (S.panel !== "timeline" || S.day !== day || S.userId !== who) return // another day or person was picked while this one loaded
  frame().removeAttribute("busy")
  if (!cached || JSON.stringify(cached) !== JSON.stringify(data)) showDay(data, fit && !cached)
  setTimeout(() => { fetchDay(addDays(day, -1)); fetchDay(addDays(day, 1)) }, 300)
}
const dayCacheC = new Map()
const dayKey = (day) => `${S.userId}|${day}`
function fetchDay(day, fresh = false) {
  const key = dayKey(day)
  if (!fresh && dayCacheC.has(key)) return Promise.resolve(dayCacheC.get(key))
  return api("api/day?" + new URLSearchParams({ date: day, tz: S.tz, ...userParam() }))
    .then((d) => { d.date = day; if (!d.geocoding_pending && day !== ymdOf(new Date())) dayCacheC.set(key, d); return d })
    .catch((e) => ({ error: e.message, date: day }))
}
let geocodeTimer = 0
function showDay(data, fit) {
  S.dayData = data.error ? null : data
  clearSelection()
  renderDay(data)
  drawDayOnMap(fit)
  updateRangeStats()
  clearTimeout(geocodeTimer) // one chain of address checks at a time, however often the day is opened
  // Addresses arrive one a second or slower. Keep asking while they do, gently, and more slowly when the
  // service is refusing; the rows and a notice say what is going on, so it never just sits there.
  if (data.geocoding_pending > 0 && geocodeRetry < 60) {
    const day = S.day, who = S.userId
    const slow = data.geocoding?.state === "failing" || data.geocoding?.state === "waiting"
    geocodeTimer = setTimeout(async () => {
      if (S.day !== day || S.userId !== who || S.panel !== "timeline") return
      geocodeRetry++
      const again = await fetchDay(day)
      if (S.day === day && S.userId === who && !again.error && !$("dialog[open]") && !$("#timeline-feed-frame .track-info-panel:not(.hidden)")) showDay(again, false)
    }, slow ? 20000 : Math.min(2500 + geocodeRetry * 1500, 15000))
  }
}

// What the timeline says while a stop's address is on its way, or is not coming.
function geocodeLabel(g, pending) {
  if (g?.state === "failing") return "Address lookup isn't working"
  if (g?.state === "waiting") return "Address lookup is waiting…"
  return pending > 1 ? `Looking up address… (${pending} waiting)` : "Looking up address…"
}
function geocodeNotice(d) {
  const g = d.geocoding
  if (!g || (g.state !== "failing" && g.state !== "waiting")) return ""
  const why = /429/.test(g.error || "") ? "the address service asked for a pause" : g.error || "the address service did not answer"
  const mins = g.retry_at ? Math.max(1, Math.round((g.retry_at * 1000 - Date.now()) / 60000)) : 0
  return `<div class="geo-notice" role="status">${icon("circle-alert", "w-4")}<span>${g.state === "failing" ? "Addresses aren't loading" : "Address lookup is waiting"}: ${esc(why)}.${mins ? ` Trying again in about ${mins} min.` : ""}
    <button type="button" class="link-btn" data-geo-retry>Try again now</button> · <a class="link" href="#settings/services">Address settings</a></span></div>`
}

// -- pieces of a day
const legExtra = (sec) => { const min = Math.floor(sec / 60); return min <= 0 ? 0 : Math.min(48, Math.round(Math.sqrt(min) * 3.2)) }
const visitStays = (d) => (d?.entries || []).filter((e) => e.kind === "stay")
const shortName = (e) => (e.place || e.address?.label || "").split(",")[0].trim()
function factsLine(d) {
  const names = []
  for (const e of visitStays(d)) { const n = shortName(e); if (n && names.at(-1) !== n) names.push(n) }
  if (!names.length) return ""
  let route = names.slice(0, 6).join(" → ")
  if (names.length > 6) route += " → …"
  return d.distance_m > 0 ? `${route} · ${dist(d.distance_m)}` : route
}
const movingSeconds = (e) => (e.segments?.length ? e.segments.filter((s) => s.mode !== "stationary").reduce((t, s) => t + (s.end - s.start), 0) : e.end - e.start)
function modeDistances(d) {
  const by = {}
  for (const e of (d.entries || []).filter((x) => x.kind === "move")) {
    for (const sg of e.segments?.length ? e.segments : [{ mode: e.mode, distance_m: e.distance_m }]) {
      if (sg.mode !== "stationary" && sg.distance_m > 0) by[sg.mode] = (by[sg.mode] || 0) + sg.distance_m
    }
  }
  return Object.entries(by).sort((a, b) => b[1] - a[1])
}
const visitLabel = (n) => `${n} ${n === 1 ? "visit" : "visits"}`
const dayLabelLong = (day) => fmt.dayLong.format(utcDate(day))

function dayNav(day) {
  const atEnd = day >= todayYmd() ? "disabled" : ""
  return `<div class="timeline-day-header__nav">
    <button type="button" data-daynav="-1" title="Previous day" aria-label="Previous day" class="btn btn-ghost btn-xs btn-square">${icon("chevron-left", "w-4 h-4")}</button>
    <div class="font-semibold text-sm text-center flex-1">${esc(dayLabelLong(day))}</div>
    <button type="button" data-daynav="1" title="Next day" aria-label="Next day" ${atEnd} class="btn btn-ghost btn-xs btn-square">${icon("chevron-right", "w-4 h-4")}</button>
  </div>`
}
function dayActions(selectable) {
  return `<button type="button" class="btn btn-ghost btn-sm btn-square day-menu" aria-label="Day actions" aria-haspopup="dialog" title="Day actions" data-day-menu="${selectable}">${icon("ellipsis-vertical", "w-4 h-4")}</button>`
}

function placeStatsLink(name, className) {
  return `<a class="${className}" href="#place/p/${encodeURIComponent(name)}/all" title="Place stats for ${esc(name)}" aria-label="Place stats for ${esc(name)}">${icon("chart-column")}</a>`
}

function visitRow(e, i) {
  const status = visitStatus(e)
  const kind = visitKind(e)
  const secondary = e.place ? e.address?.label && e.address.label !== e.place ? e.address.label : "" : e.address?.secondary || (kind === "unknown" ? `${e.lat.toFixed(5)}, ${e.lon.toFixed(5)}` : "")
  const geocoding = kind === "unknown" && S.dayData?.geocoding_pending > 0
  const name = geocoding ? geocodeLabel(S.dayData.geocoding, S.dayData.geocoding_pending) : visitName(e)
  const tokens = `${visitName(e)} ${secondary} ${e.note || ""} ${e.place_note || ""}`.toLowerCase()
  const clip = (t) => (t.length > 160 ? t.slice(0, 157) + "…" : t)
  const noteLine = e.note ? `<div class="visit-row__note" title="${esc(e.note)}">${icon("sticky-note", "w-3")} ${esc(clip(e.note))}</div>`
    : e.place_note ? `<div class="visit-row__note visit-row__note--place" title="About this place: ${esc(e.place_note)}">${icon("info", "w-3")} ${esc(clip(e.place_note))}</div>` : ""
  return `<li class="visit-row${status === "suggested" ? " visit-row--subdued" : ""}" data-idx="${i}" data-status="${status}" tabindex="0" role="button"
      data-entry-type="visit" data-started-at="${e.start}" data-ended-at="${e.end}" data-group="${esc((e.group || "").toLowerCase())}" data-search-tokens="${esc(tokens)}" aria-label="${esc(name)} · ${hm(e.start)}${status === "suggested" ? " · not confirmed yet" : ""}">
    <span class="visit-row__check"><input type="checkbox" data-check="${i}" aria-label="Select visit for merge" tabindex="-1"></span>
    <div class="visit-row__time">${hm(e.start)}</div>
    <div class="visit-row__rail"><span class="visit-status-dot"></span></div>
    <div class="visit-row__content">
      <div class="visit-row__title"><span>${esc(name)}</span>${kind !== "unknown" && !geocoding ? placeStatsLink(visitName(e), "visit-row__stats") : ""}</div>
      <div class="visit-row__meta">
        ${localChip(e.start, e.tz)}
        ${e.group && e.group.toLowerCase() !== (e.place || "").toLowerCase() ? `<a class="group-chip" href="#place/g/${encodeURIComponent(e.group)}/all" title="Counts as ${esc(e.group)} · see everything about it">${esc(e.group)}</a>` : ""}
        ${secondary ? `<span class="visit-row__address">${esc(secondary)}</span>` : ""}
        <span class="visit-row__points">${e.points} pts</span>
        ${status === "suggested" ? `<span class="visit-tag" title="Not confirmed yet: open ✎ to confirm, rename or drop it"><span class="visit-tag__dot" style="background-color:#f59e0b"></span>review</span>` : ""}
      </div>
      ${noteLine}
    </div>
    <div class="visit-row__actions">
      <button type="button" class="visit-edit-btn" data-edit="${i}" aria-haspopup="dialog" aria-expanded="false" aria-label="Edit ${esc(name)} at ${hm(e.start)}" title="Edit visit">${icon("pencil", "w-3 h-3")}</button>
      <span class="visit-row__duration">${durShort(e.end - e.start)}</span>
    </div>
  </li>`
}
function journeyRow(e, i) {
  const m = modeFor(e.mode, e.vehicle?.role)
  const moving = movingSeconds(e)
  const span = e.end - e.start
  const duration = moving > 0 && moving < span * 0.8 ? `${durShort(moving)} moving` : durShort(span)
  const timing = e.time_uncertain ? "Time uncertain" : e.estimated ? `Est. ${duration}` : duration
  return `<div class="timeline-entry timeline-entry--journey" style="--tl-leg-extra: ${legExtra(span)}px" data-idx="${i}"
      data-entry-type="journey" data-started-at="${e.start}" data-ended-at="${e.end}">
    <div class="journey-leg cursor-pointer" data-leg="${i}" tabindex="0" role="button" aria-expanded="false" aria-label="${esc(m.verb[0].toUpperCase() + m.verb.slice(1))}${e.distance_m > 0 ? `, ${dist(e.distance_m)}` : ""}, ${e.time_uncertain ? "time uncertain" : (e.estimated ? "estimated departure " : "") + hm(e.start)}: show the track">
      <div class="journey-leg__time">${e.estimated ? "≈" : ""}${hm(e.start)}</div>
      <div class="journey-leg__rail-col" aria-hidden="true"></div>
      <div class="journey-leg__summary">
        <span class="journey-leg__verb">${esc(m.verb)}</span>
        ${e.vehicle ? `<span class="journey-leg__sep">·</span><span class="journey-leg__vehicle" title="${esc(e.vehicle.display)}${e.vehicle.role ? ` (${esc(e.vehicle.role)})` : ""}">${icon(vehicleIcon(e.vehicle), "w-3 h-3 journey-leg__vehicle-icon")} ${esc(e.vehicle.name)}</span>` : ""}
        ${e.distance_m > 0 ? `<span class="journey-leg__sep">·</span><span>${dist(e.distance_m)}</span>` : ""}
        <span class="journey-leg__sep">·</span><span>${timing}</span>
        ${localChip(e.start, e.tz, "left ") + (e.tz_end ? localChip(e.end, e.tz_end, "arrived ") : "")}
      </div>
      ${icon("chevron-down", "journey-leg__chevron track-info-chevron")}
    </div>
    <div class="hidden track-info-panel" data-track-frame="${i}"></div>
  </div>`
}
function gapRow(from, to) {
  return `<div class="timeline-entry timeline-entry--gap" style="--tl-leg-extra: ${legExtra(to - from)}px" data-entry-type="gap">
    <div class="gap-leg"><div class="gap-leg__time">${hm(from)}</div><div class="gap-leg__rail-col" aria-hidden="true"></div>
    <div class="gap-leg__summary">${durShort(to - from)} untracked</div><span></span></div></div>`
}
function entryRows(d) {
  let rows = ""
  let prevEnd = d.flight_until || null
  if (d.flight_until) {
    const midnight = dayBounds(ymdOf(new Date(d.flight_until * 1000)))[0].getTime() / 1000
    rows += `<div class="timeline-entry timeline-entry--gap" data-entry-type="gap">
      <div class="gap-leg"><div class="gap-leg__time">${hm(midnight)}</div><div class="gap-leg__rail-col" aria-hidden="true"></div>
      <div class="gap-leg__summary">Flight continued from yesterday · Est. arrival ${hm(d.flight_until)}</div></div></div>`
  }
  d.entries.forEach((e, i) => {
    // An interior stretch with no record at all reads as a dotted rail.
    if (prevEnd !== null && e.start - prevEnd >= 3600) rows += gapRow(prevEnd, e.start)
    rows += e.kind === "stay" ? visitRow(e, i) : journeyRow(e, i)
    prevEnd = e.end
  })
  return rows
}
function selectionBar() {
  return `<div class="selection-bar" id="selection-bar" ${S.selecting ? "" : "hidden"}>
    <span class="selection-bar__count" id="sel-count">Select visits</span>
    <span class="selection-bar__actions">
      <button type="button" class="selection-bar__action selection-bar__merge" data-selact="merged" title="Combine the selected visits into one" disabled>Merge</button>
      <button type="button" class="selection-bar__action selection-bar__confirm" data-selact="confirmed" title="Mark the selected visits as real" disabled>Confirm</button>
      <button type="button" class="selection-bar__action selection-bar__delete" data-selact="declined" title="Remove the visit grouping; your location points stay" disabled>Delete</button>
      <button type="button" class="selection-bar__cancel" id="sel-cancel" title="Cancel" aria-label="Cancel">${icon("x", "w-3.5 h-3.5")}</button>
    </span>
  </div>`
}
function dayModes(d) {
  const md = modeDistances(d)
  const moving = (d.entries || []).filter((e) => e.kind === "move").reduce((t, e) => t + movingSeconds(e), 0)
  if (!md.length && !moving) return ""
  return `<div class="timeline-day-modes">
    ${md.map(([k, v]) => `<span class="mode-chip">${icon(mode(k).icon, "mode-chip__icon")}<span class="sr-only">${esc(mode(k).label)}</span>${dist(v)}</span>`).join("")}
    ${moving ? `<span class="mode-chip mode-chip--muted">${durShort(moving)} moving</span>` : ""}
  </div>`
}
// The visits, journeys, selection bar and footer of a day (shared by the
// single day and a day opened inside a period).
function dayNoteBlock(d) {
  return d.day_note ? `<div class="day-note">${icon("sticky-note", "w-4")}<span>${esc(d.day_note)}</span><button type="button" class="link-btn" data-day-note>Edit</button></div>` : ""
}
function dayBody(d, { range = false } = {}) {
  if (d.error || (!d.entries?.length && !d.flight_until)) {
    const who = currentUser()
    return `${dayNoteBlock(d)}<div class="text-center muted py-8"><p class="text-sm">${d.error ? esc(d.error) : "No visits tracked this day."}</p>
      <p class="text-xs mt-1">Visits are auto-detected from ${who ? esc(who.name) + "'s" : "your"} location data.</p></div>${reviewFooter(d)}`
  }
  return `${geocodeNotice(d)}${dayNoteBlock(d)}${dayModes(d)}
    ${selectionBar()}
    <ol class="timeline-entries" id="entries">${entryRows(d)}</ol>
    <div class="timeline-entries-empty-filtered hidden" id="empty-filtered"><p class="text-sm">No visits match the current search.</p><button type="button" class="btn btn-ghost btn-xs" id="clear-filters">Clear search</button></div>
    ${reviewFooter(d)}
    ${range ? "" : `<footer class="timeline-day-footer">
      <button type="button" class="btn btn-ghost btn-xs btn-square" data-daynav="-1" title="Previous day" aria-label="Previous day">${icon("chevron-left", "w-4 h-4")}</button>
      <button type="button" class="btn btn-ghost btn-xs btn-square" data-daynav="1" title="Next day" aria-label="Next day" ${S.day >= todayYmd() ? "disabled" : ""}>${icon("chevron-right", "w-4 h-4")}</button>
    </footer>`}`
}

let renderedDay = null
function renderDay(data) {
  const main = $(".timeline-main")
  const keep = renderedDay === S.day ? main.scrollTop : 0
  renderedDay = S.day
  const d = data || { entries: [] }
  const n = visitStays(d).length
  const stops = visitStays(d)
  const first = visitName(stops[0] || {}), last = visitName(stops.at(-1) || {})
  const facts = d.error || n < 2 ? "" : first === last && first !== "Unknown place" ? `Round trip from ${first}` : `${first} → ${last}`
  const summary = carried(d) ? `<span>${esc(carriedText(d))}</span>` : `<span>${visitLabel(n)}</span>${facts ? ` · <span class="timeline-day-facts">${esc(facts)}</span>` : ""}`
  frame().innerHTML = `<div class="timeline-day" data-day="${S.day}" data-selection-mode="${S.selecting}">
    <div class="timeline-day-header">
      <div class="timeline-day-header__top">${dayNav(S.day)}${dayActions(n >= 2)}</div>
      ${d.entries?.length ? `<p class="timeline-day-header__summary">${summary}</p>` : ""}
    </div>
    ${dayBody(d)}
  </div>`
  main.scrollTo({ top: keep, behavior: "instant" })
  // A re-render (the live update, addresses arriving) keeps the stop that was picked open.
  if (S.selectedVisit !== null) $$("#timeline-feed-frame .visit-row").forEach((li) => li.classList.toggle("visit-row--selected", Number(li.dataset.idx) === S.selectedVisit))
  afterRender(d)
}
// A day with no fixes of its own: the stay on it is carried over from the last fix before it, not something seen.
const carried = (d) => !d.error && d.points === 0 && d.entries?.length > 0
const carriedText = (d) => { const n = shortName(visitStays(d)[0] || {}); return n ? `No data this day · last seen at ${n}` : "No data this day" }
function afterRender(d) {
  paintTags(visitStays(d))
}
// Groups (Home, Work…) and named places as chips that filter the visits shown.
function paintTags(stays) {
  const named = [...new Set(stays.filter((s) => s.place).map((s) => s.place))]
  const groups = [...new Map(stays.filter((s) => s.group).map((s) => [s.group.toLowerCase(), s.group])).values()]
  $("#place-tags-section").hidden = !named.length && !groups.length
  $("#place-tags").innerHTML = groups.map((g) => `<button type="button" class="tag-chip tag-chip--toggle tag-chip--group" style="background-color: ${groupColor(g)};" data-group="${esc(g.toLowerCase())}" aria-pressed="false" title="Show only visits in the group ${esc(g)}">${esc(g)}</button>`).join("") + named.map((p) => `<button type="button" class="tag-chip tag-chip--toggle" style="background-color: #16a34a;" data-tag="${esc(p.toLowerCase())}" aria-pressed="false">${esc(p)}</button>`).join("")
  applyVisitFilters()
}

// -- a period of several days, read like a diary from its latest day back
let rangeReq = 0
const rangeDays = new Map() // the days the diary on screen was built from, by date
// Keep the cached full day intact when a trip occupies only part of it.
function diarySlice(d) {
  if (!d.entries || d.error) return d
  const from = Math.floor(S.start / 1000), to = Math.floor(S.end / 1000) + 1
  const entries = d.entries.filter(e => e.end > from && e.start < to)
  const track = (d.track || []).filter(p => p[0] >= from && p[0] <= to)
  return { ...d, entries, track, points: track.length, distance_m: entries.reduce((n, e) => n + (e.distance_m || 0), 0) }
}
async function showRange(fit) {
  const req = ++rangeReq
  renderedDay = null
  S.day = null
  S.dayData = null
  clearSelection()
  drawDayOnMap(false)
  const days = periodDayList()
  frame().toggleAttribute("busy", true)
  // Many days take a moment: count them in as they arrive.
  let got = 0
  const counting = days.length > 7
  if (counting) progress(`Loading ${days.length} days…`)
  const [, all] = await Promise.all([loadPeriod(fit), Promise.all(days.map((d) => fetchDay(d).then((x) => { got++; if (counting && req === rangeReq) progress(`Loading days… ${got} of ${days.length}`); return x })))])
  if (req !== rangeReq) return
  if (counting) $("#progress").classList.remove("visible")
  frame().removeAttribute("busy")
  rangeDays.clear()
  all.forEach((d, i) => {
    all[i] = diarySlice(d)
    rangeDays.set(d.date, all[i])
  })
  updateRangeStats()
  const withData = all.filter((d) => !d.error && d.entries?.length && !carried(d))
  const visits = withData.reduce((t, d) => t + visitStays(d).length, 0)
  const f = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" })
  const label = f.formatRange ? f.formatRange(atNoon(days[0]), atNoon(days.at(-1))) : `${days[0]} – ${days.at(-1)}`
  const clamped = periodDayList(400).length > days.length
  frame().innerHTML = `<div>
    <div class="timeline-range-head" data-range-start="${days[0]}" data-range-end="${days.at(-1)}">
      <div class="min-w-0">
        <button type="button" class="btn btn-ghost btn-xs btn-square range-step" data-step="-1" aria-label="Previous period">${icon("chevron-left", "w-4 h-4")}</button>
        <div class="font-semibold text-sm">${esc(label)}</div>
        <div class="timeline-range-head__meta">${days.length} days · ${visitLabel(visits)}</div>
        ${clamped ? `<div class="timeline-range-head__meta">Showing the latest ${days.length} days</div>` : ""}
        <button type="button" class="btn btn-ghost btn-xs btn-square range-step" data-step="1" aria-label="Next period"${periodLastDay() >= todayYmd() ? " disabled" : ""}>${icon("chevron-right", "w-4 h-4")}</button>
      </div>
      <div class="flex items-center gap-1"><button type="button" class="btn btn-ghost btn-xs" id="all-days" hidden>All days</button></div>
    </div>
    ${withData.length ? all.slice().reverse().map((d) => (withData.includes(d) ? diaryDay(d) : emptyDay(d))).join("") : `<div class="timeline-day"><div class="text-center muted py-8"><p class="text-sm">No visits tracked in this period.</p></div></div>`}
  </div>`
  frame().querySelectorAll(".range-step").forEach((b) => (b.onclick = () => shiftPeriod(+b.dataset.step)))
  $(".timeline-main").scrollTo({ top: 0, behavior: "instant" })
  paintTags(withData.flatMap(visitStays))
}
function diaryDay(d) {
  const date = utcDate(d.date)
  const n = visitStays(d).length
  const facts = factsLine(d)
  return `<section class="timeline-diary-day"><details class="timeline-day" name="timeline-range-day" data-day="${d.date}">
    <summary class="timeline-day-header timeline-day-header--range timeline-diary-head">
      <span class="timeline-diary-head__number">${date.getUTCDate()}</span>
      <span class="min-w-0">
        <span class="timeline-diary-head__weekday">${esc(new Intl.DateTimeFormat(undefined, { weekday: "long", timeZone: "UTC" }).format(date))}</span>
        <span class="timeline-diary-head__month">${esc(fmt.month.format(date))}</span>
      </span>
      <span class="timeline-day-header__meta ml-auto"><span>${visitLabel(n)}</span>${icon("chevron-down", "timeline-day-chevron")}</span>
      ${facts ? `<span class="timeline-diary-head__facts">${esc(facts)}</span>` : ""}
    </summary>
    <div class="timeline-diary-body"></div>
  </details></section>`
}
// A day of the period with nothing recorded: a line saying so, so the list has every day of the period in it.
function emptyDay(d) {
  const date = utcDate(d.date)
  const what = d.error ? "Couldn't load this day" : d.date === todayYmd() ? "Nothing recorded yet today" : carried(d) ? carriedText(d) : "No data"
  return `<section class="timeline-diary-day timeline-diary-day--empty" data-day="${d.date}"><div class="timeline-day-header timeline-day-header--range timeline-diary-head">
      <span class="timeline-diary-head__number">${date.getUTCDate()}</span>
      <span class="min-w-0">
        <span class="timeline-diary-head__weekday">${esc(new Intl.DateTimeFormat(undefined, { weekday: "long", timeZone: "UTC" }).format(date))}</span>
        <span class="timeline-diary-head__month">${esc(fmt.month.format(date))}</span>
      </span>
      <span class="timeline-day-header__meta ml-auto muted">${esc(what)}</span>
    </div></section>`
}
// Opening a day of the period selects it on the map; closing it goes back.
async function rangeDayToggled(det, { resume = false } = {}) {
  const day = det.dataset.day
  const body = det.querySelector(".timeline-diary-body")
  if (det.open) {
    if (body.hasChildNodes()) return
    // Days that are today's, or still waiting for their addresses, are not kept in the cache, so the day the
    // heading was drawn from is used; and a day still waiting for addresses is fetched again to pick them up.
    let d = rangeDays.get(day)
    if (!d || (!resume && d.geocoding_pending > 0)) {
      d = diarySlice(await fetchDay(day, true))
      rangeDays.set(day, d)
      if (!det.open) return
    }
    S.day = day
    S.dayData = d && !d.error ? d : null
    clearSelection()
    body.innerHTML = `<div class="flex justify-end px-2">${dayActions(visitStays(d).length >= 2)}</div>${dayBody(d || { entries: [] }, { range: true })}`
    $("#all-days").hidden = false
    if (!keepCamera) replay.showDay(day) // the seekbar goes to the day opened (the replay opening it is already there)
    drawDayOnMap(!keepCamera && !resume)
    keepCamera = false
    applyVisitFilters()
    if (!resume) setTimeout(() => det.scrollIntoView({ block: "start", behavior: "smooth" }), 50)
  } else if (!$("details.timeline-day[open]")) {
    body.innerHTML = ""
    S.day = null
    S.dayData = null
    clearSelection()
    $("#all-days").hidden = true
    drawDayOnMap(false)
    fitToPoints(S.points)
  } else body.innerHTML = ""
}
// Replay crossing into another day of the period opens that day, leaving
// the camera with the replay (timeline_feed_controller.js selectInRange).
let keepCamera = false
document.addEventListener("replay:day-changed", (e) => {
  const det = $(`#timeline-feed-frame details.timeline-day[data-day="${e.detail.day}"]`)
  if (!det || det.open) return
  keepCamera = true
  det.open = true
})
// A day tab on the seekbar: that day opens in the list and the map goes to all of it.
document.addEventListener("replay:day-picked", (e) => {
  const day = e.detail.day
  const det = $(`#timeline-feed-frame details.timeline-day[data-day="${day}"]`)
  if (det && !det.open) det.open = true // rangeDayToggled draws it and frames it
  else if (S.day === day && S.dayData) { selectVisit(-1, false); clearSelection(); drawDayOnMap(true) }
  else if (S.panel === "timeline" && periodIsDay()) selectDay(day, true)
  else if (S.points?.length) {
    const pts = S.points.filter((p) => ymdOf(new Date(p[0] * 1000)) === day)
    if (pts.length) fitToPoints(pts)
  }
})
function stepRangeDay(dir) {
  const days = $$("details.timeline-day[name]").sort((a, b) => (a.dataset.day < b.dataset.day ? -1 : 1))
  const next = days[days.findIndex((x) => x.open) + dir]
  if (next) next.open = true
}

// Declined and merged visits leave the list; this lets you take them back.
function reviewFooter(data) {
  const rs = (data?.reviews || []).filter((r) => r.status !== "confirmed")
  if (!rs.length) return ""
  return `<button type="button" class="timeline-lowconf-toggle" aria-expanded="false" data-review-undo>${rs.length} ${rs.length === 1 ? "visit" : "visits"} removed in review</button>
    <ul class="review-undo" hidden>${rs.map((r) => `<li><span>${r.status === "declined" ? "Deleted" : "Merged"} ${hm(r.start)}–${hm(r.end)}</span><button type="button" class="btn btn-ghost btn-xs" data-unreview="${r.id}">${icon("undo-2", "w-3")} Undo</button></li>`).join("")}</ul>`
}

function applyVisitFilters() {
  const q = $("#visit-search").value.trim().toLowerCase()
  const tags = $$("#place-tags [data-tag].tag-chip--active").map((t) => t.dataset.tag)
  const groups = $$("#place-tags [data-group].tag-chip--active").map((t) => t.dataset.group) // any of the groups chosen
  let visible = 0, total = 0
  $$("#timeline-feed-frame .visit-row").forEach((li) => {
    total++
    const tok = li.dataset.searchTokens || ""
    const ok = (!q || tok.includes(q)) && tags.every((t) => tok.includes(t)) && (!groups.length || groups.includes(li.dataset.group || ""))
    li.classList.toggle("visit-row--hidden", !ok)
    if (ok) visible++
  })
  $("#empty-filtered")?.classList.toggle("hidden", !(total && !visible))
}

// ---- visit review --------------------------------------------------------
async function review(status, entries, { silent, sheet } = {}) {
  if (!entries.length) return
  const items = status === "merged"
    ? [{ start: entries[0].start, end: entries.at(-1).end }]
    : entries.map((e) => ({ start: e.start, end: e.end }))
  try {
    const r = await api("api/visits/review", { method: "POST", body: { user: S.userId, status, items } })
    dayCacheC.clear()
    S.selecting = false
    await refreshTimeline()
    if (sheet) sheet.close()
    if (!silent) {
      const what = { confirmed: "Confirmed", declined: "Deleted", merged: "Merged" }[status]
      toast(`${what} ${status === "merged" ? entries.length + " visits" : entries.length === 1 ? "1 visit" : entries.length + " visits"}`, "success", {
        label: "Undo",
        fn: () => attempt(async () => { for (const id of r.ids || []) await api(`api/visits/review/${id}`, { method: "DELETE" }); dayCacheC.clear(); await refreshTimeline() }, "Couldn't undo"),
      })
    }
  } catch (err) { toast(err.message, "error") }
}
// Reload what the timeline shows after an edit, keeping its place.
async function refreshTimeline() {
  loadVehicles()
  if (S.panel !== "timeline") return loadPeriod(false)
  if (periodIsDay()) return selectDay(S.day, false)
  const open = S.day
  await showRange(false)
  const det = open && $(`details.timeline-day[data-day="${open}"]`)
  if (det) {
    det.open = true
    await rangeDayToggled(det, { resume: true })
    if (!$(".action-sheet[open]")) det.scrollIntoView({ block: "start" })
  }
}
function selectedEntries() {
  return $$("#timeline-feed-frame [data-check]:checked").map((c) => S.dayData.entries[Number(c.dataset.check)]).sort((a, b) => a.start - b.start)
}
function updateSelectionBar() {
  const sel = selectedEntries()
  $$("#timeline-feed-frame .visit-row").forEach((r) => r.classList.toggle("visit-row--checked", !!r.querySelector("[data-check]:checked")))
  const c = $("#sel-count")
  if (c) c.textContent = sel.length ? `${sel.length} selected` : "Select visits"
  $$("[data-selact]").forEach((b) => (b.disabled = b.dataset.selact === "merged" ? sel.length < 2 : !sel.length))
}
function setSelecting(on) {
  S.selecting = on
  $$("#timeline-feed-frame .timeline-day").forEach((d) => (d.dataset.selectionMode = on))
  $$("#timeline-feed-frame .selection-bar").forEach((b) => (b.hidden = !on))
  if (!on) $$("#timeline-feed-frame [data-check]").forEach((c) => (c.checked = false))
  updateSelectionBar()
}

// ---------------------------------------------------------------- the day on the map
// Visits as circles with HTML labels (Dawarich's visits layer); hovering a
// row dims everything outside its time, as timeline_map_bridge.js does.
let labels = []
function drawDayOnMap(fit) {
  seekRow = null
  if (S.dayData) replay.feedDay(S.dayData)
  syncListWindow()
  if (!map?.getSource("visits")) return
  labels.forEach((m) => m.remove())
  labels = []
  const d = S.dayData
  if (!d || S.panel !== "timeline") {
    if (map.getLayer("places-label")) map.setLayoutProperty("places-label", "visibility", S.layers.places ? "visible" : "none")
    setData("visits", EMPTY)
    restoreHighlight()
    return
  }
  drawVisits()
  applyLayerVisibility()
  if (map.getLayer("places-label")) map.setLayoutProperty("places-label", "visibility", "none")
  dayHighlight()
  if (fit && d.track.length) scheduleFit(d.track)
}
// The day's stops as circles with names: with the Visits layer on, and always while editing points. (Off by default:
// the playhead and the list say where you were.) Three stops at Home get one label, not three on top of each other.
function drawVisits() {
  labels.forEach((m) => m.remove())
  labels = []
  const d = S.dayData
  if (!d || !map?.getSource("visits")) return
  if (!(S.editing || S.layers.visits) || S.panel !== "timeline") return setData("visits", EMPTY)
  const stays = d.entries.map((e, i) => ({ e, i })).filter((x) => x.e.kind === "stay")
  setData("visits", {
    type: "FeatureCollection",
    features: stays.map(({ e, i }) => ({ type: "Feature", properties: { idx: i }, geometry: { type: "Point", coordinates: [e.lon, e.lat] } })),
  })
  const named = [] // one label per place: three stops at Home read "Home" once, not three times over each other
  stays.forEach(({ e, i }) => {
    const el = document.createElement("div")
    el.className = "map-html-label map-html-label--visits"
    el.dataset.idx = i
    el.textContent = visitKind(e) === "unknown" ? "" : visitName(e)
    const near = el.textContent && named.some((n) => n.t === el.textContent && Math.hypot((n.lat - e.lat) * 111000, (n.lon - e.lon) * 111000 * Math.cos((e.lat * Math.PI) / 180)) < 80)
    if (near) { el.dataset.dup = "1"; el.style.display = "none" }
    else if (el.textContent) named.push({ t: el.textContent, lat: e.lat, lon: e.lon })
    labels.push(new maplibregl.Marker({ element: el, anchor: "top", offset: [0, 14] }).setLngLat([e.lon, e.lat]).addTo(map))
  })
}
// One fit at a time, after the panel has slid in (its resize would cut a
// running camera animation short).
let fitTimer
function scheduleFit(track) {
  clearTimeout(fitTimer)
  fitTimer = setTimeout(() => { if (!map) return; map.resize(); applyInset(0); fitToPoints(track, 60, 800) }, Math.max(0, slideUntil - performance.now()) + 30)
}
// A journey that starts after the last fix at its place (the stay was extended through a silence) also takes
// that fix, so the line leaves from where the person was and not from the first fix out on the road.
const rawLegCoords = (e) => {
  const tr = S.dayData?.track || []
  let a = tr.findIndex((p) => p[0] >= e.start - 1)
  if (a < 0) return []
  if (a > 0 && tr[a][0] > e.start + 1) a--
  return tr.slice(a).filter((p) => p[0] <= e.end + 1).map((p) => [p[2], p[1]])
}
const legCoords = (e) => (e.kind === "move" && S.tracks?.find((t) => t.start === e.start)?.coords) || rawLegCoords(e)
// The day's journeys as lines (a stop's own points are not a line).
const dayLinesFC = (d) => ({
  type: "FeatureCollection",
  features: (d.entries || []).filter((e) => e.kind === "move").map(legCoords).filter((c) => c.length > 1)
    .map((c) => ({ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: c } })),
})
const lineFC = (c) => ({ type: "FeatureCollection", features: c.length > 1 ? [{ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: c } }] : [] })

// Inside a period, the selected day stands out and the rest steps back.
function dayHighlight() {
  const d = S.dayData
  if (!d || periodIsDay()) return restoreHighlight()
  setRouteOpacity(0.04)
  setData("leg-hover", dayLinesFC(d))
}
function setRouteOpacity(o) {
  const st = S.settings
  for (const id of ["routes", "speed-routes"]) if (map.getLayer(id)) map.setPaintProperty(id, "line-opacity", o === null ? st.opacity : o)
  if (map.getLayer("points")) { map.setPaintProperty("points", "circle-opacity", o ?? 1); map.setPaintProperty("points", "circle-stroke-opacity", o ?? 1) }
}
// sel: the row in focus (or null: none), hi/lo its and the others' opacity;
// no arguments puts everything back.
function setVisitOpacity(sel, hi, lo) {
  if (!map.getLayer("visits")) return
  const reset = hi === undefined
  const expr = reset ? 0.9 : sel === null ? lo : ["case", ["==", ["get", "idx"], sel], hi, lo]
  map.setPaintProperty("visits", "circle-opacity", expr)
  map.setPaintProperty("visits", "circle-stroke-opacity", reset ? 1 : expr)
  labels.forEach((m) => { const k = Number(m.getElement().dataset.idx); m.getElement().style.opacity = reset ? "" : k === sel ? hi : lo })
}
function entryHover(el) {
  if (!S.dayData || !map) return
  const i = Number(el.dataset.idx)
  const e = S.dayData.entries[i]
  if (!e) return
  setRouteOpacity(0.08)
  setData("leg-hover", e.kind === "move" ? lineFC(legCoords(e)) : EMPTY)
  if (e.kind === "stay") {
    setVisitOpacity(i, 1, 0.15)
    if (map.getLayer("visits-halo") && S.selectedVisit === null) map.setFilter("visits-halo", ["==", ["get", "idx"], i])
  } else setVisitOpacity(null, 0, 0.05)
}
function entryUnhover() {
  if (!map) return
  restoreHighlight()
  if (map.getLayer("visits-halo")) map.setFilter("visits-halo", ["==", ["get", "idx"], S.selectedVisit ?? -1])
}
function restoreHighlight() {
  if (!map?.getLayer("routes")) return
  if (S.dayData && !periodIsDay()) {
    setRouteOpacity(0.04)
    setData("leg-hover", dayLinesFC(S.dayData))
  } else {
    setRouteOpacity(null)
    setData("leg-hover", EMPTY)
  }
  if (S.dayData) setVisitOpacity()
}

// A selected track: white border and a flowing gradient in its color
// (tracks_layer.js's selection + _buildFlowGradient).
let flowRaf = 0, flowColor = "#6366f1", flowLength = 0
function flowGradient(phase) {
  const n = Math.max(3, Math.min(24, Math.round(flowLength / 400))), dash = 0.15, soft = 0.04
  const hi = "rgba(255,255,255,0.5)", period = 1 / n
  const stops = []
  for (let i = -1; i <= n; i++) {
    const c = (i + phase) * period, h = (dash * period) / 2
    for (const [pos, col] of [[c - h - soft, flowColor], [c - h, hi], [c + h, hi], [c + h + soft, flowColor]]) if (pos >= 0 && pos <= 1) stops.push([pos, col])
  }
  stops.sort((a, b) => a[0] - b[0])
  if (!stops.length || stops[0][0] > 0) stops.unshift([0, flowColor])
  if (stops.at(-1)[0] < 1) stops.push([1, flowColor])
  const expr = ["interpolate", ["linear"], ["line-progress"]]
  stops.forEach(([p, c], k) => { if (k < stops.length - 1 && Math.abs(p - stops[k + 1][0]) < 1e-6) return; expr.push(p, c) })
  return expr
}
function selectTrack(coords, color) {
  cancelAnimationFrame(flowRaf)
  setData("sel", lineFC(coords))
  if (coords.length < 2) return
  flowColor = color
  flowLength = coords.reduce((t, c, k) => (k ? t + haversine([0, coords[k - 1][1], coords[k - 1][0]], [0, c[1], c[0]]) : 0), 0)
  let phase = 0, last = 0, lastPaint = 0
  const anim = (ts) => {
    if (!map.getLayer("sel-flow")) return
    if (last) phase = (phase + ((ts - last) / 1000) * 0.25) % 1
    last = ts
    if (ts - lastPaint > 33) { map.setPaintProperty("sel-flow", "line-gradient", flowGradient(phase)); lastPaint = ts }
    flowRaf = requestAnimationFrame(anim)
  }
  flowRaf = requestAnimationFrame(anim)
}
function clearSelection() {
  cancelAnimationFrame(flowRaf)
  if (!map?.getSource("sel")) return
  setData("sel", EMPTY)
  setData("seg-hl", EMPTY)
  setData("leg-points", EMPTY)
}

function selectVisit(idx, fly) {
  S.selectedVisit = idx
  const e = S.dayData?.entries[idx]
  $$("#timeline-feed-frame .visit-row").forEach((li) => li.classList.toggle("visit-row--selected", Number(li.dataset.idx) === idx))
  if (map.getLayer("visits-halo")) map.setFilter("visits-halo", ["==", ["get", "idx"], e?.kind === "stay" ? idx : -1])
  if (e && fly) map.flyTo({ center: [e.lon, e.lat], zoom: 15, duration: 600 })
}

function visitPopup(idx) {
  const e = S.dayData?.entries[idx]
  if (!e) return
  new maplibregl.Popup({ offset: 16, maxWidth: "300px" }).setLngLat([e.lon, e.lat]).setHTML(`
    <div class="popup-header">${esc(visitName(e))}</div>
    ${e.address?.secondary && !e.place ? `<div class="popup-sub">${esc(e.address.secondary)}</div>` : ""}
    <div class="popup-row"><span class="label">Arrived</span><span class="value">${hm(e.start)}</span></div>
    <div class="popup-row"><span class="label">Left</span><span class="value">${hm(e.end)}</span></div>
    ${localChip(e.start, e.tz) ? `<div class="popup-row"><span class="label">There</span><span class="value">${localChip(e.start, e.tz)}</span></div>` : ""}
    <div class="popup-row"><span class="label">Duration</span><span class="value">${durShort(e.end - e.start)}</span></div>
    <div class="popup-row"><span class="label">Points</span><span class="value">${e.points}</span></div>
    ${visitKind(e) !== "unknown" ? `<div class="popup-actions"><a class="btn btn-xs btn-outline" href="#place/p/${encodeURIComponent(visitName(e))}/all">${icon("chart-column", "w-3 h-3")} Place stats</a></div>` : ""}`).addTo(map)
}

// -- a journey's card: track_info + the condensed segment legs
const SHORT_LEG = 300, STOP_GAP = 240
function displayLegs(e) {
  const segs = (e.segments?.length ? e.segments : [{ mode: e.mode, start: e.start, end: e.end, distance_m: e.distance_m }]).slice().sort((a, b) => a.start - b.start)
  const moving = segs.filter((s) => s.mode !== "stationary")
  if (!moving.length) return null
  const units = moving.map((s) => ({ kind: s.mode === "unknown" && !s.corrected ? "uncertain" : "leg", mode: s.mode, seg: s, distance: s.distance_m || 0, start: s.start, end: s.end, short: !s.corrected && s.end - s.start < SHORT_LEG }))
  const grouped = []
  let run = []
  const flush = () => { if (run.length >= 2) grouped.push({ kind: "transfer", distance: run.reduce((t, u) => t + u.distance, 0), start: run[0].start, end: run.at(-1).end, count: run.length }); else grouped.push(...run); run = [] }
  for (const u of units) {
    if (u.short && (!run.length || u.start - run.at(-1).end < STOP_GAP)) run.push(u)
    else { flush(); u.short ? run.push(u) : grouped.push(u) }
  }
  flush()
  const items = []
  grouped.forEach((u, k) => {
    if (k) { const gap = u.start - grouped[k - 1].end; if (gap >= STOP_GAP) items.push({ kind: "stop", duration: gap }) }
    items.push(u)
  })
  const total = segs.at(-1).end - segs[0].start
  const spans = []
  let cursor = segs[0].start
  const pct = (s) => Math.round((s / total) * 1000) / 10
  if (total > 0) {
    for (const u of grouped) {
      if (u.start > cursor) spans.push({ kind: "gap", percent: pct(u.start - cursor) })
      spans.push({ kind: u.kind === "leg" ? "mode" : "uncertain", mode: u.mode, percent: pct(u.end - u.start) })
      cursor = u.end
    }
    if (segs.at(-1).end > cursor) spans.push({ kind: "gap", percent: pct(segs.at(-1).end - cursor) })
  }
  return { items, spans, segs }
}
// ---- vehicles on a journey (vehicles.go): which one, why, and correcting it
let VEH = { list: [], names: {} }
const loadVehicles = () => vehicleChoices().then((c) => { VEH = c })
loadVehicles()
const OTHER_VEHICLE = -1
// The app draws a vehicle as its mode: a car for anything driven (and for a vehicle with no mode), a bike, a ship, a bus.
const vehicleIcon = (v) => ({ cycling: "bike", motorcycle: "bike", boat: "ship", bus: "bus" })[v?.mode] || "car"
const vehName = (id) => (id === OTHER_VEHICLE ? "Another vehicle" : VEH.names[id] || "A vehicle")
const SEAT_NAMES = { driver: "Driver", passenger: "Passenger", "": "Not sure" }
// A leg's vehicle choice as the picker holds it: "auto" (Detected), a vehicle's id, -1 (another vehicle), 0 (not in one).
const legChoice = (seg) => (seg.vehicle_from === "corrected" ? String(seg.vehicle || 0) : "auto")
function vehicleSelect(seg, cls = "segment-leg__select") {
  const cur = legChoice(seg)
  const detected = seg.vehicle && seg.vehicle_from !== "corrected" ? `Detected: ${vehName(seg.vehicle)}` : "Detected"
  const opts = [["auto", detected], ...VEH.list.map((v) => [String(v.id), v.display]), [String(OTHER_VEHICLE), "Another vehicle"], ["0", "Not in a vehicle"]]
  // A vehicle that is archived or gone is still what the leg says: keep it selectable so the picker does not lie.
  if (/^\d+$/.test(cur) && cur !== "0" && !opts.some(([v]) => v === cur)) opts.splice(1, 0, [cur, vehName(Number(cur))])
  return `<select class="${cls}" data-setvehicle="${seg.start}:${seg.end}" aria-label="Vehicle, currently ${esc(vehicleLabel(seg))}">
    ${opts.map(([v, t]) => `<option value="${esc(v)}"${v === cur ? " selected" : ""}>${esc(t)}</option>`).join("")}
  </select>`
}
const vehicleLabel = (seg) => (seg.vehicle ? vehName(seg.vehicle) : seg.vehicle_from === "corrected" ? "Not in a vehicle" : "No vehicle")
function seatSelect(seg, cls = "segment-leg__select") {
  const cur = seg.vehicle_role || ""
  return `<select class="${cls}" data-setseat="${seg.start}:${seg.end}" data-vehicle="${seg.vehicle}" aria-label="Seat, currently ${esc(SEAT_NAMES[cur])}">
    ${Object.entries(SEAT_NAMES).map(([v, t]) => `<option value="${v}"${v === cur ? " selected" : ""}>${esc(t)}</option>`).join("")}
  </select>`
}
// Why a leg has its vehicle, in the person's words: the signal that said so, the trip it was filled in from, or them.
// How the seat came to be what it is, in words: the user's own rules are numbered as in Settings → Vehicles.
function seatWhy(seg) {
  const w = seg.vehicle_seat_why || ""
  const driver = seg.vehicle_role === "driver"
  if (w === "ride_along") return "the matching drive already has a driver"
  if (w === "signal") return "the seat comes from the signal"
  if (w.startsWith("rule:")) return `the seat comes from your rule ${w.slice(5)}`
  if (w === "strong") return driver ? "theirs was the strong connection" : "someone else had the strong connection"
  if (w === "usually") return driver ? "they usually drive it" : "someone who usually drives it was along"
  if (w === "alone") return driver ? "alone in it, and they usually drive it" : "alone in it, and they usually ride"
  if (w === "unsure") return "nothing says who was driving"
  if (w === "off") return "no rule fits, and guessing is off"
  return ""
}
function vehicleWhy(seg) {
  const seat = seg.vehicle_role ? ` · ${seg.vehicle_role}` : ""
  const sw = seatWhy(seg)
  const seatNote = sw && seg.vehicle_from !== "corrected" ? `<br>Seat: ${esc(sw)}` : ""
  if (seg.vehicle_from === "corrected") return seg.vehicle ? `${esc(vehName(seg.vehicle))}${seat} · you set this` : "Not in a vehicle · you set this"
  if (seg.vehicle_from === "ride_along") return `${esc(vehName(seg.vehicle))}${seat} · likely shared ride based on matching GPS tracks${seatNote}`
  if (seg.vehicle && seg.vehicle_from === "fill") return `${esc(vehName(seg.vehicle))}${seat} · filled in: same trip as the next leg${seatNote}`
  if (seg.vehicle) {
    const [entity, value] = (seg.vehicle_signal || "").split(" = ")
    return `${esc(vehName(seg.vehicle))}${seat}${entity ? ` · from <code>${esc(entity)}</code>${value ? ` = <code>${esc(value)}</code>` : ""}` : ""}${seatNote}`
  }
  return seg.vehicle_note ? esc(seg.vehicle_note) : ""
}
// The journey-level pickers: they apply to every leg that is not walking, running or stopped.
const VEHICLE_FREE = new Set(["walking", "running", "stationary"])
function journeyVehicleControls(e) {
  const legs = (e.segments || []).filter((s) => !VEHICLE_FREE.has(s.mode))
  if (!legs.length || !S.userId) return ""
  const corrected = legs.filter((s) => s.vehicle_from === "corrected")
  const first = corrected[0]
  const same = corrected.length === legs.length && corrected.every((s) => s.vehicle === first.vehicle)
  const cur = !corrected.length ? "auto" : same ? String(first.vehicle) : "mixed"
  const seat = same && first.vehicle ? first.vehicle_role || "" : ""
  const opts = [["auto", "Detected"], ...VEH.list.map((v) => [String(v.id), v.display]), [String(OTHER_VEHICLE), "Another vehicle"], ["0", "Not in a vehicle"]]
  if (cur === "mixed") opts.push(["mixed", "Different for different legs"])
  else if (/^\d+$/.test(cur) && cur !== "0" && !opts.some(([v]) => v === cur)) opts.splice(1, 0, [cur, vehName(Number(cur))])
  return `<div class="track-info-vehicle">
    <label class="track-info-vehicle__field"><span class="track-info-stats__label">Vehicle</span>
      <select class="select select-xs select-bordered" data-journeyvehicle="${e.start}:${e.end}" aria-label="Vehicle for this journey">
        ${opts.map(([v, t]) => `<option value="${esc(v)}"${v === cur ? " selected" : ""}${v === "mixed" ? " disabled" : ""}>${esc(t)}</option>`).join("")}
      </select></label>
    ${same && first.vehicle ? `<label class="track-info-vehicle__field"><span class="track-info-stats__label">Seat</span>
      <select class="select select-xs select-bordered" data-journeyseat="${e.start}:${e.end}" aria-label="Seat for this journey">
        ${Object.entries(SEAT_NAMES).map(([v, t]) => `<option value="${v}"${v === seat ? " selected" : ""}>${esc(t)}</option>`).join("")}
      </select></label>` : ""}
  </div>`
}
const EDIT_MODES = ["unknown", "stationary", "walking", "running", "cycling", "driving", "bus", "train", "flying", "boat", "motorcycle"]
const MODE_NAMES = { unknown: "Unknown", stationary: "Stationary" }
const modeName = (m) => MODE_NAMES[m] || mode(m).label
function modeSelect(seg, label, cls = "segment-leg__select") {
  return `<select class="${cls}" data-setmode="${seg.start}:${seg.end}" aria-label="Transportation mode, currently ${esc(label)}">
    ${EDIT_MODES.map((m) => `<option value="${m}"${m === seg.mode ? " selected" : ""}>${esc(modeName(m))}</option>`).join("")}
    ${seg.corrected ? `<option value="auto">Restore auto-detection</option>` : ""}
  </select>`
}
const nums = (distance, duration) => `<span class="segment-leg__nums"><span class="segment-leg__mid" aria-hidden="true">·</span>${dist(distance)}<span class="segment-leg__mid" aria-hidden="true">·</span>${durShort(duration)}</span>`
function legsHTML(e) {
  const dl = displayLegs(e)
  if (!dl) return `<p class="text-sm muted">No movement detected on this track.</p>`
  const ribbon = `<div class="segment-ribbon" aria-hidden="true">${dl.spans.map((s) => s.kind === "mode" ? `<i style="width: ${s.percent}%; background: ${modeVar(s.mode)}"></i>` : `<i class="segment-ribbon__${s.kind === "gap" ? "gap" : "uncertain"}" style="width: ${s.percent}%"></i>`).join("")}</div>`
  const items = dl.items.map((it) => {
    if (it.kind === "stop") return `<div class="segment-stop">stop · ${durShort(it.duration)}</div>`
    if (it.kind === "transfer") return `<div class="segment-leg segment-leg--neutral" title="${it.count} short stretches in a row, each too brief to tell how you moved">${icon("route", "segment-leg__icon")}<span class="segment-leg__mode">short moves</span>${nums(it.distance, it.end - it.start)}</div>`
    const label = it.kind === "uncertain" ? "moving" : modeName(it.mode)
    return `<div class="segment-leg${it.kind === "uncertain" ? " segment-leg--neutral" : ""}" data-seg="${it.start}:${it.end}:${it.mode}">
      ${icon(it.kind === "uncertain" ? "route" : mode(it.mode).icon, "segment-leg__icon")}
      <form class="segment-leg__form" onsubmit="return false"><label class="segment-leg__mode segment-leg__mode--editable"><span>${esc(label)}</span>${icon("chevron-down", "segment-leg__caret")}${modeSelect(it.seg, label)}</label></form>
      ${nums(it.distance, it.end - it.start)}
      ${it.kind === "leg" && S.userId ? vehicleControls(it.seg) : ""}
    </div>`
  }).join("")
  const raw = dl.segs.map((s) => `<div class="segment-row flex items-center gap-2 py-1 text-sm" data-seg="${s.start}:${s.end}:${s.mode}">
      ${icon(mode(s.mode).icon, "segment-row__icon")}
      <label class="segment-row__label">${esc(modeName(s.mode))}<span class="segment-row__caret" aria-hidden="true">▾</span>${modeSelect(s, modeName(s.mode), "segment-row__select")}</label>
      ${s.corrected ? `<span class="segment-row__edited" title="Edited by you">${icon("square-pen", "w-3 h-3")}</span>` : ""}
      <span class="text-xs muted truncate min-w-0 tabular-nums"><span aria-hidden="true" class="opacity-40 mr-1">·</span>${dist(s.distance_m || 0)}<span aria-hidden="true" class="opacity-40 mx-1">·</span>${durShort(s.end - s.start)}</span>
    </div>`).join("")
  return `<div class="track-segments">
    <div class="segment-legs">${ribbon}${items}</div>
    <details class="segment-rawlist"><summary>All segments (${dl.segs.length})</summary><div class="segment-rawlist__rows">${raw}</div></details>
  </div>`
}
function trackCard(e, idx) {
  const n = S.dayData.entries.slice(0, idx + 1).filter((x) => x.kind === "move").length
  const avg = e.avg_kmh || (e.end > e.start ? (e.distance_m / (e.end - e.start)) * 3.6 : 0)
  return `<div class="track-info-card">
    <div class="track-info-card__id">Track #${n}</div>
    ${e.time_uncertain ? '<p class="text-xs muted">These GPS fixes are too far apart for the recorded time. Speed is unavailable.</p>' : e.estimated ? '<p class="text-xs muted">Journey times are estimated from available GPS fixes.</p>' : ""}
    <div class="track-info-stats">
      <span><span class="track-info-stats__label">Dist</span> <strong>${dist(e.distance_m)}</strong></span>
      ${e.time_uncertain ? "" : `<span><span class="track-info-stats__label">Avg</span> <strong>${speed(avg)}</strong></span>`}
      ${e.max_kmh ? `<span><span class="track-info-stats__label">Max</span> <strong>${speed(e.max_kmh)}</strong></span>` : ""}
      <span class="track-info-mode capitalize">${esc(modeName(e.mode))}</span>
    </div>
    ${journeyVehicleControls(e)}
    <div class="track-info-actions">
      <label class="track-info-toggle"><input type="checkbox" class="toggle toggle-xs toggle-success" data-showpts="${idx}"><span>Show points</span></label>
      <button type="button" class="btn btn-xs btn-ghost gap-1 px-2" data-replayleg="${idx}">${icon("play", "w-3 h-3")}<span>Replay</span></button>
      <button type="button" class="btn btn-xs btn-ghost gap-1 px-2 text-error" data-delleg="${idx}" title="Delete the points of this track">${icon("trash-2", "w-3 h-3")}<span>Delete</span></button>
    </div>
    <div class="track-info-segments track-segments-list">${legsHTML(e)}</div>
  </div>`
}
function toggleLeg(row) {
  const idx = Number(row.dataset.leg)
  const panel = row.parentElement.querySelector("[data-track-frame]")
  const chevron = row.querySelector(".track-info-chevron")
  const opening = panel.classList.contains("hidden")
  $$("#timeline-feed-frame .track-info-panel:not(.hidden)").forEach((p) => {
    p.classList.add("hidden")
    const c = p.parentElement.querySelector(".track-info-chevron")
    if (c) c.style.transform = ""
    p.parentElement.querySelector(".journey-leg")?.setAttribute("aria-expanded", "false")
  })
  clearSelection()
  row.setAttribute("aria-expanded", String(opening))
  if (!opening) return restoreHighlight()
  restoreHighlight()
  const e = S.dayData.entries[idx]
  panel.innerHTML = trackCard(e, idx)
  panel.classList.remove("hidden")
  if (chevron) chevron.style.transform = "rotate(180deg)"
  const c = legCoords(e)
  if (c.length) {
    const b = new maplibregl.LngLatBounds()
    c.forEach((x) => b.extend(x))
    map.fitBounds(b, { padding: 60, maxZoom: 15, duration: 800 })
  }
  selectTrack(c, modeColor(e.mode))
}
function segHover(el) {
  const [a, b, m] = el.dataset.seg.split(":")
  const c = (S.dayData?.track || []).filter((p) => p[0] >= Number(a) - 1 && p[0] <= Number(b) + 1).map((p) => [p[2], p[1]])
  setData("seg-hl", { type: "FeatureCollection", features: c.length > 1 ? [{ type: "Feature", properties: { color: modeColor(m) }, geometry: { type: "LineString", coordinates: c } }] : [] })
}
// The vehicle and seat of one leg, each a label that is its own picker (like the mode's), and why it is what it is.
function vehicleControls(seg) {
  const why = vehicleWhy(seg)
  const label = vehicleLabel(seg)
  return `<span class="segment-leg__vehicle">${seg.vehicle ? icon(vehicleIcon(VEH.list.find((v) => v.id === seg.vehicle)), "segment-leg__vehicle-icon") : ""}
    <form class="segment-leg__form" onsubmit="return false"><label class="segment-leg__mode segment-leg__mode--editable segment-leg__mode--vehicle"><span>${esc(label)}</span>${icon("chevron-down", "segment-leg__caret")}${vehicleSelect(seg)}</label>
    ${seg.vehicle ? `<label class="segment-leg__mode segment-leg__mode--editable segment-leg__mode--vehicle"><span>${esc(SEAT_NAMES[seg.vehicle_role || ""].toLowerCase())}</span>${icon("chevron-down", "segment-leg__caret")}${seatSelect(seg)}</label>` : ""}</form></span>
    ${why || seg.vehicle_note ? `<span class="segment-leg__why">${why || ""}${seg.vehicle_note && why ? `<br>${esc(seg.vehicle_note)}` : ""}</span>` : ""}`
}
// Saves a vehicle correction for [start, end] and keeps the journey open, as a mode correction does.
async function saveVehicle(el, ranges, vehicle, role, doneText) {
  try {
    for (const [start, end] of ranges) await api("api/vehicles/override", { method: "POST", body: { user: S.userId, start, end, vehicle, role } })
    dayCacheC.clear()
    const open = el.closest(".timeline-entry")?.dataset.startedAt
    await refreshTimeline()
    const again = open && $(`#timeline-feed-frame .timeline-entry--journey[data-started-at="${open}"] .journey-leg`)
    if (again) toggleLeg(again)
    toast(doneText, "success")
  } catch (err) { toast(err.message, "error") }
}
const choiceValue = (v) => (v === "auto" ? "auto" : Number(v))
function choiceText(v) { return v === "auto" ? "Back to the detected vehicle" : v === "0" ? "Marked as not in a vehicle" : `Marked as ${vehName(Number(v))}` }
async function setSegmentVehicle(sel) {
  const [start, end] = sel.dataset.setvehicle.split(":").map(Number)
  const seg = (S.dayData.entries.flatMap((e) => e.segments || [])).find((s) => s.start === start && s.end === end)
  // Keep the seat the leg had when it stays in a vehicle.
  const role = sel.value !== "auto" && sel.value !== "0" ? seg?.vehicle_role || "" : ""
  return saveVehicle(sel, [[start, end]], choiceValue(sel.value), role, choiceText(sel.value))
}
async function setSegmentSeat(sel) {
  const [start, end] = sel.dataset.setseat.split(":").map(Number)
  return saveVehicle(sel, [[start, end]], Number(sel.dataset.vehicle), sel.value, `Seat: ${SEAT_NAMES[sel.value].toLowerCase()}`)
}
// For the journey as a whole: every leg that is not walking, running or stopped gets it.
function journeyLegRanges(sel, attr) {
  const [start, end] = sel.dataset[attr].split(":").map(Number)
  const e = S.dayData.entries.find((x) => x.kind === "move" && x.start === start && x.end === end)
  return { start, end, legs: (e?.segments || []).filter((s) => !VEHICLE_FREE.has(s.mode)) }
}
async function setJourneyVehicle(sel) {
  const { start, end, legs } = journeyLegRanges(sel, "journeyvehicle")
  if (sel.value === "auto") return saveVehicle(sel, [[start, end]], "auto", "", choiceText("auto"))
  const seat = sel.value === "0" ? "" : legs.find((s) => s.vehicle_from === "corrected")?.vehicle_role || ""
  return saveVehicle(sel, legs.map((s) => [s.start, s.end]), choiceValue(sel.value), seat, choiceText(sel.value))
}
async function setJourneySeat(sel) {
  const { legs } = journeyLegRanges(sel, "journeyseat")
  const vehicle = legs.find((s) => s.vehicle_from === "corrected")?.vehicle
  if (vehicle == null) return
  return saveVehicle(sel, legs.map((s) => [s.start, s.end]), vehicle, sel.value, `Seat: ${SEAT_NAMES[sel.value].toLowerCase()}`)
}
async function setSegmentMode(sel) {
  const [start, end] = sel.dataset.setmode.split(":").map(Number)
  try {
    await api("api/modes", { method: "POST", body: { user: S.userId, start, end, mode: sel.value } })
    dayCacheC.clear()
    const open = sel.closest(".timeline-entry")?.dataset.startedAt
    await refreshTimeline()
    // Keep the edited journey open.
    const again = open && $(`#timeline-feed-frame .timeline-entry--journey[data-started-at="${open}"] .journey-leg`)
    if (again) toggleLeg(again)
    toast(sel.value === "auto" ? "Back to the detected mode" : `Marked as ${modeName(sel.value).toLowerCase()}`, "success")
  } catch (err) { toast(err.message, "error") }
}

async function deleteRange(from, to, label) {
  if (!confirm(`Delete ${label}? You can undo this from the edit history.`)) return
  try {
    const r = await api("api/points/delete", { method: "POST", body: { user: S.userId, from, to } })
    toast(`Deleted ${r.deleted.toLocaleString()} points`, "success", { label: "Undo", fn: () => undoEdit(r.edit) })
    afterEdit()
  } catch (err) { toast(err.message, "error") }
}

// Keep a visit correction separate from shared place management.
function actionSheet(title, body, subtitle = "", headerAction = "") {
  const dlg = document.createElement("dialog")
  dlg.className = "modal action-sheet"
  dlg.setAttribute("aria-label", title)
  dlg.innerHTML = `<div class="modal-box">
    <header>
      <span class="sheet-symbol">${icon(subtitle ? "map-pin" : "calendar-clock")}</span>
      <div><div class="sheet-title"><h3>${esc(title)}</h3>${headerAction}</div>${subtitle ? `<p>${esc(subtitle)}</p>` : ""}</div>
      <button type="button" data-close aria-label="Close">${icon("x")}</button>
    </header>
    ${body}
  </div>`
  dlg.addEventListener("click", ev => { if (ev.target === dlg) dlg.close() })
  document.body.append(dlg)
  dlg.onclose = () => dlg.remove()
  $("[data-close]", dlg).onclick = () => dlg.close()
  dlg.showModal()
  return dlg
}

function openEditor(btn) {
  const li = btn.closest(".visit-row")
  const idx = Number(btn.dataset.edit)
  const e = S.dayData?.entries[idx]
  if (!e) return
  const day = S.day, user = S.userId
  const isPlace = e.zone?.startsWith("place:")
  // A saved place can win a tie with an identically named HA zone.
  // Keep deletion out of the visit sheet when the two are indistinguishable.
  const saved = isPlace && S.zones.find(z => z.id === e.zone)
  const canDeletePlace = saved && !S.zones.some(z => z.id.startsWith("zone.") &&
    z.name.trim().toLowerCase() === saved.name.trim().toLowerCase() &&
    haversine([0, saved.lat, saved.lon], [0, z.lat, z.lon]) <= z.radius)
  const status = visitStatus(e)
  const nextStay = S.dayData.entries.slice(idx + 1).find((x) => x.kind === "stay")
  const stats = li.querySelector(".visit-row__stats") ? placeStatsLink(visitName(e), "sheet-place-stats") : ""
  btn.setAttribute("aria-expanded", "true")
  function restoreRow() {
    btn.setAttribute("aria-expanded", "false")
    if (S.day !== day || S.userId !== user || $("dialog[open]")) return
    const rows = $$("#timeline-feed-frame .visit-row:not(.visit-row--hidden)")
    const row = rows.find(r => +r.dataset.startedAt === e.start) || rows.find(r => +r.dataset.idx >= idx) || rows.at(-1)
    const target = row?.querySelector("[data-edit]") || $("#timeline-feed-frame [data-day-menu]")
    target?.focus({ preventScroll: true })
    row?.scrollIntoView({ block: "nearest" })
  }
  async function finish() {
    await refreshTimeline()
    sheet.close()
  }
  const action = (attrs, glyph, label, detail = "", variant = "") => {
    return `<button type="button" class="sheet-action${variant ? " " + variant : ""}" ${attrs}>
      ${icon(glyph)}<span>${esc(label)}${detail ? `<small>${esc(detail)}</small>` : ""}</span></button>`
  }
  const impact = "Editing or deleting this saved place affects everyone."
  const sheet = actionSheet(visitName(e), `
    <div class="sheet-actions">
      ${action('data-change autofocus', "map-pinned", "Change place", "", "sheet-action--primary")}
      ${status === "suggested" ? action('data-rev="confirmed"', "check", "Confirm visit") : ""}
      ${nextStay ? action('data-rev="merge-next"', "merge", "Merge with next", `${visitName(nextStay)} at ${hm(nextStay.start)}`) : ""}
      ${e.review_id ? action('data-rev="undo"', "undo-2", "Undo review") : ""}
      ${action("data-note", "sticky-note", "Notes")}
      ${action('data-joinplace title="Name this spot, or say it is the same place as another one"', "map-pin-plus", isPlace ? "Edit saved place" : "Save or join place", isPlace ? impact : "")}
      ${canDeletePlace ? action(`data-delplace="${esc(e.zone)}"`, "trash-2", "Delete place", "", "text-error") : ""}
      ${action('data-rev="declined" title="Remove the visit grouping; your location points stay"', "trash-2", "Delete visit", "", "text-error")}
    </div>`, `${hm(e.start)} – ${hm(e.end)} · ${durShort(e.end - e.start)}`, stats)
  sheet.addEventListener("close", restoreRow)
  const ed = $(".sheet-actions", sheet)
  const statsLink = $(".sheet-place-stats", sheet)
  if (statsLink) statsLink.onclick = () => sheet.close()
  ed.querySelector("[data-change]").onclick = () => changeVisit(e, visitName(e), () => {
    clearHistoryDays()
    finish()
  })
  ed.querySelectorAll("[data-rev]").forEach((b) => (b.onclick = async () => {
    const what = b.dataset.rev
    if (what === "merge-next") return review("merged", [e, nextStay], { sheet })
    if (what === "undo") return attempt(async () => { await api(`api/visits/review/${e.review_id}`, { method: "DELETE" }); dayCacheC.clear(); await finish() }, "Couldn't undo the review")
    review(what, [e], { sheet })
  }))
  ed.querySelector("[data-note]").onclick = () => {
    const label = visitName(e)
    const fields = [{ title: "This visit", value: e.note || "", payload: { kind: "visit", user: S.userId, start: e.start, end: e.end, label } }]
    if (e.zone) fields.push({ title: "Every visit to this place · all people", value: e.place_note || "", payload: { kind: "place", ref: e.zone, label } })
    const dlg = actionSheet("Notes", `
      ${fields.map(f => `<label>${f.title}<textarea class="textarea note-dialog__text" rows="3" maxlength="5000"></textarea></label>`).join("")}
      <p class="hint">Clear a note and save to remove it.</p>
      <p role="alert"></p>
      <div class="modal-action"><button class="btn btn-sm" data-cancel>Cancel</button>
        <button class="btn btn-primary btn-sm" data-save>Save</button></div>`, `${label} · ${hm(e.start)}`)
    const inputs = $$("textarea", dlg)
    inputs.forEach((input, i) => { input.value = fields[i].value })
    $("[data-cancel]", dlg).onclick = () => dlg.close()
    const save = $("[data-save]", dlg)
    save.onclick = async () => {
      save.disabled = true
      inputs.forEach(input => { input.readOnly = true })
      try {
        for (const [i, field] of fields.entries()) {
          const body = inputs[i].value.trim()
          if (body === field.value) continue
          await api("api/notes", { method: "PUT", body: { ...field.payload, body } })
          field.value = body
          dayCacheC.clear()
        }
        dlg.close()
        await finish()
      } catch (err) {
        $('[role="alert"]', dlg).textContent = err.message
        save.disabled = false
        inputs.forEach(input => { input.readOnly = false })
      }
    }
  }
  ed.querySelector("[data-joinplace]").onclick = async () => {
    if (await openPlaceEditor({ lat: e.lat, lon: e.lon, label: e.place || visitName(e), zone: isPlace ? e.zone : null })) {
      await refreshZones()
      dayCacheC.clear()
      finish()
    }
  }
  const del = ed.querySelector("[data-delplace]")
  if (del) del.onclick = async () => {
    if (!confirm(`Delete the place “${visitName(e)}”? Visits there go back to their addresses.`)) return
    del.disabled = true
    const ok = await attempt(async () => { await api(`api/places/${encodeURIComponent(e.zone)}`, { method: "DELETE" }); return true }, "Couldn't delete the place")
    if (!ok) { del.disabled = false; return }
    toast(`Deleted “${visitName(e)}”`, "success")
    await refreshZones()
    dayCacheC.clear()
    finish()
  }
}

export function clearHistoryDays() {
  dayCacheC.clear()
  rangeDays.clear()
  forgetCalendar()
}

// Notes (visit, day, place): save, then redraw the timeline so they show.
async function writeNote(payload, text) {
  try {
    await api("api/notes", { method: "PUT", body: { ...payload, body: text } })
    dayCacheC.clear()
    await refreshTimeline()
    toast(text ? "Note saved" : "Note removed", "success")
    return true
  } catch (err) { toast(err.message, "error") }
}
async function editDayNote() {
  const day = S.day
  if (!day || !S.userId) return
  const d = dayCacheC.get(dayKey(day)) || S.dayData
  const text = await noteDialog({ title: "Note for this day", sub: fmt.dayLong.format(utcDate(day)), body: d?.day_note || "", placeholder: "How the day went…" })
  if (text !== null) await writeNote({ kind: "day", user: S.userId, ref: day, label: day }, text)
}

// "Add a place" from the day header or Tools: click the map to drop one.
let placing = false
function startCreatePlace() {
  if (S.editing) setEditing(false)
  dismissPoint()
  placing = true
  $("#place-bar").hidden = false
  map.getCanvas().style.cursor = "crosshair"
}
function stopPlacing() {
  placing = false
  $("#place-bar").hidden = true
  map.getCanvas().style.cursor = ""
}
// The same dialog as everywhere else a place is named: name, radius and group.
async function createPlaceAt(lngLat) {
  stopPlacing()
  if (!(await openPlaceEditor({ lat: lngLat.lat, lon: lngLat.lng }))) return
  await refreshZones()
  dayCacheC.clear()
  refreshTimeline()
}

async function refreshZones() {
  S.zones = await api("api/zones").catch(() => [])
  drawPlaces()
}

// ---------------------------------------------------------------- point editing
// Dawarich's "Edit points": drag a point to move it, click it to delete,
// Shift-drag a box to select several. Edits go to a history with undo.
class EditHistoryControl {
  onAdd() {
    this.el = document.createElement("div")
    this.el.className = "maplibregl-ctrl map-edit-history"
    this.el.setAttribute("role", "region")
    this.el.setAttribute("aria-label", "Edit history")
    this.refresh()
    return this.el
  }
  onRemove() { this.el.remove() }
  async refresh(busy = false) {
    if (!this.el) return
    const edits = await api("api/edits").catch(() => [])
    this.el.setAttribute("aria-busy", String(busy))
    const btn = (action, label, enabled, ic) => `<button type="button" class="map-edit-history__icon" data-hist="${action}" title="${label}" aria-label="${label}" ${enabled ? "" : "disabled"}>${icon(ic, "w-4")}</button>`
    this.el.innerHTML = `<div class="map-edit-history__header">
        <h2 class="map-edit-history__title">Edit history</h2>
        <span class="map-edit-history__capacity" title="Edits kept for undo">${edits.length}/200</span>
        <div class="map-edit-history__actions">${btn("undo", "Undo", edits.length, "undo-2")}<span class="map-edit-history__divider"></span>${btn("close", "Stop editing", true, "x")}</div>
      </div>
      <ol class="map-edit-history__list">${edits.slice(0, 12).map((e, i) => `<li class="map-edit-history__entry" ${i === 0 ? 'data-state="current"' : ""}>
        <button type="button" class="map-edit-history__step" data-undo="${e.id}" title="Undo this and the changes after it">
          <span class="map-edit-history__distance">${esc(e.summary)}</span>
          <span class="map-edit-history__point">${e.count} ${e.count === 1 ? "point" : "points"}</span>
          <span class="map-edit-history__time">${fmt.hm.format(new Date(e.created * 1000))}</span>
        </button></li>`).join("") || `<li class="map-edit-history__entry"><span class="map-edit-history__step muted">No edits yet. Drag a point to move it.</span></li>`}</ol>`
    this.el.onclick = async (ev) => {
      const h = ev.target.closest("[data-hist]")?.dataset.hist
      if (h === "close") return setEditing(false)
      if (h === "undo" && edits[0]) return undoEdit(edits[0].id)
      const u = ev.target.closest("[data-undo]")
      if (u) {
        // Undo back to this entry: newest first.
        let n = 0
        const ok = await attempt(async () => { for (const e of edits) { await api(`api/edits/${e.id}/undo`, { method: "POST" }); n++; if (String(e.id) === u.dataset.undo) break } return true }, "Undo stopped part way")
        if (ok) toast("Undone", "success")
        if (ok || n) afterEdit()
      }
    }
  }
}
let historyCtl = null

function setEditing(on) {
  if (placing) stopPlacing()
  dismissPoint()
  cancelGesture()
  map.getCanvas().style.cursor = ""
  S.editing = on
  drawVisits()
  S.selectedPoints.clear()
  $("#lo-edit") && ($("#lo-edit").checked = on)
  $("#map-wrap").classList.toggle("is-editing", on)
  if (on) {
    map.boxZoom.disable()
    historyCtl = new EditHistoryControl()
    map.addControl(historyCtl, "top-right")
    toast(matchMedia("(hover: none)").matches ? "Editing points: drag one to move it, tap to edit time or coordinates" : "Editing points: drag to move, click to edit, Shift-drag to select", "info")
  } else {
    map.boxZoom.enable()
    if (historyCtl) map.removeControl(historyCtl)
    historyCtl = null
    $("#edit-bar").hidden = true
  }
  applyLayerVisibility()
  loadPeriod(false)
}

function updateSelection() {
  const ids = [...S.selectedPoints]
  if (map.getLayer("points-selected")) map.setFilter("points-selected", ["in", ["get", "id"], ["literal", ids]])
  $("#edit-bar").hidden = !ids.length
  $("#edit-count").textContent = `${ids.length} ${ids.length === 1 ? "point" : "points"} selected`
}

async function deletePoints(ids) {
  try {
    const r = await api("api/points/delete", { method: "POST", body: { ids } })
    S.selectedPoints.clear()
    updateSelection()
    toast(`Deleted ${r.deleted.toLocaleString()} ${r.deleted === 1 ? "point" : "points"}`, "success", { label: "Undo", fn: () => undoEdit(r.edit) })
    afterEdit()
  } catch (err) { toast(err.message, "error") }
}

let currentPoint = null, pointRequest = 0
function dismissPoint() {
  pointRequest++
  currentPoint?.remove()
  currentPoint = null
}

function trackPointPopup(pop) {
  currentPoint = pop
  pop.on("close", () => { if (currentPoint === pop) currentPoint = null })
}

function previewMove(f, target) {
  const { id, ts } = f.properties
  const { lat, lng: lon } = target
  const pop = new maplibregl.Popup({ offset: 8 }).setLngLat(target).setHTML(`
    <div class="popup-header">Move this point?</div>
    <div class="popup-sub">${fmt.full.format(new Date(ts * 1000))}</div>
    <div>${lat.toFixed(6)}, ${lon.toFixed(6)}</div>
    <div class="popup-actions">
      <button type="button" class="btn btn-sm btn-ghost" data-cancel>Cancel</button>
      <button type="button" class="btn btn-sm btn-primary" data-save>Save point</button>
    </div>`).addTo(map)
  trackPointPopup(pop)
  const root = pop.getElement()
  const save = root.querySelector("[data-save]")
  const cancel = root.querySelector("[data-cancel]")
  cancel.onclick = () => pop.remove()
  save.onclick = async () => {
    save.disabled = cancel.disabled = true
    try {
      const r = await api(`api/points/${id}`, { method: "PATCH", body: { lat, lon } })
      pop.remove()
      toast("Point moved", "success", { label: "Undo", fn: () => undoEdit(r.edit) })
      afterEdit()
    } catch (err) {
      toast(err.message, "error")
      save.disabled = cancel.disabled = false
    }
  }
}

function editPoint(id, p) {
  const { lat, lon } = p
  const sheet = actionSheet(`Edit GPS point #${id}`, `
    <form data-point style="display:grid;gap:6px">
      <label>Time on this device<input class="input input-sm" type="datetime-local" name="time" step="1" required></label>
      <label>Latitude<input class="input input-sm" name="lat" type="number" step="any" min="-90" max="90" required value="${lat}"></label>
      <label>Longitude<input class="input input-sm" name="lon" type="number" step="any" min="-180" max="180" required value="${lon}"></label>
      <button class="btn btn-sm btn-primary">Save point</button><button type="button" class="btn btn-sm btn-ghost" data-cancel>Cancel</button>
    </form>
    <button type="button" class="btn btn-xs btn-ghost btn-error" data-delete>${icon("trash-2", "w-3")} Delete point</button>`,
    [p.source, p.acc != null ? "Accuracy " + len(p.acc) : ""].filter(Boolean).join(" \u00b7 "))
  sheet.classList.add("point-popup")
  const form = $("[data-point]", sheet)
  $("[data-cancel]", sheet).onclick = () => sheet.close()
  $("[data-delete]", sheet).onclick = () => { sheet.close(); deletePoints([id]) }
  const fields = form.elements
  const date = new Date(p.ts * 1000)
  fields.time.value = new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 19)
  const initial = fields.time.value
  form.onsubmit = async ev => {
    ev.preventDefault()
    const ts = fields.time.value === initial ? p.ts : new Date(fields.time.value).getTime() / 1000
    const body = { ts, lat: fields.lat.valueAsNumber, lon: fields.lon.valueAsNumber }
    const save = form.querySelector("button")
    save.disabled = true
    try {
      const r = await api(`api/points/${id}`, { method: "PATCH", body })
      sheet.close()
      toast("Point saved", "success", { label: "Undo", fn: () => undoEdit(r.edit) })
      afterEdit()
    } catch (err) { toast(err.message, "error"); save.disabled = false }
  }
}

async function pointPopup(f, editing = S.editing) {
  dismissPoint()
  const request = pointRequest
  const id = f.properties.id
  const p = id ? await api(`api/points/${id}`).catch(() => null) : null
  if (request !== pointRequest) return
  if (editing) return p ? editPoint(id, p) : toast("Could not load this point", "error")
  const lat = p?.lat ?? f.geometry.coordinates[1]
  const lon = p?.lon ?? f.geometry.coordinates[0]
  const row = (l, v) => (v === undefined || v === null || v === "" ? "" : `<div class="popup-row"><span class="label">${l}</span><span class="value">${esc(v)}</span></div>`)
  const pop = new maplibregl.Popup({ offset: 8 }).setLngLat([lon, lat]).setHTML(`
    <div class="popup-header">${fmt.full.format(new Date(f.properties.ts * 1000))}</div>
    ${row("Latitude", lat.toFixed(6))}${row("Longitude", lon.toFixed(6))}
    ${f.properties.held ? `<div class="popup-sub">Counted as at ${esc(f.properties.held)}: its accuracy reaches the place, so it isn't a departure.</div>` : ""}
    ${!p ? row("Accuracy", f.properties.acc != null ? len(f.properties.acc) : null) : ""}
    ${p ? row("Accuracy", p.acc != null ? len(p.acc) : null) + row("Altitude", p.alt != null ? altitude(p.alt) : null) + row("Speed", p.speed != null ? speed(p.speed * 3.6) : null) + row("Battery", p.batt != null ? Math.round(p.batt) + "%" : null) + row("Activity", p.activity) + row("Source", p.source) : ""}
    <div class="popup-actions"><button class="btn btn-xs" data-place>Add place here</button>
    ${p ? '<button class="btn btn-xs" data-edit>Edit point</button>' : ""}</div>
    `).addTo(map)
  const root = pop.getElement()
  trackPointPopup(pop)
  root.classList.add("point-popup")
  root.querySelector("[data-place]").onclick = () => {
    pop.remove()
    createPlaceAt({ lat, lng: lon })
  }
  root.querySelector("[data-edit]")?.addEventListener("click", () => { pop.remove(); pointPopup(f, true) })
  // What time it was there, when the point is in another time zone.
  if (S.prefs.localTime !== false) {
    api("api/tz?" + new URLSearchParams({ lat, lon })).then((z) => {
      const chip = localChip(f.properties.ts, z.tz)
      if (chip) pop.getElement()?.querySelector(".popup-header")?.insertAdjacentHTML("afterend", `<div class="popup-sub">${chip}</div>`)
    }).catch(() => {})
  }
}

// A fix can occur in several rendered tiles. Keep distinct IDs even at identical coordinates.
function pointHits(features) {
  if (features.length === 1 && features[0].properties.id) return features
  const hits = new Map()
  for (const f of features) {
    if (f.properties.id && !hits.has(f.properties.id)) hits.set(f.properties.id, f)
  }
  return [...hits.values()]
}

function choosePoint(hits, destination = null) {
  const editing = S.editing
  const pick = f => destination ? previewMove(f, destination) : pointPopup(f, editing)
  if (!hits.length) return
  if (hits.length === 1) return pick(hits[0])
  dismissPoint()
  const user = S.userId
  hits.sort((a, b) => a.properties.ts - b.properties.ts || a.properties.id - b.properties.id)
  const clock = new Intl.DateTimeFormat(undefined, { timeZone: S.tz, timeStyle: "medium", hour12: fmt.hm.resolvedOptions().hour12 })
  const size = 20
  const label = f => {
    const date = new Date(f.properties.ts * 1000)
    return fmt.short.format(date) + " \u00b7 " + clock.format(date)
  }
  const sheet = actionSheet(destination ? "Which point should move?" : "Choose a GPS point",
    `<div class="flex items-center gap-2 mb-2" data-paging>
       <button class="btn btn-sm" data-prev>Previous</button>
       <select class="select select-sm flex-1 min-w-0" aria-label="Jump to points starting at"></select>
       <button class="btn btn-sm" data-next>Next</button>
     </div>
     <div class="sheet-actions" data-hits></div>`, `${hits.length} points overlap. Times shown in ${S.tz}.`)
  const list = $("[data-hits]", sheet)
  const pages = $("select", sheet)
  $("[data-paging]", sheet).hidden = hits.length <= size
  for (let i = 0; i < hits.length; i += size) {
    pages.add(new Option(label(hits[i]), i))
  }
  let start = 0
  function render() {
    list.innerHTML = hits.slice(start, start + size).map((f, i) => {
      const [lon, lat] = f.geometry.coordinates
      return `<button class="sheet-action" data-hit="${start + i}">
        <span>${esc(label(f))}
        <small>#${esc(f.properties.id)} &middot; ${lat.toFixed(6)}, ${lon.toFixed(6)}</small></span></button>`
    }).join("")
    pages.value = String(start)
    $("[data-prev]", sheet).disabled = !start
    $("[data-next]", sheet).disabled = start + size >= hits.length
    $(".modal-box", sheet).scrollTop = 0
  }
  pages.onchange = () => { start = Number(pages.value); render() }
  $("[data-prev]", sheet).onclick = () => { start -= size; render() }
  $("[data-next]", sheet).onclick = () => { start += size; render() }
  list.onclick = e => {
    const item = e.target.closest("[data-hit]")
    if (!item) return
    sheet.close()
    if (user === S.userId && editing === S.editing) pick(hits[Number(item.dataset.hit)])
  }
  render()
}

let cancelGesture = () => {}
function bindEditing() {
  let drag = null, box = null
  const canvas = map.getCanvasContainer()
  const surface = map.getCanvas()
  const focus = document.createElement("div")
  focus.className = "edit-point-focus"
  focus.hidden = true
  focus.setAttribute("aria-hidden", "true")
  canvas.append(focus)
  let hovered = null
  function clearHover() {
    if (hovered === null) return
    hovered = null
    focus.hidden = true
    surface.style.cursor = ""
  }
  map.on("mousemove", "points", (e) => {
    if (!S.editing || drag || box) return
    const hits = pointHits(e.features)
    if (!hits.length) return clearHover()
    const f = hits[0]
    const { id, ts } = f.properties
    if (!id || e.originalEvent.shiftKey || e.originalEvent.buttons) return clearHover()
    const key = id + "/" + hits.length
    if (hovered === key) return
    hovered = key
    const { x, y } = map.project(f.geometry.coordinates)
    focus.style.transform = `translate(${x}px, ${y}px)`
    focus.dataset.hint = hits.length > 1 ? `${hits.length} points \u00b7 Click to choose` : fmt.hm.format(new Date(ts * 1000)) + "  \u00b7  Click to edit or drag to move"
    focus.hidden = false
    // Keep the hint inside the map without shifting the ring off the fix.
    const margin = Math.min(125, surface.clientWidth / 2)
    focus.style.setProperty("--hint-x", Math.max(margin - x, Math.min(0, surface.clientWidth - margin - x)) + "px")
    focus.style.setProperty("--hint-bottom", y < 56 ? "-50px" : "20px")
    surface.style.cursor = "move"
  })
  map.on("mouseleave", "points", clearHover)
  map.on("mouseout", clearHover)
  map.on("movestart", clearHover)
  cancelGesture = () => {
    clearHover()
    if (!drag && !box) return
    drag = box = null
    $("#select-box").hidden = true
    surface.style.cursor = ""
    setData("drag-point", EMPTY)
    map.dragPan.enable()
  }
  window.addEventListener("blur", cancelGesture)
  function begin(e, threshold) {
    if (!S.editing) return
    const hits = pointHits(e.features)
    if (!hits.length) return
    dismissPoint()
    e.preventDefault()
    drag = { hits, start: e.point, threshold }
    clearHover()
    surface.style.cursor = "grabbing"
    map.dragPan.disable()
  }
  function preview(e) {
    // Ignore hand movement during a tap, including a drag back to the start.
    drag.lngLat = e.point.dist(drag.start) >= drag.threshold ? e.lngLat.wrap() : null
    setData("drag-point", drag.lngLat ? { type: "FeatureCollection", features: [{ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: drag.lngLat.toArray() } }] } : EMPTY)
  }
  map.on("mousedown", "points", (e) => {
    if (!e.originalEvent.shiftKey && e.originalEvent.button === 0) begin(e, 5)
  })
  map.on("mousemove", (e) => {
    if (drag) {
      preview(e)
    } else if (box) {
      const r = canvas.getBoundingClientRect()
      const x = e.originalEvent.clientX - r.left, y = e.originalEvent.clientY - r.top
      Object.assign($("#select-box").style, { left: Math.min(x, box.x) + "px", top: Math.min(y, box.y) + "px", width: Math.abs(x - box.x) + "px", height: Math.abs(y - box.y) + "px" })
      box.end = [x, y]
    }
  })
  map.on("mousedown", (e) => {
    if (!S.editing || !e.originalEvent.shiftKey) return
    e.preventDefault()
    const r = canvas.getBoundingClientRect()
    clearHover()
    box = { x: e.originalEvent.clientX - r.left, y: e.originalEvent.clientY - r.top }
    $("#select-box").hidden = false
    Object.assign($("#select-box").style, { left: box.x + "px", top: box.y + "px", width: 0, height: 0 })
    map.dragPan.disable()
  })
  map.on("touchstart", (e) => { if (e.points.length > 1) cancelGesture() })
  map.on("touchstart", "points", (e) => { if (e.points.length === 1) begin(e, 10) })
  map.on("touchmove", (e) => { if (drag) preview(e) })
  map.on("touchend", finish)
  map.on("touchcancel", cancelGesture)
  map.on("mouseup", finish)
  function finish() {
    if (!drag && !box) return
    map.dragPan.enable()
    surface.style.cursor = ""
    if (box) {
      $("#select-box").hidden = true
      if (box.end) {
        const feats = map.queryRenderedFeatures([[Math.min(box.x, box.end[0]), Math.min(box.y, box.end[1])], [Math.max(box.x, box.end[0]), Math.max(box.y, box.end[1])]], { layers: ["points"] })
        feats.forEach((f) => f.properties.id && S.selectedPoints.add(f.properties.id))
        updateSelection()
      }
      box = null
      return
    }
    if (!drag) return
    const d = drag
    drag = null
    setData("drag-point", EMPTY)
    choosePoint(d.hits, d.lngLat)
  }
  $("#edit-delete").onclick = () => deletePoints([...S.selectedPoints])
  $("#edit-clear").onclick = () => { S.selectedPoints.clear(); updateSelection() }
}

// ---------------------------------------------------------------- layers tab
const LAYER_TILES = [
  ["points", "dots-scattered", "Points", "Show individual location points", "points"],
  ["routes", "route", "Routes", "Show your routes between points", "tracks"],
  ["visits", "map-pin-check", "Visits", "Circles and names for the day's stops while the timeline is open", "visits"],
  ["places", "map-pin", "Places", "Show your named places and Home Assistant zones", "places"],
  ["heatmap", "flame", "Heatmap", "Show density heatmap", "heatmap"],
]
function renderLayers() {
  renderMapOptions()
  $("#layer-tiles").innerHTML = LAYER_TILES.map(([k, ic, label, desc, prev]) => `
    <label class="layer-tile" data-preview="${prev}" data-title="${esc(label)}" data-desc="${esc(desc)}">
      <input type="checkbox" class="layer-tile__input" data-layer="${k}" ${S.layers[k] ? "checked" : ""} aria-label="${esc(label)}">
      ${icon(ic, "layer-tile__icon")}<span class="layer-tile__label">${label}</span>
    </label>`).join("")
  $("#layer-options").innerHTML = `
    <div><span class="layer-options__label">Points</span>
      <label class="toggle-row"><input type="checkbox" class="toggle toggle-sm toggle-primary" id="lo-edit" ${S.editing ? "checked" : ""}><span>Edit points</span></label>
      <p class="text-sm muted">${matchMedia("(hover: none)").matches ? "Drag a point to correct it, or tap one to delete it." : "Drag a point to correct it, click one to delete it, or hold Shift and drag a box to select several."} Every change can be undone.</p></div>
    <div><span class="layer-options__label">Routes</span>
      <label class="toggle-row"><input type="checkbox" class="toggle toggle-sm" id="lo-speed" ${S.settings.speedColors ? "checked" : ""}><span>Speed-colored routes</span></label>
      <div class="speed-legend" id="speed-legend">${speedLegend()}</div>
      <details class="speed-editor" id="speed-editor">
        <summary>${icon("palette", "w-4")} Edit speed color gradient</summary>
        <div id="speed-rows">${speedRows()}</div>
        <div class="speed-editor__actions"><button type="button" class="btn btn-ghost btn-xs" id="speed-add">${icon("plus", "w-3")} Add stop</button><button type="button" class="btn btn-ghost btn-xs" id="speed-reset">Reset to default</button></div>
        <p class="text-xs muted">From each speed up, routes take that color. Speeds are in ${speedUnit()}.</p>
      </details></div>
    <div><span class="layer-options__label">Places</span>
      ${groupToggles()}
      <p class="text-sm muted">${S.zones.filter((z) => z.id.startsWith("place:")).length} named places, ${S.zones.filter((z) => !z.id.startsWith("place:")).length} Home Assistant zones. <a href="#data/places" class="link">Manage places</a></p></div>`
}

// Each group of places (Home, Work…) in its own color, with a switch to hide or show it on the map.
function groupToggles() {
  const groups = [...new Map(S.zones.filter((z) => z.group).map((z) => [z.group.toLowerCase(), z.group])).entries()]
  if (!groups.length) return ""
  const off = S.settings.groupsOff || []
  return `<div class="group-toggles">${groups.map(([k, g]) => `<label class="toggle-row"><input type="checkbox" class="toggle toggle-sm" data-gtoggle="${esc(k)}" ${off.includes(k) ? "" : "checked"}><span class="group-dot" style="background:${groupColor(g)}"></span><span class="label-text">${esc(g)}</span></label>`).join("")}</div>`
}

const speedLegend = () => `${speedStops().map(([v, c]) => `<span><i style="background:${esc(c)}"></i>${v}+</span>`).join("")}<span class="muted">${speedUnit()}</span>`
const speedRows = () => speedStops().map(([v, c], i) => `<div class="speed-row" data-i="${i}">
  <label class="speed-row__speed"><span class="sr-only">Speed (${speedUnit()})</span><input type="number" class="input input-sm" data-speed min="0" max="1000" step="1" value="${v}" aria-label="Speed in ${speedUnit()}, stop ${i + 1}"><small class="muted">${speedUnit()}</small></label>
  <input type="color" class="color-input" data-color value="${esc(c)}" aria-label="Color, stop ${i + 1}">
  <button type="button" class="btn btn-ghost btn-xs" data-remove title="Remove this stop" aria-label="Remove stop ${i + 1}" ${speedStops().length <= 2 ? "disabled" : ""}>${icon("x", "w-3")}</button></div>`).join("")
function saveSpeedStops(stops) {
  saveSettings({ [speedKey()]: stops })
  $("#speed-legend").innerHTML = speedLegend()
  if (S.settings.speedColors) drawPeriod(false)
}
// Rebuilding the rows keeps them sorted after an edit; typing doesn't, so it is done on change.
function readSpeedRows() {
  return $$("#speed-rows .speed-row").map((r) => [Math.max(0, Number($("[data-speed]", r).value) || 0), $("[data-color]", r).value]).sort((a, b) => a[0] - b[0])
}

// Hover card with a short loop of the layer, as in Dawarich.
let previewCard
function showPreview(tile) {
  // Not on a touch screen or a narrow one: there is nowhere beside the panel to put it, and no hover to take it away.
  if (!tile || matchMedia("(hover: none)").matches || innerWidth < 900) return
  previewCard ??= Object.assign(document.createElement("div"), { className: "layer-preview-card" })
  previewCard.innerHTML = `<img src="previews/${tile.dataset.preview}.gif" alt="" width="368" height="200"><p class="layer-preview-card__title">${tile.dataset.title}</p><p class="layer-preview-card__text">${tile.dataset.desc}</p>`
  document.body.appendChild(previewCard)
  const r = tile.getBoundingClientRect()
  const panel = $("#panel").getBoundingClientRect()
  previewCard.style.left = `${Math.min(panel.right + 12, innerWidth - 380)}px`
  previewCard.style.top = `${Math.min(Math.max(8, r.top - 40), innerHeight - 300)}px`
}
const hidePreview = () => previewCard?.remove()

// ---------------------------------------------------------------- how the map looks (under the layers)
// The look of the map lives with the layers it applies to. Each group folds away; the style and the routes start open.
const lgroup = (iconName, title, inner, open = false) => `<details class="layer-group"${open ? " open" : ""}><summary>${icon(iconName, "w-4")}<span>${title}</span>${icon("chevron-down", "layer-group__chevron")}</summary><div class="layer-group__body">${inner}</div></details>`
function renderMapOptions() {
  const st = S.settings
  $("#layer-map").innerHTML =
  lgroup("palette", "Map style", `
    <label class="form-row"><span class="label-text">Style</span>
      <select class="select select-sm" id="s-style">${[...STYLES, "custom"].map((n) => `<option value="${n}" ${n === S.style ? "selected" : ""}>${n[0].toUpperCase() + n.slice(1)}</option>`).join("")}</select></label>
    <div class="theme-block">
      <span class="label-text text-sm">Color themes</span>
      <div class="theme-swatches" id="theme-swatches">${THEME_KEYS.map((k) => `<button type="button" class="theme-swatch${st.customTheme?.base === k ? " on" : ""}" data-theme="${k}" title="${k.replace(/_/g, " ")}" aria-label="${k.replace(/_/g, " ")} theme" aria-pressed="${st.customTheme?.base === k}"></button>`).join("")}</div>
      <p class="hint" id="theme-label">${st.customTheme?.base ? `Based on: ${st.customTheme.base.replace(/_/g, " ")}` : "Pick a theme to switch to the Custom style."}</p>
      <details class="theme-custom" id="theme-custom" ${S.style === "custom" ? "open" : ""} ${S.style === "custom" ? "" : "hidden"}>
        <summary>Customize colors</summary>
        <div class="theme-tokens">${THEME_TOKENS.map(([k, l]) => `<label class="theme-token"><input type="color" data-token="${k}" value="${st.customTheme?.tokens?.[k] || "#808080"}"><span>${l}</span><small class="muted">${(st.customTheme?.tokens?.[k] || "").toUpperCase()}</small></label>`).join("")}</div>
      </details>
    </div>
    <label class="toggle-row"><input type="checkbox" class="toggle" id="s-globe" ${st.globe ? "checked" : ""}><span class="label-text">Globe view</span></label>
    <p class="hint">Render the map as a 3D globe when zoomed out. A custom basemap URL is in <a href="#settings/general" class="link">Settings</a>.</p>`, true) +
  lgroup("route", "Route appearance", `
    <div class="form-row"><span class="label-text">Routes</span><input type="color" id="s-color" value="${st.color}" class="color-input"></div>
    <label class="form-row"><span class="label-text">Line width</span><input type="range" class="range" id="s-width" min="1" max="8" step="0.5" value="${st.width}"></label>
    <label class="form-row"><span class="label-text">Line opacity</span><input type="range" class="range" id="s-opacity" min="0.2" max="1" step="0.05" value="${st.opacity}"></label>
    <p class="hint">Track gaps, visit detection and GPS noise: <a href="#settings/processing" class="link">Settings → Data processing</a>.</p>
    <button type="button" class="btn btn-ghost btn-xs" id="s-reset">Reset to defaults</button>`) +
  lgroup("layers", "Base map layers", `
    <p class="hint">Toggle base map elements. Changes apply immediately.</p>
    ${BASEMAP_LABELS.map(([k, label, desc]) => `<label class="toggle-row toggle-row--split"><span><span class="label-text">${label}</span><small>${desc}</small></span><input type="checkbox" class="toggle toggle-sm" data-basemap="${k}" ${st.basemap[k] !== false ? "checked" : ""}></label>`).join("")}`) +
  lgroup("map-pin", "Points of interest", `
    <p class="hint">Choose which point-of-interest categories appear on the map. Needs the Points of interest base map layer above.</p>
    ${Object.entries(POI_GROUPS).map(([k, g]) => `<label class="toggle-row"><input type="checkbox" class="toggle toggle-sm" data-poi="${k}" ${(st.poiOff || []).includes(k) ? "" : "checked"}><span class="label-text">${esc(g.label)}</span></label>`).join("")}`) +
  lgroup("radio", "Live mode", `
    <label class="toggle-row"><input type="checkbox" class="toggle toggle-sm" id="s-live" ${st.live !== false ? "checked" : ""}><span><span class="label-text">Live mode</span><small>Show new points in real time.</small></span></label>`) +
  `<div class="layer-map__reset"><button type="button" class="btn btn-ghost btn-sm" id="s-reset-all">${icon("rotate-ccw", "w-4")} Reset the map's look to defaults</button></div>`
  fillThemeSwatches()
}

// Color themes, as Dawarich's poster themes: swatches painted from each theme's own colors.
const THEME_KEYS = ["autumn", "blueprint", "contrast_zones", "copper_patina", "emerald", "forest", "gradient_roads", "japanese_ink", "midnight_blue", "monochrome_blue", "neon_cyberpunk", "noir", "ocean", "pastel_dream", "sunset", "terracotta", "warm_beige"]
const THEME_TOKENS = [["bg", "Background"], ["water", "Water"], ["parks", "Parks"], ["buildings", "Buildings"], ["railway", "Railways"], ["boundaries", "Boundaries"], ["road_motorway", "Motorway roads"], ["road_primary", "Primary roads"], ["road_residential", "Residential roads"], ["road_default", "Other roads"]]
async function applyTheme(key) {
  const raw = await loadThemeTokens(key)
  const derived = extendTokens(raw)
  const tokens = {}
  for (const [k] of THEME_TOKENS) { const v = raw[k] ?? derived[k]; if (v) tokens[k] = v }
  saveSettings({ customTheme: { base: key, tokens } })
  $$("[data-token]").forEach((i) => { if (tokens[i.dataset.token]) { i.value = tokens[i.dataset.token]; i.nextElementSibling.nextElementSibling.textContent = i.value.toUpperCase() } })
  $$(".theme-swatch").forEach((b) => { b.classList.toggle("on", b.dataset.theme === key); b.setAttribute("aria-pressed", b.dataset.theme === key) })
  const l = $("#theme-label")
  if (l) l.textContent = `Based on: ${(raw.name || key).trim()}`
}
async function fillThemeSwatches() {
  await Promise.all($$(".theme-swatch").map(async (b) => {
    try {
      const t = await loadThemeTokens(b.dataset.theme)
      b.style.background = `linear-gradient(135deg, ${t.bg} 0 38%, ${t.water} 38% 52%, ${t.parks} 52% 64%, ${t.road_primary || t.road_default} 64% 82%, ${t.road_residential || t.road_default} 82% 100%)`
      b.title = t.name || b.title
    } catch {}
  }))
}

function saveSettings(patch) {
  S.settings = { ...S.settings, ...patch }
  const saved = store.patch("settings", patch)
  if (!saved) storageError()
  return saved
}

// ---------------------------------------------------------------- search tab
let searchTimer, searchMarker
async function runSearch(q) {
  const box = $("#search-results")
  if (q.length < 2) { box.innerHTML = ""; return }
  box.innerHTML = `<li class="muted text-sm">Searching…</li>`
  const c = map.getCenter()
  const u = currentUser()
  const asked = q
  try {
    // Where you have been comes first, with what the place page knows about it; the rest of the world follows.
    const online = api("api/geocode/search?" + new URLSearchParams({ q, lat: c.lat.toFixed(4), lon: c.lng.toFixed(4) })).then((r) => ({ list: r })).catch((e) => ({ error: e }))
    const visited = u ? await api("api/places/search?" + new URLSearchParams({ user: u.id, q })).catch(() => []) : []
    const stale = () => $("#place-search").value.trim() !== asked || currentUser()?.id !== u?.id
    if (stale()) return
    let others = []
    const ICON = { p: "map-pin-check", g: "tag", t: "building-2", c: "earth" }
    const NOUN = { g: "group", t: "city", c: "country" }
    const ZOOM = { p: 16, g: 13, t: 11, c: 5 }
    const visitedRow = (v, i) => {
      const bits = [`${v.visits} ${v.visits === 1 ? "visit" : "visits"}`, durShort(v.duration_s), `last ${fmt.short.format(new Date(v.last * 1000))}`]
      if (v.kind === "p" && v.sub) bits.push(esc(v.sub))
      if (v.kind === "t" && v.sub) bits.push(esc(v.sub))
      return `<li class="search-hit"><button type="button" class="search-result search-result--visited" data-v="${i}">
        ${icon(v.source === "address" ? "map-pin" : ICON[v.kind], "w-4")}
        <span><b>${esc(v.name)}</b><small>${bits.join(" · ")}</small></span>${NOUN[v.kind] ? `<span class="badge">${NOUN[v.kind]}</span>` : ""}</button>
        <a class="search-hit__stats btn btn-xs btn-outline" href="${placeHref(v.kind, v.name)}" title="Everything about ${esc(v.name)}">${icon("chart-column", "w-3 h-3")} Stats</a></li>`
    }
    const otherRow = (r, i) => `<li class="search-hit"><button type="button" class="search-result" data-i="${i}">
      ${icon(r.kind === "place" ? "map-pin-check" : r.kind === "zone" ? "house" : "map-pin", "w-4")}
      <span><b>${esc(r.label)}</b>${r.secondary ? `<small>${esc(r.secondary)}</small>` : ""}</span>
      <span class="badge">${esc(r.kind === "zone" ? "HA zone" : r.kind === "place" ? "your place" : kindLabel(r.kind))}</span></button></li>`
    if (visited.length) box.innerHTML = `<li class="search-section">Places you've been</li>${visited.map(visitedRow).join("")}`
    box.onclick = (e) => {
      if (e.target.closest(".search-hit__stats")) return // the link goes to the place page
      const b = e.target.closest(".search-result")
      if (!b) return
      const v = b.dataset.v !== undefined ? visited[Number(b.dataset.v)] : null
      const r = v ? { label: v.name, lat: v.lat, lon: v.lon } : others[Number(b.dataset.i)]
      setData("search-hit", { type: "FeatureCollection", features: [{ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [r.lon, r.lat] } }] })
      searchMarker?.remove()
      const link = v ? `<div class="popup-actions"><a class="btn btn-xs btn-outline" href="${placeHref(v.kind, v.name)}">${icon("chart-column", "w-3 h-3")} Place stats</a></div>` : ""
      const sub = v ? `${v.visits} ${v.visits === 1 ? "visit" : "visits"} · ${durShort(v.duration_s)}` : r.secondary || ""
      searchMarker = new maplibregl.Popup({ offset: 12 }).setLngLat([r.lon, r.lat]).setHTML(`<div class="popup-header">${esc(r.label)}</div>${sub ? `<div class="popup-sub">${esc(sub)}</div>` : ""}${link}`).addTo(map)
      map.flyTo({ center: [r.lon, r.lat], zoom: v ? ZOOM[v.kind] : 15, duration: 800 })
    }
    const found = await online
    if (stale()) return
    if (found.error && !visited.length) throw found.error
    const seen = new Set()
    const visitedNames = new Set(visited.filter((v) => v.kind === "p").map((v) => v.name.toLowerCase()))
    others = (found.list || [])
      .filter((r) => !((r.kind === "place" || r.kind === "zone") && visitedNames.has(r.label.toLowerCase())))
      .filter((r) => { const k = r.label + "|" + (r.secondary || ""); return !seen.has(k) && seen.add(k) })
    if (!visited.length) box.innerHTML = others.length ? "" : `<li class="muted text-sm">Nothing found.</li>`
    if (others.length) box.insertAdjacentHTML("beforeend",
      (visited.length ? `<li class="search-section">Elsewhere</li>` : "") + others.map(otherRow).join(""))
  } catch (err) {
    box.innerHTML = `<li class="muted text-sm">Search failed: ${esc(err.message)}</li>`
  }
}
// The search's marker and popup belong to the search tab.
function clearSearchHit() {
  searchMarker?.remove()
  searchMarker = null
  setData("search-hit", EMPTY)
}
// The place page for a kind of place the search found: p, g, t or c, over all time.
const placeHref = (kind, name) => `#place/${kind}/${encodeURIComponent(name)}/all`

// "railway/station" -> "station", "highway/primary" -> "street".
function kindLabel(kind = "") {
  const [k, v = ""] = kind.split("/")
  if (k === "highway") return "street"
  if (k === "place") return v || "place"
  if (k === "building" || v === "yes") return k
  return (v || k).replace(/_/g, " ")
}

// ---------------------------------------------------------------- replay
const replay = createReplay({
  getMap: () => map,
  setData,
  getDay: (d) => fetchDay(d),
  describe: (e) => (e.kind === "stay" ? [visitName(e), durShort(e.end - e.start), visitKind(e) !== "unknown" ? `#place/p/${encodeURIComponent(visitName(e))}/all` : ""] : [mode(e.mode).label, dist(e.distance_m || 0)]),
  onEntry: onReplayEntry,
})
function toggleReplayDock(force) {
  const dock = $("#replay-dock")
  const open = force ?? !dock.classList.contains("open")
  if (!open && barAlways()) return // always shown: there is nothing to close
  store.set("replay", open)
  dock.classList.toggle("open", open)
  $("#replay-panel").classList.toggle("hidden", !open)
  $("#btn-replay").classList.toggle("map-button-cluster__btn--active", open)
  $("#range-stats").setAttribute("aria-expanded", open)
  if (open) replay.setup()
  else replay.close()
}

// ---------------------------------------------------------------- people
let menuStale = false
async function loadUsers() {
  let users
  try { users = await api("api/users") } catch {
    // One failed poll (a restart, a dropped connection) must not switch whose history is on screen.
    if (S.users) return
    users = []
  }
  let changed = JSON.stringify(users) !== JSON.stringify(S.users)
  S.users = users
  if (!S.users.some((u) => u.id === S.userId)) {
    // Default to whoever is looking (HA ingress tells us), else the first person.
    S.userId = S.me?.user_id || S.users[0]?.id || null
    changed = true
  }
  if (!changed) return
  // Rebuilding the menu while it is open would take focus and a click away from it: it is redrawn when it closes.
  if ($("#user-menu").open) menuStale = true
  else renderUserMenu()
}
async function toggleIncognito() {
  const u = currentUser()
  if (!u) return
  const enabled = !u.incognito
  if (enabled && !confirm(`Go incognito for ${u.name}? Moonpebble will keep storing GPS fixes locally. They will stay hidden from history and exports even after you resume. Home Assistant still records as usual.`)) return
  try {
    await api("api/incognito?user=" + u.id, { method: "PUT", body: { enabled } })
    $("#user-menu").open = false
    await loadUsers()
    toast(enabled ? "Incognito on · GPS still stored" : "Showing new fixes again", "success")
  } catch (err) { toast(err.message, "error") }
}
function renderUserMenu() {
  menuStale = false
  const u = currentUser()
  $("#user-menu summary").innerHTML = `${avatar(u)}${u?.incognito ? "Incognito " : ""}<span class="user-button__name">${esc(u?.name || "No people yet")}</span>${icon("chevron-down", "w-4")}`
  $("#user-menu summary").setAttribute("aria-label", u ? `Whose history: ${u.name}` : "Whose history")
  $("#user-list").innerHTML = `<p class="menu-title">Whose history</p>` +
    S.users.map((x) => `<button type="button" class="user-item${x.id === S.userId ? " on" : ""}" data-user="${x.id}" aria-pressed="${x.id === S.userId}">
      ${avatar(x)}<span><b>${esc(x.name)}${x.id === S.me?.user_id ? ' <span class="badge badge-sm">you</span>' : ""}</b>
      <small>${x.incognito ? "Incognito · " : ""}${x.last ? `Last seen ${fmt.short.format(new Date(x.last * 1000))}` : "No data yet"}</small></span></button>`).join("") +
    (u && (S.me?.is_admin || S.me?.user_id === u.id) ? `<button type="button" class="user-item user-item--link" data-incognito><span>${u.incognito ? "Resume showing locations" : "Go incognito"} · ${esc(u.name)}<small>GPS recording continues</small></span></button>` : "") +
    `<a class="user-item user-item--link" href="#data/people">${icon("users", "w-4")}<span>${S.me?.is_admin ? "Manage people" : "People"}</span></a>` +
    // On a phone the top bar has no room for these, so they live here.
    `<div class="user-menu__extra"><button type="button" class="user-item user-item--link" data-theme-toggle title="Tap to switch to ${THEME_LABEL[NEXT_THEME[themeMode()]]}">${icon(THEME_ICON[themeMode()], "w-4")}<span>Theme: ${THEME_LABEL[themeMode()]}</span></button>
      <button type="button" class="user-item user-item--link" data-help-start>${icon("circle-help", "w-4")}<span>Getting started</span></button>
      <a class="user-item user-item--link" href="https://github.com/jb773/moonpebble" target="_blank" rel="noopener">${icon("info", "w-4")}<span>Moonpebble on GitHub</span></a></div>`
}
function switchUser(id, { cardDay } = {}) {
  if (S.editing) setEditing(false)
  if (placing) stopPlacing()
  dismissPoint()
  S.userId = id
  if (!cardDay) store.set("user", id)
  renderUserMenu()
  forgetCalendar()
  S.live = null
  drawLive()
  // What is on screen is the other person's until the new data arrives: take it away rather than leave it looking current.
  S.points = []
  S.tracks = null
  S.dayData = null
  rangeDays.clear()
  drawPeriod(false)
  $("#range-stats-text").textContent = $("#replay-totals").textContent = "Loading…"
  if (S.panel === "timeline" && $("#page-map").hidden === false) frame().innerHTML = loader(currentUser() ? `Loading ${currentUser().name}'s timeline…` : "Loading…")
  refreshLive().catch(() => {})
  $("#user-menu").open = false
  if (cardDay) {
    S.day = null
    route() // the card can change the person without changing the day
    return
  }
  if (!$("#page-data").hidden) return renderData()
  if (!$("#page-trips").hidden) return renderTrips()
  if (!$("#page-stats").hidden) return renderStats(location.hash.split("/")[1])
  if (!$("#page-place").hidden) return route()
  if (S.panel === "timeline") refreshTimeline()
  else loadPeriod()
}

function setHAStatus() {
  paintHAIcon()
}

// ---------------------------------------------------------------- routing
let booted = false
function route() {
  const [page, arg, arg2, arg3] = location.hash.replace(/^#/, "").split("/")
  if (page === "data" && arg === "ha") return location.replace("#settings/home-assistant") // moved into Settings
  const current = ["data", "trips", "stats", "place", "settings"].includes(page) ? page : "map"
  for (const name of ["map", "data", "trips", "stats", "place", "settings"]) $(`#page-${name}`).hidden = name !== current
  $$(".nav-link").forEach((a) => a.classList.toggle("active", a.dataset.nav === (current === "place" ? "stats" : current)))
  $("#data-menu").open = false
  if (current !== "trips") leaveViews()
  if (current !== "map") {
    if (S.editing) setEditing(false)
    if (placing) stopPlacing()
    dismissPoint()
    replay.stop(); hidePreview(); clearSearchHit()
  }
  if (current === "data") renderData(arg || "imports")
  else if (current === "trips") renderTrips(arg)
  else if (current === "stats") renderStats(arg)
  else if (current === "place") renderPlace(arg, arg2, arg3)
  else if (current === "settings") renderSettingsPage(arg)
  else {
    map?.resize()
    // #map/day/2026-11-30 opens that day on the timeline.
    if (booted && arg === "day" && /^\d{4}-\d{2}-\d{2}$/.test(arg2 || "")) { if (!(S.day === arg2 && S.panel === "timeline")) selectDay(arg2, true) }
    else if (booted) syncHash()
  }
}

// ---------------------------------------------------------------- wiring
function fillIcons() {
  const set = (sel, name, cls = "") => $$(sel).forEach((el) => (el.innerHTML = icon(name, cls)))
  set("#period-prev", "chevron-left", "w-4 h-4"); set("#period-next", "chevron-right", "w-4 h-4"); $("#period-now").innerHTML = `${icon("locate-fixed", "w-4 h-4")}<span>Now</span>`
  set("#period-cal-icon", "calendar", "w-4 h-4 shrink-0"); set("#period-chevron", "chevron-down", "w-4 h-4 shrink-0")
  set("#panel-close", "x")
  set("#search-icon", "search", "h-4 w-4")
  set("#btn-tools", "wrench")
  $$("[data-icon]").forEach((el) => (el.outerHTML = icon(el.dataset.icon)))
  set('[data-tab="timeline"].map-button-cluster__btn', "calendar-clock")
  set('[data-tab="layers"].map-button-cluster__btn', "layers")
  set('[data-tab="search"].map-button-cluster__btn', "search")
  set("#btn-replay", "play", "w-5 h-5")
  set("#replay-tab-icon", "play", "replay-tab__icon"); set("#replay-tab-chevron", "chevron-up", "replay-tab__chevron")
  set("#replay-follow-icon", "locate-fixed", "replay-follow-icon")
  set("#replay-play .play-icon", "play"); set("#replay-play .pause-icon", "pause")
  $("#data-menu .caret").innerHTML = icon("chevron-down", "w-3")
  $("#help-icon").innerHTML = icon("circle-help")
  $("#settings-link").innerHTML = icon("settings", "w-5")
  themeIcon()
}
// The theme changed (you picked one, or Home Assistant did): the icon and, if wanted, the map follow.
function onThemeChange(theme) {
  themeIcon()
  const want = theme === DARK ? "dark" : "light"
  if (S.prefs.mapTheme !== false && (S.style === "light" || S.style === "dark") && S.style !== want) {
    if (map) reloadStyle(want)
    else S.style = want
  }
}
// The navbar button cycles Match Home Assistant, Light, Dark. The split sun/moon means "follows Home Assistant".
const THEME_ICON = { auto: "sun-moon", light: "sun", dark: "moon" }
const THEME_LABEL = { auto: "Match Home Assistant", light: "Light", dark: "Dark" }
const NEXT_THEME = { auto: "light", light: "dark", dark: "auto" }
const themeIcon = () => {
  const m = themeMode()
  const btn = $("#theme-toggle")
  btn.innerHTML = icon(THEME_ICON[m])
  btn.title = btn.ariaLabel = `Theme: ${THEME_LABEL[m]}. Click for ${THEME_LABEL[NEXT_THEME[m]]}.`
}

function bind() {
  document.addEventListener("theme:resync", () => onThemeChange(document.documentElement.dataset.theme))
  $("#theme-toggle").onclick = () => setThemeMode(NEXT_THEME[themeMode()])
  document.addEventListener("theme:mode", () => { themeIcon(); renderUserMenu() })
  window.addEventListener("hashchange", route)
  $("#user-menu").addEventListener("toggle", () => { if (!$("#user-menu").open && menuStale) renderUserMenu() })
  // Only one menu open at a time, closed by clicking elsewhere.
  document.addEventListener("click", (e) => $$("details.dropdown[open]").forEach((d) => { if (!d.contains(e.target)) d.open = false }))
  $("#user-list").onclick = (e) => {
    if (e.target.closest("[data-incognito]")) return toggleIncognito()
    const b = e.target.closest("[data-user]")
    if (e.target.closest("[data-theme-toggle]")) { $("#theme-toggle").click(); $("#user-menu").open = false; renderUserMenu() }
    else if (e.target.closest("[data-help-start]")) { $("#user-menu").open = false; $("#getting-started").showModal() }
    else if (b) switchUser(Number(b.dataset.user))
    else if (e.target.closest("a")) $("#user-menu").open = false
  }
  bindPeriod()
  // cluster + panel
  $$(".map-button-cluster__btn[data-tab]").forEach((b) => (b.onclick = () => openPanel(b.dataset.tab)))
  $("#panel-close").onclick = () => (sheetUi() && S.panel === "timeline" && tlLevel() === "full" ? setTlLevel("half") : closePanel())
  $("#panel-size").onclick = () => (phoneQuery.matches ? cycleTl() : toggleTools())
  bindSheetDrag()
  bindSeekScroll()
  bindReplayLift()
  for (const [id, name] of [["#replay-step-prev", "chevron-left"], ["#replay-step-next", "chevron-right"]]) $(id).innerHTML = icon(name, "w-4 h-4")
  const relayout = () => { applyUiMode(); if (barAlways() && !$("#replay-dock").classList.contains("open")) toggleReplayDock(true); if (S.panel === "timeline") applyTlLayout(); else syncSheetState(); placeTab(); fitMapInset() }
  phoneQuery.addEventListener("change", relayout)
  $("#btn-locate").onclick = () => fitToPoints(S.dayData && S.panel === "timeline" ? S.dayData.track : S.points)
  $("#btn-import").onclick = () => { location.hash = "#data/imports" }
  $("#btn-replay").onclick = () => toggleReplayDock()
  $("#tool-replay").onclick = () => toggleReplayDock(true)
  $("#tool-edit").onclick = () => { toolsMenu(false); setEditing(!S.editing) }
  $("#place-cancel").onclick = stopPlacing
  $("#tool-place").onclick = () => { toolsMenu(false); startCreatePlace() }
  $("#btn-help").onclick = () => $("#keyboard-shortcuts").showModal()
  bindTools()
  const closeHelp = () => { $("#help-menu").open = false }
  $("#help-keys").onclick = () => { closeHelp(); $("#keyboard-shortcuts").showModal() }
  $("#help-start").onclick = () => { closeHelp(); $("#getting-started").showModal() }
  document.addEventListener("click", (e) => { if (!e.target.closest("#help-menu")) closeHelp() })
  $("#range-stats").onclick = () => toggleReplayDock()
  document.addEventListener("replay:close", () => toggleReplayDock(false))
  // the timeline (timeline_feed_controller.js)
  const tl = $("#timeline-feed-frame")
  tl.addEventListener("click", (e) => {
    const menu = e.target.closest("[data-day-menu]")
    if (menu) {
      const dlg = actionSheet("Day actions", `
        <div class="sheet-actions">
          ${menu.dataset.dayMenu === "true" ? `<button type="button" class="sheet-action" data-select>${icon("circle-check")}${S.selecting ? "Stop selecting visits" : "Select visits"}</button>` : ""}
          <button type="button" class="sheet-action" data-day>${icon("sticky-note")}Note for this day</button>
          <button type="button" class="sheet-action" data-map>${icon("map-pin-plus")}Add a place on the map</button>
        </div>`)
      dlg.onclick = ev => {
        const b = ev.target.closest(".sheet-action")
        if (!b) return
        dlg.close()
        if (b.matches("[data-select]")) setSelecting(!S.selecting)
        if (b.matches("[data-day]")) editDayNote()
        if (b.matches("[data-map]")) {
          if (sheetUi()) setTlLevel("half")
          startCreatePlace()
        }
      }
      return
    }
    if (e.target.closest("#sel-cancel")) return setSelecting(false)
    if (e.target.closest("[data-day-note]")) return editDayNote()
    if (e.target.closest("[data-check]")) { e.stopPropagation(); return updateSelectionBar() }
    const selAct = e.target.closest("[data-selact]")
    if (selAct) return review(selAct.dataset.selact, selectedEntries())
    const undoToggle = e.target.closest("[data-review-undo]")
    if (undoToggle) { const ul = undoToggle.nextElementSibling; ul.hidden = !ul.hidden; return undoToggle.setAttribute("aria-expanded", !ul.hidden) }
    const unrev = e.target.closest("[data-unreview]")
    if (unrev) return attempt(async () => { await api(`api/visits/review/${unrev.dataset.unreview}`, { method: "DELETE" }); dayCacheC.clear(); await refreshTimeline() }, "Couldn't undo")
    const delLeg = e.target.closest("[data-delleg]")
    if (delLeg) { const x = S.dayData.entries[Number(delLeg.dataset.delleg)]; return deleteRange(x.start, x.end, `the points of this ${mode(x.mode).label.toLowerCase()} track`) }
    const rp = e.target.closest("[data-replayleg]")
    if (rp) { const x = S.dayData.entries[Number(rp.dataset.replayleg)]; toggleReplayDock(true); return replay.seek(x.start) }
    if (e.target.closest("#clear-filters")) { $("#visit-search").value = ""; $$("#place-tags .tag-chip--active").forEach((t) => t.classList.remove("tag-chip--active")); return applyVisitFilters() }
    if (e.target.closest("#all-days")) { $$("details.timeline-day[open]").forEach((d) => (d.open = false)); return }
    const nav = e.target.closest("[data-daynav]")
    if (nav) return selectDay(addDays(S.day, Number(nav.dataset.daynav)), true)
    const edit = e.target.closest("[data-edit]")
    if (edit) { e.stopPropagation(); return openEditor(edit) }
    const visit = e.target.closest(".visit-row")
    if (visit) {
      if (e.target.closest("a")) return
      if (S.selecting) { const c = visit.querySelector("[data-check]"); c.checked = !c.checked; return updateSelectionBar() }
      replay.moveTo(Number(visit.dataset.startedAt))
      selectVisit(Number(visit.dataset.idx), true)
      return
    }
    const leg = e.target.closest(".journey-leg[data-leg]")
    if (leg) toggleLeg(leg)
    // Clicking an event in the list puts the playhead on it.
    const journey = e.target.closest(".timeline-entry--journey")
    if (journey && !e.target.closest("button, a, input, select, .track-info-panel")) replay.moveTo(Number(journey.dataset.startedAt))
    else if (leg) replay.moveTo(Number(leg.closest(".timeline-entry--journey")?.dataset.startedAt))
  })
  tl.addEventListener("change", (e) => {
    if (e.target.matches("[data-setmode]")) return setSegmentMode(e.target)
    if (e.target.matches("[data-setvehicle]")) return setSegmentVehicle(e.target)
    if (e.target.matches("[data-setseat]")) return setSegmentSeat(e.target)
    if (e.target.matches("[data-journeyvehicle]")) return setJourneyVehicle(e.target)
    if (e.target.matches("[data-journeyseat]")) return setJourneySeat(e.target)
    const sp = e.target.closest("[data-showpts]")
    if (sp) {
      const x = S.dayData.entries[Number(sp.dataset.showpts)]
      const pts = (S.dayData.track || []).filter((p) => p[0] >= x.start && p[0] <= x.end)
      setData("leg-points", sp.checked ? { type: "FeatureCollection", features: pts.map((p) => ({ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [p[2], p[1]] } })) } : EMPTY)
    }
  })
  // Opening a day of a period ("toggle" does not bubble, so capture it).
  tl.addEventListener("click", async (e) => {
    if (!e.target.closest("[data-geo-retry]")) return
    try {
      await api("api/geocode/retry", { method: "POST" })
      toast("Trying the address lookup again", "success")
      geocodeRetry = 0
      if (S.day) selectDay(S.day, false)
    } catch (err) { toast(err.message, "error") }
  })
  tl.addEventListener("toggle", (e) => { if (e.target.matches?.("details.timeline-day[name]")) rangeDayToggled(e.target) }, true)
  tl.addEventListener("keydown", (e) => {
    const visit = e.target.closest?.(".visit-row")
    if (visit && (e.key === "Enter" || e.key === " ") && e.target === visit) { e.preventDefault(); visit.click() }
    const leg = e.target.closest?.(".journey-leg[data-leg]")
    if (leg && (e.key === "Enter" || e.key === " ") && e.target === leg) { e.preventDefault(); toggleLeg(leg); replay.moveTo(Number(leg.closest(".timeline-entry--journey")?.dataset.startedAt)) }
  })
  // Hover: the map dims everything outside the entry's time.
  const trackOpen = () => $$("#timeline-feed-frame .track-info-panel:not(.hidden)").length > 0
  tl.addEventListener("mouseover", (e) => {
    const seg = e.target.closest("[data-seg]")
    if (seg) return segHover(seg)
    const el = e.target.closest(".visit-row, .timeline-entry--journey")
    if (!el || el.contains(e.relatedTarget) || trackOpen()) return
    entryHover(el)
  })
  tl.addEventListener("mouseout", (e) => {
    const seg = e.target.closest("[data-seg]")
    if (seg && !seg.contains(e.relatedTarget)) setData("seg-hl", EMPTY)
    const el = e.target.closest(".visit-row, .timeline-entry--journey")
    if (!el || el.contains(e.relatedTarget)) return
    entryUnhover()
  })
  $("#visit-search").oninput = applyVisitFilters
  $("#place-tags").onclick = (e) => {
    const t = e.target.closest("[data-tag],[data-group]")
    if (!t) return
    t.classList.toggle("tag-chip--active")
    t.setAttribute("aria-pressed", t.classList.contains("tag-chip--active"))
    applyVisitFilters()
  }
  // layers tab
  $("#layer-tiles").onchange = (e) => {
    const layer = e.target.dataset.layer
    S.layers[layer] = e.target.checked
    if (!store.patch("layers", { [layer]: e.target.checked })) storageError()
    if (layer === "visits") drawVisits()
    applyLayerVisibility()
  }
  $("#layer-tiles").addEventListener("mouseover", (e) => { const t = e.target.closest(".layer-tile"); if (t) showPreview(t) })
  $("#layer-tiles").addEventListener("mouseout", (e) => { if (!e.relatedTarget?.closest?.(".layer-tile")) hidePreview() })
  $("#layer-tiles").addEventListener("focusin", (e) => showPreview(e.target.closest(".layer-tile")))
  $("#layer-tiles").addEventListener("focusout", hidePreview)
  $("#layer-options").addEventListener("change", (e) => {
    if (e.target.id === "lo-edit") return setEditing(e.target.checked)
    if (e.target.dataset.gtoggle) {
      const off = new Set(S.settings.groupsOff || [])
      e.target.checked ? off.delete(e.target.dataset.gtoggle) : off.add(e.target.dataset.gtoggle)
      saveSettings({ groupsOff: [...off] })
      return drawPlaces()
    }
    if (e.target.id === "lo-speed") { saveSettings({ speedColors: e.target.checked }); drawPeriod(false); applyLayerVisibility() }
    else if (e.target.matches("[data-speed], [data-color]")) {
      saveSpeedStops(readSpeedRows())
      if (e.target.matches("[data-speed]")) $("#speed-rows").innerHTML = speedRows()
    }
  })
  $("#layer-options").addEventListener("input", (e) => { if (e.target.matches("[data-color]")) saveSpeedStops(readSpeedRows()) })
  $("#layer-options").addEventListener("click", (e) => {
    const rm = e.target.closest("[data-remove]")
    if (rm) {
      const stops = readSpeedRows()
      if (stops.length > 2) { stops.splice(+rm.closest(".speed-row").dataset.i, 1); saveSpeedStops(stops); $("#speed-rows").innerHTML = speedRows() }
    } else if (e.target.closest("#speed-add")) {
      const stops = readSpeedRows()
      saveSpeedStops([...stops, [(stops.at(-1)?.[0] ?? 0) + (isMi() ? 20 : 30), "#38bdf8"]])
      $("#speed-rows").innerHTML = speedRows()
    } else if (e.target.closest("#speed-reset")) {
      saveSpeedStops(null)
      $("#speed-rows").innerHTML = speedRows()
    }
  })
  // how the map looks, under the layers
  const sett = $("#layer-map")
  let themeTimer
  sett.addEventListener("input", (e) => {
    const t = e.target
    if (t.dataset.token) {
      const th = S.settings.customTheme || { base: "noir", tokens: {} }
      saveSettings({ customTheme: { ...th, tokens: { ...th.tokens, [t.dataset.token]: t.value } } })
      t.nextElementSibling.nextElementSibling.textContent = t.value.toUpperCase()
      clearTimeout(themeTimer)
      themeTimer = setTimeout(() => reloadStyle("custom"), 150)
      return
    }
    if (t.id === "s-color") saveSettings({ color: t.value })
    else if (t.id === "s-width") saveSettings({ width: Number(t.value) })
    else if (t.id === "s-opacity") saveSettings({ opacity: Number(t.value) })
    else if (t.id === "s-split") saveSettings({ splitMin: Math.max(5, Number(t.value) || 60) })
    else return
    applyRouteStyle(); drawPeriod(false); updateRangeStats()
  })
  sett.addEventListener("change", async (e) => {
    const t = e.target
    if (t.id === "s-style") {
      if (t.value === "custom" && !S.settings.customTheme) await attempt(() => applyTheme("noir"), "Couldn't load the theme")
      $("#theme-custom").hidden = t.value !== "custom"
      reloadStyle(t.value)
    } else if (t.id === "s-live") saveSettings({ live: t.checked })
    else if (t.dataset.poi) {
      const off = new Set(S.settings.poiOff || [])
      t.checked ? off.delete(t.dataset.poi) : off.add(t.dataset.poi)
      saveSettings({ poiOff: [...off] }); reloadStyle()
    }
    else if (t.id === "s-globe") { saveSettings({ globe: t.checked }); map.setProjection?.({ type: t.checked ? "globe" : "mercator" }) }
    else if (t.dataset.basemap) {
      saveSettings({ basemap: { ...S.settings.basemap, [t.dataset.basemap]: t.checked } })
      for (const id of TILE_LAYER_CATEGORIES[t.dataset.basemap]) if (map.getLayer(id)) map.setLayoutProperty(id, "visibility", t.checked ? "visible" : "none")
    }
  })
  sett.addEventListener("click", async (e) => {
    // (a swatch: <html> carries a data-theme too, so a bare [data-theme] would match every click in here)
    const sw = e.target.closest(".theme-swatch[data-theme]")
    if (sw) {
      if ((await attempt(() => applyTheme(sw.dataset.theme).then(() => true), "Couldn't load the theme")) !== true) return
      $("#s-style").value = "custom"
      $("#theme-custom").hidden = false
      $("#theme-custom").open = true
      return reloadStyle("custom")
    }
    if (e.target.closest("#s-reset-all")) {
      if (!confirm("Reset the map's look to the defaults? Layers, colors, base map and points of interest.")) return
      const { color, width, opacity, splitMin, globe, tiles, tilesFallback, poiOff, customTheme, speedColors, speedStops, speedStopsMi } = DEFAULT_SETTINGS
      saveSettings({ color, width, opacity, splitMin, globe, tiles, tilesFallback, poiOff, customTheme, speedColors, speedStops, speedStopsMi, basemap: {} })
      map.setProjection?.({ type: "mercator" })
      await reloadStyle("light")
      renderMapOptions(); applyRouteStyle(); drawPeriod(false)
      return
    }
    if (e.target.id !== "s-reset") return
    const { color, width, opacity, splitMin } = DEFAULT_SETTINGS
    saveSettings({ color, width, opacity, splitMin })
    renderMapOptions(); applyRouteStyle(); drawPeriod(false)
  })
  // search tab
  $("#place-search").oninput = (e) => { clearTimeout(searchTimer); searchTimer = setTimeout(() => runSearch(e.target.value.trim()), 350) }
}

function bindMap() {
  replay.bind()
  bindEditing()
  map.on("click", "visits", (e) => {
    if (placing || S.editing) return
    const idx = e.features[0].properties.idx
    selectVisit(idx, false)
    visitPopup(idx)
    $(`#timeline-feed-frame .visit-row[data-idx="${idx}"]`)?.scrollIntoView({ block: "nearest", behavior: "smooth" })
  })
  map.on("click", "points", (e) => {
    if (placing || S.editing || map.queryRenderedFeatures(e.point, { layers: ["visits"] }).length) return
    choosePoint(pointHits(e.features))
  })
  // Hovering a visit on the map lights up its row, as in Dawarich.
  map.on("mousemove", "visits", (e) => {
    const idx = e.features[0]?.properties.idx
    $$("#timeline-feed-frame .visit-row.hl").forEach((r) => r.classList.remove("hl"))
    const row = $(`#timeline-feed-frame .visit-row[data-idx="${idx}"]`)
    if (row) { row.classList.add("hl"); row.scrollIntoView({ block: "nearest", behavior: "smooth" }) }
  })
  map.on("mouseleave", "visits", () => $$("#timeline-feed-frame .visit-row.hl").forEach((r) => r.classList.remove("hl")))
  // A named place on the map: its name, and the way into everything the place page knows about it.
  map.on("click", "places-fill", (e) => {
    if (placing || S.editing) return
    const under = ["visits", "points"].filter((l) => map.getLayer(l))
    if (under.length && map.queryRenderedFeatures(e.point, { layers: under }).length) return // a stop or a point was meant
    const p = e.features[0]?.properties
    if (!p?.name) return
    new maplibregl.Popup({ offset: 8, maxWidth: "280px" }).setLngLat(e.lngLat).setHTML(`
      <div class="popup-header">${esc(p.name)}</div>
      ${p.group ? `<div class="popup-sub">${esc(p.group)}</div>` : ""}
      <div class="popup-actions"><a class="btn btn-xs btn-outline" href="#place/p/${encodeURIComponent(p.name)}/all">${icon("chart-column", "w-3 h-3")} Place stats</a>
      ${p.group ? `<a class="btn btn-xs btn-ghost" href="#place/g/${encodeURIComponent(p.group)}/all">${esc(p.group)} stats</a>` : ""}</div>`).addTo(map)
  })
  map.on("click", (e) => {
    if (placing) return createPlaceAt(e.lngLat.wrap())
  })
  ;["visits", "points", "places-fill"].forEach((l) => {
    map.on("mouseenter", l, () => { if (!placing && !S.editing) map.getCanvas().style.cursor = "pointer" })
    map.on("mouseleave", l, () => { if (!placing && !S.editing) map.getCanvas().style.cursor = "" })
  })
}

function bindKeys() {
  // keyboard, like Dawarich: T, L, /, S, R, ?, Esc, arrows
  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || $("dialog[open]")) return
    const k = e.key, t = e.target
    const field = t.closest?.("input, select, textarea, [contenteditable]")
    // Esc closes an open menu (whose history, help, My data) and nothing behind it.
    if (k === "Escape") {
      const dd = $("details.dropdown[open]")
      if (dd) { e.preventDefault(); dd.open = false; dd.querySelector("summary")?.focus(); return }
    }
    if (k === "?" && !field) return $("#keyboard-shortcuts").showModal()
    // The rest are the map's, and only while it is on screen.
    if ($("#page-map").hidden) return
    // A focused control keeps its own keys: Space ticks a checkbox, the arrows move a slider or a radio, Enter presses a button.
    if (field && k !== "Escape") return
    if ((k === " " || k === "Enter") && t.closest?.("button, a, summary, label, [role=button]")) return
    if (field) t.blur()
    if (S.editing && (k === "Delete" || k === "Backspace") && S.selectedPoints.size) { e.preventDefault(); return deletePoints([...S.selectedPoints]) }
    if (k === "t" || k === "T") openPanel("timeline")
    else if (k === "l" || k === "L") openPanel("layers")
    else if (k === "s" || k === "S") location.hash = "#settings/general"
    else if (k === "/") { e.preventDefault(); openPanel("search", false) }
    else if (k === "c" || k === "C") toolsMenu()
    else if (k === "r" || k === "R") toggleReplayDock()
    else if (k === "Escape") {
      if (!$("#tools-pop").hidden) toolsMenu(false)
      else if ($("#period-picker").open) $("#period-picker").open = false
      else if (placing) stopPlacing()
      else if (currentPoint) dismissPoint()
      else if (S.editing) setEditing(false)
      else if ($("#replay-dock").classList.contains("open") && !replay.resting) fullDay() // first Esc: the whole day; the next closes the panel
      else closePanel()
    }
    else if (S.panel === "timeline" && (k === "ArrowLeft" || k === "ArrowRight")) {
      const dir = k === "ArrowLeft" ? -1 : 1
      if (periodIsDay() && S.day) selectDay(addDays(S.day, dir), true)
      else stepRangeDay(dir)
    }
    else if (k === " " && $("#replay-dock").classList.contains("open")) { e.preventDefault(); replay.toggle() }
  })
}

// ---------------------------------------------------------------- boot
// HA navigates the outer panel. The app's own hash belongs to the ingress iframe.
function bindCardTimeline() {
  // The dashboard may be above an intermediate ingress frame. A retained frame
  // also needs to see HA pushState navigation after its initial load.
  let host = window
  while (host.parent !== host) {
    try {
      void host.parent.location.hash
      host = host.parent
    } catch { break }
  }
  let last = ""
  function follow() {
    let hash = host.location.hash
    if (host !== window) {
      try {
        const saved = sessionStorage.getItem("moonpebble:timeline")
        if (saved) {
          sessionStorage.removeItem("moonpebble:timeline")
          const pending = JSON.parse(saved)
          if (!hash.startsWith("#moonpebble/") && Date.now() - pending.at < 30000) hash = pending.hash
        }
      } catch { /* The URL still works when storage is disabled. */ }
    }
    if (hash === last) return
    last = hash
    const match = /^#moonpebble\/timeline\/(\d+)\/(\d{4}-\d{2}-\d{2})?$/.exec(hash)
    if (!match) return
    const user = S.users.find(u => u.id === Number(match[1]))
    if (!user) return toast("This person is unavailable.", "error")
    const day = match[2] || (user.last ? ymdOf(new Date(user.last * 1000)) : todayYmd())
    history.replaceState(null, "", `#map/day/${day}`)
    if (booted) return switchUser(user.id, { cardDay: day })
    S.userId = user.id
    renderUserMenu()
  }
  follow()
  if (host === window) return
  const events = ["location-changed", "hashchange", "popstate"]
  for (const name of events) host.addEventListener(name, follow)
  window.addEventListener("pagehide", e => {
    if (!e.persisted) for (const name of events) host.removeEventListener(name, follow)
  })
}

async function main() {
  ;[S.cfg, S.me] = await Promise.all([api("api/config"), api("api/me").catch(() => null)])
  if (S.cfg.tz && S.cfg.tz !== "Local" && S.cfg.tz !== "UTC") S.tz = S.cfg.tz
  setupFormatters()
  applyChrome()
  initTheme(onThemeChange)
  // The page head already painted the theme, so initTheme saw no change: bring the map's style in line before it is built.
  onThemeChange(document.documentElement.dataset.theme)
  fillIcons()
  initHAStatus()
  setHAStatus()
  document.addEventListener("zones:changed", () => afterDataChange())
  document.addEventListener("vehicles:changed", () => {
    clearHistoryDays()
    refreshTimeline().catch((err) => toast(err.message, "error"))
  })
  // Don't hold the page for the first map tiles: menus, My data and the
  // timeline work while the basemap is still loading.
  const mapReady = initMap()
  await Promise.all([refreshZones(), loadUsers()])
  bindCardTimeline()
  // Open on the latest day with data, as a fresh Dawarich map does; the
  // period button names it before the basemap has loaded.
  const u = currentUser()
  const lastDay = u?.last ? ymdOf(new Date(u.last * 1000)) : ymdOf(new Date())
  setPeriod(...dayBounds(lastDay))
  bind()
  bindKeys()
  route()
  // The timeline opens straight away; the map catches up when its first
  // tiles arrive (addAppLayers draws whatever is loaded by then).
  const deep = location.hash.match(/^#map\/day\/(\d{4}-\d{2}-\d{2})/)
  booted = true
  if (deep) selectDay(deep[1], true)
  else if (store.get("panel", null) === "timeline") openPanel("timeline")
  else loadPeriod()
  await mapReady
  bindMap()
  // The Replay bar is open unless it was closed by hand last time.
  // (On a phone there is no switch for it: the strip is part of the map.)
  applyUiMode()
  if (store.get("replay", true) || barAlways()) toggleReplayDock(true)
  if (S.dayData?.track?.length) fitToPoints(S.dayData.track, 60, 0)
  else if (S.points.length) fitToPoints(S.points, 60, 0)
  window.addEventListener("beforeunload", () => store.set("panel", S.panel))
  refreshLive()
  if (!S.users.some((x) => x.points) && !store.get("onboarded", false)) {
    store.set("onboarded", true)
    $("#getting-started").showModal()
  }

  // Where they are right now is cheap to ask, so it is asked often.
  setInterval(() => { if (!document.hidden) refreshLive().catch(() => {}) }, 15000)
  setInterval(async () => {
    S.cfg = await api("api/config").catch(() => S.cfg)
    setHAStatus()
    applyChrome()
    if (S.settings.live === false || document.hidden || S.end < new Date(Date.now() - 86400000) || $("#page-map").hidden) return
    if (S.panel === "timeline" && S.day === ymdOf(new Date())) {
      const day = S.day, who = S.userId
      const data = await fetchDay(day)
      // The answer is for the day and person asked about: not painted under another one picked in the meantime.
      if (S.day === day && S.userId === who && !data.error && periodIsDay() && !S.selecting && !$("dialog[open]") && !$("#timeline-feed-frame .track-info-panel:not(.hidden)")) { S.dayData = data; renderDay(data); drawDayOnMap(false) }
    }
    if (!replay.playing && !replay.scrubbing) loadPeriod(false, { refresh: true })
  }, 60000)
}

// Point edits (map editing UI still to come; timeline deletes use these).
async function undoEdit(id) {
  try { await api(`api/edits/${id}/undo`, { method: "POST" }); toast("Undone", "success"); afterEdit() } catch (err) { toast(err.message, "error") }
}
function afterEdit() {
  forgetCalendar()
  dayCacheC.clear()
  historyCtl?.refresh()
  if (S.panel === "timeline" && !periodIsDay()) loadPeriod(false)
  refreshTimeline()
}

// For views.js: a map with the user's basemap, for trip pages.
// `extra` makes a bare map for drawing a picture (no controls, no gestures): the trip thumbnails.
export async function makeMap(container, extra = null) {
  const m = new maplibregl.Map({ container, style: await buildStyle(S.style), center: [10, 50], zoom: 3, attributionControl: false, ...extra })
  if (extra) return { map: m, maplibregl }
  m.addControl(new maplibregl.NavigationControl({ visualizePitch: true }), "top-right")
  m.addControl(new maplibregl.AttributionControl({ compact: true }), "bottom-right")
  return { map: m, maplibregl }
}
export { selectDay }

// For data.js: open the map on a place.
export function showPlace(lat, lon) {
  location.hash = "#map"
  setTimeout(() => { map?.resize(); map?.flyTo({ center: [lon, lat], zoom: 16, duration: 700 }) }, 80)
}

// For data.js: open the map on a range (unix seconds), as another person's if given.
export function showPeriod(fromTs, toTs, userId, { timeline = false } = {}) {
  const prev = { userId: S.userId, start: S.start, end: S.end }
  if (userId && S.userId !== userId) {
    S.userId = userId
    store.set("user", userId)
    renderUserMenu()
    forgetCalendar()
  }
  location.hash = "#map"
  const [a, b] = timeline ? [new Date(fromTs * 1000), new Date(toTs * 1000)] : [dayBounds(ymdOf(new Date(fromTs * 1000)))[0], dayBounds(ymdOf(new Date(toTs * 1000)))[1]]
  setTimeout(() => {
    // From a trip: the days as a diary beside the map, the map framed on the whole route.
    if (timeline && S.panel !== "timeline") { S.day = null; fitRange = true; setPeriod(a, b); openPanel("timeline", false) }
    else applyPeriod(a, b)
  }, 60)
  // Moving to another person and to old dates makes it look as if today's data is gone, so say so and offer the way back.
  const who = currentUser()?.name
  const f = fmt.short
  const when = ymdOf(a) === ymdOf(b) ? f.format(a) : `${f.format(a)} – ${f.format(b)}`
  toast(`Showing ${who ? who + "'s history" : "history"} for ${when}`, "info", {
    label: "Back",
    fn: () => {
      if (prev.userId !== S.userId) switchUser(prev.userId)
      if (prev.start && prev.end) applyPeriod(prev.start, prev.end)
    },
  })
}

// For data.js: refresh map-side state after imports and edits.
export async function afterDataChange() {
  forgetCalendar()
  dayCacheC.clear()
  await Promise.all([refreshZones(), loadUsers()])
}

main().catch((e) => {
  console.error(e)
  document.body.insertAdjacentHTML("afterbegin", `<p style="padding:16px;color:#ef4444">Failed to start: ${esc(e.message)}</p>`)
})
