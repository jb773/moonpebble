// Settings, laid out like Dawarich's settings pages (General, Data processing,
// Integrations). What Dawarich has for accounts, e-mail, billing, family and
// photo services is not here; Home Assistant takes the place of Integrations.
import { themeMode, setThemeMode, resolveTheme } from "./theme.js"
import { vehiclesTab, forgetVehicleCaches } from "./vehicles.js"
import { $, $$, api, esc, icon, S, store, storageError, toast, setupFormatters, MODES, DATE_FORMATS, formatDate, len, lenUnit, lenFromM, lenToM, unit, FONTS, applyChrome, isMi, speedUnit } from "./util.js"

const TABS = { general: "General", processing: "Data processing", "home-assistant": "Home Assistant", vehicles: "Vehicles", services: "Services", sensors: "Sensors" }
const ALIASES = { integrations: "home-assistant", ha: "home-assistant" } // where these used to be
let tab = "general"

// Settings → Services shows how address lookups are going, refreshed every few seconds while it is open. One
// timer for the module: a new render, leaving the tab or leaving Settings stops it (the page is only hidden).
let geoTimer = null
const stopGeo = () => { clearInterval(geoTimer); geoTimer = null }
window.addEventListener("hashchange", () => { if (!/^#settings\/services/.test(location.hash)) stopGeo() })

export async function renderSettingsPage(which = tab) {
  stopGeo()
  which = ALIASES[which] || which
  tab = TABS[which] ? which : "general"
  const root = $("#page-settings")
  root.innerHTML = `<div class="data-inner">
    <div class="page-head"><h1>Settings</h1>
      <div class="tabs" role="tablist">${Object.entries(TABS).map(([k, l]) => `<a class="tab${k === tab ? " tab-active" : ""}" role="tab" href="#settings/${k}">${l}</a>`).join("")}</div>
    </div>
    <div id="settings-body"><div class="card"><div class="skeleton"></div></div></div></div>`
  const body = $("#settings-body")
  try {
    if (tab === "general") await general(body)
    else if (tab === "processing") await processing(body)
    else if (tab === "services") await services(body)
    else if (tab === "sensors") await sensors(body)
    else if (tab === "vehicles") { forgetVehicleCaches(); await vehiclesTab(body) }
    else await homeAssistant(body)
  } catch (e) { body.innerHTML = `<div class="card"><p class="text-error">${esc(e.message)}</p></div>` }
}

const section = (iconName, title, inner, cls = "") => `<section class="card settings-card ${cls}"><div class="card-head"><h2>${icon(iconName, "w-5 muted")} ${title}</h2></div>${inner}</section>`
const note = (admin) => (admin ? "" : `<p class="hint">Only Home Assistant administrators can change this.</p>`)

// ---------------------------------------------------------------- general
async function general(body) {
  const admin = S.me?.is_admin
  const p = await api("api/settings/processing")
  const zones = (typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [S.tz]).slice()
  if (!zones.includes("UTC")) zones.unshift("UTC")
  // A day with one-digit month and day, so the padding differences show.
  const sample = new Date(Date.UTC(2026, 0, 5, 14, 5))
  const prefs = S.prefs
  body.innerHTML = `<div class="settings-grid">
  ${section("clock", "Time zone", `
    <p class="hint">All days, timelines and statistics are cut at midnight in this time zone. It applies to everyone.</p>
    <label class="form-row form-row--stack"><span class="label-text">Time zone</span>
      <select class="select" id="g-tz" ${admin ? "" : "disabled"}>
        <option value="">Home Assistant's time zone (${esc(p.effective_timezone)})</option>
        ${zones.map((z) => `<option ${z === p.values.timezone ? "selected" : ""}>${esc(z)}</option>`).join("")}
      </select></label>
    ${note(admin)}
    ${admin ? `<p><button class="btn btn-primary btn-sm" id="g-tz-save">${icon("save", "w-4")} Save time zone</button></p>` : ""}`)}
  ${section("palette", "Appearance", `
    <label class="form-row form-row--stack"><span class="label-text">Theme</span>
      <select class="select" id="g-theme">${[["auto", "Match Home Assistant"], ["light", "Light"], ["dark", "Dark"]].map(([k, l]) => `<option value="${k}" ${themeMode() === k ? "selected" : ""}>${l}</option>`).join("")}</select></label>
    <p class="hint" id="g-theme-note"></p>
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Map follows the theme</span><small>Switch the map between its Light and Dark styles when the theme changes. A Custom or other map style is left alone.</small></span><input type="checkbox" class="toggle toggle-sm" id="g-map-theme" ${prefs.mapTheme !== false ? "checked" : ""}></label>
    <label class="form-row form-row--stack"><span class="label-text">Typeface</span>
      <select class="select" id="g-font">${Object.entries(FONTS).map(([k, f]) => `<option value="${k}" ${prefs.font === k ? "selected" : ""}>${esc(f.label)}</option>`).join("")}</select></label>
    <p class="font-preview" id="g-font-preview">The quick brown fox jumps over the lazy dog.<br>Torstraße 12, Berlin · 2:05 PM · 5.52 mi · 0123456789</p>
    <p class="hint">Remembered by this browser. The fonts are part of Moonpebble, so nothing is loaded from the internet.</p>
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Hide the Moonpebble branding</span><small>No logo, name or version in the page, so it looks like part of Home Assistant. The map's own credit for OpenStreetMap and Protomaps stays: their licenses require it. Applies to everyone.</small></span><input type="checkbox" class="toggle toggle-sm" id="g-debadge" ${S.cfg.debadge ? "checked" : ""} ${admin ? "" : "disabled"}></label>
    ${note(admin)}`)}
  ${section("calendar", "Date and time", `
    <p class="hint">How dates and times are written. This is remembered by this browser.</p>
    <label class="form-row form-row--stack"><span class="label-text">Date format</span>
      <select class="select" id="g-date">${DATE_FORMATS.map(([k, l]) => `<option value="${k}" ${prefs.date === k ? "selected" : ""}>${k === "auto" ? l : `${l}: ${formatDate(k, sample, "UTC")}`}</option>`).join("")}</select></label>
    <label class="form-row form-row--stack"><span class="label-text">Time format</span>
      <select class="select" id="g-time">${[["auto", "Automatic (your browser)"], ["12h", "12-hour (2:05 PM)"], ["24h", "24-hour (14:05)"]].map(([k, l]) => `<option value="${k}" ${prefs.time === k ? "selected" : ""}>${l}</option>`).join("")}</select></label>
    <label class="form-row form-row--stack"><span class="label-text">First day of the week</span>
      <select class="select" id="g-week">${[["monday", "Monday"], ["sunday", "Sunday"]].map(([k, l]) => `<option value="${k}" ${prefs.week === k ? "selected" : ""}>${l}</option>`).join("")}</select></label>
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Local time for places in another time zone</span><small>On the timeline and in map popups, a stop in another time zone also shows what time it was there and how far ahead or behind that is: "7:20 AM local · 7 h ahead". Days still start and end in your own time zone.</small></span><input type="checkbox" class="toggle toggle-sm" id="g-localtime" ${prefs.localTime !== false ? "checked" : ""}></label>
    <p class="hint">Example: <b id="g-example"></b></p>`)}
  ${section("ruler", "Distance", `
    <p class="hint">Used everywhere distances, speeds, radii and altitude are shown, whatever country the data is from. Automatic follows Home Assistant's unit system, or your time zone.</p>
    <div class="radio-row">
      <label><input type="radio" name="g-unit" value="auto" ${!S.unit ? "checked" : ""}> Automatic (now ${S.cfg.distance_unit === "mi" ? "miles" : "kilometers"})</label>
      <label><input type="radio" name="g-unit" value="km" ${S.unit === "km" ? "checked" : ""}> Kilometers</label>
      <label><input type="radio" name="g-unit" value="mi" ${S.unit === "mi" ? "checked" : ""}> Miles</label>
    </div>`)}
  ${section("globe", "Basemap source", `
    <p class="hint">Serve the base map from your own source instead of the default. Accepts Protomaps vector tiles (<code>…/{z}/{x}/{y}.mvt</code>) or raster XYZ tiles (<code>.png</code>, <code>.jpg</code>). Leave empty for the default. Remembered by this browser; the map's style, layers and colors are under Layers on the map.</p>
    <label class="form-row form-row--stack"><span class="label-text">Custom basemap URL</span>
      <input class="input input-sm w-full" id="g-tiles" placeholder="${esc(S.cfg.tile_url)}" value="${esc(S.settings.tiles || "")}"></label>
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Fill gaps with the default basemap</span><small>Areas your source does not cover are drawn from the default tile server.</small></span><input type="checkbox" class="toggle toggle-sm" id="g-fallback" ${S.settings.tilesFallback ? "checked" : ""}></label>`)}
  ${section("toggle-right", "Features", `
    <p class="hint">Turn off what you do not use. Remembered by this browser.</p>
    <label class="toggle-row toggle-row--split"><span><span class="label-text">Trip suggestions</span><small>Offer a trip when you were away from home for a few days.</small></span><input type="checkbox" class="toggle" id="g-trips" ${prefs.trips !== false ? "checked" : ""}></label>`)}
  ${section("info", "About", `
    <dl class="kv">${S.cfg.debadge ? "" : `<dt>Version</dt><dd>${esc(S.cfg.version)}</dd>`}<dt>Addresses</dt><dd>${esc(S.cfg.geocoder)}</dd><dt>Data</dt><dd><a href="#data/imports">Imports</a> · <a href="#data/export">Export and backup</a></dd></dl><p class="hint">Derived from <a href="https://github.com/Freika/dawarich" target="_blank" rel="noopener">Dawarich</a>, AGPL-3.0. The license is in <code>LICENSE</code>.</p>`)}
  ${section("circle-help", "Help", `
    <p class="hint">A short tour of the map, and the keys that move around it.</p>
    <p class="row"><button type="button" class="btn btn-outline btn-sm" id="g-help-start">Getting started</button>
      <button type="button" class="btn btn-outline btn-sm" id="g-help-keys">Keyboard shortcuts</button>
      <a class="btn btn-ghost btn-sm" href="https://github.com/jb773/moonpebble" target="_blank" rel="noopener">Moonpebble on GitHub</a></p>`)}
  </div>`
  $("#g-help-start").onclick = () => $("#getting-started").showModal()
  $("#g-help-keys").onclick = () => $("#keyboard-shortcuts").showModal()
  const example = () => {
    const f = S.prefs
    const date = formatDate(f.date, sample, "UTC")
    const t = f.time === "12h" ? "2:05 PM" : f.time === "24h" ? "14:05" : new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit", timeZone: "UTC" }).format(sample)
    $("#g-example").textContent = `${date || new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeZone: "UTC" }).format(sample)}, ${t}`
  }
  example()
  // Leave unrelated edits (such as a partially typed tile URL) alone.
  const refreshPrefs = () => {
    for (const key of ["date", "time", "week", "font"]) $("#g-" + key).value = S.prefs[key]
    $("#g-trips").checked = S.prefs.trips
    $("#g-map-theme").checked = S.prefs.mapTheme
    $("#g-localtime").checked = S.prefs.localTime
    preview()
    example()
  }
  body.addEventListener("prefs:refresh", refreshPrefs)
  const savePref = (patch) => {
    if (!store.patch("prefs", patch)) {
      storageError()
      refreshPrefs()
      return false
    }
    S.prefs = { ...S.prefs, ...patch }
    setupFormatters()
    if ("week" in patch) document.dispatchEvent(new CustomEvent("week:changed"))
    example()
    toast("Saved", "success")
    return true
  }
  const themeNote = () => {
    const r = resolveTheme()
    $("#g-theme-note").textContent = themeMode() === "auto"
      ? (r.source === "Home Assistant" ? `Following Home Assistant, which is ${r.theme.endsWith("dark") ? "dark" : "light"} right now, and changing with it.` : "Moonpebble can't see Home Assistant's theme from here (it isn't open inside Home Assistant), so it follows your system's light or dark setting.")
      : "The theme stays as you chose it. The sun/moon button in the navbar switches it too."
  }
  themeNote()
  $("#g-theme").onchange = (e) => { if (setThemeMode(e.target.value)) toast("Saved", "success"); else e.target.value = themeMode(); themeNote() }
  $("#g-map-theme").onchange = (e) => { if (savePref({ mapTheme: e.target.checked }) && e.target.checked) document.dispatchEvent(new CustomEvent("theme:resync")) }
  const preview = () => { $("#g-font-preview").style.fontFamily = (FONTS[S.prefs.font] || FONTS.figtree).stack || "" }
  preview()
  $("#g-font").onchange = (e) => { if (savePref({ font: e.target.value })) { applyChrome(); preview() } }
  if (admin) $("#g-debadge").onchange = async (e) => {
    try {
      const app = await api("api/settings/app")
      await api("api/settings/app", { method: "PUT", body: { ...app.values, debadge: e.target.checked } })
      S.cfg = await api("api/config")
      applyChrome()
      toast("Saved", "success")
    } catch (err) { toast(err.message, "error"); e.target.checked = !e.target.checked }
  }
  $("#g-date").onchange = (e) => savePref({ date: e.target.value })
  $("#g-time").onchange = (e) => savePref({ time: e.target.value })
  $("#g-week").onchange = (e) => { savePref({ week: e.target.value }) }
  $("#g-trips").onchange = (e) => savePref({ trips: e.target.checked })
  $("#g-localtime").onchange = (e) => savePref({ localTime: e.target.checked })
  // The map listens for this and reloads its style.
  const basemap = (patch) => { document.dispatchEvent(new CustomEvent("map:basemap", { detail: patch })) }
  $("#g-tiles").onchange = (e) => basemap({ tiles: e.target.value.trim() })
  $("#g-fallback").onchange = (e) => basemap({ tilesFallback: e.target.checked })
  $$("[name=g-unit]").forEach((r) => (r.onchange = (e) => {
    S.unit = e.target.value === "auto" ? null : e.target.value
    const saved = store.set("unit", S.unit)
    document.dispatchEvent(new CustomEvent("unit:changed"))
    if (saved) toast("Saved", "success")
    else storageError()
    renderSettingsPage("general")
  }))
  if (admin) $("#g-tz-save").onclick = async () => {
    try {
      await api("api/settings/processing", { method: "PUT", body: { ...p.values, timezone: $("#g-tz").value } })
      toast("Time zone saved. Reloading…", "success")
      setTimeout(() => location.reload(), 600)
    } catch (e) { toast(e.message, "error") }
  }
}

// ---------------------------------------------------------------- data processing
// o.len: the value is meters in the database, shown in feet or meters.
const field = (key, label, v, o = {}) => {
  if (o.len) { v = lenFromM(v); o = { ...o, min: lenFromM(o.min), max: lenFromM(o.max), unit: lenUnit() } }
  return `<label class="form-control settings-field"><span class="label-text font-medium">${label}</span>
  <span class="row-tight"><input class="input input-sm" type="number" data-k="${key}" ${o.len ? 'data-len="1"' : ""} value="${v}" min="${o.min ?? 0}" max="${o.max ?? 100000}" step="${o.step ?? 1}" style="width:7rem" ${o.disabled ? "disabled" : ""}>${o.unit ? `<span class="muted text-sm">${o.unit}</span>` : ""}</span>
  ${o.hint ? `<small class="muted">${o.hint}</small>` : ""}</label>`
}
const toggle = (key, label, on, hint, dis) => `<label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">${label}</span>${hint ? `<small>${hint}</small>` : ""}</span><input type="checkbox" class="toggle toggle-primary toggle-sm" data-k="${key}" ${on ? "checked" : ""} ${dis ? "disabled" : ""}></label>`

const selectField = (key, label, v, opts, o = {}) => `<label class="form-control settings-field"><span class="label-text font-medium">${label}</span>
  <select class="select select-sm select-bordered" data-k="${key}" style="max-width:20rem" ${o.disabled ? "disabled" : ""}>${opts.map(([val, text]) => `<option value="${esc(val)}" ${val === v ? "selected" : ""}>${esc(text)}</option>`).join("")}</select>
  ${o.hint ? `<small class="muted">${o.hint}</small>` : ""}</label>`

// What the stored speeds turned out to be, so nobody has to guess the unit.
const speedCheckNote = (c) => {
  if (!c.points) return `<p class="hint">No points in the last ${c.days} days to check.</p>`
  const pct = Math.round((c.with_speed / c.points) * 100)
  let unit
  if (!c.with_speed) unit = "None of them carry a speed, so speed is worked out from positions alone."
  else if (c.detected) unit = `Their speed looks like <strong>${esc(c.detected)}</strong> (stored speed ÷ speed from positions ≈ ${c.ratio.toFixed(2)}, over ${c.compared} moving points).`
  else unit = c.compared < 20 ? `Too few moving points with a speed (${c.compared}) to tell the unit yet.` : `The unit is unclear (stored ÷ position speed ≈ ${c.ratio.toFixed(2)}): set it below.`
  return `<p class="hint">Last ${c.days} days: ${c.points} points, ${c.with_speed} with a speed (${pct}%), ${c.with_activity} with a phone activity. ${unit}</p>`
}

async function processing(body) {
  const admin = S.me?.is_admin
  const r = await api("api/settings/processing")
  const v = r.values
  const dis = !admin
  const modeBoxes = r.modes.map((m) => `<label class="cursor-pointer label justify-start gap-2 py-0.5"><input type="checkbox" class="checkbox checkbox-sm" data-mode="${m}" ${v.disabled_transportation_modes.includes(m) ? "" : "checked"} ${dis ? "disabled" : ""}><span class="text-sm">${icon(MODES[m]?.icon || "route", "w-4")} ${esc(MODES[m]?.label || m)}</span></label>`).join("")
  body.innerHTML = `
  <p class="hint settings-intro">How Moonpebble turns your points into visits and trips, which readings it treats as GPS noise, and how long a stay counts toward a city. These apply to everyone and to your whole history; nothing is stored twice, so changes take effect right away.</p>
  ${note(admin)}
  <div class="settings-grid">
  ${section("route", "Track generation", `
    <div class="settings-fields">
      ${field("splitMin", "Time gap between tracks", S.settings.splitMin, { min: 5, max: 1440, unit: "min", hint: "A longer gap in the data starts a new line on the map. Remembered by this browser." })}
    </div>
    ${toggle("splitMidnight", "Split tracks at midnight", S.settings.splitMidnight, "End each line at midnight in your time zone, so no line spans two days. Remembered by this browser.")}`, "local")}
  ${section("map-pin", "Visit detection", `
    <p class="hint">How points are grouped into visits. Home Assistant only reports a position when it changes, so a long stay can be a single point: leave the minimum at 1 unless your points come from a constant tracker.</p>
    <div class="settings-fields">
      ${field("visit_radius_meters", "Visit radius", v.visit_radius_meters, { min: 5, max: 500, len: true, disabled: dis, hint: "Points within this radius count as the same visit." })}
      ${field("visit_min_duration_minutes", "Minimum visit duration", v.visit_min_duration_minutes, { min: 1, max: 240, unit: "min", disabled: dis, hint: "Skip stops shorter than this. Raise it to ignore short drive-through stops." })}
      ${field("visit_min_points", "Minimum points to count as a visit", v.visit_min_points, { min: 1, max: 20, disabled: dis, hint: "Lower: more visits, including brief stops." })}
      ${field("merge_threshold_minutes", "Merge visits closer than", v.merge_threshold_minutes, { min: 0, max: 120, unit: "min", disabled: dis, hint: "Two visits at the same spot with a shorter break become one." })}
    </div>`)}
  ${section("satellite", "GPS noise filtering", `
    ${toggle("gps_filtering_enabled", "GPS noise filtering", v.gps_filtering_enabled, "Hide readings that cannot be a real position, like one point on another continent between two at home. They stay in your data: My data → Points can list them and delete them.", dis)}
    ${toggle("gps_accuracy_filter_enabled", "Hide inaccurate points", v.gps_accuracy_filter_enabled, "Also hide points whose reported accuracy is worse than the threshold below.", dis)}
    <div class="settings-fields">${field("gps_accuracy_threshold", "Accuracy threshold", v.gps_accuracy_threshold, { min: 50, max: 1000, len: true, disabled: dis })}</div>`)}
  ${section("chart-column", "City statistics", `
    <div class="settings-fields">${field("min_minutes_spent_in_city", "Min minutes in city", v.min_minutes_spent_in_city, { min: 0, max: 1440, unit: "min", disabled: dis, hint: "How long you must stay in a city, in a day, for it to count in Stats." })}</div>`)}
  ${section("gauge", "Speed and activity", `
    ${speedCheckNote(r.speed_check)}
    <div class="settings-fields">
      ${selectField("speed_source", "Speed used to tell modes apart", v.speed_source, [["auto", "Automatic: reported speed, checked against positions"], ["reported", "Reported speed whenever there is one"], ["derived", "From positions only, ignore reported speed"]], { disabled: dis, hint: "Home Assistant's companion app reports speed on the phone's device tracker; Moonpebble picks it up for new points. Use positions only if reported speeds look wrong." })}
      ${selectField("speed_unit", "Unit of speeds already stored", v.speed_unit, [["auto", "Detect automatically"], ...r.speed_units.map((u) => [u, u])], { disabled: dis, hint: "Applies to all stored speeds, including imports. Leave on automatic unless the detected unit above is wrong or unclear." })}
      ${selectField("ha_speed_unit", "Unit Home Assistant reports speed in", v.ha_speed_unit, r.speed_units.map((u) => [u, u]), { disabled: dis, hint: "The companion app reports metres per second. Speeds are converted to m/s as they are stored; this only changes new points." })}
    </div>
    ${toggle("use_activity_hints", "Use the phone's activity", v.use_activity_hints, "Walking, cycling or in-vehicle from the phone's activity sensor counts as a clue alongside speed.", dis)}`, "settings-wide")}
  ${section("car", "Transportation mode detection", `
    <p class="hint">Disabled modes won't be guessed for your trips. Modes you correct by hand stay as they are.</p>
    <div class="settings-modes">${modeBoxes}</div>`, "settings-wide")}
  </div>
  <div class="sticky-save"><span class="muted text-sm" id="p-status"></span>
    <button class="btn btn-ghost btn-sm" id="p-reset" ${dis ? "disabled" : ""}>Reset to defaults</button>
    <button class="btn btn-primary btn-sm" id="p-save">${icon("save", "w-4")} Apply settings</button></div>
  <section class="settings-existing"><h2>${icon("refresh-ccw", "w-5 muted")} Existing data</h2>
    <p class="hint">Visits, trips and statistics are worked out from your points whenever they are needed, so settings above apply to the whole history without a rebuild. If something still looks out of date, force a recalculation.</p>
    <button class="btn btn-outline btn-sm" id="p-recalc" ${dis ? "disabled" : ""}>${icon("refresh-ccw", "w-4")} Recalculate everything</button></section>`

  const read = () => {
    const out = { ...v, disabled_transportation_modes: $$("[data-mode]").filter((c) => !c.checked).map((c) => c.dataset.mode) }
    $$("[data-k]").forEach((el) => {
      const k = el.dataset.k
      if (k === "splitMin" || k === "splitMidnight") return
      out[k] = el.tagName === "SELECT" ? el.value : el.type === "checkbox" ? el.checked : el.dataset.len ? Math.round(lenToM(Number(el.value))) : Number(el.value)
    })
    return out
  }
  const savedLocal = () => {
    const sm = Math.min(1440, Math.max(5, Number($("[data-k=splitMin]").value) || 60))
    const mid = $("[data-k=splitMidnight]").checked
    if (sm !== S.settings.splitMin || mid !== !!S.settings.splitMidnight) {
      const patch = {}
      if (sm !== S.settings.splitMin) patch.splitMin = sm
      if (mid !== !!S.settings.splitMidnight) patch.splitMidnight = mid
      if (!store.patch("settings", patch)) return null
      Object.assign(S.settings, patch)
      return true
    }
    return false
  }
  $("#p-save").onclick = async () => {
    const localChanged = savedLocal()
    if (localChanged === null) return storageError()
    if (!admin) return toast(localChanged ? "Saved for this browser" : "Only administrators can change the rest", localChanged ? "success" : "error")
    try {
      await api("api/settings/processing", { method: "PUT", body: read() })
      document.dispatchEvent(new CustomEvent("zones:changed"))
      toast("Settings applied", "success")
      $("#p-status").textContent = "Applied just now"
    } catch (e) { toast(e.message, "error") }
  }
  $("#p-reset").onclick = async () => {
    if (!confirm("Put every data processing setting back to its default?")) return
    try {
      await api("api/settings/processing", { method: "PUT", body: { reset: true } })
      document.dispatchEvent(new CustomEvent("zones:changed"))
      renderSettingsPage("processing")
    } catch (e) { toast(e.message, "error") }
  }
  $("#p-recalc").onclick = async () => {
    try { await api("api/settings/recalculate", { method: "POST" }); document.dispatchEvent(new CustomEvent("zones:changed")); toast("Recalculating. Pages will load a little slower once.", "success") } catch (e) { toast(e.message, "error") }
  }
}

// ---------------------------------------------------------------- Home Assistant
// Everything about the Home Assistant side is on this one page; what each entity and card is lives in the docs.
const groupList = (inUse) => {
  const groups = [...(inUse || [])]
  for (const g of ["Home", "Work", "School", "Family", "Gym"]) if (!groups.some((x) => x.toLowerCase() === g.toLowerCase())) groups.push(g)
  return groups
}
const afterSave = async () => {
  S.cfg = await api("api/config").catch(() => S.cfg)
  document.dispatchEvent(new CustomEvent("zones:changed"))
}

async function homeAssistant(body) {
  const admin = S.me?.is_admin
  const [st, zones, app, persons, inUse, side] = await Promise.all([api("api/ha/status"), api("api/ha/zones").catch(() => []), api("api/settings/app"), api("api/persons").catch(() => []), api("api/groups").catch(() => []), api("api/ha/sidebar").catch(() => ({ supported: false }))])
  const v = app.values
  const up = st.status === "connected"
  const off = st.status === "disabled"
  const dis = admin ? "" : "disabled"
  const known = new Set(persons.map((p) => p.entity))
  const extra = v.tracked_entities.filter((e) => !known.has(e))
  const cards = S.cfg.cards?.status === "installed"
  body.innerHTML = `<div class="settings-grid">
  ${section("house", "Home Assistant", `
    <p class="row-tight"><span class="status-badge ${up ? "status-badge--ok" : off ? "" : "status-badge--warn"}">${up ? "Connected" : off ? "Not configured" : "Disconnected"}</span>
      <span class="muted text-sm">${off ? "To connect, run Moonpebble as the Home Assistant add-on, or, standalone (Docker), set <code>HA_URL</code> and <code>HA_TOKEN</code> (a long-lived access token) and restart it." : `Recording ${(st.tracked || []).length} ${(st.tracked || []).length === 1 ? "person" : "people"} · sensors via ${esc({ integration: "the Moonpebble integration", rest: "REST", off: "nothing" }[st.entities] || st.entities)}`}</span></p>
    ${off ? "" : `<div class="row-tight"><label class="row-tight">Import the last <input class="input input-sm" type="number" id="bf-days" min="1" max="3650" value="10" style="width:5rem"> days of history</label>
      <button class="btn btn-sm" id="bf-go" ${dis}>${icon("history", "w-4")} Import</button></div><p class="muted text-sm" id="bf-result"></p>`}`)}
  ${section("panel-left", "In the sidebar", `
    <p class="hint">The whole app (map, timeline, places, settings) as an entry in Home Assistant's sidebar.</p>
    ${side.supported ? `<p class="row-tight"><span class="status-badge ${side.on ? "status-badge--ok" : "status-badge--warn"}">${side.on ? "In the sidebar" : "Not in the sidebar"}</span>
      <button class="btn btn-sm" id="side-go" ${admin ? "" : "disabled"}>${side.on ? "Remove from the sidebar" : "Show in the sidebar"}</button></p>
      <p class="muted text-sm" id="side-result"></p>` : `<p class="muted text-sm">Available when Moonpebble runs as the Home Assistant add-on.</p>`}`)}
  ${section("layout-dashboard", "On a dashboard", `
    <p class="hint">Cards that show where everyone is at a glance. They link back to the app.</p>
    <p class="row-tight"><span class="status-badge ${cards ? "status-badge--ok" : "status-badge--warn"}">${cards ? "Cards installed" : esc(S.cfg.cards?.status || "Cards not installed")}</span>
      <button class="btn btn-sm" id="dash-go" ${up && admin ? "" : "disabled"}>${icon("map-pinned", "w-4")} Add a Moonpebble dashboard</button></p>
    <p class="muted text-sm" id="dash-result">Or add single cards: <b>Add card → Moonpebble</b> on any dashboard.</p>`)}
  ${section("users", "What to record", `
    <label class="toggle-row toggle-row--split"><span class="label-text font-medium">Publish sensors</span><input type="checkbox" class="toggle toggle-primary toggle-sm" id="a-publish" ${v.publish_sensors ? "checked" : ""} ${dis}></label>
    <p class="hint">People linked under <a href="#data/people">People</a> are always recorded. Check others, or none to record every person.</p>
    <div class="check-list" id="a-tracked">${persons.map((p) => `<label><input type="checkbox" value="${esc(p.entity)}" ${v.tracked_entities.includes(p.entity) ? "checked" : ""} ${dis}> ${esc(p.name)} <small class="muted">${esc(p.entity)}</small></label>`).join("") || '<span class="muted text-sm">No people found in Home Assistant.</span>'}</div>
    <label class="form-row form-row--stack"><span class="label-text">Other devices</span><input class="input input-sm" id="a-devices" placeholder="device_tracker.car, device_tracker.pixel_7" value="${esc(extra.join(", "))}" ${dis}></label>
    ${note(admin)}
    ${admin ? `<p><button class="btn btn-primary btn-sm" id="a-save">${icon("save", "w-4")} Save</button></p>` : ""}`)}
  ${section("map-pin", "Zones", `
    <datalist id="zone-groups">${groupList(inUse).map((g) => `<option value="${esc(g)}">`).join("")}</datalist>
    <p class="hint">Give a zone a group (Home, Work…) to count it with your other places. Switch it off to ignore it: positions are still recorded.</p>
    ${zones.length ? `<ul class="zone-list">${zones.map((z, i) => `<li><div class="toggle-row toggle-row--split"><label for="zone-on-${i}"><span class="label-text">${esc(z.name)}</span><small>${len(z.radius)}</small></label><span class="row-tight"><input class="input input-xs" list="zone-groups" data-zone-group="${esc(z.id)}" value="${esc(z.group || "")}" placeholder="Group" maxlength="40" aria-label="Group for ${esc(z.name)}" style="width:7rem" ${dis}><input type="checkbox" class="toggle toggle-sm" id="zone-on-${i}" data-zone="${esc(z.id)}" ${z.ignored ? "" : "checked"} aria-label="Use the zone ${esc(z.name)}" ${dis}></span></div></li>`).join("")}</ul>` : `<p class="muted">No zones.</p>`}`)}
  </div>`
  const read = () => ({
    ...v,
    publish_sensors: $("#a-publish").checked,
    tracked_entities: [...$$("#a-tracked input:checked").map((c) => c.value), ...$("#a-devices").value.split(/[\s,]+/).filter(Boolean)],
  })
  if (admin) $("#a-save").onclick = async () => {
    try { await api("api/settings/app", { method: "PUT", body: read() }); await afterSave(); toast("Saved", "success") } catch (e) { toast(e.message, "error") }
  }
  const sideGo = $("#side-go")
  if (sideGo) sideGo.onclick = async () => {
    sideGo.disabled = true
    try {
      const r = await api("api/ha/sidebar", { method: "PUT", body: { show: !side.on } })
      toast(r.on ? "Added to the sidebar" : "Removed from the sidebar", "success")
      await renderSettingsPage("home-assistant")
      if (r.on) $("#side-result") && ($("#side-result").innerHTML = `Open it from the sidebar (refresh Home Assistant if it isn't there yet).`)
    } catch (err) { $("#side-result").textContent = "Failed: " + err.message; sideGo.disabled = false }
  }
  const dash = $("#dash-go")
  dash.onclick = async () => {
    dash.disabled = true
    $("#dash-result").textContent = "Adding…"
    try {
      const r = await api("api/ha/dashboard", { method: "POST" })
      $("#dash-result").innerHTML = `Added. <a class="link" href="/${esc(r.path.replace(/^\//, ""))}" target="_top">Open it</a> (refresh Home Assistant if it isn't in the sidebar yet).`
    } catch (err) { $("#dash-result").textContent = "Failed: " + err.message }
    dash.disabled = false
  }
  const go = $("#bf-go")
  if (go) go.onclick = async () => {
    go.disabled = true
    $("#bf-result").textContent = "Fetching from Home Assistant…"
    try {
      const r = await api("api/ha/backfill?days=" + $("#bf-days").value, { method: "POST" })
      $("#bf-result").textContent = `Added ${r.points.toLocaleString()} points.`
      document.dispatchEvent(new CustomEvent("zones:changed"))
    } catch (err) { $("#bf-result").textContent = "Failed: " + err.message }
    go.disabled = false
  }
  $$("[data-zone-group]").forEach((inp) => (inp.onchange = async () => {
    try {
      await api("api/ha/zones/group", { method: "PUT", body: { id: inp.dataset.zoneGroup, group: inp.value.trim() } })
      document.dispatchEvent(new CustomEvent("zones:changed"))
      toast("Saved", "success")
    } catch (e) { toast(e.message, "error") }
  }))
  $$("[data-zone]").forEach((cb) => (cb.onchange = async () => {
    const ids = $$("[data-zone]").filter((x) => !x.checked).map((x) => x.dataset.zone)
    try {
      await api("api/ha/zones/ignored", { method: "PUT", body: { ids } })
      document.dispatchEvent(new CustomEvent("zones:changed"))
      toast("Saved", "success")
    } catch (e) { toast(e.message, "error"); cb.checked = !cb.checked }
  }))
}

// ---------------------------------------------------------------- services
async function services(body) {
  const admin = S.me?.is_admin
  const app = await api("api/settings/app")
  const v = app.values
  const dis = admin ? "" : "disabled"
  body.innerHTML = `<div class="settings-grid">
  ${section("search", "Address lookup", `
    <p class="hint">Names unnamed stops and powers place search. Photon and Nominatim are public services that see the coordinates you look up. Use your own server, or Off, to keep them private.</p>
    <label class="form-row form-row--stack"><span class="label-text">Service</span>
      <select class="select" id="a-geo" ${dis}>${[["photon", "Photon (komoot)"], ["nominatim", "Nominatim (OpenStreetMap)"], ["none", "Off"]].map(([k, l]) => `<option value="${k}" ${v.geocoder === k ? "selected" : ""}>${l}</option>`).join("")}</select></label>
    <label class="form-row form-row--stack"><span class="label-text">Your own server (optional)</span><input class="input" id="a-geo-url" placeholder="http://192.168.1.10:2322" value="${esc(v.geocoder_url)}" ${dis}></label>
    <label class="form-row form-row--stack"><span class="label-text">Language (optional)</span><input class="input" id="a-geo-lang" placeholder="en" maxlength="10" value="${esc(v.geocoder_language)}" style="width:8rem" ${dis}></label>
    <p class="geo-state" id="a-geo-state" role="status"></p>
    <p class="row-tight"><button class="btn btn-sm" id="a-geo-test">${icon("search", "w-4")} Test lookup</button><button class="btn btn-ghost btn-sm" id="a-geo-retry" ${dis}>Try again now</button><span class="muted text-sm" id="a-geo-result"></span></p>`)}
  ${section("globe", "Map and units", `
    <label class="form-row form-row--stack"><span class="label-text">Base map tiles</span><input class="input" id="a-tiles" value="${esc(v.tile_url)}" ${dis}><small class="muted">Protomaps vector or raster tiles. The default for everyone.</small></label>
    <label class="form-row form-row--stack"><span class="label-text">Distance unit</span>
      <select class="select" id="a-unit" style="width:16rem" ${dis}><option value="auto" ${v.distance_unit === "auto" ? "selected" : ""}>Automatic (Home Assistant's)</option><option value="km" ${v.distance_unit === "km" ? "selected" : ""}>Kilometers</option><option value="mi" ${v.distance_unit === "mi" ? "selected" : ""}>Miles</option></select><small class="muted">The default for everyone and the sensors.</small></label>`)}
  ${section("download", "Importing", `
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Skip repeated positions</span><small>When a file has the same position again and again (a tracker that writes every 30 seconds), only the first and last of each still period are kept. Movement is never thinned. The default for the importer and the import folder.</small></span><input type="checkbox" class="toggle toggle-sm" id="a-thin" ${v.thin_imports ? "checked" : ""} ${dis}></label>`)}
  ${section("folder-open", "Folders", `
    <dl class="kv"><dt>Import folder</dt><dd>${S.cfg.watch_dir ? `<code>${esc(S.cfg.watch_dir)}</code>` : '<span class="muted">off</span>'}</dd></dl>
    <label class="toggle-row toggle-row--split"><span><span class="label-text font-medium">Keep a copy as daily files</span><small>One GeoJSON file per person per day${app.export_dir_base ? ` in <code>${esc(app.export_dir_base)}</code>. See <a href="#data/export">Export</a>.` : `. <b>No export folder is set up</b>, so this is off: as the Home Assistant add-on, turn on <b>Keep a copy of your data in the share folder</b> in its Configuration tab; standalone, set <code>EXPORT_DIR</code>.`}</small></span><input type="checkbox" class="toggle toggle-sm" id="a-export" ${v.export_to_share && app.export_dir_base ? "checked" : ""} ${app.export_dir_base && admin ? "" : "disabled"}></label>`)}
  </div>
  <div class="sticky-save"><span class="muted text-sm" id="a-status">${admin ? "" : "Only administrators can change these."}</span>
    <button class="btn btn-ghost btn-sm" id="a-reset" ${dis}>Reset to defaults</button>
    <button class="btn btn-primary btn-sm" id="a-save" ${dis}>${icon("save", "w-4")} Save</button></div>`
  const read = () => ({
    ...v,
    geocoder: $("#a-geo").value, geocoder_url: $("#a-geo-url").value.trim(), geocoder_language: $("#a-geo-lang").value.trim(),
    tile_url: $("#a-tiles").value.trim(), distance_unit: $("#a-unit").value, thin_imports: $("#a-thin").checked,
    // With no export folder the switch is shown off and disabled; keep what is stored rather than overwrite it.
    export_to_share: app.export_dir_base ? $("#a-export").checked : v.export_to_share,
  })
  // How lookups are going, refreshed while this page is open.
  const ago = (ts) => { const m = Math.round((Date.now() / 1000 - ts) / 60); return m < 1 ? "just now" : m < 60 ? `${m} min ago` : `${Math.round(m / 60)} h ago` }
  const paintGeo = async () => {
    const el = $("#a-geo-state")
    if (!el || !el.isConnected || $("#page-settings").hidden) return stopGeo()
    try {
      const g = await api("api/geocode/status")
      if (!el.isConnected) return
      const mins = g.retry_at ? Math.max(1, Math.round((g.retry_at * 1000 - Date.now()) / 60000)) : 0
      const why = /429/.test(g.error || "") ? "the service asked for a pause (rate limit)" : g.error
      el.className = "geo-state geo-state--" + g.state
      el.innerHTML = {
        off: "Address lookup is off.",
        idle: `Working. ${g.done.toLocaleString()} looked up since Moonpebble started${g.last_ok ? `, the last ${ago(g.last_ok)}` : ""}.`,
        working: `Looking up ${g.queued.toLocaleString()} ${g.queued === 1 ? "place" : "places"} now (about one a second). ${g.done.toLocaleString()} done so far.`,
        waiting: `Waiting: ${esc(why || "the service asked for a pause")}. Trying again in about ${mins || 1} min. ${g.queued.toLocaleString()} waiting.`,
        failing: `Not working: ${esc(why || "no answer")}. ${g.failed.toLocaleString()} lookups have failed${mins ? `; the next try is in about ${mins} min` : ""}. Check the service and its address, or use your own server.`,
      }[g.state] || ""
    } catch { el.textContent = "" }
  }
  stopGeo()
  geoTimer = setInterval(paintGeo, 4000)
  paintGeo()
  $("#a-geo-retry").onclick = async () => {
    try { await api("api/geocode/retry", { method: "POST" }); toast("Trying again", "success"); paintGeo() } catch (e) { toast(e.message, "error") }
  }
  $("#a-save").onclick = async () => {
    try { await api("api/settings/app", { method: "PUT", body: read() }); await afterSave(); toast("Saved", "success"); $("#a-status").textContent = "Saved just now"; paintGeo() } catch (e) { toast(e.message, "error") }
  }
  $("#a-reset").onclick = async () => {
    if (!confirm("Put these settings back to their defaults?")) return
    try { await api("api/settings/app", { method: "PUT", body: { reset: true } }); await afterSave(); renderSettingsPage("services") } catch (e) { toast(e.message, "error") }
  }
  $("#a-geo-test").onclick = async () => {
    const out = $("#a-geo-result")
    out.textContent = "Saving and testing…"
    try {
      if (admin) await api("api/settings/app", { method: "PUT", body: read() })
      const r = await api("api/settings/geocoder-test", { method: "POST" })
      out.innerHTML = r.ok ? `<span class="text-success">${icon("check", "w-4")} Works: ${esc(r.label)}</span>` : `<span class="text-error">${esc(r.error)}</span>`
    } catch (e) { out.innerHTML = `<span class="text-error">${esc(e.message)}</span>` }
  }
}

// ---------------------------------------------------------------- sensors
// What each person's phone tells Home Assistant besides its position, live and as a log: for working out
// why a trip got the mode it did.
let sensorView = { user: 0, hours: 24, kinds: { fix: true, speed: true, activity: true, vehicle: true } }

const truncText = (t) => (t.length > 80 ? t.slice(0, 80) + "…" : t)

async function sensors(body) {
  const to = Math.floor(Date.now() / 1000) + 1
  const from = to - sensorView.hours * 3600
  const q = new URLSearchParams({ from, to })
  if (sensorView.user) q.set("user", sensorView.user)
  const r = await api("api/sensors?" + q)
  sensorView.user = r.user
  const now = Date.now() / 1000
  const ago = (ts) => {
    if (!ts) return ""
    const s = Math.max(0, Math.round(now - ts))
    return s < 90 ? `${s} s ago` : s < 5400 ? `${Math.round(s / 60)} min ago` : s < 172800 ? `${Math.round(s / 3600)} h ago` : `${Math.round(s / 86400)} days ago`
  }
  const when = new Intl.DateTimeFormat(undefined, { timeZone: S.tz, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" })
  const t = (ts) => esc(when.format(new Date(ts * 1000)))
  const mps = (v) => (v == null ? "—" : `${(isMi() ? v * 2.236936 : v * 3.6).toFixed(v * 3.6 < 10 ? 1 : 0)} ${speedUnit()} <span class="muted">(${(+v).toFixed(1)} m/s)</span>`)
  const pct = (n, of) => (of ? `${Math.round((n / of) * 100)}%` : "—")
  const unlinkedAct = r.devices.filter((d) => d.kind === "activity" && !d.person)
  const rangeOpts = [[1, "Last hour"], [6, "Last 6 hours"], [24, "Last 24 hours"], [72, "Last 3 days"], [168, "Last 7 days"], [720, "Last 30 days"]]

  const personCard = (u) => {
    const l = u.live
    const warn = []
    let speedLine, actLine
    if (!u.person) speedLine = actLine = `<span class="muted">Not linked to a Home Assistant person</span>`
    else if (!l) speedLine = actLine = `<span class="muted">Nothing heard from this person's phone since Moonpebble started</span>`
    else {
      speedLine = !l.speed_seen ? `<span class="status-badge status-badge--warn">no update yet</span>`
        : l.speed == null ? `<span class="status-badge status-badge--warn">tracker reports no speed</span> <span class="muted">${ago(l.speed_ts)}</span>`
        : `${mps(l.speed)} <span class="muted">· ${ago(l.speed_ts)}</span>`
      actLine = l.activity_seen ? `${esc(l.activity || "unknown")} <span class="muted">· ${ago(l.activity_ts)}</span>`
        : `<span class="status-badge status-badge--warn">no activity sensor</span>`
      if (!l.activity_seen) {
        warn.push(`No <code>${esc(l.activity_sensor)}</code> heard. Turn on <b>Detected activity</b> in the companion app (Settings → Companion app → Manage sensors): "in vehicle" vs "on bicycle" settles exactly the driving-or-cycling question.`)
        if (unlinkedAct.length) warn.push(`Heard instead, linked to nobody: ${unlinkedAct.map((d) => `<code>${esc(d.entity)}</code>`).join(", ")}. An activity sensor is matched to a phone by name, so it has to be called <code>${esc(l.activity_sensor)}</code>.`)
      }
      if (l.speed_seen && l.speed == null) warn.push("The device tracker carries no <code>speed</code> attribute, so every speed is worked out from positions.")
    }
    return section("radio", esc(u.name), `
      <dl class="kv">
        <dt>Person</dt><dd>${u.person ? `<code>${esc(u.person)}</code>` : "—"}</dd>
        <dt>Phone</dt><dd>${l?.tracker ? `<code>${esc(l.tracker)}</code>` : "—"}</dd>
        <dt>Speed now</dt><dd>${speedLine}</dd>
        <dt>Activity now</dt><dd>${actLine}</dd>
        <dt>${esc(rangeOpts.find(([h]) => h === sensorView.hours)?.[1] || "")}</dt><dd>${u.fixes.toLocaleString()} fixes · ${pct(u.with_speed, u.fixes)} with a speed · ${pct(u.with_activity, u.fixes)} with an activity · ${u.speed_events.toLocaleString()} tracker updates · ${u.activity_events.toLocaleString()} activity changes</dd>
      </dl>
      ${warn.map((w) => `<p class="hint">${w}</p>`).join("")}`)
  }

  const detail = (e) => {
    const a = e.attrs || {}
    const bits = []
    if (e.kind === "fix") {
      if (a.speed_age_s != null) bits.push(`speed reading ${a.speed_age_s} s ${a.speed_age_s >= 0 ? "old" : "newer"}`)
      if (a.speed_note) bits.push(esc(a.speed_note))
      if (a.activity_raw !== undefined && a.activity_age_s != null) bits.push(`activity ${esc(a.activity_raw || "unknown")}, ${Math.round(a.activity_age_s / 60)} min old`)
      if (a.activity_note) bits.push(esc(a.activity_note))
      if (a.accuracy != null) bits.push(`±${Math.round(a.accuracy)} m`)
    } else if (e.kind === "speed") {
      if (a.speed !== undefined) bits.push(`raw speed ${esc(a.speed)}`)
      if (a.course !== undefined) bits.push(`course ${esc(a.course)}°`)
      if (a.gps_accuracy !== undefined) bits.push(`±${esc(a.gps_accuracy)} m`)
      if (a.source_type) bits.push(esc(a.source_type))
      if (a.battery_level !== undefined) bits.push(`battery ${esc(a.battery_level)}%`)
    } else {
      for (const [k, v] of Object.entries(a)) if (!/^(friendly_name|icon)$/.test(k)) bits.push(`${esc(k)} ${esc(typeof v === "object" ? JSON.stringify(v) : v)}`)
    }
    return bits.join(" · ")
  }
  const value = (e) => (e.kind === "activity" || e.kind === "vehicle" ? esc(truncText(e.text || "—")) : e.kind === "fix" ? `${mps(e.value)}${e.text ? ` · ${esc(e.text)}` : ""}` : mps(e.value))
  const kindLabel = { fix: "Fix stored", speed: "Tracker update", activity: "Activity", vehicle: "Vehicle signal" }
  const shown = r.events.filter((e) => sensorView.kinds[e.kind]).reverse()
  const logQ = new URLSearchParams({ from: r.from, to: r.to, user: r.user })

  body.innerHTML = `
  <p class="hint settings-intro">What each person's phone reports to Home Assistant besides its position: the speed on its device tracker and its activity sensor, as it arrives, and what each stored fix ended up carrying. Kept for ${r.settings.keep_days} days, and included in the GeoJSON export. Speed is used ${esc({ auto: "when it agrees with the positions", reported: "whenever there is one", derived: "never (positions only)" }[r.settings.speed_source] || r.settings.speed_source)}; a reading counts for a fix up to ${r.settings.speed_max_age_s} s old. The phone's activity is ${r.settings.use_activity_hints ? `used, up to ${Math.round(r.settings.activity_max_age_s / 60)} min old` : "<b>not used</b> (Data processing → Speed and activity)"}.</p>
  <div class="row-tight" style="margin-bottom:1rem">
    <select class="select select-sm select-bordered" id="sn-range" aria-label="Period to show">${rangeOpts.map(([h, l]) => `<option value="${h}" ${h === sensorView.hours ? "selected" : ""}>${l}</option>`).join("")}</select>
    <button class="btn btn-sm" id="sn-refresh">${icon("refresh-ccw", "w-4")} Refresh</button>
  </div>
  <div class="settings-grid">
    ${r.users.length ? r.users.map(personCard).join("") : section("radio", "No people yet", `<p class="hint">Link a Home Assistant person under My data → People.</p>`)}
    ${section("activity", "Log", `
      <div class="row-tight">
        <select class="select select-sm select-bordered" id="sn-user" aria-label="Whose log">${r.users.map((u) => `<option value="${u.user_id}" ${u.user_id === r.user ? "selected" : ""}>${esc(u.name)}</option>`).join("")}</select>
        ${Object.entries(kindLabel).map(([k, l]) => `<label class="label cursor-pointer gap-1 py-0"><input type="checkbox" class="checkbox checkbox-sm" data-sn-kind="${k}" ${sensorView.kinds[k] ? "checked" : ""}><span class="text-sm">${l}</span></label>`).join("")}
        <a class="btn btn-sm btn-ghost" href="api/sensors/log.json?${logQ}" download="moonpebble-sensors.json">${icon("download", "w-4")} Download</a>
      </div>
      ${r.events.length >= 1000 ? `<p class="hint">Showing the newest 1,000 entries; the download has them all.</p>` : ""}
      ${shown.length ? `<div class="table-wrap"><table class="table table-sm sensor-log"><thead><tr><th>Time</th><th>What</th><th>Value</th><th>Details</th></tr></thead><tbody>
        ${shown.map((e) => `<tr class="sensor-log--${e.kind}"><td class="whitespace-nowrap">${t(e.ts)}</td><td class="whitespace-nowrap">${kindLabel[e.kind] || esc(e.kind)}${e.kind !== "fix" ? `<br><small class="muted">${esc(e.entity)}</small>` : ""}</td><td class="whitespace-nowrap">${value(e)}</td><td class="text-sm">${detail(e)}</td></tr>`).join("")}
      </tbody></table></div>` : `<p class="hint">Nothing logged for ${esc(r.users.find((u) => u.user_id === r.user)?.name || "this person")} in this period. Logging began with this version of Moonpebble: new fixes and phone sensor updates show up here as they arrive.</p>`}`, "settings-wide")}
    ${section("radio", "Every phone sensor heard", `
      <p class="hint">Since Moonpebble last started, linked to a person or not. A sensor linked to nobody is ignored.</p>
      ${r.devices.length ? `<div class="table-wrap"><table class="table table-sm"><thead><tr><th>Entity</th><th>Kind</th><th>Person</th><th>Last value</th><th>When</th></tr></thead><tbody>
        ${r.devices.map((d) => `<tr><td><code>${esc(d.entity)}</code></td><td>${d.kind === "speed" ? "Device tracker" : "Activity"}</td><td>${d.person ? esc(d.person) : `<span class="muted">nobody</span>`}</td><td>${d.kind === "speed" ? mps(d.value) : esc(d.text || "unknown")}</td><td class="whitespace-nowrap">${ago(d.ts)}</td></tr>`).join("")}
      </tbody></table></div>` : `<p class="hint">None yet${S.cfg?.ha === false ? "" : ": they appear as the phones report"}.</p>`}`, "settings-wide")}
  </div>`

  const rerender = () => sensors(body).catch((e) => toast(e.message, "error"))
  $("#sn-range").onchange = (e) => { sensorView.hours = Number(e.target.value); rerender() }
  $("#sn-refresh").onclick = rerender
  if ($("#sn-user")) $("#sn-user").onchange = (e) => { sensorView.user = Number(e.target.value); rerender() }
  $$("[data-sn-kind]").forEach((c) => (c.onchange = () => { sensorView.kinds[c.dataset.snKind] = c.checked; rerender() }))
}
