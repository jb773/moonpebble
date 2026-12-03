// Shared state and helpers for the Moonpebble UI.
import { icon } from "./icons.js"
export { icon }

export const $ = (s, el = document) => el.querySelector(s)
export const $$ = (s, el = document) => [...el.querySelectorAll(s)]
export const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c])

export async function api(path, opts = {}) {
  if (opts.body && typeof opts.body !== "string" && !(opts.body instanceof Blob)) {
    opts = { ...opts, body: JSON.stringify(opts.body), headers: { "Content-Type": "application/json" } }
  }
  const r = await fetch(path, opts)
  const body = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(body.error || r.statusText)
  return body
}

export const store = {
  get: (k, d) => { try { const v = localStorage.getItem("bc." + k); return v === null ? d : JSON.parse(v) } catch { return d } },
  set: (k, v) => localStorage.setItem("bc." + k, JSON.stringify(v)),
}

// Flash messages, bottom-right like Dawarich's. An action adds a button
// (e.g. Undo) and keeps the message up longer.
export function toast(msg, kind = "info", action) {
  let stack = $("#flash-stack")
  if (!stack) {
    stack = document.createElement("div")
    stack.id = "flash-stack"
    document.body.appendChild(stack)
  }
  const t = document.createElement("div")
  t.className = `flash flash--${kind}`
  t.innerHTML = `${icon(kind === "error" ? "circle-alert" : kind === "success" ? "check" : "info", "w-4")}<span>${esc(msg)}</span>${action ? `<button type="button" class="flash__action">${esc(action.label)}</button>` : ""}`
  if (action) t.querySelector(".flash__action").onclick = () => { t.remove(); action.fn() }
  stack.appendChild(t)
  const life = action ? 8000 : 3800
  setTimeout(() => t.classList.add("flash--out"), life)
  setTimeout(() => t.remove(), life + 400)
}

// ---------------------------------------------------------------- state
// ?shot=1 marks the test environment used for the README screenshots: Home Assistant shows as connected
// and Figtree is used whatever is saved. Nothing else changes.
export const SHOT = new URLSearchParams(location.search).has("shot")

export const PREF_DEFAULTS = { date: "auto", time: "auto", week: "monday", trips: true, font: "figtree", mapTheme: true, localTime: true }

// Typefaces to choose from (Settings → General). The files are in fonts/ and fonts.css; "system" and
// "default" need none. The stacks fall back to the system font while a file loads.
const FALLBACK = 'ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif'
export const FONTS = {
  figtree: { label: "Figtree (default)", stack: `Figtree, ${FALLBACK}` },
  inter: { label: "Inter", stack: `"Inter var", Inter, ${FALLBACK}` },
  roboto: { label: "Roboto (Home Assistant's own)", stack: `Roboto, ${FALLBACK}` },
  system: { label: "System font", stack: FALLBACK },
  manrope: { label: "Manrope", stack: `Manrope, ${FALLBACK}` },
  "dm-sans": { label: "DM Sans", stack: `"DM Sans", ${FALLBACK}` },
  "plus-jakarta": { label: "Plus Jakarta Sans", stack: `"Plus Jakarta Sans", ${FALLBACK}` },
  outfit: { label: "Outfit", stack: `Outfit, ${FALLBACK}` },
  "ibm-plex": { label: "IBM Plex Sans", stack: `"IBM Plex Sans", ${FALLBACK}` },
  atkinson: { label: "Atkinson Hyperlegible (easy to read)", stack: `"Atkinson Hyperlegible", ${FALLBACK}` },
}

// A color for each group: Home and Work have their own, the rest are picked from a set by name, always the same.
const GROUP_COLORS = ["#0ea5e9", "#f59e0b", "#ec4899", "#14b8a6", "#8b5cf6", "#ef4444", "#22c55e", "#f97316"]
export function groupColor(name) {
  const k = String(name || "").toLowerCase()
  if (k === "home") return "#2a78d6"
  if (k === "work") return "#7c5cd6"
  let h = 0
  for (const c of k) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return GROUP_COLORS[h % GROUP_COLORS.length]
}

/** Applies what the page's chrome depends on: the typeface, and the branding (or none). */
export function applyChrome() {
  // A font no longer offered (the old "default" key, say) falls back to Figtree.
  const f = FONTS[S.prefs?.font] || FONTS.figtree
  const root = document.documentElement
  // Test environment (?shot=1): always Figtree, whatever this browser saved, so screenshots match.
  if (SHOT) root.style.setProperty("--bc-font", FONTS.figtree.stack)
  else if (f.stack) root.style.setProperty("--bc-font", f.stack)
  else root.style.removeProperty("--bc-font")
  const bare = !!S.cfg?.debadge
  document.body.classList.toggle("debadged", bare)
  document.title = bare ? "Location history" : "Moonpebble"
}
export const S = {
  prefs: { ...PREF_DEFAULTS, ...store.get("prefs", {}) },
  cfg: null,
  me: null,
  tz: Intl.DateTimeFormat().resolvedOptions().timeZone,
  users: [],
  userId: store.get("user", null),
  unit: store.get("unit", null),
}
export const currentUser = () => S.users.find((u) => u.id === S.userId) || null
export const userParam = () => (S.userId ? { user: S.userId } : {})

// ---------------------------------------------------------------- formatting
export let fmt = {}
// Date, time and week preferences (Settings → General), as in Dawarich.
// Several US styles come first on purpose: US readers differ on padding and month names.
export const DATE_FORMATS = [
  ["auto", "Automatic (your browser)", null],
  ["mm/dd/yyyy", "MM/DD/YYYY (US)", (p) => `${p.mm}/${p.dd}/${p.y}`],
  ["m/d/yyyy", "M/D/YYYY (US)", (p) => `${p.m}/${p.d}/${p.y}`],
  ["mon d, yyyy", "Mon D, YYYY (US)", (p) => `${p.mon} ${p.d}, ${p.y}`],
  ["month d, yyyy", "Month D, YYYY (US)", (p) => `${p.month} ${p.d}, ${p.y}`],
  ["ddd, mon d, yyyy", "Day, Mon D, YYYY (US)", (p) => `${p.ddd}, ${p.mon} ${p.d}, ${p.y}`],
  ["dd/mm/yyyy", "DD/MM/YYYY", (p) => `${p.dd}/${p.mm}/${p.y}`],
  ["dd.mm.yyyy", "DD.MM.YYYY", (p) => `${p.dd}.${p.mm}.${p.y}`],
  ["d mon yyyy", "D Mon YYYY", (p) => `${p.d} ${p.mon} ${p.y}`],
  ["yyyy-mm-dd", "YYYY-MM-DD", (p) => `${p.y}-${p.mm}-${p.dd}`],
]
const DATE_PATTERNS = Object.fromEntries(DATE_FORMATS.filter((f) => f[2]).map(([k, , fn]) => [k, fn]))
export function dateParts(date, timeZone) {
  const o = { timeZone }
  const get = (opts, type) => new Intl.DateTimeFormat("en-US", { ...o, ...opts }).formatToParts(date).find((x) => x.type === type).value
  const m = Number(get({ month: "numeric" }, "month")), d = Number(get({ day: "numeric" }, "day"))
  return {
    y: get({ year: "numeric" }, "year"), m, d, mm: String(m).padStart(2, "0"), dd: String(d).padStart(2, "0"),
    mon: get({ month: "short" }, "month"), month: get({ month: "long" }, "month"), ddd: get({ weekday: "short" }, "weekday"),
  }
}
/** A date written in one of the formats above (used for the examples in Settings). */
export const formatDate = (key, date, timeZone = S.tz) => (DATE_PATTERNS[key] ? DATE_PATTERNS[key](dateParts(date, timeZone)) : null)
let hmFor = new Map(), hmMake = null
const dtfOffset = new Map()
export function setupFormatters() {
  const o = { timeZone: S.tz }
  const p = S.prefs || PREF_DEFAULTS
  const ymd = new Intl.DateTimeFormat("en-CA", { ...o, year: "numeric", month: "2-digit", day: "2-digit" })
  // The clock in the user's style, for the user's time zone or for another place's.
  const mkHm = (timeZone) => p.time === "24h" ? new Intl.DateTimeFormat("en-GB", { timeZone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
    : p.time === "12h" ? new Intl.DateTimeFormat("en-US", { timeZone, hour: "numeric", minute: "2-digit", hour12: true })
    : new Intl.DateTimeFormat(undefined, { timeZone, hour: "numeric", minute: "2-digit" })
  hmFor = new Map()
  hmMake = mkHm
  const hm = mkHm(S.tz)
  const pattern = DATE_PATTERNS[p.date]
  const numeric = (d) => pattern(dateParts(d, S.tz))
  const autoShort = new Intl.DateTimeFormat(undefined, { ...o, month: "short", day: "numeric", year: "numeric" })
  // Whatever the clock style, code that needs the hour and minute of a moment (the replay's scrubber, the
  // density bars) must not read them out of display text: "2:05 PM" is not "14:05".
  const clock = new Intl.DateTimeFormat("en-GB", { ...o, hour: "numeric", minute: "numeric", hourCycle: "h23" })
  const clockUTC = hm.resolvedOptions().hour12 ? new Intl.DateTimeFormat(hm.resolvedOptions().locale, { timeZone: "UTC", hour: "numeric", minute: "2-digit", hour12: true })
    : new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  fmt = {
    hm,
    clock,
    clockUTC,
    ymd,
    dayLong: new Intl.DateTimeFormat(undefined, { weekday: "long", month: "long", day: "numeric", timeZone: "UTC" }),
    month: new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric", timeZone: "UTC" }),
    short: pattern ? { format: numeric } : autoShort,
    full: { format: (d) => `${pattern ? numeric(d) : autoShort.format(d)}, ${hm.format(d)}` },
  }
}
export const hm = (ts) => fmt.hm.format(new Date(ts * 1000))
// "8:50 PM–1:04 PM (+1)": how many days after it started a stretch ends, the way an airline ticket says it.
export function hmSpan(start, end) {
  const off = Math.round((utcDate(ymdOf(new Date(end * 1000))) - utcDate(ymdOf(new Date(start * 1000)))) / 864e5)
  const plus = off > 0 ? ` <small class="day-plus" title="Ends ${off === 1 ? "the next day" : `${off} days later`}">(+${off})</small>` : ""
  return `${hm(start)}–${hm(end)}${plus}`
}
// The loading indicator for a page waiting on its data: pebbles lighting up one after another.
export const loader = (label = "Loading…") =>
  `<div class="mp-loader" role="status" aria-live="polite"><div class="mp-loader__trail" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i></div><p class="mp-loader__label">${esc(label)}</p></div>`
// ---- places in another time zone: what time it was there, and how far ahead or behind
function zoneOffsetMin(zone, ms) {
  try {
    let f = dtfOffset.get(zone)
    if (!f) {
      f = new Intl.DateTimeFormat("en-US", { timeZone: zone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" })
      dtfOffset.set(zone, f)
    }
    const p = Object.fromEntries(f.formatToParts(ms).map((x) => [x.type, Number(x.value)]))
    return Math.round((Date.UTC(p.year, p.month - 1, p.day, p.hour % 24, p.minute, p.second) - Math.floor(ms / 1000) * 1000) / 60000)
  } catch {
    return null
  }
}
const spanText = (min) => { const a = Math.abs(min), h = Math.floor(a / 60), m = a % 60; return [h ? `${h} h` : "", m ? `${m} min` : ""].filter(Boolean).join(" ") }
/**
 * The local time at a place in another zone, for something that happened at unix time `ts`:
 * { text: "7:20 AM", label: "7 h ahead" }, or null when it is the same clock as the user's (or unknown).
 */
export function localNote(ts, zone) {
  if (!zone || zone === S.tz || !hmMake) return null
  const ms = ts * 1000
  const there = zoneOffsetMin(zone, ms), here = zoneOffsetMin(S.tz, ms)
  if (there === null || here === null || there === here) return null
  if (!hmFor.has(zone)) hmFor.set(zone, hmMake(zone))
  const diff = there - here
  return { text: hmFor.get(zone).format(new Date(ms)), label: `${spanText(diff)} ${diff > 0 ? "ahead" : "behind"}`, diff, zone }
}
/** "7:20 AM local · 7 h ahead" as a small chip, or "" (also when the setting is off). */
export function localChip(ts, zone, prefix = "") {
  if (S.prefs?.localTime === false) return ""
  const n = localNote(ts, zone)
  return n ? `<span class="tz-local" title="${esc(zone.replace(/_/g, " "))}">${prefix}${esc(n.text)} local · ${esc(n.label)}</span>` : ""
}

/** Minutes since local midnight (0–1439) of a unix time, in the display time zone. */
export function minutesOfDay(ts) {
  const parts = fmt.clock.formatToParts(new Date(ts * 1000))
  const get = (t) => Number(parts.find((p) => p.type === t)?.value)
  return (get("hour") % 24) * 60 + get("minute")
}
/** A minute of the day (0–1439) written in the user's clock style: "14:05" or "2:05 PM". */
export const clockText = (m) => fmt.clockUTC.format(new Date(Date.UTC(2000, 0, 1, Math.floor(m / 60), m % 60)))
export const ymdOf = (d) => fmt.ymd.format(d)
export const utcDate = (s) => { const [y, m, d] = s.split("-").map(Number); return new Date(Date.UTC(y, m - 1, d)) }
export const addDays = (s, n) => { const d = utcDate(s); d.setUTCDate(d.getUTCDate() + n); return d.toISOString().slice(0, 10) }
export function durShort(sec) {
  sec = Math.max(0, Math.round(sec))
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60)
  if (d && h) return `${d}d ${h}h`
  if (d) return `${d}d`
  if (h) return `${h}h ${m}m`
  return `${m}m`
}
// Chosen in this browser, else what the server works out (Home Assistant's units, or the time zone), else the language.
export const unit = () => S.unit || S.cfg?.distance_unit || (/^en-US/i.test(navigator.language || "") ? "mi" : "km")
export const isMi = () => unit() === "mi"
export const speedUnit = () => (isMi() ? "mph" : "km/h")
export const kmhToUnit = (kmh) => (isMi() ? kmh / 1.609344 : kmh)
// Short lengths (radii, GPS accuracy, altitude, distance to a place): feet or meters.
export const lenUnit = () => (isMi() ? "ft" : "m")
export const lenFromM = (m) => Math.round(isMi() ? m * 3.28084 : m)
export const lenToM = (v) => (isMi() ? v / 3.28084 : v)
export function dist(m) {
  const mi = unit() === "mi"
  const v = mi ? m / 1609.344 : m / 1000
  return `${v.toFixed(v >= 100 ? 0 : 1)} ${mi ? "mi" : "km"}`
}
export function len(m) {
  const ft = m * 3.28084
  if (isMi()) return ft < 1000 ? `${Math.round(ft)} ft` : dist(m)
  return m < 1000 ? `${Math.round(m)} m` : dist(m)
}
export const altitude = (m) => `${lenFromM(m).toLocaleString()} ${lenUnit()}`
export const speed = (kmh) => (unit() === "mi" ? `${(kmh / 1.609344).toFixed(0)} mph` : `${kmh.toFixed(0)} km/h`)
export const toLocalInput = (d) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
export function dayBounds(ymd) {
  const [y, m, d] = ymd.split("-").map(Number)
  return [new Date(y, m - 1, d, 0, 0, 0), new Date(y, m - 1, d, 23, 59, 59)]
}
export const pretty = (s) => s.replace(/^(person|device_tracker)\./, "").replace(/^import:/, "").replace(/_/g, " ")

export function avatar(u, cls = "") {
  if (!u) return `<span class="avatar ${cls}" style="background:#64748b">?</span>`
  const initials = u.name.split(/\s+/).map((p) => p[0]).slice(0, 2).join("").toUpperCase()
  // Their Home Assistant picture when they have one; initials on their color otherwise.
  if (u.picture) return `<span class="avatar avatar--photo ${cls}" style="background-color:${esc(u.color)};background-image:url('${esc(String(u.picture).replace(/[\s'"\\]/g, (c) => "%" + c.charCodeAt(0).toString(16).toUpperCase().padStart(2, "0")))}')" role="img" aria-label="${esc(u.name)}"></span>`
  return `<span class="avatar ${cls}" style="background:${esc(u.color)}">${esc(initials)}</span>`
}

export function haversine(a, b) {
  const R = 6371000, r = Math.PI / 180
  const dLat = (b[1] - a[1]) * r, dLon = (b[2] - a[2]) * r
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a[1] * r) * Math.cos(b[1] * r) * Math.sin(dLon / 2) ** 2
  return 2 * R * Math.asin(Math.min(1, Math.sqrt(h)))
}

// ---------------------------------------------------------------- transport modes
// Same modes as Dawarich's detector. Colors are CSS variables (--mode-*),
// stepped per theme and validated for color-blind separation.
export const MODES = {
  walking: { verb: "walked", label: "Walking", icon: "footprints", mdi: "mdi:walk" },
  running: { verb: "ran", label: "Running", icon: "activity", mdi: "mdi:run" },
  cycling: { verb: "cycled", label: "Cycling", icon: "bike", mdi: "mdi:bike" },
  driving: { verb: "drove", label: "Driving", icon: "car", mdi: "mdi:car" },
  bus: { verb: "took the bus", label: "Bus", icon: "bus", mdi: "mdi:bus" },
  train: { verb: "took the train", label: "Train", icon: "train-front", mdi: "mdi:train" },
  boat: { verb: "sailed", label: "Boat", icon: "ship", mdi: "mdi:ferry" },
  motorcycle: { verb: "rode", label: "Motorcycle", icon: "bike", mdi: "mdi:motorbike" },
  flying: { verb: "flew", label: "Flying", icon: "plane", mdi: "mdi:airplane" },
  stationary: { verb: "waited", label: "Stopped", icon: "timer", mdi: "mdi:timer-sand" },
  unknown: { verb: "traveled", label: "Other", icon: "route", mdi: "mdi:map-marker-path" },
}
export const mode = (m) => MODES[m] || MODES.unknown
export const modeVar = (m) => `var(--mode-${MODES[m] ? m : "unknown"})`
export function modeColor(m) {
  return getComputedStyle(document.documentElement).getPropertyValue(`--mode-${MODES[m] ? m : "unknown"}`).trim() || "#888"
}

const monthName = new Intl.DateTimeFormat(undefined, { month: "long" })
/** Trips (newest first) under their year, and by default under each month of it: the month a trip started in. */
export function groupTrips(trips, by) {
  const sorted = [...trips].sort((x, y) => y.start - x.start)
  if (by === "all") return [{ trips: sorted }]
  const years = []
  for (const t of sorted) {
    const d = new Date(t.start * 1000)
    let y = years.at(-1)
    if (!y || y.year !== d.getFullYear()) years.push((y = { year: d.getFullYear(), title: String(d.getFullYear()), trips: [], months: [] }))
    y.trips.push(t)
    let m = y.months.at(-1)
    if (!m || m.month !== d.getMonth()) y.months.push((m = { month: d.getMonth(), title: monthName.format(d), trips: [] }))
    m.trips.push(t)
  }
  return years
}
