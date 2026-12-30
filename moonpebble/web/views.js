// Trips and Stats pages: a lighter take on Dawarich's trips, stats and
// insights. Charts are plain SVG/HTML, colors come from the validated mode
// palette and the theme, and every chart has hover detail and a text twin.
import { $, $$, esc, api, toast, icon, S, store, groupTrips, currentUser, fmt, dist, durShort, mode, modeVar, MODES, haversine, hm, ymdOf, loader, num, attempt, dayBounds } from "./util.js"
import { tripVehicle } from "./corrections.js"
import { makeMap, showPeriod, clearHistoryDays } from "./app.js"
import { tripPicture, releaseThumbs } from "./tripthumbs.js"
import { openPlaceEditor } from "./placeedit.js"
import { mileageUrl, showVehicleStats } from "./vehicles.js"

let tripMap = null
// Every render of these pages takes a token; leaving them, or a newer render, makes the older one stale, so an
// answer that arrives late (another trip, year or person) is dropped instead of painting over the page.
let viewToken = 0
export function leaveViews() {
  viewToken++
  tripMap?.remove()
  tripMap = null
  thumbWatch?.disconnect()
  thumbWatch = null
  releaseThumbs()
  hideTip()
}
let thumbWatch = null
// A failed load: what went wrong, and a way to try again (instead of a loader that spins for ever).
function failCard(root, title, err, retry) {
  root.innerHTML = `<div class="data-inner"><div class="page-head"><h1>${esc(title)}</h1></div><div class="card"><p class="text-error">${icon("circle-alert", "w-4")} ${esc(err?.message || String(err))}</p><p><button type="button" class="btn btn-sm" data-retry>${icon("refresh-cw", "w-4")} Try again</button></p></div></div>`
  root.querySelector("[data-retry]").onclick = retry
}

const dshort = (ts) => fmt.short.format(new Date(ts * 1000))
// "Dec 1 – Dec 4", or just "Dec 1" for a trip within one day.
const tripSpan = (start, end) => {
  const day = (ts) => ymdOf(new Date(ts * 1000))
  return day(start) === day(Math.max(start, end - 1)) ? dshort(start) : `${dshort(start)} – ${dshort(end - 1)}`
}
const dayCount = (t) => Math.max(1, Math.round((t.end - t.start) / 86400))
function decodePolyline(str) {
  const out = []
  let i = 0, lat = 0, lon = 0
  while (str && i < str.length) {
    for (const which of [0, 1]) {
      let shift = 0, result = 0, b
      do { b = str.charCodeAt(i++) - 63; result |= (b & 0x1f) << shift; shift += 5 } while (b >= 0x20)
      const d = result & 1 ? ~(result >> 1) : result >> 1
      if (which === 0) lat += d; else lon += d
    }
    out.push([lat / 1e5, lon / 1e5])
  }
  return out
}
function routeSVG(route, w = 280, h = 140) {
  const pts = decodePolyline(route)
  if (pts.length < 2) return `<div class="trip-thumb trip-thumb--empty">${icon("route", "w-4")}</div>`
  const lats = pts.map((p) => p[0]), lons = pts.map((p) => p[1])
  const [a, b, c, d] = [Math.min(...lats), Math.max(...lats), Math.min(...lons), Math.max(...lons)]
  const k = Math.cos(((a + b) / 2) * Math.PI / 180), pad = 12
  const s = Math.min((w - 2 * pad) / Math.max(1e-9, (d - c) * k), (h - 2 * pad) / Math.max(1e-9, b - a))
  const ox = (w - (d - c) * k * s) / 2, oy = (h - (b - a) * s) / 2
  const xy = pts.map(([la, lo]) => `${(ox + (lo - c) * k * s).toFixed(1)},${(h - oy - (la - a) * s).toFixed(1)}`)
  return `<svg class="trip-thumb" viewBox="0 0 ${w} ${h}" preserveAspectRatio="xMidYMid meet" aria-hidden="true">
    <polyline points="${xy.join(" ")}" fill="none" stroke="var(--route)" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="${xy[0].split(",")[0]}" cy="${xy[0].split(",")[1]}" r="4" fill="#22c55e" stroke="#fff" stroke-width="1.5"/>
    <circle cx="${xy.at(-1).split(",")[0]}" cy="${xy.at(-1).split(",")[1]}" r="4" fill="#ef4444" stroke="#fff" stroke-width="1.5"/></svg>`
}
// Each vehicle's share of the person's moving, split by seat, with the mileage log for it as a CSV.
function vehiclesCard(vehicles, u, year) {
  const seat = (v, k) => {
    const s = v.seats?.[k]
    return s && (s.distance_m > 0 || s.journeys) ? `${dist(s.distance_m)} <small class="muted">· ${num(s.journeys)}</small>` : `<span class="muted">—</span>`
  }
  const anyUnknown = vehicles.some((v) => v.seats?.unknown?.journeys)
  const range = year ? `&from=${year}-01-01&to=${year}-12-31` : ""
  return `<div class="card"><div class="card-head"><h2>Vehicles</h2><span class="muted text-sm">Select a vehicle for monthly mileage and journey details.</span></div>
    <div class="table-wrap"><table class="table table-compact veh-table"><thead><tr><th>Vehicle</th><th class="n">Distance</th><th class="n">Time</th><th class="n">Journeys</th><th class="n">Driver</th><th class="n">Passenger</th>${anyUnknown ? `<th class="n" title="Journeys where nothing says who was driving">Seat not known</th>` : ""}<th>Mileage log</th></tr></thead><tbody>
    ${vehicles.map((v) => `<tr><td>${icon(({ cycling: "bike", motorcycle: "bike", boat: "ship", bus: "bus" })[v.mode] || "car", "w-4 muted")} <button class="link" data-vehicle-stats="${v.other ? "other" : v.id}">${esc(v.display || v.name)}</button>${v.archived ? ` <small class="muted">archived</small>` : ""}</td>
      <td class="n">${dist(v.distance_m)}</td><td class="n">${durShort(v.duration_s)}</td><td class="n">${num(v.journeys)}</td>
      <td class="n">${seat(v, "driver")}</td><td class="n">${seat(v, "passenger")}</td>${anyUnknown ? `<td class="n">${seat(v, "unknown")}</td>` : ""}
      <td class="whitespace-nowrap"><a class="link" href="${esc(mileageUrl(v.other ? "other" : v.id, range, u.id))}" download="moonpebble-mileage-${esc(v.other ? "other" : v.name.toLowerCase().replace(/[^a-z0-9]+/g, "-"))}.csv">CSV</a>
        ${v.other ? "" : `<span class="muted">·</span> <a class="link" href="${esc(mileageUrl(v.id, range + "&seat=driver", u.id))}" download="moonpebble-mileage-driver.csv" title="Only the journeys you drove, for a business mileage claim">as driver</a>`}</td></tr>`).join("")}
    </tbody></table></div></div>`
}

function modeBars(modes, total) {
  const rows = Object.entries(modes).filter(([, v]) => v > 0).sort((a, b) => b[1] - a[1])
  if (!rows.length) return `<p class="muted text-sm">No trips detected.</p>`
  const max = rows[0][1]
  return `<ul class="hbars">${rows.map(([m, v]) => `<li title="${esc(mode(m).label)}: ${dist(v)} (${Math.round((v / total) * 100)}%)">
    <span class="hbars__label">${icon(mode(m).icon, "w-4")}${esc(mode(m).label)}</span>
    <span class="hbars__track"><span class="hbars__bar" style="width:${Math.max(2, (v / max) * 100)}%;background:${modeVar(m)}"></span></span>
    <span class="hbars__value">${dist(v)}</span></li>`).join("")}</ul>`
}

// ================================================================ trips
// The suggested trips: tick the ones to add, rename in place (or pick another suggested name), add them
// together or one by one. Nothing here leaves the page.
function suggCard(sugg, u) {
  const picked = sugg.filter((t) => t.picked).length
  const row = (t, i) => `<li class="sugg${t.picked ? "" : " sugg--off"}" data-i="${i}">
      <label class="sugg__pick"><input type="checkbox" data-pick ${t.picked ? "checked" : ""} aria-label="Add ${esc(t.name)}"></label>
      <button type="button" class="sugg__thumb" data-map-toggle title="Show the trip on a map" aria-label="Show ${esc(t.name)} on a map">${routeSVG(t.route, 160, 96)}</button>
      <div class="sugg__main">
        ${t.editing
          ? `<input class="input input-sm sugg__input" data-name-input value="${esc(t.name)}" maxlength="80" aria-label="Trip name">
             <div class="sugg__chips">${(t.names || []).filter((n) => n !== t.name).map((n) => `<button type="button" class="chip" data-chip="${esc(n)}">${esc(n)}</button>`).join("")}</div>`
          : `<button type="button" class="sugg__name" data-edit-name title="Rename">${esc(t.name)}<span class="sugg__pencil">${icon("pencil", "w-3")}</span></button>`}
        <small>${tripSpan(t.start, t.end)} · ${num(t.days)} ${t.days === 1 ? "day" : "days"} · up to ${dist(t.farthest_km * 1000)} away</small>
      </div>
      <div class="row-tight"><button class="btn btn-ghost btn-xs" data-map-toggle aria-expanded="${t.mapOpen ? "true" : "false"}">${icon("map", "w-3")} ${t.mapOpen ? "Hide map" : "Map"}</button><button class="btn btn-ghost btn-xs" data-dismiss="${i}">Dismiss</button><button class="btn btn-outline btn-xs" data-addsugg="${i}">Add</button></div>
      ${t.mapOpen ? `<div class="sugg__map" data-sugg-map aria-label="Map of ${esc(t.name)}"></div>` : ""}
    </li>`
  return `<div class="card sugg-card">
      <div class="card-head"><h2>${icon("sparkles", "w-4")} Suggested trips <span class="muted text-sm">${sugg.length}</span></h2>
        <div class="row-tight">
          <label class="sugg__all"><input type="checkbox" data-pick-all ${picked === sugg.length ? "checked" : ""}> <span>All</span></label>
          <button class="btn btn-ghost btn-xs" data-dismiss-picked ${picked ? "" : "disabled"}>Dismiss selected</button>
          <button class="btn btn-primary btn-xs" data-add-picked ${picked ? "" : "disabled"}>Add ${picked === 1 ? "1 trip" : `${picked} trips`}</button>
        </div></div>
      <p class="muted text-sm sugg__hint">Days ${esc(u.name)} spent more than ${dist(80000)} from home. Click a name to change it.</p>
      <ul class="sugg-list">${sugg.map(row).join("")}</ul></div>`
}

function tripCard(t) {
  const n = t.countries.length
  return `<div class="trip-card-wrap"><a class="trip-card" href="#trips/${t.id}" data-trip="${t.id}">
    ${routeSVG(t.route)}
    <div class="trip-card__body"><b>${esc(t.name)}</b>
      <small>${tripSpan(t.start, t.end)}</small>
      <div class="trip-card__stats"><span>${dist(t.distance_m)}</span><span>${num(t.days || dayCount(t))} ${(t.days || dayCount(t)) === 1 ? "day" : "days"}</span>${n ? `<span>${n} ${n === 1 ? "country" : "countries"}</span>` : ""}</div>
      ${n ? `<div class="chip-list">${t.countries.slice(0, 4).map((c) => `<span class="chip">${esc(c)}</span>`).join("")}</div>` : ""}
    </div></a>
    <button type="button" class="trip-card__map btn btn-xs" data-trip-map="${t.id}" title="Scroll through this trip on the map and timeline">${icon("map", "w-3")} Map</button></div>`
}
const tripsWord = (n) => `${num(n)} ${n === 1 ? "trip" : "trips"}`
function tripList(trips, by) {
  if (!trips.length) return `<div class="card empty-card">${icon("luggage", "empty-card__icon")}<p><b>No trips yet</b></p><p class="muted text-sm">Create one, or add a suggestion above. Trips group days into a story with a route, places and countries.</p></div>`
  const grid = (list) => `<div class="trip-grid">${list.map(tripCard).join("")}</div>`
  const groups = groupTrips(trips, by)
  if (by === "all") return grid(groups[0].trips)
  return groups.map((y) => `<section class="trip-year">
    <h2 class="trip-year__title">${y.title} <small>${tripsWord(y.trips.length)} · ${dist(y.trips.reduce((a, t) => a + t.distance_m, 0))}</small></h2>
    ${by === "year" ? grid(y.trips) : y.months.map((m) => `<h3 class="trip-month">${esc(m.title)} <small>${tripsWord(m.trips.length)}</small></h3>${grid(m.trips)}`).join("")}
  </section>`).join("")
}
// Maps behind the routes, made for the cards that come into view.
function watchThumbs(trips) {
  thumbWatch?.disconnect()
  if (typeof IntersectionObserver === "undefined") return
  const byId = new Map(trips.map((t) => [String(t.id), t]))
  thumbWatch = new IntersectionObserver((entries) => {
    for (const en of entries) {
      if (!en.isIntersecting) continue
      thumbWatch.unobserve(en.target)
      const t = byId.get(en.target.dataset.trip)
      const pts = t && decodePolyline(t.route)
      if (!pts || pts.length < 2) continue
      tripPicture(`${t.id}|${t.route.length}|${t.route.slice(-8)}`, pts).then((url) => {
        const old = en.target.querySelector(".trip-thumb")
        if (!url || !old || !en.target.isConnected) return
        const img = new Image()
        img.className = "trip-thumb trip-thumb--map"
        img.alt = ""
        img.src = url
        old.replaceWith(img)
      })
    }
  }, { rootMargin: "200px" })
  $$("#trip-list .trip-card").forEach((c) => thumbWatch.observe(c))
}
export async function renderTrips(id) {
  leaveViews()
  const root = $("#page-trips")
  const u = currentUser()
  if (!u) { root.innerHTML = `<div class="data-inner"><div class="card"><p class="muted">No people yet.</p></div></div>`; return }
  if (id) return renderTrip(Number(id))
  const token = viewToken
  const live = () => token === viewToken && currentUser()?.id === u.id && !$("#page-trips").hidden
  root.innerHTML = `<div class="data-inner"><div class="page-head"><h1>Trips</h1></div><div class="card">${loader("Loading trips…")}</div></div>`
  let tripsBy = store.get("tripsBy", "month")
  // The trips come first; the suggestions look through two years of days and fill in when they are ready.
  let trips
  try { trips = await api(`api/trips?user=${u.id}`) } catch (err) {
    if (live()) failCard(root, "Trips", err, () => renderTrips())
    return
  }
  if (!live()) return
  const sugg = []
  const suggBox = () => $("#sugg-box")
  const drawSugg = () => {
    const box = suggBox()
    if (!box) return
    box.innerHTML = sugg.length ? suggCard(sugg, u) : ""
    mountSuggMap()
    pictureSuggs()
  }
  // The map of the one suggestion that is open: the way it went, and its stops named, so a strange town name has a place.
  let mounted = null
  async function mountSuggMap() {
    const open = sugg.find((t) => t.mapOpen)
    const host = open && $("[data-sugg-map]")
    if (!host) { tripMap?.remove(); tripMap = null; mounted = null; return }
    if (mounted === open && tripMap && host.contains(tripMap.getContainer())) return
    tripMap?.remove()
    tripMap = null
    mounted = open
    const { map, maplibregl } = await makeMap(host)
    if (mounted !== open || !host.isConnected || !live()) { map.remove(); return }
    tripMap?.remove()
    tripMap = map
    const pts = decodePolyline(open.route)
    const draw = () => {
      const line = pts.length > 1 ? [{ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: pts.map((p) => [p[1], p[0]]) } }] : []
      map.addSource("sugg", { type: "geojson", data: { type: "FeatureCollection", features: line } })
      map.addLayer({ id: "sugg-casing", type: "line", source: "sugg", layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": "#fff", "line-width": 6, "line-opacity": 0.6 } })
      map.addLayer({ id: "sugg-line", type: "line", source: "sugg", layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": S.settings?.color || "#6366f1", "line-width": 3.5, "line-opacity": 0.9 } })
      map.addSource("sugg-stops", { type: "geojson", data: { type: "FeatureCollection", features: (open.stops || []).map((p) => ({ type: "Feature", properties: { name: p.name }, geometry: { type: "Point", coordinates: [p.lon, p.lat] } })) } })
      map.addLayer({ id: "sugg-stops", type: "circle", source: "sugg-stops", paint: { "circle-radius": 7, "circle-color": "#22c55e", "circle-stroke-color": "#fff", "circle-stroke-width": 2 } })
      map.addLayer({ id: "sugg-stops-label", type: "symbol", source: "sugg-stops", layout: { "text-field": ["get", "name"], "text-font": ["Noto Sans Medium"], "text-size": 12, "text-offset": [0, 1.2], "text-anchor": "top", "text-allow-overlap": false }, paint: { "text-color": "#111827", "text-halo-color": "#fff", "text-halo-width": 1.6 } })
      const b = new maplibregl.LngLatBounds()
      pts.forEach((p) => b.extend([p[1], p[0]]))
      ;(open.stops || []).forEach((p) => b.extend([p.lon, p.lat]))
      if (!b.isEmpty()) map.fitBounds(b, { padding: 40, maxZoom: 13, duration: 0 })
    }
    if (map.loaded()) draw(); else map.once("load", draw)
  }
  // A real map behind each route, a few at a time (the thumbnails share one hidden map).
  function pictureSuggs() {
    sugg.forEach((t, i) => {
      const pts = decodePolyline(t.route)
      if (pts.length < 2) return
      tripPicture(`s|${t.route.length}|${t.route.slice(-8)}`, pts).then((url) => {
        const el = $(`.sugg[data-i="${i}"] .sugg__thumb`)
        if (!url || !el || !el.isConnected || el.querySelector("img")) return
        const img = new Image()
        img.alt = ""
        img.src = url
        img.className = "trip-thumb trip-thumb--map"
        el.replaceChildren(img)
      })
    })
  }
  if (S.prefs.trips !== false) {
    // Only for the page that asked: not after switching person, opening a trip or leaving.
    api(`api/trips/suggest?user=${u.id}`).then((list) => { if (live() && location.hash === "#trips") { sugg.splice(0, sugg.length, ...list.map((t) => ({ ...t, picked: true, editing: false, mapOpen: false }))); drawSugg() } }).catch(() => {})
  }
  root.innerHTML = `<div class="data-inner">
    <div class="page-head"><h1>Trips</h1><button class="btn btn-primary btn-sm" id="new-trip">${icon("plus", "w-4")} New trip</button></div>
    <div id="sugg-box"></div>
    ${trips.length > 1 ? `<div class="trip-by" role="group" aria-label="Group trips by">${[["month", "By month"], ["year", "By year"], ["all", "All"]].map(([k, l]) => `<button type="button" class="btn btn-xs ${tripsBy === k ? "btn-primary" : "btn-ghost"}" data-by="${k}" aria-pressed="${tripsBy === k}">${l}</button>`).join("")}</div>` : ""}
    <div id="trip-list">${tripList(trips, tripsBy)}</div></div>`
  $("#new-trip").onclick = () => tripDialog({ user_id: u.id })
  const paint = () => { if (!live()) return; $("#trip-list").innerHTML = tripList(trips, tripsBy); watchThumbs(trips) }
  paint()
  root.onclick = async (e) => {
    const by = e.target.closest("[data-by]")
    if (by) {
      tripsBy = by.dataset.by
      store.set("tripsBy", tripsBy)
      $$(".trip-by [data-by]").forEach((b) => {
        const on = b.dataset.by === tripsBy
        b.classList.toggle("btn-primary", on)
        b.classList.toggle("btn-ghost", !on)
        b.setAttribute("aria-pressed", String(on))
      })
      paint()
      return
    }
    const tm = e.target.closest("[data-trip-map]")
    if (tm) {
      const t = trips.find((x) => String(x.id) === tm.dataset.tripMap)
      if (t) showPeriod(t.start, Math.max(t.start, t.end - 1), t.user_id || u.id, { timeline: true })
      return
    }
    const sg = (el) => sugg[Number(el.closest("[data-i]").dataset.i)]
    const add = e.target.closest("[data-addsugg]")
    if (add) return addSugg([sugg[Number(add.dataset.addsugg)]])
    if (e.target.closest("[data-add-picked]")) return addSugg(sugg.filter((t) => t.picked))
    const mapBtn = e.target.closest("[data-map-toggle]")
    if (mapBtn) {
      const t = sg(mapBtn)
      const was = t.mapOpen
      sugg.forEach((x) => (x.mapOpen = false))
      t.mapOpen = !was
      drawSugg()
      if (t.mapOpen) $("[data-sugg-map]")?.scrollIntoView({ block: "nearest", behavior: "smooth" })
      return
    }
    const dis = e.target.closest("[data-dismiss]")
    if (dis) return dismissSugg([sugg[Number(dis.dataset.dismiss)]])
    if (e.target.closest("[data-dismiss-picked]")) return dismissSugg(sugg.filter((t) => t.picked))
    if (e.target.closest("[data-edit-name]")) {
      sugg.forEach((t) => (t.editing = false))
      sg(e.target.closest("[data-edit-name]")).editing = true
      drawSugg()
      const input = $(".sugg__input")
      input?.focus()
      input?.select()
      return
    }
    const chip = e.target.closest("[data-chip]")
    if (chip) {
      const t = sg(chip)
      t.name = chip.dataset.chip
      t.editing = false
      return drawSugg()
    }
  }
  // Ticks change the numbers on the buttons, nothing else, so they never lose your place.
  root.onchange = (e) => {
    if (e.target.matches("[data-pick-all]")) { sugg.forEach((t) => (t.picked = e.target.checked)); return drawSugg() }
    if (e.target.matches("[data-pick]")) { sugg[Number(e.target.closest("[data-i]").dataset.i)].picked = e.target.checked; drawSugg() }
  }
  // A name is kept on Enter or when you click away, dropped on Escape; clicking a chip does not count as clicking away.
  const keepName = (input) => {
    const t = sugg[Number(input.closest("[data-i]").dataset.i)]
    const v = input.value.trim()
    if (v) t.name = v
    t.editing = false
  }
  root.onkeydown = (e) => {
    if (!e.target.matches?.("[data-name-input]")) return
    if (e.key === "Enter") { e.preventDefault(); keepName(e.target); drawSugg() }
    else if (e.key === "Escape") { sugg[Number(e.target.closest("[data-i]").dataset.i)].editing = false; drawSugg() }
  }
  root.onmousedown = (e) => { if (e.target.closest("[data-chip]")) e.preventDefault() }
  root.onfocusout = (e) => { if (e.target.matches?.("[data-name-input]") && e.target.isConnected) { keepName(e.target); drawSugg() } }

  // One add or dismiss at a time: a double click must not make the same trip twice. The buttons are disabled
  // while it runs and come back with the redraw.
  let busy = false
  const lock = () => { busy = true; $$("#sugg-box button, #sugg-box input").forEach((b) => (b.disabled = true)) }
  async function addSugg(list) {
    if (!list.length || busy) return
    lock()
    const made = []
    try {
      for (const t of list) {
        try { made.push({ t, saved: await api("api/trips", { method: "POST", body: { user_id: u.id, name: (t.name || t.names?.[0] || "Trip").trim(), start: t.selected_start || t.start, end: t.selected_end || t.end } }) }) } catch (err) { toast(`Couldn't add “${t.name}”: ${err.message}`, "error") }
      }
      if (!made.length) return
      const gone = new Set(made.map((m) => m.t.start))
      sugg.splice(0, sugg.length, ...sugg.filter((t) => !gone.has(t.start)))
      const had = trips.length
      const saved = made.map((m) => m.saved)
      toast(saved.length === 1 ? `Added “${saved[0].name}”` : `Added ${saved.length} trips`, "success", {
        label: "Undo",
        fn: async () => {
          for (const m of saved) await attempt(() => api(`api/trips/${m.id}`, { method: "DELETE" }), `Couldn't remove “${m.name}”`)
          if (!$("#page-trips").hidden && location.hash === "#trips") renderTrips()
        },
      })
      trips = await api(`api/trips?user=${u.id}`).catch(() => trips)
      if (!live()) return
      if (had < 2 && trips.length > 1) { busy = false; return renderTrips() }
      paint()
    } finally {
      busy = false
      if (live()) drawSugg()
    }
  }
  async function dismissSugg(list) {
    if (!list.length || busy) return
    lock()
    try {
      const gone = new Set()
      for (const t of list) {
        const ok = await attempt(() => api(`api/trips/suggest?user=${u.id}&dismiss=${ymdOf(new Date(t.start * 1000))}`), `Couldn't dismiss “${t.name}”`)
        if (ok !== undefined) gone.add(t.start)
      }
      sugg.splice(0, sugg.length, ...sugg.filter((t) => !gone.has(t.start)))
    } finally {
      busy = false
      if (live()) drawSugg()
    }
  }
}

function tripDialog(t) {
  let dlg = $("#trip-dialog")
  if (!dlg) {
    dlg = document.createElement("dialog")
    dlg.className = "modal"
    dlg.id = "trip-dialog"
    document.body.appendChild(dlg)
  }
  // Calendar days in the display time zone (the one days are cut in everywhere). A trip ends at 23:59:59 of its
  // last day, or at midnight after it: either way the last day is the one just before the end.
  const day = (ts) => (ts ? ymdOf(new Date(ts * 1000)) : "")
  const lastDay = (t2) => (t2.end ? day(Math.max(t2.start || t2.end, t2.end - 1)) : "")
  dlg.innerHTML = `<form class="modal-box" id="trip-form">
    <h3 class="modal-title">${t.id ? "Edit trip" : "New trip"}</h3>
    <label class="form-row form-row--stack"><span class="label-text">Name</span><input class="input" name="name" required value="${esc(t.name || "")}" placeholder="Summer in Lisbon"></label>
    <div class="grid-2"><label class="form-row form-row--stack"><span class="label-text">From</span><input class="input" type="date" name="start" required value="${day(t.start)}"></label>
      <label class="form-row form-row--stack"><span class="label-text">To</span><input class="input" type="date" name="end" required value="${lastDay(t)}"></label></div>
    <label class="form-row form-row--stack"><span class="label-text">Notes</span><textarea class="input textarea" name="notes" rows="3">${esc(t.notes || "")}</textarea></label>
    <div class="modal-action">${t.id ? `<button type="button" class="btn btn-ghost btn-error btn-sm" id="trip-del" style="margin-right:auto">${icon("trash-2", "w-4")} Delete</button>` : ""}
      <button type="button" class="btn btn-sm" id="trip-cancel">Cancel</button><button class="btn btn-primary btn-sm" id="trip-save">${t.id ? "Save" : "Create"}</button></div></form>
    <form method="dialog" class="modal-backdrop"><button>Close</button></form>`
  dlg.showModal()
  // While saving or deleting, every button waits, so a double click can't make or remove a trip twice.
  let busy = false
  const hold = (on) => { busy = on; $$("#trip-form button").forEach((b) => (b.disabled = on)) }
  $("#trip-cancel").onclick = () => dlg.close()
  if ($("#trip-del")) $("#trip-del").onclick = async () => {
    if (busy || !confirm(`Delete “${t.name}”? Its points stay.`)) return
    hold(true)
    try {
      await api(`api/trips/${t.id}`, { method: "DELETE" })
      dlg.close()
      toast(`Deleted “${t.name}”`, "success")
      if (location.hash === "#trips") renderTrips()
      else location.hash = "#trips"
    } catch (err) { toast(`Couldn't delete the trip: ${err.message}`, "error"); hold(false) }
  }
  $("#trip-form").onsubmit = async (e) => {
    e.preventDefault()
    if (busy) return
    const f = new FormData(e.target)
    let [a, b] = [f.get("start"), f.get("end")]
    if (a > b) [a, b] = [b, a]
    // From midnight at the start of the first day to the last second of the last one, in the display time zone.
    const body = { user_id: t.user_id, name: f.get("name"), notes: f.get("notes"), start: Math.floor(dayBounds(a)[0].getTime() / 1000), end: Math.floor(dayBounds(b)[1].getTime() / 1000) }
    if (a === day(t.start)) body.start = t.start
    if (b === lastDay(t)) body.end = t.end
    hold(true)
    try {
      const saved = await api(t.id ? `api/trips/${t.id}` : "api/trips", { method: t.id ? "PUT" : "POST", body })
      dlg.close()
      if (location.hash === `#trips/${saved.id}`) renderTrip(saved.id)
      else location.hash = `#trips/${saved.id}`
    } catch (err) { toast(err.message, "error"); hold(false) }
  }
}

async function renderTrip(id) {
  leaveViews() // the previous trip's map goes first (Save on a trip page renders it again)
  const token = viewToken
  const live = () => token === viewToken && !$("#page-trips").hidden
  const root = $("#page-trips")
  root.innerHTML = `<div class="data-inner"><div class="card">${loader("Loading trip…")}</div></div>`
  let d
  try { d = await api(`api/trips/${id}`) } catch (e) {
    if (!live()) return
    root.innerHTML = `<div class="data-inner"><a class="link text-sm" href="#trips">${icon("arrow-left", "w-4")} All trips</a><div class="card"><p class="text-error">${icon("circle-alert", "w-4")} ${esc(e.message)}</p><p><button type="button" class="btn btn-sm" data-retry>${icon("refresh-cw", "w-4")} Try again</button></p></div></div>`
    root.querySelector("[data-retry]").onclick = () => renderTrip(id)
    return
  }
  if (!live()) return
  const t = d.trip
  const total = Object.values(t.modes).reduce((a, b) => a + b, 0)
  root.innerHTML = `<div class="trip-page">
    <div class="trip-side">
      <a class="link text-sm" href="#trips">${icon("arrow-left", "w-4")} All trips</a>
      <div class="trip-head"><h1>${esc(t.name)}</h1><button class="btn btn-ghost btn-sm btn-square" id="trip-edit" title="Edit trip">${icon("pencil", "w-4")}</button></div>
      <button type="button" class="btn btn-primary btn-sm trip-open-map" id="trip-open-map">${icon("map", "w-4")} Timeline &amp; map</button>
      <p class="muted">${tripSpan(t.start, t.end)} · ${hm(t.start)} – ${hm(t.end)}</p>
      <div class="stat-tiles stat-tiles--4">
        <div class="stat-tile"><span class="stat-tile__label">Distance</span><b>${dist(t.distance_m)}</b></div>
        <div class="stat-tile"><span class="stat-tile__label">Days</span><b>${num(t.days)}</b></div>
        <div class="stat-tile"><span class="stat-tile__label">Places</span><b>${num(d.places.length)}</b></div>
        <div class="stat-tile"><span class="stat-tile__label">Countries</span><b>${num(t.countries.length)}</b></div>
      </div>
      ${t.countries.length || t.cities.length ? `<div class="chip-list">${t.countries.map((c) => `<span class="chip">${icon("earth", "w-3")}${esc(c)}</span>`).join("")}${t.cities.slice(0, 12).map((c) => `<span class="chip">${icon("building", "w-3")}${esc(c)}</span>`).join("")}</div>` : ""}
      ${t.notes ? `<p class="trip-notes">${esc(t.notes)}</p>` : ""}
      <h3 class="section-title">How you moved</h3>${modeBars(t.modes, total)}
      <button type="button" class="btn btn-sm" id="trip-vehicle">Set vehicle for drives</button>
      <h3 class="section-title">Day by day</h3>
      <ol class="trip-days">${d.days.map((day) => `<li><a href="#map/day/${day.date}" title="Open on the timeline">
        <span class="trip-days__date">${fmt.dayLong.format(new Date(day.date + "T12:00:00Z"))}</span>
        <span class="trip-days__places">${esc(day.places.join(" → ")) || '<span class="muted">No visits</span>'}</span>
        <span class="trip-days__dist">${dist(day.distance_m)}</span></a></li>`).join("")}</ol>
      <h3 class="section-title">Places</h3>
      <ul class="place-list">${d.places.slice(0, 12).map((p, i) => `<li data-place="${i}"><span class="place-list__dot"></span><span class="place-list__name">${esc(p.name)}</span><span class="muted">${num(p.visits)}× · ${durShort(p.duration_s)}</span></li>`).join("") || '<li class="muted">No places.</li>'}${d.places.length > 12 ? `<li class="muted">+${num(d.places.length - 12)} more (all are on the map)</li>` : ""}</ul>
    </div>
    <div class="trip-map" id="trip-map"></div>
  </div>`
  $("#trip-edit").onclick = () => tripDialog(d.selected || t)
  $("#trip-vehicle").onclick = () => tripVehicle(t, () => {
    clearHistoryDays()
    if (live()) renderTrip(id)
  })
  $("#trip-open-map").onclick = () => showPeriod(t.start, Math.max(t.start, t.end - 1), t.user_id, { timeline: true })
  const host = $("#trip-map")
  const { map, maplibregl } = await makeMap(host)
  // Left, or moved on to another trip, while the map was being made: drop it rather than leak a WebGL context.
  if (!live() || !host.isConnected) { map.remove(); return }
  tripMap?.remove()
  tripMap = map
  map.on("load", async () => {
    const pts = await api(`api/points?${new URLSearchParams({ from: t.start, to: t.end + 1, user: t.user_id, max: 40000 })}`).catch(() => [])
    if (tripMap !== map) return
    const segs = [], cur = []
    let line = []
    pts.forEach((p, i) => {
      if (i && (p[0] - pts[i - 1][0] > 3 * 3600 || haversine(pts[i - 1], p) > 100000)) { if (line.length > 1) segs.push(line); line = [] }
      line.push([p[2], p[1]])
    })
    if (line.length > 1) segs.push(line)
    map.addSource("trip", { type: "geojson", data: { type: "FeatureCollection", features: segs.map((c) => ({ type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: c } })) } })
    map.addLayer({ id: "trip-casing", type: "line", source: "trip", layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": "#fff", "line-width": 6, "line-opacity": 0.6 } })
    map.addLayer({ id: "trip-line", type: "line", source: "trip", layout: { "line-cap": "round", "line-join": "round" }, paint: { "line-color": S.settings?.color || "#6366f1", "line-width": 3.5, "line-opacity": 0.9 } })
    map.addSource("trip-places", { type: "geojson", data: { type: "FeatureCollection", features: d.places.map((p, i) => ({ type: "Feature", properties: { i, name: p.name }, geometry: { type: "Point", coordinates: [p.lon, p.lat] } })) } })
    map.addLayer({ id: "trip-places", type: "circle", source: "trip-places", paint: { "circle-radius": 7, "circle-color": "#22c55e", "circle-stroke-color": "#fff", "circle-stroke-width": 2 } })
    map.addLayer({ id: "trip-places-label", type: "symbol", source: "trip-places", minzoom: 9, layout: { "text-field": ["get", "name"], "text-font": ["Noto Sans Medium"], "text-size": 11, "text-offset": [0, 1.2], "text-anchor": "top" }, paint: { "text-color": "#111827", "text-halo-color": "#fff", "text-halo-width": 1.5 } })
    const b = new maplibregl.LngLatBounds()
    pts.forEach((p) => b.extend([p[2], p[1]]))
    if (!b.isEmpty()) map.fitBounds(b, { padding: 50, maxZoom: 14, duration: 0 })
  })
  $(".place-list").onclick = (e) => {
    const li = e.target.closest("[data-place]")
    if (!li) return
    const p = d.places[Number(li.dataset.place)]
    if (tripMap === map) map.easeTo({ center: [p.lon, p.lat], zoom: 14, duration: 700 })
  }
}

// ================================================================ stats
// The stats page is all time unless a year is picked; places carry that range with them. The range belongs to
// one render: a slower answer for the year the user just left must not draw under the year now picked.
const placeHref = (kind, name, range) => `#place/${kind}/${encodeURIComponent(name)}/${range}`
export async function renderStats(arg) {
  leaveViews()
  const token = viewToken
  const root = $("#page-stats")
  const u = currentUser()
  if (!u) { root.innerHTML = `<div class="data-inner"><div class="card"><p class="muted">No people yet.</p></div></div>`; return }
  const statsRange = /^\d{4}$/.test(arg || "") ? arg : "all"
  const live = () => token === viewToken && currentUser()?.id === u.id && !$("#page-stats").hidden
  const isAll = statsRange === "all"
  root.innerHTML = `<div class="data-inner"><div class="page-head"><h1>Stats</h1></div><div class="card">${loader("Adding it all up…")}</div></div>`
  const base = `api/stats?user=${u.id}${isAll ? "" : `&year=${statsRange}`}`
  // The numbers, charts and calendar come first; the long lists follow. Both come from the same cached answer.
  let st
  try { st = await api(`${base}&view=summary`) } catch (err) {
    if (live()) failCard(root, "Stats", err, () => renderStats(arg))
    return
  }
  if (!live()) return
  let detailsErr = null
  // Where the long lists go while they load, or what went wrong with a way to try again.
  const waiting = () => (detailsErr ? `<p class="text-error text-sm">${icon("circle-alert", "w-4")} ${esc(detailsErr.message || String(detailsErr))}</p><p><button type="button" class="btn btn-sm" data-retry-stats>${icon("refresh-cw", "w-4")} Try again</button></p>` : loader(""))
  const draw = (st, haveDetails) => {
  hideTip()
  const T = st.totals
  const placeRows = [...(st.places || []), ...(st.other_places || [])]
  const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
  const maxM = Math.max(1, ...st.months.map((m) => m.distance_m))
  const maxY = Math.max(1, ...st.by_year.map((y) => y.distance_m))
  const shareTotal = Object.values(st.time_shares).reduce((a, b) => a + b, 0) || 1
  // "At work 0%" only says that no place is in the Work group yet, so it is left out until there is time there.
  const SHARES = [["home", "At home", "var(--share-home)"], ["work", "At work", "var(--share-work)"], ["other", "Elsewhere", "var(--share-other)"], ["moving", "Moving", "var(--share-moving)"], ["untracked", "No data", "var(--share-none)"]].filter(([k]) => k !== "work" || st.time_shares.work > 0)
  const modeTotal = st.modes.reduce((a, m) => a + m.distance_m, 0)
  root.innerHTML = `<div class="data-inner stats-page">
    <div class="page-head"><div><h1>Stats</h1><p class="muted">${esc(u.name)} · ${isAll ? "All time" : statsRange}</p></div>
      <div class="tabs"><a class="tab ${isAll ? "tab-active" : ""}" href="#stats/all">All time</a>${st.years.map((y) => `<a class="tab ${String(y) === statsRange ? "tab-active" : ""}" href="#stats/${y}">${y}</a>`).join("")}</div></div>
    ${st.geocoding_pending ? `<div class="alert">${icon("loader-circle", "w-4 spin")} Looking up ${num(st.geocoding_pending)} places; countries and cities fill in as addresses arrive.</div>` : ""}
    <div class="stat-tiles">
      <div class="stat-tile"><span class="stat-tile__label">Distance</span><b>${dist(T.distance_m || 0)}</b><small>${((T.distance_m || 0) / 40075000).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}× around Earth</small></div>
      <div class="stat-tile"><span class="stat-tile__label">Days tracked</span><b>${num(T.days)}</b><small>${durShort(T.moving_s || 0)} moving</small></div>
      <div class="stat-tile"><span class="stat-tile__label">Places</span><b>${num(T.places)}</b><small>${num(T.visits)} visits</small></div>
      <div class="stat-tile"><span class="stat-tile__label">Countries</span><b>${num(T.countries)}</b><small>${num(T.cities)} cities</small></div>
      <div class="stat-tile"><span class="stat-tile__label">Trips</span><b>${num(T.trips)}</b><small><a class="link" href="#trips">See trips</a></small></div>
    </div>
    ${isAll ? `<div class="card">
      <div class="card-head"><h2>Distance by year</h2><span class="muted text-sm">${dist(T.distance_m || 0)} in total · pick a year to look closer</span></div>
      <div class="vbars vbars--years" role="img" aria-label="Distance by year">${st.by_year.map((y) => `<a class="vbars__col" href="#stats/${y.year}" data-tip="${y.year}: ${dist(y.distance_m)} · ${num(y.days)} days · ${num(y.visits)} visits">
        <span class="vbars__value">${y.distance_m ? dist(y.distance_m).replace(/ (km|mi)$/, "") : ""}</span>
        <span class="vbars__bar" style="height:${(y.distance_m / maxY) * 100}%"></span><span class="vbars__label">${y.year}</span></a>`).join("")}</div>
      <details class="table-toggle"><summary>Show as table</summary><table class="table"><thead><tr><th>Year</th><th class="n">Distance</th><th class="n">Days</th><th class="n">Visits</th></tr></thead><tbody>
        ${st.by_year.map((y) => `<tr><td><a class="link" href="#stats/${y.year}">${y.year}</a></td><td class="n">${dist(y.distance_m)}</td><td class="n">${num(y.days)}</td><td class="n">${num(y.visits)}</td></tr>`).join("")}</tbody></table></details>
    </div>
    <div class="card">
      <div class="card-head"><h2>Active days</h2><span class="year-legend">less <i class="heat-0"></i><i class="heat-1"></i><i class="heat-2"></i><i class="heat-3"></i><i class="heat-4"></i><i class="heat-5"></i> more</span></div>
      ${st.by_year.slice().reverse().map((y) => `<h3 class="section-title"><a class="link" href="#stats/${y.year}">${y.year}</a></h3>${yearCalendar(st.days, y.year)}`).join("") || `<p class="muted text-sm">No days yet.</p>`}
    </div>` : `<div class="card">
      <div class="card-head"><h2>Distance by month</h2><span class="muted text-sm">${dist(T.distance_m || 0)} in ${statsRange}</span></div>
      <div class="vbars" role="img" aria-label="Distance by month">${st.months.map((m, i) => `<div class="vbars__col" tabindex="0" data-tip="${months[i]}: ${dist(m.distance_m)} · ${num(m.days)} days · ${num(m.visits)} visits">
        <span class="vbars__value">${m.distance_m ? dist(m.distance_m).replace(/ (km|mi)$/, "") : ""}</span>
        <span class="vbars__bar" style="height:${(m.distance_m / maxM) * 100}%"></span><span class="vbars__label">${months[i]}</span></div>`).join("")}</div>
      <details class="table-toggle"><summary>Show as table</summary><table class="table"><thead><tr><th>Month</th><th class="n">Distance</th><th class="n">Days</th><th class="n">Visits</th></tr></thead><tbody>
        ${st.months.map((m, i) => `<tr><td>${months[i]}</td><td class="n">${dist(m.distance_m)}</td><td class="n">${num(m.days)}</td><td class="n">${num(m.visits)}</td></tr>`).join("")}</tbody></table></details>
    </div>
    <div class="card">
      <div class="card-head"><h2>Active days</h2><span class="year-legend">less <i class="heat-0"></i><i class="heat-1"></i><i class="heat-2"></i><i class="heat-3"></i><i class="heat-4"></i><i class="heat-5"></i> more</span></div>
      ${yearCalendar(st.days, Number(statsRange))}
    </div>`}
    <div class="grid-2">
      ${haveDetails ? `<div class="card"><div class="card-head"><h2>How you moved</h2></div>${modeBars(Object.fromEntries(st.modes.map((m) => [m.mode, m.distance_m])), modeTotal)}
        ${st.modes.length ? `<table class="table table-compact"><thead><tr><th>Mode</th><th class="n">Distance</th><th class="n">Time</th><th class="n">Trips</th></tr></thead><tbody>${st.modes.map((m) => `<tr><td>${esc(mode(m.mode).label)}</td><td class="n">${dist(m.distance_m)}</td><td class="n">${durShort(m.duration_s)}</td><td class="n">${num(m.trips)}</td></tr>`).join("")}</tbody></table>` : ""}</div>` : `<div class="card"><div class="card-head"><h2>How you moved</h2></div>${waiting()}</div>`}
      <div class="card"><div class="card-head"><h2>Where the time went</h2></div>
        <div class="stack-bar" role="img" aria-label="Time shares">${SHARES.map(([k, l, c]) => st.time_shares[k] ? `<span style="flex:${st.time_shares[k]};background:${c}" title="${l}: ${durShort(st.time_shares[k])} (${Math.round((st.time_shares[k] / shareTotal) * 100)}%)"></span>` : "").join("")}</div>
        <ul class="legend-list">${SHARES.map(([k, l, c]) => `<li><i style="background:${c}"></i>${l}<span class="muted">${Math.round(((st.time_shares[k] || 0) / shareTotal) * 100)}% · ${durShort(st.time_shares[k] || 0)}</span></li>`).join("")}</ul>
        ${st.records.length ? `<h3 class="section-title">Records</h3><ul class="records">${st.records.map((r) => `<li>${icon("trophy", "w-4")}<span>${esc(r.label)}</span><b>${r.unit === "m" ? dist(r.value) : (typeof r.value === "number" ? r.value.toLocaleString() : esc(r.value)) + " " + esc(r.unit)}</b><a class="link text-sm" href="#map/day/${r.date}">${fmt.short.format(new Date(r.date + "T12:00:00Z"))}</a></li>`).join("")}</ul>` : ""}
      </div>
    </div>
    ${haveDetails && st.vehicles?.length ? vehiclesCard(st.vehicles, u, isAll ? "" : statsRange) : ""}
    ${haveDetails && st.groups?.length ? `<div class="card"><div class="card-head"><h2>Places by group</h2><span class="muted text-sm">Places in a group count together; each keeps its own visits</span></div>
      <div class="group-grid">${st.groups.map((g) => `<div class="group-card"><div class="group-card__head"><a class="link" href="${placeHref("g", g.name, statsRange)}" title="Everything about ${esc(g.name)}"><b>${esc(g.name)}</b></a><span class="muted">${num(g.visits)} ${g.visits === 1 ? "visit" : "visits"} · ${durShort(g.duration_s)}</span></div>
        <ul class="group-card__list">${g.places.slice(0, 8).map((p) => `<li><a class="truncate link" href="${placeHref("p", p.name, statsRange)}">${esc(p.name)}</a><span class="group-card__bar"><i style="width:${Math.max(3, Math.round((p.duration_s / Math.max(1, g.duration_s)) * 100))}%"></i></span><span class="muted">${num(p.visits)}× · ${durShort(p.duration_s)}</span></li>`).join("")}</ul></div>`).join("")}</div>
      <p class="hint">Put places in a group from the pencil on a visit, here in Top places, or under My data → Places; group Home Assistant zones in Settings → Home Assistant.</p></div>` : ""}
    ${haveDetails ? `<div class="grid-2">
      <div class="card"><div class="card-head"><h2>Top places</h2></div>
        <table class="table"><thead><tr><th>Place</th><th class="n">Visits</th><th class="n">Time</th><th></th></tr></thead><tbody>
        ${placeRows.map((p, i) => `${i === st.places.length ? '<tr><th colspan="4">Other saved and manually named places</th></tr>' : ""}<tr><td>${icon(p.kind === "address" ? "map-pin" : "map-pin-check", "w-4 muted")} <a class="link" href="${placeHref("p", p.name, statsRange)}">${esc(p.name)}</a>${p.group ? ` <a class="group-chip" href="${placeHref("g", p.group, statsRange)}">${esc(p.group)}</a>` : ""}</td><td class="n">${num(p.visits)}</td><td class="n">${durShort(p.duration_s)}</td><td class="n"><button class="btn btn-ghost btn-xs" data-editplace="${i}" title="${p.kind === "address" ? "Name this place, or say it is the same as another" : "Edit this place"}" aria-label="Edit ${esc(p.name)}">${icon("pencil", "w-3")}</button></td></tr>`).join("") || `<tr><td colspan="4" class="empty-row">No places yet.</td></tr>`}</tbody></table></div>
      <div class="card"><div class="card-head"><h2>Countries & cities</h2></div>
        ${st.countries.length ? `<ul class="count-list">${st.countries.map((c) => `<li>${icon("earth", "w-4")}<a class="link" href="${placeHref("c", c.name, statsRange)}"><b>${esc(c.name)}</b></a><span class="muted">${num(c.days)} ${c.days === 1 ? "day" : "days"}</span></li>`).join("")}</ul>` : `<p class="muted text-sm">Countries appear once addresses are looked up.</p>`}
        ${st.cities.length ? `<div class="chip-list">${st.cities.slice(0, 40).map((c) => `<a class="chip" href="${placeHref("t", c.name, statsRange)}" title="${esc(c.country || "")}">${esc(c.name)} <small class="muted">${num(c.days)}d</small></a>`).join("")}</div>` : ""}
      </div>
    </div>` : `<div class="card">${waiting()}</div>`}
  </div>`
  root.querySelectorAll("[data-vehicle-stats]").forEach((button) => {
    button.onclick = () => showVehicleStats(button.dataset.vehicleStats, button.textContent, isAll ? null : statsRange)
  })
  // Shared hover tooltip for chart marks.
  root.querySelectorAll("[data-tip]").forEach((el) => {
    el.onmouseenter = el.onfocus = () => showTip(el)
    el.onmouseleave = el.onblur = hideTip
  })
  }
  draw(st, false)
  const full = (s, d) => ({ ...s, modes: d.modes, vehicles: d.vehicles, places: d.places, other_places: d.other_places, groups: d.groups, countries: d.countries, cities: d.cities, geocoding_pending: d.geocoding_pending })
  const summary = st
  const loadDetails = async () => {
    try {
      const d = await api(`${base}&view=details`)
      if (!live()) return false
      detailsErr = null
      st = full(summary, d)
      draw(st, true)
      return true
    } catch (err) {
      if (!live()) return false
      detailsErr = err
      draw(st, false)
      return false
    }
  }
  let editing = false
  root.onclick = async (e) => {
    if (e.target.closest("[data-retry-stats]")) {
      detailsErr = null
      draw(st, false)
      if (await loadDetails()) refreshStale()
      return
    }
    const b = e.target.closest("[data-editplace]")
    if (!b || editing) return
    const p = [...st.places, ...(st.other_places || [])][Number(b.dataset.editplace)]
    if (!p) return
    editing = true
    try {
      let zone = null
      if (p.kind === "place") {
        // The saved place of that name nearest to where the visits were.
        const zones = await attempt(() => api("api/zones"), "Couldn't load your places")
        if (!zones) return
        const cands = zones.filter((z) => z.id.startsWith("place:") && z.name === p.name)
        cands.sort((a, c) => haversine([0, a.lat, a.lon], [0, p.lat, p.lon]) - haversine([0, c.lat, c.lon], [0, p.lat, p.lon]))
        zone = cands[0]?.id || null
      }
      const label = p.kind === "address" ? p.name : ""
      if (await openPlaceEditor({ lat: p.lat, lon: p.lon, label, zone, name: p.kind === "zone" || (p.kind === "place" && !zone) ? p.name : "" })) {
        document.dispatchEvent(new CustomEvent("zones:changed"))
        if (live()) renderStats(arg)
      }
    } finally { editing = false }
  }
  // What we drew may be the last answer; a fresh one is being worked out. Ask again shortly and redraw only if it moved.
  const refreshStale = async () => {
    for (let n = 0; st.stale && n < 4; n++) {
      await new Promise((r) => setTimeout(r, 2000))
      if (!live()) return
      let next
      try {
        const [s2, d2] = await Promise.all([api(`${base}&view=summary`), api(`${base}&view=details`)])
        next = full(s2, d2)
      } catch { return } // what is on screen stays; the next visit asks again
      if (!live()) return
      if (JSON.stringify({ ...next, stale: 0 }) !== JSON.stringify({ ...st, stale: 0 })) draw(next, true)
      st = next
    }
  }
  if (await loadDetails()) refreshStale()
}

function yearCalendar(days, year) {
  const first = new Date(Date.UTC(year, 0, 1))
  // Each column is a week, starting on the day chosen in Settings → General.
  const offset = S.prefs?.week === "sunday" ? first.getUTCDay() : (first.getUTCDay() + 6) % 7
  const vals = Object.values(days).filter((v) => v > 0)
  const max = Math.max(1, ...vals)
  const cells = []
  for (let i = 0; i < offset; i++) cells.push(`<i class="cal-cell cal-cell--pad"></i>`)
  for (let d = new Date(first); d.getUTCFullYear() === year; d.setUTCDate(d.getUTCDate() + 1)) {
    const key = d.toISOString().slice(0, 10)
    const v = days[key]
    const heat = v === undefined ? 0 : v <= 0 ? 1 : Math.min(5, 1 + Math.ceil((Math.log(v + 1) / Math.log(max + 1)) * 4))
    cells.push(`<a class="cal-cell heat-${heat}" href="#map/day/${key}" data-tip="${fmt.short.format(new Date(key + "T12:00:00Z"))}: ${v === undefined ? "no data" : dist(v)}"></a>`)
  }
  const monthsRow = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"].map((m) => `<span>${m}</span>`).join("")
  return `<div class="year-cal"><div class="year-cal__months">${monthsRow}</div><div class="year-cal__grid">${cells.join("")}</div></div>`
}

let tipEl
// A tip whose mark is replaced or left behind (a year bar clicked, a calendar cell tapped) never gets its
// mouseleave or blur, so it also goes on every navigation.
window.addEventListener("hashchange", () => hideTip())
function showTip(el) {
  tipEl ??= Object.assign(document.createElement("div"), { className: "chart-tip" })
  tipEl.textContent = el.dataset.tip
  document.body.appendChild(tipEl)
  const r = el.getBoundingClientRect()
  tipEl.style.left = `${r.left + r.width / 2}px`
  tipEl.style.top = `${r.top - 8}px`
}
function hideTip() { tipEl?.remove() }
void MODES
