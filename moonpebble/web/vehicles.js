// Settings → Vehicles: the household's vehicles, and which Home Assistant signal means which one for whom
// (vehicles.go). Moonpebble decides nothing here: the person setting it up picks the entity, the value that
// means "in this vehicle", and what that does to a journey.
import { $, $$, api, esc, icon, S, toast, MODES, isMi, speedUnit, dist, durShort, currentUser, ymdOf, hmSpan, fmt } from "./util.js"

// Starting points only: picking a kind fills in a mode, an icon and a speed limit the user has not set
// themselves. Every one of them stays editable.
const KINDS = {
  car: { label: "Car", mode: "driving", icon: "mdi:car" },
  suv: { label: "SUV", mode: "driving", icon: "mdi:car-estate" },
  truck: { label: "Pickup or truck", mode: "driving", icon: "mdi:truck" },
  van: { label: "Van", mode: "driving", icon: "mdi:van-utility" },
  rv: { label: "RV or camper", mode: "driving", icon: "mdi:rv-truck" },
  motorcycle: { label: "Motorcycle", mode: "motorcycle", icon: "mdi:motorbike" },
  scooter: { label: "Moped or scooter", mode: "motorcycle", icon: "mdi:moped" },
  bicycle: { label: "Bicycle", mode: "cycling", icon: "mdi:bicycle" },
  ebike: { label: "E-bike or e-scooter", mode: "cycling", icon: "mdi:bicycle-electric" },
  boat: { label: "Boat", mode: "boat", icon: "mdi:sail-boat" },
  other: { label: "Something else", mode: "", icon: "mdi:map-marker-path" },
}
const INFLUENCE = {
  set: "Decides the mode: moving while connected counts as this mode",
  prefer: "Leans toward this mode: the speed can still overrule it",
  label: "Only labels the journey: the mode is left to detection",
}
const MATCH = { equals: "is", contains: "contains", regex: "matches the pattern", on: "is on (or not empty)" }
const ROLE = { "": "Either seat", driver: "Driver", passenger: "Passenger" }
const USUALLY = { either: "No preference", drives: "Usually the driver", rides: "Usually a passenger" }
const COMPANY = { any: "in it, alone or not", alone: "alone in it", together: "in it with someone else", with: "in it with …", without: "in it without …" }
const SIGNAL = { any: "any connection", strong: "the strong connection (Android Auto, CarPlay)", weak: "not the strong connection" }
const SEAT_RESULT = { driver: "the driver", passenger: "a passenger", unknown: "not known (stop guessing)" }
const DAY_LETTERS = ["S", "M", "T", "W", "T", "F", "S"]
const DAY_NAMES = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
// How long a stationary connection must hold before it counts as being in the vehicle. Moving always counts.
const CONFIRM = [[0, "As soon as it connects"], [60, "Once moving, or after 1 minute connected"], [180, "Once moving, or after 3 minutes connected"], [300, "Once moving, or after 5 minutes connected"], [900, "Once moving, or after 15 minutes connected"], [-1, "Only once it is moving"]]
const confirmChoices = (cur) => (CONFIRM.some(([n]) => n === cur) || cur == null ? CONFIRM : [...CONFIRM, [cur, `Once moving, or after ${Math.round(cur / 60)} minutes connected`]].sort((x, y) => (x[0] < 0 ? 1e9 : x[0]) - (y[0] < 0 ? 1e9 : y[0])))
const minToTime = (m) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`
const timeToMin = (t) => { const [h, m] = String(t || "").split(":").map(Number); return Number.isFinite(h) && Number.isFinite(m) ? h * 60 + m : null }
const blankSeatRule = (over = {}) => ({ id: 0, user_id: 0, company: "any", with_user: 0, signal: "any", days: [], from_min: 0, to_min: 0, seat: "driver", ...over })

const kmhToShown = (k) => (k ? Math.round(isMi() ? k / 1.609344 : k) : "")
const shownToKmh = (v) => (v === "" || v == null || Number(v) <= 0 ? 0 : isMi() ? Number(v) * 1.609344 : Number(v))
const kindLabel = (k) => KINDS[k]?.label || k || ""
const modeLabel = (m) => (m ? MODES[m]?.label || m : "No mode")
const when = () => new Intl.DateTimeFormat(undefined, { timeZone: S.tz, month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })

const blankRule = (people) => ({ id: 0, user_id: people[0]?.id || 0, entity: "", attribute: "", match: "equals", value: "", strong: false, role: "", lag_s: null, grace_s: null, ignore_zones: [], enabled: true })
const blankVehicle = (people) => ({ id: 0, name: "", kind: "car", mode: "driving", influence: "set", make: "", model: "", year: 0, color: "", display: "", icon: "mdi:car", max_kmh: 0, archived: false, ha_device: true, ha_events: true, confirm_s: 180, no_seat_guess: false, usual_first: false, seat_rules: [], people: [], rules: [] })
const KIND_ICON = { car: "car", suv: "car", truck: "car", van: "car", rv: "car", motorcycle: "bike", scooter: "bike", bicycle: "bike", ebike: "bike", boat: "sailboat", other: "route" }
const kindIcon = (k, cls = "w-5") => icon(KIND_ICON[k] || "car", cls)
const opts = (pairs, cur) => pairs.map(([v, t]) => `<option value="${esc(v)}" ${String(v) === String(cur) ? "selected" : ""}>${esc(t)}</option>`).join("")
const personName = (id) => vs.data.people.find((p) => p.id === id)?.name || ""
const nameList = (names) => (names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`)

let vs = { data: null, body: null, draft: null, dlg: null, tab: "vehicle", entities: {}, values: {} }

export async function vehiclesTab(body) {
  vs.body = body
  vs.data = await api("api/vehicles")
  render(body)
}

// ---------------------------------------------------------------- the list: one calm card per vehicle

function render(body) {
  const d = vs.data
  body.innerHTML = `
  <div class="veh-head">
    <div><h2 class="veh-head__t">Vehicles</h2>
      <p class="hint">Moonpebble watches Home Assistant for a sign that you are in one (a phone's Bluetooth, the Wi-Fi that Android Auto or CarPlay uses),
      then tags your journeys with it and tells Home Assistant who is in which. It reaches back over the last ${d.history_days} days too.</p></div>
    ${d.admin && d.vehicles.length ? `<button class="btn btn-primary btn-sm" id="veh-add">${icon("plus", "w-4")} Add a vehicle</button>` : ""}
  </div>
  ${d.ha ? "" : `<p class="hint">Home Assistant is not connected, so there are no signals to read. Vehicles can still be set up.</p>`}
  ${d.admin ? "" : `<p class="hint">Only Home Assistant administrators can change vehicles.</p>`}
  ${d.vehicles.length ? `<div class="veh-list">${d.vehicles.map(card).join("")}</div>` : `<div class="veh-hero">
      <span class="veh-avatar veh-avatar--lg">${icon("car", "w-8")}</span>
      <h3>No vehicles yet</h3>
      <p class="hint">Add your car, motorcycle or bike, then pick the signal that says you are in it.</p>
      ${d.admin ? `<button class="btn btn-primary btn-sm" id="veh-add">${icon("plus", "w-4")} Add a vehicle</button>` : ""}</div>`}`
  wire(body)
}

function card(v) {
  const admin = vs.data.admin
  const sub = [kindLabel(v.kind), [v.year || "", v.make, v.model].filter(Boolean).join(" "), v.color].filter(Boolean).join(" · ")
  const phones = [...new Set(v.rules.filter((r) => r.enabled).map((r) => personName(r.user_id)).filter(Boolean))]
  const detected = !v.rules.length ? `<span class="warn">No phone signals configured</span>`
    : phones.length && phones.length <= 2 ? `Detected by ${esc(nameList(phones))}'s ${phones.length > 1 ? "phones" : "phone"}`
    : `Detected by ${v.rules.length} signal${v.rules.length === 1 ? "" : "s"}`
  const usual = (v.people || []).filter((p) => p.role === "drives").map((p) => personName(p.user_id)).filter(Boolean)
  const nr = (v.seat_rules || []).length
  const driver = nr ? `Driver set by ${nr} rule${nr === 1 ? "" : "s"}` : usual.length ? `${esc(nameList(usual))} usually drives` : v.no_seat_guess ? "Driver never guessed" : "Driver guessed from phones"
  const ha = v.archived ? "Nothing sent: archived" : v.ha_device || v.ha_events ? `Home Assistant ${[v.ha_device ? "device" : "", v.ha_events ? "events" : ""].filter(Boolean).join(" and ")}` : "Not sent to Home Assistant"
  const slug = v.slug || v.id
  const menu = !admin && !S.userId ? "" : `<details class="dropdown dropdown-end">
      <summary class="btn btn-ghost btn-sm btn-circle" aria-label="More about ${esc(v.name)}">${icon("ellipsis-vertical", "w-4")}</summary>
      <ul class="dropdown-content menu veh-menu">
        ${S.userId ? `<li class="menu-title">Mileage log (CSV)</li>
        <li><a href="${esc(mileageUrl(v.id))}" download="moonpebble-mileage-${esc(slug)}.csv">${icon("download", "w-4")} All journeys</a></li>
        <li><a href="${esc(mileageUrl(v.id, "&seat=driver"))}" download="moonpebble-mileage-${esc(slug)}-driver.csv">${icon("download", "w-4")} Only the ones I drove</a></li>` : ""}
        ${admin ? `<li class="veh-menu__danger"><button type="button" data-veh-del="${v.id}">${icon("trash-2", "w-4")} Delete…</button></li>` : ""}
      </ul></details>`
  return `<article class="vcard${v.archived ? " vcard--off" : ""}" data-vid="${v.id}">
    <header class="vcard__head"><span class="veh-avatar">${kindIcon(v.kind)}</span>
      <div class="vcard__title"><h3>${esc(v.display_text || v.name)}</h3>${sub ? `<p class="hint">${esc(sub)}</p>` : ""}</div>${menu}</header>
    <p class="vcard__status${v.now.length ? " on" : ""}"><span class="dot"></span>${v.archived ? "Archived" : v.now.length ? `${esc(nameList(v.now))} in it now` : "Not in use"}</p>
    <ul class="vcard__facts">
      <li>${icon("radio", "w-4")}<span>${detected}</span></li>
      <li>${icon("users", "w-4")}<span>${driver}</span></li>
      <li>${icon("house", "w-4")}<span>${esc(ha)}</span></li>
    </ul>
    <footer class="vcard__foot">
      ${S.userId ? `<button class="btn btn-sm" data-veh-stats="${v.id}">${icon("chart-column", "w-4")} View stats</button>` : ""}
      ${admin ? `<button class="btn btn-sm" data-veh-edit="${v.id}">${icon("square-pen", "w-4")} Edit</button>` : ""}
    </footer>
  </article>`
}

function wire(body) {
  $$("[data-veh-stats]", body).forEach((button) => {
    button.onclick = () => {
      const v = vs.data.vehicles.find((x) => x.id === Number(button.dataset.vehStats))
      showVehicleStats(v.id, v.display_text || v.name)
    }
  })
  $$("#veh-add").forEach((b) => (b.onclick = () => startEdit(null)))
  $$("[data-veh-edit]").forEach((b) => (b.onclick = () => startEdit(vs.data.vehicles.find((x) => x.id === Number(b.dataset.vehEdit)))))
  $$("[data-veh-del]").forEach((b) => (b.onclick = async () => {
    b.closest("details").open = false
    const v = vs.data.vehicles.find((x) => x.id === Number(b.dataset.vehDel))
    if (!confirm(`Delete ${v.name}? Its journeys keep their mode but lose the vehicle, and its stored signals go too.`)) return
    try { await api(`api/vehicles/${v.id}`, { method: "DELETE" }); toast(`${v.name} deleted`); await vehiclesTab(body) } catch (e) { toast(e.message, "error") }
  }))
}

// ---------------------------------------------------------------- dialogs

// A native dialog on the page, removed when it closes. Dialogs open on top of each other: the vehicle's, then one for a signal or a rule.
function openDialog() {
  const el = document.createElement("dialog")
  el.className = "modal veh-dialog"
  document.body.appendChild(el)
  el.addEventListener("close", () => el.remove())
  el.addEventListener("click", (e) => { if (e.target.closest('[data-act="close"]')) el.close() })
  return el
}
const shell = ({ title, lead = "", avatar = "", tabs = "", body, foot, sm = false }) => `<div class="modal-box veh-box${sm ? " veh-box--sm" : ""}">
  <div class="veh-box__head">${avatar ? `<span class="veh-avatar">${avatar}</span>` : ""}
    <div class="veh-box__title"><h3 class="modal-title">${esc(title)}</h3>${lead ? `<p class="hint">${esc(lead)}</p>` : ""}</div>
    <button type="button" class="btn btn-ghost btn-sm btn-circle" data-act="close" aria-label="Close">${icon("x", "w-4")}</button></div>
  ${tabs}
  <div class="veh-pane">${body}</div>
  <p class="veh-err" role="alert" hidden></p>
  <div class="modal-action veh-foot">${foot}</div></div>`
const dlgError = (el, msg) => { const p = el.querySelector(".veh-err"); p.textContent = msg; p.hidden = !msg }
const paneScroll = (el, fn) => { const y = el.querySelector(".veh-pane")?.scrollTop || 0; fn(); const p = el.querySelector(".veh-pane"); if (p) p.scrollTop = y }

export async function renderVehicleStats(body, live) {
  const user = currentUser()
  if (!user) {
    body.innerHTML = '<div class="card">Select a person to see their mileage.</div>'
    return
  }
  const { vehicles } = await api("api/vehicles")
  if (!live()) return
  const choices = vehicles.map((v) => [v.id, (v.display_text || v.name) + (v.archived ? " (archived)" : "")])
  choices.push(["other", "Other vehicles"])
  body.innerHTML = `<div class="card mileage-page">
    <div class="mileage-heading"><span class="veh-avatar">${icon("car", "w-5")}</span>
      <div><h2>Mileage for ${esc(user.name)}</h2><a class="link text-sm" href="#settings/vehicles">Manage vehicles</a></div>
    </div><div class="mileage-report"></div></div>`
  mileageReport($(".mileage-report", body), user, choices[0][0], null, choices)
}

export function showVehicleStats(vehicle, name, year) {
  const user = currentUser()
  if (!user) return
  const el = openDialog()
  el.innerHTML = shell({
    title: name, avatar: icon("car", "w-5"), lead: `Mileage for ${user.name}`,
    body: '<div class="mileage-report"></div>',
    foot: '<button class="btn btn-sm" data-act="close">Done</button>',
  })
  el.showModal()
  mileageReport($(".mileage-report", el), user, vehicle, year)
}

// Read a year once, then filter and page the mileage log locally.
function mileageReport(el, user, vehicle, year, choices) {
  const latest = ymdOf(user.last ? new Date(user.last * 1000) : new Date()).slice(0, 4)
  el.innerHTML = `<div class="mileage-controls">
      ${choices ? `<label class="mileage-vehicle">Vehicle<select class="select select-bordered select-sm" data-car>${opts(choices, vehicle)}</select></label>` : ""}
      <label>Year <input class="input input-bordered input-sm" type="number" min="1971" max="9999" required value="${year || latest}"></label>
      <label>Seat <select class="select select-bordered select-sm" data-seat><option value="">All seats</option><option value="driver">Driver</option><option value="passenger">Passenger</option></select></label>
      <a class="btn btn-sm btn-ghost" download="moonpebble-mileage.csv">${icon("download", "w-4")} CSV</a>
      </div><div class="mileage-results" aria-live="polite"></div>`
  const yearInput = $("input", el), seat = $("[data-seat]", el), results = $(".mileage-results", el)
  const download = $("a[download]", el)
  const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
  let rows = [], month = -1, controller
  const sum = (list) => list.reduce((n, r) => n + r.distance_m, 0)
  function draw() {
    const y = Number(yearInput.value)
    const all = rows.filter((r) => !seat.value || r.seat === seat.value)
    const totals = months.map(() => 0)
    for (const r of all) totals[r.month] += r.distance_m
    const max = Math.max(1, ...totals)
    const list = month < 0 ? all : all.filter((r) => r.month === month)
    const days = new Set(list.map((r) => r.day)).size
    const distance = sum(list)
    const seconds = list.reduce((s, r) => s + r.end - r.start, 0)
    const start = month < 0 ? 0 : month, end = month < 0 ? 12 : month + 1
    const date = (m, d) => new Date(Date.UTC(y, m, d)).toISOString().slice(0, 10)
    download.href = mileageUrl(vehicle, `&from=${date(start, 1)}&to=${date(end, 0)}&seat=${seat.value}`, user.id)
    download.hidden = !list.length
    const period = month < 0 ? String(y) : fmt.month.format(new Date(Date.UTC(y, month, 1)))
    const metric = (label, value, detail) => `<div><span>${label}</span><b>${value}</b><small>${detail}</small></div>`
    const longest = list.reduce((n, r) => Math.max(n, r.distance_m), 0)
    results.innerHTML = `<div class="mileage-overview">
      <header><h3>${esc(period)}</h3>
        <button class="btn btn-xs" aria-pressed="${month < 0}" data-month="-1">Full year · ${dist(sum(all))}</button>
      </header>
      <div class="mileage-months" role="group" aria-label="Distance by month">
        ${months.map((m, i) => `<button data-month="${i}" aria-pressed="${month === i}" title="${m} · ${dist(totals[i])}" aria-label="${m} · ${dist(totals[i])}">
          <span><i style="height:${100 * totals[i] / max}%"></i></span>${m}</button>`).join("")}
      </div>
      <div class="mileage-metrics">
        ${metric("Distance", dist(distance), `${dist(longest)} longest leg`)}
        ${metric("Travel time", durShort(seconds), `${days} active ${days === 1 ? "day" : "days"}`)}
        ${metric("Journey legs", list.length, list.length ? `${dist(distance / list.length)} average` : "—")}
      </div></div>
      ${list.length ? `<section class="mileage-history"><h3>Journey log</h3><div class="mileage-log"></div></section>` :
        `<p class="muted text-sm">No matching journeys in ${esc(period)}. Try another year, month or seat.</p>`}`
    $$("[data-month]", results).forEach((b) => {
      b.onclick = () => { month = Number(b.dataset.month); draw(); $(`[data-month="${month}"]`, results).focus() }
    })
    if (!list.length) return
    const log = $(".mileage-log", results)
    function more(offset) {
      const batch = list.slice(offset, offset + 30)
      log.insertAdjacentHTML("beforeend", batch.map((r) => `<a href="#map/day/${r.day}" data-act="close">
        <span class="mileage-route"><b>${esc(r.from || "Unknown start")} ${icon("arrow-right", "w-3")} ${esc(r.to || "Unknown end")}</b>
        <small>${esc(fmt.short.format(new Date(r.start * 1000)))} · ${hmSpan(r.start, r.end)}</small>${r.ride_along ? `<small class="mileage-shared">${icon("users", "w-3")} Likely shared ride</small>` : ""}</span>
        <span class="mileage-amount"><b>${dist(r.distance_m)}</b><small>${durShort(r.end - r.start)} · ${esc(r.seat && ROLE[r.seat] || "Seat unknown")}</small></span>
        ${icon("chevron-right", "w-4")}</a>`).join(""))
      if (offset + batch.length < list.length) {
        const button = document.createElement("button")
        button.className = "btn btn-sm"
        button.textContent = "Show more"
        button.onclick = () => { button.remove(); more(offset + batch.length) }
        log.append(button)
      }
    }
    more(0)
  }
  async function load() {
    controller?.abort()
    download.hidden = true
    seat.disabled = true
    results.textContent = ""
    if (!yearInput.reportValidity()) return
    controller = new AbortController()
    const { signal } = controller
    results.textContent = "Loading mileage…"
    try {
      const query = new URLSearchParams({ user: user.id, vehicle, year: yearInput.value, tz: S.tz })
      const data = await api("api/mileage?" + query, { signal })
      if (signal.aborted || !el.isConnected) return
      rows = data.reverse().map((r) => {
        const day = ymdOf(new Date(r.start * 1000))
        return { ...r, day, month: Number(day.slice(5, 7)) - 1 }
      })
      seat.disabled = false
      draw()
    } catch (err) { if (!signal.aborted) results.textContent = err.message }
  }
  seat.onchange = draw
  yearInput.onchange = load
  if (choices) $("[data-car]", el).onchange = (event) => {
    vehicle = event.target.value
    month = -1
    load()
  }
  el.closest("dialog")?.addEventListener("close", () => controller?.abort())
  load()
}

// ---------------------------------------------------------------- the vehicle's dialog

const TABS = [["vehicle", "Vehicle", "car"], ["detection", "Detection", "radio"], ["drivers", "Drivers", "users"], ["ha", "Home Assistant", "house"]]

function startEdit(v) {
  vs.draft = v ? { ...JSON.parse(JSON.stringify(v)), _modeSet: true, _iconSet: true } : blankVehicle(vs.data.people)
  vs.draft.seat_rules = vs.draft.seat_rules || []
  vs.draft.people = vs.draft.people || []
  for (const r of vs.draft.rules) r.ignore_zones = r.ignore_zones || []
  vs.tab = "vehicle"
  const el = openDialog()
  vs.dlg = el
  el.addEventListener("close", () => { if (vs.dlg === el) { vs.dlg = null; vs.draft = null } })
  paint()
  wireEditor(el)
  el.showModal()
  el.querySelector('[data-f="name"]')?.focus()
  primeEntities()
}

function paint() {
  const el = vs.dlg
  if (!el) return
  const v = vs.draft
  const tabs = `<div class="tabs veh-tabs" role="tablist">${TABS.map(([k, label, ic]) => {
    const n = k === "detection" ? v.rules.length : k === "drivers" ? v.seat_rules.length : 0
    return `<button type="button" role="tab" class="tab${k === vs.tab ? " tab-active" : ""}" data-act="tab" data-tab="${k}" aria-selected="${k === vs.tab}">${icon(ic, "w-4")} ${label}${n ? ` <span class="veh-count">${n}</span>` : ""}</button>`
  }).join("")}</div>`
  paneScroll(el, () => {
    el.innerHTML = shell({
      title: v.id ? preview(v) : "New vehicle", avatar: kindIcon(v.kind), tabs,
      lead: v.id ? [kindLabel(v.kind), v.archived ? "archived" : ""].filter(Boolean).join(" · ") : "Start with its name; the rest can wait.",
      body: [["vehicle", vehiclePane], ["detection", detectionPane], ["drivers", driversPane], ["ha", haPane]].map(([k, fn]) => `<div data-pane="${k}" ${k === vs.tab ? "" : "hidden"}>${fn(v)}</div>`).join(""),
      foot: `<button type="button" class="btn btn-ghost btn-sm" data-act="close">Cancel</button><button type="button" class="btn btn-primary btn-sm" data-act="save">${icon("save", "w-4")} Save</button>`,
    })
  })
}

const field = (label, input, hint = "", cls = "") => `<label class="form-control settings-field ${cls}"><span class="label-text font-medium">${label}</span>${input}${hint ? `<small class="muted">${hint}</small>` : ""}</label>`
const toggle = (k, on, title, sub = "") => `<label class="veh-toggle"><input type="checkbox" class="checkbox checkbox-sm" data-f="${k}" ${on ? "checked" : ""}><span><b>${title}</b>${sub ? `<small>${sub}</small>` : ""}</span></label>`

function vehiclePane(v) {
  return `<div class="veh-form">
    ${field("Name", `<input class="input input-sm" data-f="name" value="${esc(v.name)}" placeholder="Highlander" maxlength="80">`)}
    ${field("Kind", `<select class="select select-sm select-bordered" data-f="kind">${opts([...Object.entries(KINDS).map(([k, x]) => [k, x.label]), ...(KINDS[v.kind] || !v.kind ? [] : [[v.kind, v.kind]])], v.kind)}</select>`)}
    ${field("Make", `<input class="input input-sm" data-f="make" value="${esc(v.make)}" placeholder="Toyota">`)}
    ${field("Model", `<input class="input input-sm" data-f="model" value="${esc(v.model)}" placeholder="Highlander">`)}
    ${field("Year", `<input class="input input-sm" type="number" min="0" max="3000" data-f="year" value="${v.year || ""}" placeholder="2021">`)}
    ${field("Color", `<input class="input input-sm" data-f="color" value="${esc(v.color)}" placeholder="Silver">`)}
  </div>
  <details class="veh-more"><summary>More options</summary>
    <div class="veh-form">
      ${field("Shown as", `<input class="input input-sm" data-f="display" value="${esc(v.display)}" placeholder="{year} {make} {model}">`,
        `Use {name}, {make}, {model}, {year}, {color}, {kind}. Empty: the name. Now: <b id="veh-preview">${esc(preview(v))}</b>`, "veh-form__wide")}
      ${toggle("archived", v.archived, "Archived", "Keep it on past journeys, but stop detecting it.")}
    </div>
  </details>`
}

function detectionPane(v) {
  const d = vs.data
  const modes = [["", "No mode (only label journeys)"], ...d.modes.map((m) => [m, modeLabel(m)])]
  return `<p class="veh-lede">Any one signal is enough. Add one for each person's phone, or several for one phone (Bluetooth and Wi-Fi, say).</p>
  <div class="veh-sect">
    <div class="veh-sect__head"><h4>Signals</h4><button type="button" class="btn btn-sm btn-primary" data-act="sig-add">${icon("plus", "w-4")} Add a signal</button></div>
    ${v.rules.length ? `<ul class="veh-rows">${v.rules.map(signalRow).join("")}</ul>`
      : `<div class="veh-empty">No phone signals configured. You can still assign this vehicle on the timeline.</div>`}
    ${v.rules.length ? `<p><button type="button" class="btn btn-sm btn-ghost" data-act="test">${icon("history", "w-4")} Check them against the last ${d.history_days} days</button></p>` : ""}
  </div>
  <div class="veh-sect">
    <h4>GPS passenger detection</h4>
    ${toggle("ride_along", !v.no_ride_along, "Enable by default for this vehicle",
      "Match a person's drive to someone already in this vehicle when their GPS tracks stay close. Phone signals and manual corrections still apply.")}
    ${d.people.length ? `<div class="veh-form">${d.people.map((p) => {
      const choice = v.people.find((x) => x.user_id === p.id)?.ride_along
      return field(esc(p.name), `<select class="select select-sm select-bordered" data-ride="${p.id}">
        ${opts([["", v.no_ride_along ? "Default (off)" : "Default (on)"], ["true", "On"], ["false", "Off"]], choice ?? "")}</select>`)
    }).join("")}</div>
    <p class="hint">On and Off override the vehicle default for that person. Changes also apply to past drives.</p>` : ""}
  </div>
  <div class="veh-sect">
    <h4>What it does to a journey</h4>
    <div class="veh-form">
      ${field("Mode", `<select class="select select-sm select-bordered" data-f="mode">${opts(modes, v.mode)}</select>`)}
      ${field("Effect", `<select class="select select-sm select-bordered" data-f="influence" ${v.mode ? "" : "disabled"}>${opts(Object.entries(INFLUENCE), v.mode ? v.influence : "label")}</select>`, "", "veh-form__wide")}
    </div>
    <details class="veh-more"><summary>Ignore it when it is too fast</summary>
      ${field("Ignore it above", `<span class="row-tight"><input class="input input-sm" type="number" min="0" step="1" data-f="max" value="${kmhToShown(v.max_kmh)}" placeholder="never" style="width:7rem"><span class="muted text-sm">${speedUnit()}</span></span>`,
        "Average speed of a leg. Leave empty to always trust the signal; set it for a bike that rides on a car rack.")}
    </details>
  </div>`
}

function signalRow(r, i) {
  const what = !r.entity ? "Pick an entity" : r.match === "on" ? "is on" : `${MATCH[r.match]} ${r.value}`
  return `<li class="veh-row${r.enabled ? "" : " veh-row--off"}">
    <button type="button" class="veh-row__main" data-act="sig-edit" data-i="${i}">
      <span class="veh-row__t"><b>${esc(personName(r.user_id) || "Nobody")}</b> <span class="muted">${esc(what)}</span>
        ${r.strong ? `<span class="chip">Android Auto / CarPlay</span>` : ""}${r.role ? `<span class="chip">${esc(ROLE[r.role])}</span>` : ""}${r.enabled ? "" : `<span class="chip">off</span>`}</span>
      <span class="veh-row__sub">${esc(r.entity || "No entity yet")}${r.attribute ? ` → ${esc(r.attribute)}` : ""}</span></button>
    <span class="veh-row__btns"><button type="button" class="btn btn-ghost btn-xs btn-circle" data-act="sig-del" data-i="${i}" aria-label="Remove signal">${icon("trash-2", "w-4")}</button></span></li>`
}

function driversPane(v) {
  const d = vs.data
  const guess = !v.no_seat_guess
  const n = v.seat_rules.length
  return `<p class="veh-lede">Phones say who is in a vehicle, but rarely who is driving. Write rules for how your household uses this one; the first rule that fits decides.</p>
  <div class="veh-sect">
    <div class="veh-sect__head"><h4>Rules</h4><span class="row-tight">
      <button type="button" class="btn btn-sm" data-act="setups">${icon("sparkles", "w-4")} Common setups</button>
      <button type="button" class="btn btn-sm btn-primary" data-act="rule-add">${icon("plus", "w-4")} Add a rule</button></span></div>
    ${n ? `<ol class="veh-rows">${v.seat_rules.map((r, i) => `<li class="veh-row"><span class="veh-num">${i + 1}</span>
        <button type="button" class="veh-row__main" data-act="rule-edit" data-i="${i}"><span class="veh-row__t">${ruleHtml(r)}</span></button>
        <span class="veh-row__btns">
          <button type="button" class="btn btn-ghost btn-xs btn-circle" data-act="rule-up" data-i="${i}" ${i === 0 ? "disabled" : ""} aria-label="Move up">${icon("chevron-up", "w-4")}</button>
          <button type="button" class="btn btn-ghost btn-xs btn-circle" data-act="rule-down" data-i="${i}" ${i === n - 1 ? "disabled" : ""} aria-label="Move down">${icon("chevron-down", "w-4")}</button>
          <button type="button" class="btn btn-ghost btn-xs btn-circle" data-act="rule-del" data-i="${i}" aria-label="Remove rule">${icon("trash-2", "w-4")}</button></span></li>`).join("")}</ol>`
      : `<div class="veh-empty">No rules yet. Moonpebble makes its own guess.</div>`}
  </div>
  <div class="veh-sect">
    <h4>When no rule fits</h4>
    ${toggle("seat_guess", guess, "Make a guess", "The person whose phone has the strong connection drives; failing that, whoever usually drives it. Off: the seat stays unknown.")}
    <div ${guess ? "" : "hidden"}>
      <div class="veh-form">
        ${field("With two or more people in it", `<select class="select select-sm select-bordered" data-f="usual_first">${opts([["0", "Strong connection first, then who usually drives"], ["1", "Who usually drives first, then strong connection"]], v.usual_first ? "1" : "0")}</select>`,
          "Put the usual driver first if both phones connect, or the same person is nearly always at the wheel.", "veh-form__wide")}
      </div>
      <h4 class="veh-sub">Who usually drives it?</h4>
      <div class="veh-form">${d.people.map((p) => field(esc(p.name), `<select class="select select-sm select-bordered" data-person="${p.id}">${opts(Object.entries(USUALLY), (v.people || []).find((x) => x.user_id === p.id)?.role || "either")}</select>`)).join("")}</div>
    </div>
  </div>`
}

function haPane(v) {
  return `<p class="veh-lede">Each vehicle can have its own device in Home Assistant: in use or parked, who has it, where it is, how far it went.</p>
  <div class="veh-sect veh-stack">
    ${toggle("ha_device", v.ha_device, "A device in Home Assistant", "Status, driver, location, distance and last used.")}
    ${toggle("ha_events", v.ha_events, "Events for automations", "<code>moonpebble_vehicle_entered</code>, <code>_left</code> and <code>_trip_ended</code>.")}
  </div>
  <div class="veh-sect">
    <h4>When it counts as in use</h4>
    <p class="hint">A phone can join the car's Wi-Fi in the driveway, or someone can sit in it with the engine off. Journeys are never affected: a journey needs movement anyway.</p>
    <div class="veh-form">${field("Counts as in use", `<select class="select select-sm select-bordered" data-f="confirm_s">${opts(confirmChoices(v.confirm_s), v.confirm_s)}</select>`, "", "veh-form__wide")}</div>
    <details class="veh-more"><summary>Icon</summary>
      ${field("Icon", `<input class="input input-sm" data-f="icon" value="${esc(v.icon)}" placeholder="mdi:car">`, "A Material Design icon for Home Assistant.")}
    </details>
  </div>`
}

// Scalars live in the dialog's fields; the signals and rules are in the draft, and their own dialogs change them.
function readForm() {
  const v = vs.draft
  const el = vs.dlg
  const f = (k) => el.querySelector(`[data-f="${k}"]`)
  v.name = f("name").value.trim()
  v.kind = f("kind").value
  v.make = f("make").value.trim()
  v.model = f("model").value.trim()
  v.year = Number(f("year").value) || 0
  v.color = f("color").value.trim()
  v.display = f("display").value
  v.icon = f("icon").value.trim()
  v.mode = f("mode").value
  v.influence = v.mode ? f("influence").value : "label"
  v.max_kmh = shownToKmh(f("max").value)
  v.archived = f("archived").checked
  v.ha_device = f("ha_device").checked
  v.ha_events = f("ha_events").checked
  v.confirm_s = Number(f("confirm_s").value)
  v.no_seat_guess = !f("seat_guess").checked
  v.usual_first = f("usual_first").value === "1"
  v.no_ride_along = !f("ride_along").checked
  v.people = vs.data.people.map(({ id }) => {
    const role = el.querySelector(`[data-person="${id}"]`).value
    const match = el.querySelector(`[data-ride="${id}"]`).value
    return { user_id: id, role, ride_along: match === "" ? undefined : match === "true" }
  }).filter((p) => p.role !== "either" || p.ride_along !== undefined)
  return v
}

function showTab(k) {
  vs.tab = k
  vs.dlg.querySelectorAll("[data-pane]").forEach((p) => (p.hidden = p.dataset.pane !== k))
  vs.dlg.querySelectorAll("[data-act=tab]").forEach((t) => { const on = t.dataset.tab === k; t.classList.toggle("tab-active", on); t.setAttribute("aria-selected", on) })
  vs.dlg.querySelector(".veh-pane").scrollTop = 0
}
const repaint = () => { readForm(); paint() }

function wireEditor(el) {
  el.addEventListener("input", (e) => {
    if (e.target.dataset.f === "display" || e.target.dataset.f === "name" || e.target.dataset.f === "make" || e.target.dataset.f === "model" || e.target.dataset.f === "year" || e.target.dataset.f === "color") {
      const pv = el.querySelector("#veh-preview")
      if (pv) pv.textContent = preview(readForm())
    }
  })
  el.addEventListener("change", (e) => {
    const k = e.target.dataset.f
    if (k === "kind") {
      readForm()
      const kd = KINDS[vs.draft.kind]
      if (kd) {
        // A kind only fills in what the user has not chosen themselves.
        if (!vs.draft.icon || (!vs.draft._iconSet && Object.values(KINDS).some((x) => x.icon === vs.draft.icon))) vs.draft.icon = kd.icon
        if (kd.mode && !vs.draft._modeSet) { vs.draft.mode = kd.mode; if (vs.draft.influence === "label") vs.draft.influence = "set" }
      }
      paint()
    } else if (k === "mode") { readForm(); vs.draft._modeSet = true; if (vs.draft.mode && vs.draft.influence === "label") vs.draft.influence = "set"; paint() }
    else if (k === "icon") vs.draft._iconSet = true
    else if (k === "seat_guess") repaint()
    else if (k === "ride_along") {
      for (const select of el.querySelectorAll("[data-ride]")) {
        select.options[0].textContent = e.target.checked ? "Default (on)" : "Default (off)"
      }
    }
  })
  el.addEventListener("click", async (e) => {
    const t = e.target.closest("[data-act]")
    if (!t) return
    const act = t.dataset.act
    const i = Number(t.dataset.i)
    const v = vs.draft
    if (act === "tab") return showTab(t.dataset.tab)
    if (act === "sig-add") {
      readForm()
      const last = v.rules[v.rules.length - 1]
      const r = await signalDialog(blankRule(vs.data.people), last ? last.user_id : null)
      if (r) { v.rules.push(r); paint() }
    } else if (act === "sig-edit") {
      readForm()
      const r = await signalDialog(v.rules[i])
      if (r) { v.rules[i] = r; paint() }
    } else if (act === "sig-del") { readForm(); v.rules.splice(i, 1); paint() }
    else if (act === "rule-add") {
      readForm()
      const r = await seatRuleDialog(blankSeatRule())
      if (r) { v.seat_rules.push(r); paint() }
    } else if (act === "rule-edit") {
      readForm()
      const r = await seatRuleDialog(v.seat_rules[i])
      if (r) { v.seat_rules[i] = r; paint() }
    } else if (act === "rule-del") { readForm(); v.seat_rules.splice(i, 1); paint() }
    else if (act === "rule-up" || act === "rule-down") {
      readForm()
      const j = act === "rule-up" ? i - 1 : i + 1
      const l = v.seat_rules;
      [l[i], l[j]] = [l[j], l[i]]
      paint()
    } else if (act === "setups") { readForm(); setupsDialog() }
    else if (act === "test") { readForm(); runTest() }
    else if (act === "save") save(t)
  })
}

async function save(btn) {
  const el = vs.dlg
  const v = readForm()
  if (!v.name) { showTab("vehicle"); el.querySelector('[data-f="name"]').focus(); return dlgError(el, "Give the vehicle a name.") }
  dlgError(el, "")
  btn.disabled = true
  try {
    const r = await api(v.id ? `api/vehicles/${v.id}` : "api/vehicles", { method: v.id ? "PUT" : "POST", body: v })
    el.close()
    forgetVehicleCaches()
    document.dispatchEvent(new Event("vehicles:changed"))
    toast(r.reading_history?.length ? `${v.name} saved. Reading the last ${vs.data.history_days} days of its signals from Home Assistant…` : `${v.name} saved`)
    await vehiclesTab(vs.body)
  } catch (e) { btn.disabled = false; dlgError(el, e.message) }
}

async function primeEntities() {
  const users = [...new Set((vs.draft?.rules || []).map((r) => r.user_id))]
  await Promise.all(users.map((u) => loadEntities(u, false)))
}

// ---------------------------------------------------------------- common setups

const SETUPS = [
  { id: "only", title: "One person drives it", sub: "Everyone else in it is a passenger.", who: "Who drives it?" },
  { id: "shared", title: "A shared car", sub: "Whoever is alone in it drives. Together, this person usually does.", who: "Who usually drives?" },
  { id: "alone", title: "One person drives it when alone", sub: "A rule for them; the guess handles the rest.", who: "Who?" },
  { id: "none", title: "Nobody I track drives it", sub: "A relative or friend without Home Assistant drives; everyone tracked is a passenger.", who: "" },
]

function setupsDialog() {
  const el = openDialog()
  const people = vs.data.people.map((p) => [p.id, p.name])
  el.innerHTML = shell({
    sm: true, title: "Common setups", lead: "One click adds the rules. You can change them afterwards.",
    body: `<ul class="veh-setups">${SETUPS.map((s) => `<li class="veh-setup"><div><b>${s.title}</b><small>${s.sub}</small></div>
      <div class="row-tight">${s.who ? `<select class="select select-sm select-bordered" data-who="${s.id}" aria-label="${s.who}">${opts(people, people[0]?.[0])}</select>` : ""}
      <button type="button" class="btn btn-sm btn-primary" data-act="use" data-id="${s.id}">Add</button></div></li>`).join("")}</ul>`,
    foot: `<button type="button" class="btn btn-sm" data-act="close">Close</button>`,
  })
  el.addEventListener("click", (e) => {
    const b = e.target.closest('[data-act="use"]')
    if (!b) return
    const v = vs.draft
    const who = Number(el.querySelector(`[data-who="${b.dataset.id}"]`)?.value) || 0
    if (b.dataset.id === "only") v.seat_rules.push(blankSeatRule({ user_id: who, seat: "driver" }), blankSeatRule({ seat: "passenger" }))
    else if (b.dataset.id === "none") v.seat_rules.push(blankSeatRule({ seat: "passenger" }))
    else if (b.dataset.id === "alone") v.seat_rules.push(blankSeatRule({ user_id: who, company: "alone", seat: "driver" }))
    else if (b.dataset.id === "shared") {
      // Whoever is alone in it drives; together, the guess decides, with the person picked as the usual driver.
      v.seat_rules.push(blankSeatRule({ company: "alone", seat: "driver" }))
      const person = v.people.find((p) => p.user_id === who)
      if (person) person.role = "drives"
      else v.people.push({ user_id: who, role: "drives" })
      v.no_seat_guess = false
    }
    el.close()
    vs.tab = "drivers"
    paint()
  })
  el.showModal()
}

// ---------------------------------------------------------------- one driver rule

const ruleHtml = (r) => {
  const [cond, seat] = seatRuleText(r).split(" → ")
  return `${esc(cond)} <span class="veh-arrow">→</span> <b>${esc(seat)}</b>`
}

// Resolves with the edited rule, or null when cancelled.
function seatRuleDialog(rule) {
  return new Promise((resolve) => {
    const r = JSON.parse(JSON.stringify(rule))
    const el = openDialog()
    let result = null
    el.addEventListener("close", () => resolve(result))
    const people = vs.data.people.map((p) => [p.id, p.name])
    const timed = () => r.days.length || r.from_min !== r.to_min
    const body = () => `<p class="veh-says">${ruleHtml(r)}</p>
      <div class="veh-form">
        ${field("When", `<select class="select select-sm select-bordered" data-s="user_id">${opts([[0, "anyone"], ...people], r.user_id)}</select>`)}
        ${field("is", `<select class="select select-sm select-bordered" data-s="company">${opts(Object.entries(COMPANY), r.company)}</select>`)}
        ${r.company === "with" || r.company === "without" ? field(r.company === "with" ? "with" : "without", `<select class="select select-sm select-bordered" data-s="with_user">${opts(people, r.with_user || people[0]?.[0])}</select>`) : ""}
        ${field("and their phone is on", `<select class="select select-sm select-bordered" data-s="signal">${opts(Object.entries(SIGNAL), r.signal)}</select>`)}
        ${field("then they are", `<select class="select select-sm select-bordered" data-s="seat">${opts(Object.entries(SEAT_RESULT), r.seat)}</select>`)}
      </div>
      <details class="veh-more" ${timed() ? "open" : ""}><summary>Only on some days or at some hours</summary>
        <div class="veh-form">
          <div class="form-control veh-form__wide"><span class="label-text font-medium">Days <span class="muted">(none: every day)</span></span>
            <span class="veh-days">${DAY_LETTERS.map((l, k) => `<label class="veh-day" title="${DAY_NAMES[k]}"><input type="checkbox" data-s-day="${k}" ${r.days.includes(k) ? "checked" : ""}><span>${l}</span></label>`).join("")}</span></div>
          ${field("From", `<input class="input input-sm" type="time" data-s="from" value="${r.from_min !== r.to_min ? minToTime(r.from_min) : ""}">`)}
          ${field("To", `<input class="input input-sm" type="time" data-s="to" value="${r.from_min !== r.to_min ? minToTime(r.to_min) : ""}">`)}
        </div>
        <p class="hint">Both times empty: all day. A "to" before the "from" runs over midnight. It is the time the journey started, in the household's time zone.</p>
      </details>`
    const paintRule = () => paneScroll(el, () => {
      el.innerHTML = shell({ sm: true, title: "Driver rule", lead: "Who is the driver, and when?", body: body(),
        foot: `<button type="button" class="btn btn-ghost btn-sm" data-act="close">Cancel</button><button type="button" class="btn btn-primary btn-sm" data-act="done">Done</button>` })
    })
    // The times are not part of the draft until they are both given, so a half-typed one is never thrown away by a redraw.
    const read = () => {
      const g = (k) => el.querySelector(`[data-s="${k}"]`)
      r.user_id = Number(g("user_id").value)
      r.company = g("company").value
      r.with_user = r.company === "with" || r.company === "without" ? Number(g("with_user")?.value) || 0 : 0
      r.signal = g("signal").value
      r.seat = g("seat").value
      r.days = [...el.querySelectorAll("[data-s-day]")].filter((c) => c.checked).map((c) => Number(c.dataset.sDay))
      const from = timeToMin(g("from").value), to = timeToMin(g("to").value)
      const both = from != null && to != null && from !== to
      r.from_min = both ? from : 0
      r.to_min = both ? to : 0
    }
    paintRule()
    el.addEventListener("change", (e) => {
      read()
      if (e.target.matches("select")) paintRule()
      else el.querySelector(".veh-says").innerHTML = ruleHtml(r)
    })
    el.addEventListener("click", (e) => {
      if (!e.target.closest('[data-act="done"]')) return
      const a = el.querySelector('[data-s="from"]').value, b = el.querySelector('[data-s="to"]').value
      if (!a !== !b) return dlgError(el, "Give both a From and a To time, or neither.")
      read()
      result = r
      el.close()
    })
    el.showModal()
  })
}

// ---------------------------------------------------------------- one signal

// Resolves with the edited signal, or null when cancelled.
function signalDialog(rule, sameUser) {
  return new Promise((resolve) => {
    const r = JSON.parse(JSON.stringify(rule))
    if (sameUser && !r.entity) r.user_id = sameUser
    const el = openDialog()
    let result = null
    el.addEventListener("close", () => resolve(result))
    const d = vs.data
    const body = () => {
      const ents = vs.entities[entKey(r.user_id)]
      const ent = ents?.list.find((e) => e.entity === r.entity)
      const vals = vs.values[valKey(r)]
      const attrOpts = ent ? ent.attrs.map((a) => `<option value="${esc(a.name)}">${esc(a.values.slice(0, 3).join(", "))}</option>`).join("") : ""
      const now = ent ? (r.attribute ? (ent.attrs.find((a) => a.name === r.attribute)?.values || []).join(", ") || "(empty)" : ent.state) : null
      return `<div class="veh-form">
        ${field("Whose phone", `<select class="select select-sm select-bordered" data-r="user_id">${opts(d.people.map((p) => [p.id, p.name]), r.user_id)}</select>`)}
        ${field("Entity", `<input class="input input-sm" data-r="entity" list="veh-ents" value="${esc(r.entity)}" placeholder="sensor.pixel_8_wifi_connection" spellcheck="false">
          <datalist id="veh-ents">${(ents?.list || []).map((e) => `<option value="${esc(e.entity)}">${esc([e.kind, e.name, e.state].filter(Boolean).join(" · "))}</option>`).join("")}</datalist>`,
          `${ents ? `${ents.list.length} entities${ents.phone ? `, this phone's (${esc(ents.phone)}) first` : ""}.` : d.ha ? "Loading entities…" : ""}
          ${d.ha ? `<span class="row-tight"><input type="checkbox" class="checkbox checkbox-xs" data-r-all aria-label="Show every entity" ${ents?.all ? "checked" : ""}><span>show every entity</span></span>` : ""}`, "veh-form__wide")}
        ${field("Read", `<input class="input input-sm" data-r="attribute" list="veh-attrs" value="${esc(r.attribute)}" placeholder="its state" spellcheck="false">
          <datalist id="veh-attrs">${attrOpts}</datalist>`, "Empty: the state. Bluetooth: <code>connected_paired_devices</code>.")}
        ${field("It means they are in it when it", `<select class="select select-sm select-bordered" data-r="match">${opts(Object.entries(MATCH), r.match)}</select>`)}
        ${field("Value", `<input class="input input-sm" data-r="value" list="veh-vals" value="${esc(r.value)}" ${r.match === "on" ? "disabled" : ""} placeholder="${r.match === "regex" ? "^DIRECT-.*Toyota" : "the network, device or name"}" spellcheck="false">
          <datalist id="veh-vals">${(vals?.values || []).map((x) => `<option value="${esc(x.value)}"></option>`).join("")}</datalist>`, now != null ? `Now: <code>${esc(now)}</code>` : "", "veh-form__wide")}
      </div>
      ${r.entity && d.ha ? `<div class="veh-values"><button type="button" class="btn btn-xs" data-r-values>${icon("history", "w-3")} ${vals ? "Refresh" : "Show"} values from the last ${d.history_days} days</button>${vals ? valueChips(vals) : ""}</div>` : ""}
      ${toggle("strong", r.strong, "This is how the phone connects to Android Auto or CarPlay", "A strong signal: it wins over the others, and over walking.").replace('data-f="strong"', 'data-r="strong"')}
      <details class="veh-more"><summary>Timing and places</summary>
        <div class="veh-form">
          ${field("Lag (seconds)", `<input class="input input-sm" type="number" min="0" max="3600" data-r="lag_s" value="${r.lag_s ?? ""}" placeholder="auto">`, "How late the signal says “connected”.")}
          ${field("Grace (seconds)", `<input class="input input-sm" type="number" min="0" max="3600" data-r="grace_s" value="${r.grace_s ?? ""}" placeholder="auto">`, "How long it lingers after leaving.")}
          ${field("Seat", `<select class="select select-sm select-bordered" data-r="role">${opts(Object.entries(ROLE), r.role)}</select>`, "Set it when this signal only ever means one seat.")}
          ${field("Not while stopped at", `<select class="select select-sm select-bordered" data-r="ignore_zones" multiple size="${Math.min(5, Math.max(2, d.zones.length))}">${d.zones.map((z) => `<option value="${esc(z.id)}" ${r.ignore_zones.includes(z.id) ? "selected" : ""}>${esc(z.name)}</option>`).join("")}</select>`,
            "For “in a vehicle” now: the car's hotspot reaching the house, a bike computer on its charger.", "veh-form__wide")}
        </div>
      </details>
      ${toggle("on", r.enabled, "On", "Turn it off to keep the signal without using it.").replace('data-f="on"', 'data-r="enabled"')}`
    }
    const paintSig = () => paneScroll(el, () => {
      el.innerHTML = shell({ title: rule.entity ? "Edit signal" : "New signal", lead: "What in Home Assistant says this person is in the vehicle?", body: body(),
        foot: `<button type="button" class="btn btn-ghost btn-sm" data-act="close">Cancel</button><button type="button" class="btn btn-primary btn-sm" data-act="done">Done</button>` })
    })
    const read = () => {
      const g = (k) => el.querySelector(`[data-r="${k}"]`)
      r.user_id = Number(g("user_id").value)
      r.entity = g("entity").value.trim()
      r.attribute = g("attribute").value.trim()
      r.match = g("match").value
      r.value = g("value").value
      r.role = g("role").value
      r.strong = g("strong").checked
      r.enabled = g("enabled").checked
      const num = (k) => (g(k).value === "" ? null : Math.max(0, Math.min(3600, Math.round(Number(g(k).value)))))
      r.lag_s = num("lag_s")
      r.grace_s = num("grace_s")
      r.ignore_zones = [...g("ignore_zones").selectedOptions].map((o) => o.value)
    }
    paintSig()
    el.addEventListener("change", async (e) => {
      const k = e.target.dataset.r
      const all = e.target.matches("[data-r-all]")
      if (!k && !all) return
      read()
      if (k === "user_id") { await loadEntities(r.user_id, false); paintSig() }
      else if (k === "match" || k === "attribute") paintSig()
      else if (k === "entity") {
        // A Bluetooth sensor's state is a count: what matters is the list of connected devices.
        if (/_bluetooth_connection$/.test(r.entity) && !r.attribute) { r.attribute = "connected_paired_devices"; r.match = "contains" }
        if (/(_android_auto|^input_boolean\.)/.test(r.entity) && !r.value) r.match = "on"
        paintSig()
      } else if (all) { await loadEntities(r.user_id, e.target.checked); if (!e.target.checked) delete vs.entities[`${r.user_id}|1`]; paintSig() }
    })
    el.addEventListener("click", async (e) => {
      const chip = e.target.closest("[data-val]")
      if (chip) {
        read()
        r.value = chip.dataset.val
        if (r.match === "on") r.match = r.attribute ? "contains" : "equals"
        return paintSig()
      }
      if (e.target.closest("[data-r-values]")) {
        read()
        try { vs.values[valKey(r)] = await api("api/vehicles/values?" + new URLSearchParams({ entity: r.entity, attribute: r.attribute, user: r.user_id })) } catch (err) { dlgError(el, err.message) }
        return paintSig()
      }
      if (!e.target.closest('[data-act="done"]')) return
      read()
      if (!r.entity) return dlgError(el, "Pick the entity that says someone is in it.")
      result = r
      el.close()
    })
    el.showModal()
    loadEntities(r.user_id, false).then(() => { if (el.isConnected) paintSig() })
  })
}

// ---------------------------------------------------------------- trying the signals on the past

async function runTest() {
  const v = vs.draft
  const el = openDialog()
  el.innerHTML = shell({ title: "Check against your history", lead: `The last ${vs.data.history_days} days`, sm: false,
    body: `<p class="hint">${icon("loader-circle", "w-4")} Reading…</p>`, foot: `<button type="button" class="btn btn-sm" data-act="close">Close</button>` })
  el.showModal()
  let t
  try { t = await api("api/vehicles/test", { method: "POST", body: v }) } catch (e) { t = { error: e.message } }
  const pane = el.querySelector(".veh-pane")
  if (pane) pane.innerHTML = testResult(t)
}

// The mileage log as a CSV, for the person whose page this is: every journey in it, or only the ones they drove (as the driver)
// (what a business mileage claim wants).
export function mileageUrl(vehicle, extra = "", user = S.userId) {
  const q = new URLSearchParams()
  if (user) q.set("user", user)
  if (vehicle) q.set("vehicle", vehicle)
  if (S.tz) q.set("tz", S.tz)
  return `api/export/mileage.csv?${q}${extra}`
}
// Days as runs: Mon–Fri, Sat, Sun.
function dayRuns(days) {
  const order = [1, 2, 3, 4, 5, 6, 0].filter((d) => days.includes(d)) // a week starts on Monday here
  const runs = []
  for (const d of order) {
    const last = runs[runs.length - 1]
    if (last && (last[1] + 1) % 7 === d && d !== 1) last[1] = d
    else runs.push([d, d])
  }
  return runs.map(([x, y]) => (x === y ? DAY_NAMES[x] : y === x + 1 || (x === 6 && y === 0) ? `${DAY_NAMES[x]}, ${DAY_NAMES[y]}` : `${DAY_NAMES[x]}–${DAY_NAMES[y]}`)).join(", ")
}
// A seat rule as a short sentence, so a list of them can be read at a glance.
function seatRuleText(r) {
  const name = (id) => vs.data.people.find((p) => p.id === id)?.name || "Someone"
  const who = r.user_id ? name(r.user_id) : "Anyone"
  const company = { any: "", alone: ", alone in it", together: ", with someone else in it", with: `, with ${name(r.with_user)}`, without: `, without ${name(r.with_user)}` }[r.company] || ""
  const sig = { any: "", strong: ", on the strong connection", weak: ", not on the strong connection" }[r.signal] || ""
  const when = [r.days.length ? dayRuns(r.days) : "", r.from_min !== r.to_min ? `${minToTime(r.from_min)}–${minToTime(r.to_min)}` : ""].filter(Boolean).join(" ")
  const seat = { driver: "the driver", passenger: "a passenger", unknown: "not known" }[r.seat]
  return `${who}${company}${sig}${when ? `, ${when}` : ""} → ${seat}`
}

function valueChips(vals) {
  if (!vals.values.length) return `<p class="hint">Nothing recorded in the last ${vals.days} days.</p>`
  return `<p class="hint">Click one to use it. "Moving" is how much of that time the person was on a journey: the value that means "in the vehicle" is usually the one that held while moving.</p>
  <div class="chip-list">${vals.values.slice(0, 20).map((x) => `<button type="button" class="chip veh-chip" data-val="${esc(x.value)}" title="Held ${esc(durShort(x.held_s))}, ${esc(durShort(x.moving_s))} of it moving">
    <b>${esc(x.value.length > 60 ? x.value.slice(0, 60) + "…" : x.value)}</b> <span class="muted">${durShort(x.moving_s)} moving / ${durShort(x.held_s)}</span></button>`).join("")}</div>`
}

function testResult(t) {
  if (t.error) return `<p class="text-error">${esc(t.error)}</p>`
  const f = when()
  const tm = (ts) => esc(f.format(new Date(ts * 1000)))
  const moving = t.intervals.filter((x) => x.journey).length
  return `<div class="veh-test">
    <p class="hint">Over the last ${t.days} days these signals said someone was in it <b>${t.intervals.length}</b> time${t.intervals.length === 1 ? "" : "s"}
    (${moving} during a journey). <b>${t.journeys.length}</b> journey${t.journeys.length === 1 ? "" : "s"} would get this vehicle, and <b>${t.changed}</b> would change mode.
    This lays the vehicle over today's results; once saved, the mode detection also leans on it, so the saved result can differ a little.</p>
    ${t.journeys.length ? `<div class="table-wrap"><table class="table table-sm"><thead><tr><th>When</th><th>Who</th><th>Distance</th><th>Mode now</th><th>With it</th><th>In it</th></tr></thead><tbody>
      ${t.journeys.map((j) => `<tr><td class="whitespace-nowrap">${tm(j.start)}</td><td>${esc(j.user)}</td><td>${esc(dist(j.distance_m))}</td><td>${esc(modeLabel(j.mode_before))}</td>
        <td>${j.mode_after !== j.mode_before ? `<b>${esc(modeLabel(j.mode_after))}</b>` : esc(modeLabel(j.mode_after))}${j.note ? `<br><small class="muted">${esc(j.note)}</small>` : ""}</td><td>${esc(durShort(j.vehicle_s))}</td></tr>`).join("")}
    </tbody></table></div>` : ""}
    ${t.intervals.length ? `<details><summary class="text-sm">Every time the signal said so</summary><div class="table-wrap"><table class="table table-sm"><thead><tr><th>From</th><th>To</th><th>Who</th><th>Value</th><th>Journey</th></tr></thead><tbody>
      ${t.intervals.map((x) => `<tr><td class="whitespace-nowrap">${tm(x.start)}</td><td class="whitespace-nowrap">${x.open ? "now" : tm(x.end)}</td><td>${esc(x.user)}</td><td><code>${esc(x.value)}</code></td><td>${x.journey ? "yes" : `<span class="muted">no</span>`}</td></tr>`).join("")}
    </tbody></table></div></details>` : ""}
  </div>`
}

const entKey = (uid, all) => `${uid}|${all ?? (vs.entities[`${uid}|1`] ? 1 : 0)}`
const valKey = (r) => `${r.user_id}|${r.entity}|${r.attribute}`

function preview(v) {
  const t = (v.display || "").trim()
  if (!t) return v.name || "—"
  const out = t.replace(/\{(name|make|model|year|color|kind)\}/g, (_, k) => (k === "year" ? (v.year ? String(v.year) : "") : v[k] || "")).replace(/\s+/g, " ").trim()
  return out || v.name || "—"
}

async function loadEntities(uid, all) {
  if (!vs.data.ha || !uid) return
  const key = `${uid}|${all ? 1 : 0}`
  if (vs.entities[key]) return
  try {
    const r = await api(`api/vehicles/entities?user=${uid}${all ? "&all=1" : ""}`)
    vs.entities[key] = { list: r.entities, phone: r.phone, all }
  } catch (e) { toast(e.message, "error") }
}

// The vehicles a journey can be corrected to (the timeline's pickers): the ones not archived, read once a minute.
let choices = { at: 0, list: null, names: {} }
export async function vehicleChoices() {
  if (!choices.list || Date.now() - choices.at > 60000) {
    try {
      const all = (await api("api/vehicles")).vehicles
      choices = {
        at: Date.now(),
        list: all.filter((v) => !v.archived).map((v) => ({ id: v.id, name: v.name, display: v.display_text || v.name, mode: v.mode, kind: v.kind })),
        names: Object.fromEntries(all.map((v) => [v.id, v.display_text || v.name])),
      }
    } catch { return { list: choices.list || [], names: choices.names } }
  }
  return choices
}

// Entity lists are fetched once per visit; a fresh visit to the tab reads them again.
export function forgetVehicleCaches() { vs.entities = {}; vs.values = {}; choices = { at: 0, list: null, names: {} } }
