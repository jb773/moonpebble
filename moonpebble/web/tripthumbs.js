// Trip thumbnails: the route drawn over the real base map, one picture for each trip.
//
// A WebGL map for every card would run out of contexts after a dozen, so one hidden map does them in turn:
// it flies to a trip's bounds, waits for the tiles, and the picture is taken from its canvas. The pictures
// are kept for the visit, and only the cards on screen are asked for. When the tiles can't be reached (no
// internet, a slow server) the card keeps the plain route drawing it started with.
import { S } from "./util.js"
import { makeMap } from "./app.js"

const W = 560, H = 280
const pictures = new Map() // key -> data URL ("" when it could not be made)
let host = null, shared = null, queue = Promise.resolve()
// Bumped when the pages that asked for pictures are left: jobs still queued from before then are dropped
// instead of building the hidden map again behind the page the user is on now.
let gen = 0

export function releaseThumbs() {
  gen++
  shared?.then((m) => m.map.remove()).catch(() => {})
  shared = null
  host?.remove()
  host = null
}

function ensure() {
  if (shared) return shared
  host = document.createElement("div")
  host.setAttribute("aria-hidden", "true")
  host.style.cssText = `position:fixed;left:-10000px;top:0;width:${W}px;height:${H}px;pointer-events:none;`
  document.body.appendChild(host)
  shared = makeMap(host, { interactive: false, fadeDuration: 0, pixelRatio: 1, preserveDrawingBuffer: true, canvasContextAttributes: { preserveDrawingBuffer: true } }).then(async (m) => {
    await new Promise((res, rej) => { m.map.once("load", res); m.map.once("error", (e) => (m.map.loaded() ? null : rej(e.error))) })
    const color = S.settings?.color || "#6366f1"
    m.map.addSource("r", { type: "geojson", data: { type: "FeatureCollection", features: [] } })
    m.map.addLayer({ id: "r-casing", type: "line", source: "r", filter: ["==", ["geometry-type"], "LineString"], layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": "#fff", "line-width": 7, "line-opacity": 0.7 } })
    m.map.addLayer({ id: "r-line", type: "line", source: "r", filter: ["==", ["geometry-type"], "LineString"], layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": color, "line-width": 4 } })
    m.map.addLayer({ id: "r-ends", type: "circle", source: "r", filter: ["==", ["geometry-type"], "Point"], paint: { "circle-radius": 6, "circle-color": ["get", "c"], "circle-stroke-color": "#fff", "circle-stroke-width": 2 } })
    return m
  })
  shared.catch(() => { shared = null })
  return shared
}

// Resolves once the map has drawn everything it is going to, or after a while if it never does.
const settled = (map) => new Promise((res) => {
  const t = setTimeout(() => res(false), 9000)
  const check = () => {
    if (map.loaded() && map.areTilesLoaded()) { clearTimeout(t); res(true) } else map.once("idle", check)
  }
  map.once("idle", check)
  map.triggerRepaint()
})

async function draw(pts, g) {
  const { map } = await ensure()
  if (g !== gen) return ""
  const lats = pts.map((p) => p[0]), lons = pts.map((p) => p[1])
  map.getSource("r").setData({
    type: "FeatureCollection",
    features: [
      { type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: pts.map((p) => [p[1], p[0]]) } },
      { type: "Feature", properties: { c: "#22c55e" }, geometry: { type: "Point", coordinates: [pts[0][1], pts[0][0]] } },
      { type: "Feature", properties: { c: "#ef4444" }, geometry: { type: "Point", coordinates: [pts.at(-1)[1], pts.at(-1)[0]] } },
    ],
  })
  map.fitBounds([[Math.min(...lons), Math.min(...lats)], [Math.max(...lons), Math.max(...lats)]], { padding: 34, maxZoom: 13, duration: 0 })
  if (!(await settled(map)) || g !== gen) return ""
  return map.getCanvas().toDataURL("image/jpeg", 0.8)
}

/** The picture for a trip's route ([[lat, lon], …]) as a data URL, or "" when it can't be had. `key` says which trip. */
export function tripPicture(key, pts) {
  const k = `${S.style}|${S.settings?.color || ""}|${key}`
  if (pictures.has(k)) return Promise.resolve(pictures.get(k))
  const g = gen
  const job = queue.then(async () => {
    if (pictures.has(k)) return pictures.get(k)
    if (g !== gen) return "" // asked for by a page that has since been left
    let url = ""
    try { url = pts.length > 1 ? await draw(pts, g) : "" } catch { url = "" }
    if (url) pictures.set(k, url) // a failure is tried again the next time the page opens
    return url
  })
  queue = job.catch(() => {})
  return job
}
