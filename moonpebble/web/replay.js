// Replay, ported from Dawarich's replay panel (managers/replay_panel*.js):
// one scrubber across the period's days (a tab per day over its stretch),
// point-density bars under it, play/pause, follow-the-marker and a 1x–10x
// speed slider.
//
// Scrubbing shows the fix nearest the minute; the camera glides after it,
// zooming out only as far as it takes to keep the marker and the way there
// on screen and back in (never below zoom 14) as it catches up, and the
// marker never leaves the part of the map above the panel. Playback steps
// fix to fix, each step lasting the real gap ÷ (60 × speed), clamped to
// 50 ms–4 s, with the same camera following. Any map gesture stops the
// following until the follow button is pressed again.
import { MercatorCoordinate } from "./vendor/maplibre-gl.mjs"
import { $, esc, S, fmt, ymdOf, addDays, speed as fmtSpeed, haversine, pointSpeed, minutesOfDay, clockText, localNote, api } from "./util.js"

const SPEEDS = [1, 2, 5, 10]

// The time zone of a place, from the server's grid, remembered in cells of about two kilometres.
const zoneCells = new Map()
const cellKey = (lat, lon) => `${Math.round(lat * 50)},${Math.round(lon * 50)}`
const cellZone = (p) => zoneCells.get(cellKey(p[1], p[2]))
async function lookUpZones(points) {
  const want = new Map()
  for (const p of points) {
    const k = cellKey(p[1], p[2])
    if (!zoneCells.has(k) && !want.has(k)) want.set(k, [Math.round(p[1] * 50) / 50, Math.round(p[2] * 50) / 50])
    if (want.size >= 4000) break
  }
  if (!want.size) return false
  try {
    const r = await api("api/tz", { method: "POST", body: { cells: [...want.values()] } })
    ;[...want.keys()].forEach((k, i) => zoneCells.set(k, r.tz[i] || ""))
    return true
  } catch { return false }
}
const EMPTY = { type: "FeatureCollection", features: [] }

// getDay(ymd) gives that day's timeline (stops and journeys) for the coloured strip and the name beside the clock;
// describe(entry) gives [name, detail] for one of them; onEntry says which one the playhead is on.
export function createReplay({ getMap, setData, getDay = null, describe = null, onEntry = null }) {
  const R = {
    entries: new Map(), // day -> that day's timeline entries, as the timeline lists them
    curTs: 0, // the time of the fix under the playhead
    quiet: false, // the list moved the playhead; do not scroll it back
    stripReq: 0,
    days: [], // "YYYY-MM-DD" in the period
    byDay: new Map(), // day -> indices into S.points, in time order
    dayIdx: 0,
    minute: 0, // minute of the current day
    speed: 2,
    playing: false,
    cycle: 0,
    userPanned: false,
    idx: 0, // position in the day's indices while playing
    seg: 500,
    last: 0,
    raf: 0,
    marker: null,
    pointer: null, // scrubber value under a pressed pointer
  }
  const el = (id) => $(id)
  const minuteOf = minutesOfDay
  const fmtMinute = clockText
  const dayLabel = (day, opts) => new Intl.DateTimeFormat(undefined, { timeZone: "UTC", ...opts }).format(new Date(day + "T12:00:00Z"))
  const dayPoints = () => R.byDay.get(R.days[R.dayIdx]) || []
  const range = () => R.days.length > 1 && R.days.length <= 14
  const offset = () => (range() ? R.dayIdx * 1440 : 0)

  // The latest value the scrubber may take: right now, when today is among the days shown. Nothing has
  // happened after it, so the playhead stops there however far it is dragged.
  function nowValue() {
    const k = R.days.indexOf(ymdOf(new Date()))
    if (k < 0) return Infinity
    return (range() ? k * 1440 : 0) + minuteOf(Date.now() / 1000)
  }
  const capValue = (v) => Math.min(v, nowValue())
  // Shade the part of the track that is still to come.
  function markFuture() {
    const track = el("#replay-density").parentElement
    let f = track.querySelector(".replay-future")
    if (!f) {
      f = document.createElement("div")
      f.className = "replay-future"
      el("#replay-density").after(f)
    }
    const max = Number(el("#replay-scrubber").max) || 1
    const cut = nowValue()
    f.hidden = cut >= max
    f.style.width = `${Math.max(0, 100 - (cut / max) * 100)}%`
  }

  // The calendar days of the period, in the display time zone (stepping a Date by 24 h would skip or repeat a
  // day around DST, or when the browser's zone is not the one days are cut in).
  function periodDays() {
    if (!S.start || !S.end) return []
    const out = []
    for (let d = ymdOf(S.start), last = ymdOf(S.end); d <= last && out.length < 400; d = addDays(d, 1)) out.push(d)
    return out
  }
  function groupPoints() {
    const by = new Map()
    S.points.forEach((p, i) => {
      const day = ymdOf(new Date(p[0] * 1000))
      if (!by.has(day)) by.set(day, [])
      by.get(day).push(i)
    })
    return by
  }
  // New points for the same period (the live refresh): the playhead, the day shown and the marker stay where they
  // are. Only a different set of days needs the full setup.
  function refresh() {
    if (R.pointer !== null) return
    const days = periodDays()
    if (!R.days.length || days.join() !== R.days.join()) return setup()
    const keepDay = R.days[R.dayIdx]
    R.byDay = groupPoints()
    if (!R.byDay.has(keepDay) && R.idle) return setup()
    renderDensity()
    markFuture()
    if (R.playing) return
    if (R.idle) rest()
    else { R.quiet = true; setMinute(R.minute, false); R.quiet = false }
  }
  // The style was rebuilt (a new basemap): its sources start empty, so the marker is put back.
  function redraw() {
    if (R.marker) showMarker(R.marker[0], R.marker[1])
  }
  // The timeline opened a day of the period: the seekbar goes to it, at rest.
  function showDay(day) {
    const k = R.days.indexOf(day)
    if (k < 0 || k === R.dayIdx || R.playing) return
    R.dayIdx = k
    renderDensity()
    rest()
  }

  function setup() {
    stop()
    R.days = []
    R.byDay = new Map()
    R.entries = new Map()
    R.days = periodDays()
    R.byDay = groupPoints()
    if (!R.days.length) R.days = [...R.byDay.keys()]
    // Start on the selected day of the timeline, else the first with data.
    const want = R.days.indexOf(S.day)
    R.dayIdx = want >= 0 && R.byDay.has(S.day) ? want : Math.max(0, R.days.findIndex((d) => R.byDay.has(d)))
    el("#replay-panel").classList.toggle("replay-panel--range", range())
    el("#replay-scrubber").max = (range() ? R.days.length : 1) * 1440 - 1
    el("#replay-day-segments").innerHTML = range()
      ? R.days.map((d) => `<button type="button" class="replay-day-segment" data-day="${d}">${esc(dayLabel(d, { weekday: "short", day: "numeric" }))}</button>`).join("")
      : ""
    initPlayback()
    renderDensity()
    markFuture()
    rest()
    // The zones come from the server a moment later; the clock there appears when they arrive.
    const mine = R.byDay
    lookUpZones(S.points).then((got) => { if (got && mine === R.byDay && !R.playing && !R.idle) setMinute(R.minute, false) })
  }

  // A new day opens at rest: no moment is picked, nothing is highlighted and the camera stays on the whole day. The
  // playhead appears (and the map goes to it) only once the seekbar is used. Play begins where the day does, or where
  // you are now, if the day is today.
  function rest() {
    const mine = dayPoints()
    const first = R.days[R.dayIdx] === ymdOf(new Date()) ? mine.at(-1) : mine[0]
    // The camera loop chases the last playhead until it gets there: left running, it drags the map back after a new
    // period or day has been framed, and the new view never sticks.
    camStop()
    CAM.target = null
    R.idle = true
    R.minute = first !== undefined ? minuteOf(S.points[first][0]) : 720
    R.cycle = 0
    R.curTs = 0
    el("#replay-scrubber").value = offset() + R.minute
    el("#replay-panel").classList.add("replay-panel--idle")
    clearMarker()
    showLocal(null)
    el("#replay-time-display").textContent = ""
    el("#replay-speed-display").textContent = ""
    el("#replay-data-indicator").classList.add("hidden")
    el("#replay-cycle").classList.add("hidden")
    placeHead()
    describeNow()
  }
  // Back to the whole-day view: playback stops, the playhead and its trail go, and the seekbar rests as it did on opening the day.
  function overview() {
    stop()
    camStop()
    setData("replay-trail", EMPTY)
    R.userPanned = false
    setFollow(false)
    rest()
  }
  function wake() {
    if (!R.idle) return
    R.idle = false
    el("#replay-panel").classList.remove("replay-panel--idle")
  }

  function initPlayback() {
    R.speed = 2
    R.userPanned = false
    el("#replay-speed").textContent = "2×"
    setFollow(false)
  }

  function renderDensity() {
    const bins = range() ? Math.max(1, Math.min(48, Math.round(144 / R.days.length))) : 48
    const days = range() ? R.days : [R.days[R.dayIdx]]
    const counts = []
    days.forEach((d) => {
      const c = new Array(bins).fill(0)
      for (const i of R.byDay.get(d) || []) c[Math.min(bins - 1, Math.floor((minuteOf(S.points[i][0]) / 1440) * bins))]++
      counts.push(...c)
    })
    const max = Math.max(1, ...counts)
    el("#replay-density").innerHTML = counts.map((v) => `<div class="replay-density-bar${v ? " has-data" : ""}${v / max > 0.5 ? " high-density" : ""}"></div>`).join("")
    for (const seg of el("#replay-day-segments").children) seg.toggleAttribute("aria-current", seg.dataset.day === R.days[R.dayIdx])
    el("#replay-day-display").textContent = R.days[R.dayIdx] ? dayLabel(R.days[R.dayIdx], { weekday: "long", month: "long", day: "numeric", ...(R.days[R.dayIdx].slice(0, 4) === String(new Date().getFullYear()) ? {} : { year: "numeric" }) }) : "No data loaded"
    el("#replay-day-count").textContent = R.days[R.dayIdx] ? `Day ${R.dayIdx + 1} of ${R.days.length}` : ""
    paintStrip()
  }

  // The playhead: a bold dark line that runs past both edges of the strip, drawn here rather than by the range
  // input (whose thumb is clipped to the strip and, in the accent colour, was lost among the blue stops).
  function placeHead() {
    const head = el("#replay-head"), s = el("#replay-scrubber"), track = s.parentElement
    const f = Math.min(1, Math.max(0, Number(s.value) / (Number(s.max) || 1)))
    head.style.left = `${track.offsetLeft + 2 + f * (track.clientWidth - 4)}px`
  }
  new ResizeObserver(() => placeHead()).observe(el("#replay-scrubber").parentElement)

  // ---- the strip: where the day went
  // Stops are blue blocks, journeys take the colour of how they were made, and what is left is no data. One
  // day fills the track; several days share it, a day each, as the tabs above it do.
  const dayOf = (ts) => ymdOf(new Date(ts * 1000))
  // The minute of the day, held inside the day when a stop or journey runs over midnight.
  const dayMin = (ts, day) => { const d = dayOf(ts); return d < day ? 0 : d > day ? 1440 : minuteOf(ts) }
  async function paintStrip() {
    const req = ++R.stripReq
    const track = el("#replay-density").parentElement
    const layer = el("#replay-segs")
    const days = range() ? R.days : R.days[R.dayIdx] ? [R.days[R.dayIdx]] : []
    if (!getDay || !days.length) { layer.innerHTML = ""; track.classList.remove("has-segs"); return }
    await Promise.all(days.filter((d) => !R.entries.has(d)).map(async (d) => {
      const data = await getDay(d)
      R.entries.set(d, data?.error ? [] : data?.entries || [])
    }))
    if (req !== R.stripReq) return
    R.stripDays = days
    const n = days.length
    const x = (k, m) => `${(((k * 1440 + m) / (n * 1440)) * 100).toFixed(3)}%`
    let any = false
    layer.innerHTML = days.map((d, k) => (R.entries.get(d) || []).map((e) => {
      const a = dayMin(e.start, d), b = Math.max(a, dayMin(e.end, d))
      const style = (bg) => `left:${x(k, a)};width:max(3px,calc(${x(k, b)} - ${x(k, a)}))${bg ? `;background:${bg}` : ""}`
      any = true
      if (e.kind === "stay") return `<i class="seg seg--stay" style="${style()}"></i>`
      const legs = (e.segments?.length ? e.segments : [{ mode: e.mode, start: e.start, end: e.end }]).filter((s) => s.mode !== "stationary")
      return legs.map((s) => {
        const sa = dayMin(s.start, d), sb = Math.max(sa, dayMin(s.end, d))
        return `<i class="seg seg--move" style="left:${x(k, sa)};width:max(3px,calc(${x(k, sb)} - ${x(k, sa)}));background:var(--mode-${s.mode || "unknown"})"></i>`
      }).join("")
    }).join("")).join("") + days.slice(1).map((_, k) => `<i class="seg-sep" style="left:${x(k + 1, 0)}"></i>`).join("")
    track.classList.toggle("has-segs", any)
    describeNow("quiet")
    document.dispatchEvent(new Event("replay:strip"))
  }
  // A moment's place on the strip, as a percentage: the day's share of the track plus the minute within it.
  const stripX = (ts, day = dayOf(ts)) => {
    const days = R.stripDays || [], k = days.indexOf(day)
    return k < 0 ? null : ((k * 1440 + dayMin(ts, day)) / (days.length * 1440)) * 100
  }
  // The stop or journey under the playhead, outlined on the strip so you can see how much of the day it is.
  function markActive(e, day) {
    const box = el("#replay-active")
    const a = e && stripX(e.start, day), b = e && stripX(e.end, day)
    box.hidden = a == null || b == null
    if (box.hidden) return
    box.style.left = `${a}%`
    box.style.width = `max(6px, ${b - a}%)`
  }
  // The part of the day the timeline list is showing, as a band along the strip: they line up.
  function showWindow(t0, t1) {
    const box = el("#replay-window")
    const a = t0 && stripX(t0), b = t1 && stripX(t1, dayOf(t1 - 1)) // an event ending at midnight ends the day it was in
    box.hidden = a == null || b == null || b < a
    if (box.hidden) return
    box.style.left = `${a}%`
    box.style.width = `max(8px, ${b - a}%)`
  }
  // The timeline's own copy of a day (names arrive as addresses are found): the strip and the name follow it.
  function feedDay(data) {
    if (!data?.date || !R.days.length) return
    R.entries.set(data.date, data.error ? [] : data.entries || [])
    if (R.days.includes(data.date)) paintStrip()
  }
  const entryAt = (ts) => {
    const day = dayOf(ts), list = R.entries.get(day) || []
    // Where one event ends as the next begins, the later one is where you are.
    const i = list.findLastIndex((e) => ts >= e.start && ts <= e.end)
    return { day, list, i }
  }
  // The name beside the clock, and the timeline told which row the playhead is on.
  function describeNow(source = "scrub") {
    const what = el("#replay-what"), extra = el("#replay-extra")
    if (!R.curTs || !R.marker) {
      what.textContent = extra.textContent = ""
      markActive(null)
      onEntry?.(null)
      return
    }
    const { day, list, i } = entryAt(R.curTs)
    const e = list[i]
    const [name, detail, href] = e && describe ? describe(e) : ["", ""]
    what.textContent = name
    extra.textContent = detail
    // A stop at a place you know is a way into that place's page.
    if (href) { what.dataset.href = href; what.title = `Place stats for ${name}` } else { delete what.dataset.href; what.removeAttribute("title") }
    markActive(e, day)
    onEntry?.(e ? { day, idx: i, ts: R.curTs, source: R.quiet ? "quiet" : source } : null)
  }
  // The stop or journey before or after the playhead, across the days of the period.
  function step(dir) {
    const all = R.days.flatMap((d) => (R.entries.get(d) || []).map((e) => e.start)).sort((a, b) => a - b)
    const t = dir > 0 ? all.find((s) => s > R.curTs + 1) : [...all].reverse().find((s) => s < R.curTs - 60)
    if (t === undefined) return
    const before = R.dayIdx
    seek(t, false)
    // The nearest fix can be a few seconds before the stop began, which would put the playhead in the stop before (and have
    // "next" land here again): the playhead is on the event that was stepped to.
    if (R.marker) { R.curTs = t + 1; describeNow("jump") }
    if (R.dayIdx !== before) document.dispatchEvent(new CustomEvent("replay:day-changed", { detail: { day: R.days[R.dayIdx] } }))
  }
  // An event in the timeline list was clicked: the playhead goes to it (the list is already there, the camera is the list's).
  function moveTo(ts) {
    if (!ts || !R.days.length) return
    const k = R.days.indexOf(dayOf(ts))
    if (k < 0 || !R.byDay.has(R.days[k])) return
    stop()
    if (k !== R.dayIdx) { R.dayIdx = k; renderDensity() }
    R.quiet = true
    setMinute(minuteOf(ts), false)
    // The nearest fix can be seconds before the event began; the playhead is on the event that was clicked.
    if (R.marker) { R.curTs = ts + 1; describeNow("quiet") }
    R.quiet = false
  }
  // The timeline list was scrolled by hand to this moment: the playhead follows, without moving the camera.
  function follow_(ts) {
    if (R.idle || R.playing || R.pointer !== null || !R.days.length) return // at rest, the list is read, not followed
    const k = R.days.indexOf(dayOf(ts))
    if (k < 0 || !R.byDay.has(R.days[k])) return
    if (k !== R.dayIdx) { R.dayIdx = k; renderDensity() }
    R.quiet = true
    setMinute(minuteOf(ts), false)
    R.quiet = false
  }

  // The fixes of one minute, and the minute nearest `m` that has any.
  const atMinute = (m) => dayPoints().filter((i) => minuteOf(S.points[i][0]) === m)
  function nearestMinute(m) {
    let best = null, gap = Infinity
    for (const i of dayPoints()) {
      const pm = minuteOf(S.points[i][0])
      const d = Math.abs(pm - m)
      if (d < gap) { gap = d; best = pm }
      if (pm > m && d > gap) break
    }
    return best
  }

  // Where the fix is, the clock there when it differs from the one shown: "7:20 AM local · 7 h ahead".
  function showLocal(p) {
    const box = el("#replay-local-display")
    const n = p && S.prefs?.localTime !== false ? localNote(p[0], cellZone(p)) : null
    box.classList.toggle("hidden", !n)
    if (n) {
      box.textContent = `${n.text} local · ${n.label}`
      box.title = n.zone.replace(/_/g, " ")
    }
  }

  // Dawarich's handleMinuteChange: marker on the nearest fix, camera to it.
  function setMinute(m, move = true) {
    wake()
    R.minute = m
    el("#replay-scrubber").value = offset() + m
    placeHead()
    el("#replay-time-display").textContent = fmtMinute(m)
    const here = atMinute(m)
    el("#replay-data-indicator").classList.toggle("hidden", here.length > 0)
    el("#replay-data-indicator").textContent = dayPoints().length ? "No data at this time" : "No data"
    const near = nearestMinute(m)
    if (near === null) {
      clearMarker()
      el("#replay-cycle").classList.add("hidden")
      el("#replay-speed-display").textContent = ""
      showLocal(null)
      R.curTs = 0
      describeNow()
      return
    }
    if (!here.length || near !== m) R.cycle = 0
    const list = atMinute(near)
    const i = list[R.cycle % list.length]
    const p = S.points[i]
    showLocal(p)
    showMarker(p[2], p[1])
    R.curTs = p[0]
    describeNow(move === "follow" ? "scrub" : "jump")
    el("#replay-speed-display").textContent = speedAt(i)
    if (move === "follow") follow(p[2], p[1], true) // scrubbing holds the zoom too: stray fixes at one place must not pump it out
    else if (move) flyTo(p, R.playing)
    updateCycle(here.length)
    if (R.playing) jumpTo(m)
  }

  function updateCycle(n) {
    el("#replay-cycle").classList.toggle("hidden", n < 2 || R.playing)
    if (n >= 2) el("#replay-point-counter").textContent = `fix ${(R.cycle % n) + 1}/${n}`
  }

  // A single jump (a day tab, the cycle buttons, a track's Replay button).
  function flyTo(p, fast = false) {
    const map = getMap()
    if (!map) return
    camStop()
    map.flyTo({ center: [p[2], p[1]], zoom: Math.max(map.getZoom(), 14), duration: fast ? 100 : 500 })
  }

  // The camera while scrubbing and playing: one loop that eases the centre
  // toward the marker and, when the marker runs ahead, zooms out just far
  // enough to keep the stretch between them on screen, then back in to the
  // zoom it started at as the centre catches up. Every step is timed by the
  // frame, so it moves at the same pace at 30 or 144 fps, and the marker is
  // held inside the part of the map the replay panel does not cover.
  const CAM = { target: null, home: 14, raf: 0, last: 0, lock: false }
  const TAU_PAN = 160, TAU_OUT = 110, TAU_IN = 300 // ms to cover ~63% of the way
  const MIN_ZOOM_RATE = 1.6, MIN_PAN_SPEED = 160 // the least a settling move covers: levels of zoom and pixels a second
  const ZOOM_FLOOR = 3 // never zoom out to the world: a far marker is jumped to instead
  const PAD = 48
  const okCoord = (lon, lat) => Number.isFinite(lon) && Number.isFinite(lat) && Math.abs(lat) <= 85 && Math.abs(lon) <= 180
  const clampMerc = (v) => Math.min(0.999, Math.max(0.001, v))

  // `lock`: playing. The zoom stays where it is (a stop with a few stray fixes must not pump it in and out) and the
  // camera only moves once the marker nears the edge of the box, then takes it back toward the middle.
  function follow(lon, lat, lock = false) {
    const map = getMap()
    if (!map || !okCoord(lon, lat)) return
    CAM.lock = lock
    if (!CAM.raf) {
      map.stop() // a flyTo still under way would fight the loop
      CAM.home = Math.max(map.getZoom(), 14)
      CAM.last = performance.now()
      CAM.raf = requestAnimationFrame(camFrame)
    }
    CAM.target = [lon, lat]
  }
  function camStop() {
    cancelAnimationFrame(CAM.raf)
    CAM.raf = 0
  }

  // The part of the map the marker may sit in: the container less a margin,
  // and less whatever the replay dock covers at the bottom.
  function viewBox(map) {
    const c = map.getContainer().getBoundingClientRect()
    const side = Math.min(PAD, c.width / 6)
    const top = Math.min(PAD, c.height / 6)
    let inset = top
    const panel = el("#replay-panel")
    if (panel && !panel.classList.contains("hidden")) {
      const r = (panel.closest(".replay-dock") || panel).getBoundingClientRect()
      if (r.height && r.top < c.bottom && r.top > c.top) inset = Math.max(top, c.bottom - r.top + 24)
    }
    inset = Math.max(top, Math.min(inset, c.height - top - 80)) // leave a usable strip on short screens
    return { w: c.width, h: c.height, left: side, right: c.width - side, top, bottom: c.height - inset }
  }

  // Move `cur` toward `goal` the way an exponential would, but never slower than `floor` a step, so a move settles
  // in a moment instead of creeping through its tail.
  const toward = (cur, goal, k, floor) => {
    const d = goal - cur, a = Math.abs(d)
    return a < 1e-9 ? cur : cur + Math.sign(d) * Math.min(a, Math.max(a * k, floor))
  }

  function camFrame(now) {
    const map = getMap()
    if (!map || !CAM.target) return camStop()
    const dt = Math.min(Math.max(now - CAM.last, 0), 64) || 16
    CAM.last = now
    const box = viewBox(map)
    if (!(box.w > 0 && box.h > 0)) return camStop() // the map is hidden or has no size
    const MC = MercatorCoordinate
    const t = MC.fromLngLat({ lng: CAM.target[0], lat: CAM.target[1] })
    const cc = map.getCenter()
    const c = MC.fromLngLat(cc)
    const z = map.getZoom()
    const world = (zz) => 512 * 2 ** zz

    // The map's centre is the middle of what its padding leaves, not of the container; the marker is aimed
    // at the middle of the box, so the offset is measured from there.
    const pad = map.getPadding()
    const cx = box.w / 2 + (pad.left - pad.right) / 2, cy = box.h / 2 + (pad.top - pad.bottom) / 2
    const ox = cx - (box.left + box.right) / 2, oy = cy - (box.top + box.bottom) / 2
    const b = (map.getBearing() * Math.PI) / 180, cos = Math.cos(b), sin = Math.sin(b)
    const centreFor = (zz) => {
      const s = world(zz)
      return [clampMerc(t.x + (ox * cos - oy * sin) / s), clampMerc(t.y + (ox * sin + oy * cos) / s)]
    }

    // Zoom: no further in than the zoom we started at, and no further out
    // than it takes to fit the gap between centre and marker in the box.
    const gap = Math.hypot(t.x - c.x, t.y - c.y) * world(z)
    const reach = Math.max(8, 0.42 * Math.min(box.right - box.left, box.bottom - box.top))
    const fit = gap > 1 ? z + Math.log2(reach / gap) : Infinity

    // So far away that gliding would zoom out to the world and back (another day, another country): go there.
    if (fit < CAM.home - 5) {
      const [jx, jy] = centreFor(CAM.home)
      map.jumpTo({ center: new MC(jx, jy, 0).toLngLat(), zoom: CAM.home })
      return camStop()
    }

    const zGoal = CAM.lock ? CAM.home : Math.max(ZOOM_FLOOR, Math.min(CAM.home, fit))
    const nz = toward(z, zGoal, 1 - Math.exp(-dt / (zGoal < z ? TAU_OUT : TAU_IN)), (MIN_ZOOM_RATE * dt) / 1000)

    // Centre: aim so the marker lands in the middle of the box (above the
    // dock rather than behind it), turned with the map's bearing.
    const s = world(nz)
    let [gx, gy] = centreFor(nz)
    if (CAM.lock) {
      // Inside the middle of the box the camera holds still; outside it, it aims for the middle.
      const q = map.project(CAM.target)
      const mx = (box.right - box.left) * 0.22, my = (box.bottom - box.top) * 0.22
      const inside = q.x > box.left + mx && q.x < box.right - mx && q.y > box.top + my && q.y < box.bottom - my
      if (inside) { gx = c.x; gy = c.y }
    }
    const dist = Math.hypot(gx - c.x, gy - c.y) * s
    const frac = dist > 0 ? Math.min(1, Math.max(1 - Math.exp(-dt / TAU_PAN), (MIN_PAN_SPEED * dt) / 1000 / dist)) : 0
    const nx = c.x + (gx - c.x) * frac, ny = c.y + (gy - c.y) * frac
    if (![nx, ny, nz].every(Number.isFinite)) return camStop()
    map.jumpTo({ center: new MC(nx, ny, 0).toLngLat(), zoom: nz })

    // Never let it slip out of the box, however far it jumped.
    const p = map.project(CAM.target)
    const dx = p.x < box.left ? p.x - box.left : p.x > box.right ? p.x - box.right : 0
    const dy = p.y < box.top ? p.y - box.top : p.y > box.bottom ? p.y - box.bottom : 0
    if (dx || dy) map.setCenter(map.unproject([cx + dx, cy + dy]))

    // At rest the loop ends; the next scrub or playback frame starts it again.
    if (Math.hypot(gx - nx, gy - ny) * s < 0.5 && Math.abs(zGoal - nz) < 0.01) return camStop()
    CAM.raf = requestAnimationFrame(camFrame)
  }

  // Keep the marker in view while playing, unless the map was moved by hand.
  function panToFollow(lon, lat) {
    if (!R.userPanned) follow(lon, lat, true)
  }

  function showMarker(lon, lat) {
    R.marker = [lon, lat]
    setData("replay", { type: "FeatureCollection", features: [{ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [lon, lat] } }] })
  }
  function clearMarker() {
    R.marker = null
    setData("replay", EMPTY)
  }

  function speedAt(i) {
    const kmh = pointSpeed(S.points, i)
    return kmh >= 1 ? fmtSpeed(kmh) : ""
  }

  function setPlaying(on) {
    R.playing = on
    el("#replay-panel").classList.toggle("replay-panel--playing", on)
    el("#replay-play").classList.toggle("playing", on)
    el("#replay-play .play-icon").classList.toggle("hidden", on)
    el("#replay-play .pause-icon").classList.toggle("hidden", !on)
  }
  function setFollow(on) {
    el("#replay-follow").classList.toggle("following", on)
  }

  // Playback runs a clock instead of stepping fix to fix, so the speed is what it says: at 1x a journey plays at 120
  // times real time, at 10x at 1200 times. Standing still is wound on a good deal faster (100 times that), so a day at
  // home is a few seconds and the journeys are what you watch. Between two fixes the marker slides; when you were
  // not going anywhere it stays put.
  const BASE = 120, STILL = 100
  const isMoving = (a, b) => { const dt = b[0] - a[0]; return dt > 0 && dt < 900 && haversine(a, b) > 25 && haversine(a, b) / dt > 0.7 }

  // While playing, move the playhead to the first fix at or after `m`.
  function jumpTo(m) {
    const idx = dayPoints()
    let k = 0
    for (let j = 0; j < idx.length; j++) { k = j; if (minuteOf(S.points[idx[j]][0]) >= m) break }
    R.idx = k
    R.sim = S.points[idx[k]][0]
    R.last = performance.now()
  }

  function start() {
    if (R.playing) return
    let idx = dayPoints()
    if (!idx.length) return
    R.userPanned = false
    setFollow(true)
    R.idx = Math.max(0, idx.findIndex((i) => minuteOf(S.points[i][0]) >= R.minute))
    if (R.idx >= idx.length - 1) R.idx = 0
    setPlaying(true)
    el("#replay-cycle").classList.add("hidden")
    const p = S.points[idx[R.idx]]
    showMarker(p[2], p[1])
    follow(p[2], p[1], true)
    if (R.idle) { wake(); paintPlayhead(p) }
    R.sim = p[0]
    R.last = performance.now()
    frame()
  }

  function stop() {
    cancelAnimationFrame(R.raf)
    if (R.playing) setPlaying(false)
  }

  function frame() {
    if (!R.playing) return
    let idx = dayPoints()
    const now = performance.now()
    const dt = Math.min(now - R.last, 100)
    R.last = now
    const at = (i) => S.points[idx[i]]
    let a = at(R.idx)
    if (!a) return stop()
    let b = at(R.idx + 1)
    // A journey runs at BASE times real time, but no single leg takes longer than a second and a half at 1x (a stray
    // fix far from the rest would otherwise hold the clock for seconds).
    const moving = b && isMoving(a, b)
    const rate = moving ? Math.max(BASE, (b[0] - a[0]) / 1.5) : BASE * STILL
    R.sim += (dt / 1000) * rate * R.speed
    let moved = false
    while (R.idx + 1 < idx.length && at(R.idx + 1)[0] <= R.sim) { R.idx++; moved = true }
    if (R.idx >= idx.length - 1 && R.sim >= at(idx.length - 1)[0]) {
      // the end of the day: on to the next one that has fixes
      const next = R.days.findIndex((d, k) => k > R.dayIdx && R.byDay.has(d))
      if (next < 0) { paintPlayhead(at(idx.length - 1)); return stop() }
      R.dayIdx = next
      R.idx = 0
      renderDensity()
      document.dispatchEvent(new CustomEvent("replay:day-changed", { detail: { day: R.days[R.dayIdx] } }))
      idx = dayPoints()
      R.sim = at(0)[0]
      moved = true
    }
    a = at(R.idx)
    b = at(R.idx + 1)
    let lon = a[2], lat = a[1]
    if (b && isMoving(a, b)) {
      const t = Math.min(1, Math.max(0, (R.sim - a[0]) / (b[0] - a[0])))
      lon = a[2] + (b[2] - a[2]) * t
      lat = a[1] + (b[1] - a[1]) * t
    }
    showMarker(lon, lat)
    panToFollow(lon, lat)
    if (moved) paintPlayhead(a)
    R.raf = requestAnimationFrame(frame)
  }
  // The clock, strip and name follow the fix the playhead is at.
  function paintPlayhead(p) {
    R.minute = minuteOf(p[0])
    el("#replay-scrubber").value = offset() + R.minute
    placeHead()
    el("#replay-time-display").textContent = fmtMinute(R.minute)
    showLocal(p)
    R.curTs = p[0]
    describeNow("play")
    el("#replay-data-indicator").classList.add("hidden")
  }

  // The time under the pointer, as a tip over the scrubber (range.js).
  function bindScrubberTip() {
    const scrubber = el("#replay-scrubber")
    const track = scrubber.parentElement
    let tip = track.parentElement.querySelector(".replay-scrubber-tip")
    if (!tip) {
      tip = document.createElement("div")
      tip.className = "replay-scrubber-tip"
      tip.hidden = true
      track.parentElement.appendChild(tip)
    }
    const point = (e) => {
      const rect = scrubber.getBoundingClientRect()
      const ratio = Math.min(Math.max((e.clientX - rect.left) / rect.width, 0), 1)
      const value = capValue(Math.round(ratio * Number(scrubber.max)))
      tip.textContent = range() ? `${dayLabel(R.days[Math.floor(value / 1440)], { weekday: "short" })} ${fmtMinute(value % 1440)}` : fmtMinute(value % 1440)
      tip.style.left = `${track.offsetLeft + ratio * rect.width}px`
      tip.hidden = false
      return value
    }
    scrubber.onpointerdown = (e) => { R.pointer = point(e) }
    scrubber.onpointermove = (e) => { const v = point(e); if (R.pointer !== null) R.pointer = v }
    scrubber.onpointerup = scrubber.onpointercancel = () => { R.pointer = null }
    scrubber.onpointerleave = () => { tip.hidden = true }
  }

  function bind() {
    el("#replay-play").onclick = () => (R.playing ? stop() : start())
    el("#replay-follow").onclick = () => {
      R.userPanned = false
      setFollow(true)
      if (R.marker) getMap()?.easeTo({ center: R.marker, duration: 400 })
    }
    el("#replay-speed").onclick = () => {
      R.speed = SPEEDS[(SPEEDS.indexOf(R.speed) + 1) % SPEEDS.length]
      el("#replay-speed").textContent = `${R.speed}×`
    }
    el("#replay-scrubber").oninput = (e) => {
      if (R.pointer !== null) e.target.value = R.pointer
      const v = capValue(Number(e.target.value))
      e.target.value = v
      if (range()) {
        const day = Math.min(R.days.length - 1, Math.floor(v / 1440))
        if (day !== R.dayIdx) {
          R.dayIdx = day
          renderDensity()
          document.dispatchEvent(new CustomEvent("replay:day-changed", { detail: { day: R.days[R.dayIdx] } }))
        }
      }
      setMinute(v % 1440, "follow")
    }
    el("#replay-what").onclick = () => { const to = el("#replay-what").dataset.href; if (to) location.hash = to }
    el("#replay-step-prev").onclick = () => { stop(); step(-1) }
    el("#replay-step-next").onclick = () => { stop(); step(1) }
    el("#replay-cycle-prev").onclick = () => { R.cycle = Math.max(0, R.cycle - 1 + atMinute(R.minute).length); setMinute(R.minute) }
    el("#replay-cycle-next").onclick = () => { R.cycle++; setMinute(R.minute) }
    el("#replay-close").onclick = () => document.dispatchEvent(new CustomEvent("replay:close"))
    el("#replay-day-segments").onclick = (e) => {
      const b = e.target.closest("[data-day]")
      if (!b) return
      // A day tab shows that whole day (list and map), as opening it in the list does: the playhead is for scrubbing.
      R.dayIdx = R.days.indexOf(b.dataset.day)
      renderDensity()
      overview()
      document.dispatchEvent(new CustomEvent("replay:day-picked", { detail: { day: R.days[R.dayIdx] } }))
    }
    bindScrubberTip()
    const map = getMap()
    const interrupt = () => { camStop(); if (!R.userPanned) { R.userPanned = true; setFollow(false) } }
    for (const ev of ["mousedown", "touchstart", "wheel", "dragstart"]) map?.on(ev, interrupt)
  }

  // Start at a moment (a track's Replay button).
  function seek(ts, play = true) {
    stop()
    const k = R.days.indexOf(ymdOf(new Date(ts * 1000)))
    if (k >= 0 && k !== R.dayIdx) { R.dayIdx = k; renderDensity() }
    setMinute(minuteOf(ts))
    if (play) start()
  }

  function close() {
    stop()
    camStop()
    clearMarker()
    setData("replay-trail", EMPTY)
    R.curTs = 0
    onEntry?.(null)
  }

  return {
    setup, refresh, redraw, showDay, bind, seek, moveTo, showWindow, feedDay, follow: follow_, step, stop, close, overview,
    get resting() { return !!R.idle },
    toggle: () => (R.playing ? stop() : start()),
    get playing() { return R.playing },
    get scrubbing() { return R.pointer !== null },
  }
}
