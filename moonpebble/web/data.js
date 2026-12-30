// "My data": imports, places, people and Home Assistant. Mirrors Dawarich's
// My data menu, minus photos, sharing and cloud.
import { $, $$, esc, api, toast, icon, S, currentUser, fmt, avatar, pretty, ymdOf, addDays, dayBounds, speed, dist, durShort, len, lenUnit, lenFromM, lenToM, groupColor, loader, num } from "./util.js"
import { openPlaceEditor } from "./placeedit.js"
import { renderVehicleStats } from "./vehicles.js"
import { noteDialog } from "./notes.js"
import { afterDataChange, showPeriod, showPlace } from "./app.js"

const TABS = { imports: "Imports", export: "Export", points: "Points", places: "Places", notes: "Notes", vehicles: "Vehicle stats", people: "People" }
let tab = "imports"
// The tabs share #data-body. Each render takes a token; a slower one that a newer render (another tab, another
// person) has overtaken stops after its next await instead of painting over the tab now shown.
let dataToken = 0

export async function renderData(which = tab) {
  tab = TABS[which] ? which : "imports"
  const token = ++dataToken
  const live = () => token === dataToken
  $$("#data-tabs .tab").forEach((a) => a.classList.toggle("tab-active", a.dataset.dtab === tab))
  $("#data-title").textContent = TABS[tab]
  const body = $("#data-body")
  body.innerHTML = `<div class="card">${loader()}</div>`
  body.onclick = body.onchange = null // the previous tab's handlers
  try {
    if (tab === "imports") await renderImports(body, live)
    else if (tab === "export") await renderExport(body, live)
    else if (tab === "points") await renderPoints(body, live)
    else if (tab === "places") await renderPlaces(body, live)
    else if (tab === "notes") await renderNotes(body, live)
    else if (tab === "vehicles") await renderVehicleStats(body, live)
    else await renderPeople(body, live)
  } catch (e) {
    if (!live()) return
    body.innerHTML = `<div class="card"><p class="text-error">${icon("circle-alert", "w-4")} ${esc(e.message)}</p><p><button type="button" class="btn btn-sm" id="data-retry">${icon("refresh-cw", "w-4")} Try again</button></p></div>`
    $("#data-retry").onclick = () => renderData()
  }
}

// A button that is working: disabled, with a spinner, until done() puts it back. Keeps a second click (or a
// double click) from running the same action twice.
function busyButton(btn, label = "") {
  if (!btn || btn.disabled) return null
  const html = btn.innerHTML
  btn.disabled = true
  btn.setAttribute("aria-busy", "true")
  btn.innerHTML = `<span class="spinner"></span>${label ? ` ${esc(label)}` : ""}`
  return () => { if (btn.isConnected) { btn.disabled = false; btn.removeAttribute("aria-busy"); btn.innerHTML = html } }
}
// Bytes, written so a small file is not "0.0 MB".
const fileSize = (n) => (n < 1024 ? `${num(n)} B` : n < 1048576 ? `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB` : `${(n / 1048576).toFixed(n < 10485760 ? 1 : 0)} MB`)
// Points that were in the file but are already stored, when the server says so (newer servers count them).
const dupCount = (r) => Number(r?.duplicates ?? r?.existing ?? r?.already ?? 0) || 0

const d = (ts) => (ts ? fmt.short.format(new Date(ts * 1000)) : "–")
const userOptions = (selected) =>
  S.users.map((u) => `<option value="${u.id}" ${u.id === selected ? "selected" : ""}>${esc(u.name)}</option>`).join("")
// Years of daily files would be a thousand rows. Imports that arrive together
// (same format, same owner, within an hour of each other) are shown as one batch.
// Files that were chosen, dropped or found together are one batch (the server remembers which). Imports made
// before that was recorded are grouped by being the same kind, for the same person, a few minutes apart.
function groupImports(list) {
  const out = []
  for (const i of [...list].sort((a, b) => b.created - a.created)) {
    const owner = ownerOf(i.source)?.id || 0
    const g = out.find((x) => (i.batch ? x.batch === i.batch : !x.batch && x.format === i.format && x.owner === owner && Math.abs(x.oldest - i.created) <= 300))
    if (g) {
      if (g.format !== i.format) g.format = "mixed"
      g.files++; g.sources.push(i.source); g.points += i.points; g.skipped += i.skipped; g.places += i.places || 0
      g.oldest = Math.min(g.oldest, i.created)
      if (i.first) { g.first = g.first ? Math.min(g.first, i.first) : i.first; g.last = Math.max(g.last, i.last) }
      g.names.push(i.name)
    } else out.push({ ...i, owner, files: 1, sources: [i.source], names: [i.name], oldest: i.created, places: i.places || 0 })
  }
  for (const g of out) if (g.files > 1) g.name = `${g.files} files`
  return out
}

// The same batching for a list of source names (people editor, unassigned data).
function batchesOf(sources, imports, counts = {}) {
  const set = new Set(sources), known = new Set()
  const infos = imports.filter((i) => set.has(i.source) && !known.has(i.source) && known.add(i.source))
  sources.forEach((src, n) => { if (!known.has(src)) infos.push({ source: src, name: sourceLabel(src), created: -1e9 * (n + 1), format: "", points: counts[src] || 0, skipped: 0, places: 0, first: 0, last: 0 }) })
  return groupImports(infos)
}

const ownerOf = (src) => S.users.find((u) => u.person === src || u.sources.includes(src))
// A source as people know it: the person for their Home Assistant recording, a device's name, a file's name.
// Entity ids are lower case with underscores ("person.justin_balletta"), so those are written as words.
const titled = (s) => s.replace(/(^|\s)\S/g, (c) => c.toUpperCase())
function sourceLabel(src) {
  const linked = S.users.find((u) => u.person === src)
  if (linked) return `${linked.name} (Home Assistant)`
  if (/^(person|device_tracker)\./.test(src)) return titled(pretty(src))
  return pretty(src)
}

// ---------------------------------------------------------------- points
// Dawarich's Points page: every stored fix in a table, by date range and source,
// newest first. Select some to delete (undoable), or export the range.
const pts = { page: 0, size: 50, user: null, source: "", from: "", to: "", selected: new Set(), rows: [] }
const coord = (n) => n.toFixed(6)

async function renderPoints(body, live = () => true) {
  if (pts.user == null) pts.user = currentUser()?.id ?? ""
  if (!pts.to) {
    pts.to = ymdOf(new Date())
    pts.from = addDays(pts.to, -29)
  }
  body.innerHTML = `
  <div class="card">
    <form class="filters" id="pt-form">
      <label class="field"><span>Person</span><select class="select select-sm" id="pt-user"><option value="">Everyone</option>${userOptions(pts.user)}</select></label>
      <label class="field"><span>From</span><input type="date" class="input input-sm" id="pt-from" value="${esc(pts.from)}" max="${esc(pts.to)}"></label>
      <label class="field"><span>To</span><input type="date" class="input input-sm" id="pt-to" value="${esc(pts.to)}"></label>
      <label class="field"><span>Source</span><select class="select select-sm" id="pt-source"></select></label>
      <button class="btn btn-primary btn-sm" type="submit">${icon("search", "w-4")} Search</button>
    </form>
  </div>
  <div class="card" id="pt-results"><div class="skeleton"></div></div>`
  // A person's sources are their live Home Assistant recording (their person entity) and the imports given to
  // them; Everyone lists every source with points, HA ones included.
  let fillSeq = 0
  const fillSources = async () => {
    const seq = ++fillSeq
    const u = S.users.find((x) => x.id === +pts.user)
    let src
    if (u) src = [...new Set([u.person, ...(u.sources || [])].filter(Boolean))]
    else src = (await api("api/sources").catch(() => [])).map((x) => x.source)
    const sel = $("#pt-source")
    if (!live() || seq !== fillSeq || !sel) return
    if (pts.source && !src.includes(pts.source)) pts.source = ""
    const ha = (x) => /^(person|device_tracker)\./.test(x)
    src.sort((a, b) => (ha(b) - ha(a)) || sourceLabel(a).localeCompare(sourceLabel(b)))
    sel.innerHTML = `<option value="">All sources</option>${src.map((x) => `<option value="${esc(x)}" ${x === pts.source ? "selected" : ""}>${esc(sourceLabel(x))}</option>`).join("")}`
  }
  await fillSources()
  if (!live()) return
  $("#pt-user").onchange = (e) => { pts.user = e.target.value; pts.source = ""; fillSources() }
  $("#pt-form").onsubmit = (e) => {
    e.preventDefault()
    pts.from = $("#pt-from").value
    pts.to = $("#pt-to").value
    if (pts.from > pts.to) [pts.from, pts.to] = [pts.to, pts.from]
    pts.user = $("#pt-user").value
    pts.source = $("#pt-source").value
    pts.page = 0
    pts.selected.clear()
    loadPoints()
  }
  loadPoints()
}

const rangeQuery = () => {
  const q = new URLSearchParams({ from: Math.floor(dayBounds(pts.from)[0].getTime() / 1000), to: Math.floor(dayBounds(pts.to)[1].getTime() / 1000) + 1 })
  if (pts.user) q.set("user", pts.user)
  if (pts.source) q.set("source", pts.source)
  return q
}

async function loadPoints() {
  const box = $("#pt-results")
  const q = rangeQuery()
  q.set("limit", pts.size)
  q.set("offset", pts.page * pts.size)
  let r
  try { r = await api("api/points/table?" + q) } catch (e) { box.innerHTML = `<p class="text-error">${esc(e.message)}</p>`; return }
  if (!box.isConnected) return // another tab is showing now
  pts.rows = r.points
  const pages = Math.max(1, Math.ceil(r.total / pts.size))
  if (pts.page >= pages) { pts.page = pages - 1; return loadPoints() }
  const first = r.total ? pts.page * pts.size + 1 : 0, last = pts.page * pts.size + r.points.length
  const exportQ = rangeQuery()
  const win = [...new Set([0, pts.page - 2, pts.page - 1, pts.page, pts.page + 1, pts.page + 2, pages - 1])].filter((n) => n >= 0 && n < pages).sort((a, b) => a - b)
  const pager = pages > 1 ? `<nav class="pager" aria-label="Pages">
    <button class="btn btn-sm btn-ghost" data-page="${pts.page - 1}" ${pts.page === 0 ? "disabled" : ""} aria-label="Previous page">${icon("chevron-left", "w-4")}</button>
    ${win.map((n, i) => `${i && n - win[i - 1] > 1 ? `<span class="muted">…</span>` : ""}<button class="btn btn-sm ${n === pts.page ? "btn-primary" : "btn-ghost"}" data-page="${n}" ${n === pts.page ? 'aria-current="page"' : ""}>${n + 1}</button>`).join("")}
    <button class="btn btn-sm btn-ghost" data-page="${pts.page + 1}" ${pts.page >= pages - 1 ? "disabled" : ""} aria-label="Next page">${icon("chevron-right", "w-4")}</button></nav>` : ""
  box.innerHTML = `
    <div class="card-head"><h2>${r.total ? `Displaying points ${first.toLocaleString()}–${last.toLocaleString()} of ${r.total.toLocaleString()}` : "No points in this range"}</h2>
      <div class="row-tight">
        <button class="btn btn-sm" id="pt-find-strays" title="Points that cannot be real, like one on another continent between two at home">${icon("search", "w-4")} Find stray points</button>
        <label class="row-tight muted text-sm">Per page <select class="select select-sm" id="pt-size">${[25, 50, 100, 250].map((n) => `<option ${n === pts.size ? "selected" : ""}>${n}</option>`).join("")}</select></label>
        <details class="dropdown dropdown-end"><summary class="btn btn-sm">${icon("download", "w-4")} Export ${icon("chevron-down", "w-3")}</summary>
          <ul class="menu dropdown-content">
            <li><a href="api/export.geojson?${exportQ}" download="moonpebble-${esc(pts.from)}_${esc(pts.to)}.geojson">GeoJSON</a></li>
            <li><a href="api/export.gpx?${exportQ}" download="moonpebble-${esc(pts.from)}_${esc(pts.to)}.gpx">GPX</a></li>
          </ul></details>
      </div></div>
    <div id="pt-strays"></div>
    <div class="selection-bar" id="pt-selbar" hidden><span id="pt-selcount"></span><button class="btn btn-sm btn-outline-error" id="pt-delete">${icon("trash-2", "w-4")} Delete</button><button class="btn btn-sm btn-ghost" id="pt-clear">Clear</button></div>
    ${r.total ? `<div class="table-wrap"><table class="table points-table">
      <thead><tr><th class="check"><input type="checkbox" class="checkbox checkbox-sm" id="pt-all" aria-label="Select this page"></th><th>Recorded at</th><th>Coordinates</th><th class="n">Speed</th><th class="n">Accuracy</th><th>Source</th><th></th></tr></thead>
      <tbody>${r.points.map((p) => {
        const o = ownerOf(p.source)
        return `<tr data-id="${p.id}" class="${pts.selected.has(p.id) ? "is-selected" : ""}">
          <td class="check"><input type="checkbox" class="checkbox checkbox-sm" data-sel="${p.id}" ${pts.selected.has(p.id) ? "checked" : ""} aria-label="Select point"></td>
          <td>${esc(fmt.full.format(new Date(p.ts * 1000)))}</td>
          <td><code>${coord(p.lat)}, ${coord(p.lon)}</code></td>
          <td class="n">${p.speed != null ? esc(speed(p.speed * 3.6)) : '<span class="muted">–</span>'}</td>
          <td class="n">${p.acc != null ? len(p.acc) : '<span class="muted">–</span>'}</td>
          <td class="truncate" title="${esc(p.source)}"><span class="row-tight">${o ? avatar(o, "avatar-xs") : ""}${esc(sourceLabel(p.source))}</span></td>
          <td class="n"><button class="btn btn-ghost btn-xs" data-show="${p.ts}" data-owner="${o?.id || ""}" title="Show this day on the map${o ? ` (${esc(o.name)}'s history)` : ""}" aria-label="Show this day on the map">${icon("map-pin", "w-3")}</button></td></tr>`
      }).join("")}</tbody></table></div>` : `<p class="empty-row">Nothing recorded between ${esc(pts.from)} and ${esc(pts.to)}${pts.source ? ` from ${esc(sourceLabel(pts.source))}` : ""}.</p>`}
    ${pager}`
  const sync = () => {
    const n = pts.selected.size
    $("#pt-selbar").hidden = !n
    $("#pt-selcount").textContent = `${n.toLocaleString()} selected`
    const all = $("#pt-all")
    if (all) { all.checked = n > 0 && pts.rows.every((p) => pts.selected.has(p.id)); all.indeterminate = !all.checked && pts.rows.some((p) => pts.selected.has(p.id)) }
  }
  sync()
  box.onclick = (e) => {
    const pg = e.target.closest("[data-page]")
    if (pg && !pg.disabled) { pts.page = +pg.dataset.page; loadPoints(); return }
    const sh = e.target.closest("[data-show]")
    if (sh) showDayOf(sh)
  }
  box.onchange = (e) => {
    const id = e.target.dataset.sel
    if (id) {
      e.target.checked ? pts.selected.add(+id) : pts.selected.delete(+id)
      e.target.closest("tr").classList.toggle("is-selected", e.target.checked)
    } else if (e.target.id === "pt-all") {
      pts.rows.forEach((p) => (e.target.checked ? pts.selected.add(p.id) : pts.selected.delete(p.id)))
      $$("[data-sel]", box).forEach((c) => { c.checked = e.target.checked; c.closest("tr").classList.toggle("is-selected", e.target.checked) })
    } else if (e.target.id === "pt-size") {
      pts.size = +e.target.value
      pts.page = 0
      loadPoints()
      return
    }
    sync()
  }
  $("#pt-clear").onclick = () => { pts.selected.clear(); loadPoints() }
  $("#pt-find-strays").onclick = findStrays
  $("#pt-delete").onclick = async (e) => {
    const ids = [...pts.selected]
    if (!ids.length) return
    const done = busyButton(e.currentTarget)
    if (!done) return
    try {
      const del = await api("api/points/delete", { method: "POST", body: { ids } })
      pts.selected.clear()
      toast(`Deleted ${del.deleted.toLocaleString()} ${del.deleted === 1 ? "point" : "points"}`, "success", {
        label: "Undo",
        fn: async () => { try { await api(`api/edits/${del.edit}/undo`, { method: "POST" }); toast("Undone", "success"); await afterDataChange(); loadPoints() } catch (err) { toast(err.message, "error") } },
      })
      await afterDataChange()
      loadPoints()
    } catch (err) { toast(err.message, "error"); done() }
  }
}

// "Show this day on the map" from a point: the day of that point, as the history of the person it belongs to
// (with Person = Everyone it may be someone else's than the one shown on the map).
function showDayOf(btn) {
  const ts = Number(btn.dataset.show)
  if (!ts) return
  showPeriod(ts, ts, Number(btn.dataset.owner) || null, { timeline: true })
}

// Stray points: a point that cannot be real (one on another continent between two at home). The map and the
// timeline already leave them out; this lists them, so they can be deleted for good.
async function findStrays() {
  const box = $("#pt-strays")
  const user = pts.user || S.userId
  if (!user) return toast("Choose a person first", "error")
  box.innerHTML = `<p class="muted text-sm"><span class="spinner"></span> Looking through ${esc(pts.from)} to ${esc(pts.to)}…</p>`
  const q = rangeQuery()
  q.set("user", user)
  q.delete("source")
  try {
    const r = await api("api/points/strays?" + q)
    if (!r.total) { box.innerHTML = `<p class="hint">${icon("check", "w-4 text-success")} No stray points between ${esc(pts.from)} and ${esc(pts.to)}.</p>`; return }
    const sel = new Set(r.strays.map((s) => s.id))
    const paint = () => {
      box.innerHTML = `<div class="stray-box"><p><b>${r.total.toLocaleString()} stray ${r.total === 1 ? "point" : "points"}</b> in this range${r.total > r.strays.length ? ` (showing ${r.strays.length})` : ""}. They are already left out of the map and the timeline; deleting them removes them for good (you can undo it).</p>
        <table class="table"><tbody>${r.strays.map((s) => `<tr><td class="check"><input type="checkbox" class="checkbox checkbox-sm" data-stray="${s.id}" ${sel.has(s.id) ? "checked" : ""} aria-label="Select"></td>
          <td>${esc(fmt.full.format(new Date(s.ts * 1000)))}</td><td><code>${coord(s.lat)}, ${coord(s.lon)}</code></td>
          <td class="muted">${esc(dist(s.away_m))} from where ${esc(sourceLabel(s.source))} was ${esc(durShort(s.gap_s))} earlier</td>
          <td class="n"><button class="btn btn-ghost btn-xs" data-show="${s.ts}" data-owner="${esc(user)}" title="Show this day on the map" aria-label="Show this day on the map">${icon("map-pin", "w-3")}</button></td></tr>`).join("")}</tbody></table>
        <div class="row-tight"><button class="btn btn-sm btn-outline-error" id="stray-del" ${sel.size ? "" : "disabled"}>${icon("trash-2", "w-4")} Delete ${sel.size} selected</button><button class="btn btn-sm btn-ghost" id="stray-close">Close</button></div></div>`
      $("#stray-close").onclick = () => (box.innerHTML = "")
      $$("[data-stray]", box).forEach((c) => (c.onchange = () => { c.checked ? sel.add(Number(c.dataset.stray)) : sel.delete(Number(c.dataset.stray)); $("#stray-del").disabled = !sel.size; $("#stray-del").lastChild.textContent = ` Delete ${sel.size} selected` }))
      $("#stray-del").onclick = async (e) => {
        const done = busyButton(e.currentTarget)
        if (!done) return
        try {
          const del = await api("api/points/delete", { method: "POST", body: { ids: [...sel] } })
          toast(`Deleted ${del.deleted.toLocaleString()} ${del.deleted === 1 ? "point" : "points"}`, "success", {
            label: "Undo",
            fn: async () => { try { await api(`api/edits/${del.edit}/undo`, { method: "POST" }); toast("Undone", "success"); await afterDataChange(); loadPoints() } catch (err) { toast(err.message, "error") } },
          })
          await afterDataChange()
          loadPoints()
        } catch (err) { toast(err.message, "error"); done() }
      }
    }
    paint()
  } catch (err) { box.innerHTML = `<p class="text-error text-sm">${esc(err.message)}</p>` }
}

// ---------------------------------------------------------------- imports
const queue = [] // {file, status, pct, result, error}
let uploading = false

const dirSlug = (name) => name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "person"

async function renderImports(body, live = () => true) {
  const [imported, formats] = await Promise.all([api("api/imports"), api("api/formats")])
  S.app = (await api("api/settings/app").catch(() => null))?.values
  if (!live()) return
  const imports = groupImports(imported)
  body.innerHTML = `
  <div class="card">
    <div class="card-head"><h2>New import</h2>
      <label class="row-tight muted text-sm">For <select class="select select-sm" id="imp-user">${userOptions(S.userId)}<option value="">Nobody (assign later)</option></select></label></div>
    <div class="dropzone" id="dropzone" tabindex="0" role="button">
      ${icon("upload", "dropzone__icon")}
      <p><b>Drop files here</b> or click to choose. Several at once is fine.</p>
      <p class="muted text-sm">${formats.map(esc).join(" · ")}</p>
      <input type="file" id="imp-file" multiple hidden>
      <input type="file" id="imp-dir" webkitdirectory hidden>
    </div>
    <p class="hint">Years of daily files? Put them in one <b>zip</b> and drop that, or <button type="button" class="link-btn" id="imp-pick-dir">choose a folder</button> and every location file in it is imported. Importing the same data twice never makes duplicates. A Moonpebble <b>backup</b> zip restores here too.</p>
    <label class="toggle-row"><input type="checkbox" class="toggle toggle-sm" id="imp-thin" ${(S.app?.thin_imports ?? true) ? "checked" : ""}><span><span class="label-text">Skip repeated positions</span><small>A position the same as the one before (within 1 m) is left out. The first and last of a still period are kept, and movement never is.</small></span></label>
    <ul class="import-queue" id="import-queue"></ul>
    ${S.cfg.watch_dir ? `<p class="hint">${icon("folder-open", "w-4")} Or drop files into <code>${esc(S.cfg.watch_dir)}</code>${S.cfg.watch_dir.startsWith("/share") ? " (Home Assistant's <code>share</code> folder, reachable over Samba)" : ""}. Each person has a folder there named in lower case with hyphens and no spaces, e.g. <code>${esc(S.cfg.watch_dir)}/${esc(dirSlug(currentUser()?.name || "Ana"))}/</code>: files dropped in it are filed under that person. Checked every 30 seconds.</p>` : ""}
    <details class="hint-details"><summary>Where do I get these files?</summary>
      <ul>
        <li><b>Google Timeline on your phone</b>: Settings → Location → Location services → Timeline → Export timeline data. Gives <code>Timeline.json</code> (Android) or <code>location-history.json</code> (iOS).</li>
        <li><b>Google Takeout</b> (older history): takeout.google.com → Location History. Import the whole zip.</li>
        <li><b>Dawarich</b>: Exports → GeoJSON.</li>
        <li><b>OwnTracks</b>: the recorder's <code>.rec</code> files.</li>
        <li><b>Strava, Garmin, Komoot</b>: export activities as GPX or TCX.</li>
        <li><b>Polarsteps</b>: Account → Download my data → <code>locations.json</code>. <b>Swarm</b>: <code>checkins.json</code>; venue names become places.</li>
      </ul>
    </details>
  </div>
  <div class="card">
    <div class="card-head"><h2>Import history</h2><span class="muted text-sm">${imported.length.toLocaleString()} ${imported.length === 1 ? "file" : "files"}${imports.length < imported.length ? ` in ${imports.length} batches` : ""}</span></div>
    <div class="table-wrap"><table class="table" id="import-table">
      <thead><tr>${[["name", "File"], ["format", "Format"], ["person", "Person"], ["range", "Covers"], ["points", "Points", "n"], ["places", "Places", "n"], ["created", "Imported", "n"]].map(([k, l, c]) => `<th class="${c || ""}" aria-sort="none"><button type="button" class="th-sort" data-sort="${k}">${l}<span class="th-sort__arrow" aria-hidden="true"></span></button></th>`).join("")}<th></th></tr></thead>
      <tbody id="import-rows"></tbody>
    </table></div>
  </div>`
  // Sortable like Dawarich's imports table; newest import first until a column is chosen.
  // Whose a row is: one person, several (a batch whose files went to different people), or nobody.
  const ownersOf = (i) => {
    const all = i.sources.map(ownerOf)
    return { people: [...new Set(all.filter(Boolean))], none: all.some((o) => !o) }
  }
  const sortKey = { name: (i) => i.name.toLowerCase(), format: (i) => i.format || "", person: (i) => (ownersOf(i).people[0]?.name || "~").toLowerCase(), range: (i) => i.first || 0, points: (i) => i.points, places: (i) => i.places || 0, created: (i) => i.created }
  let sort = { key: "created", dir: -1 }
  const rangeLabel = (i) => (i.first ? (d(i.first) === d(i.last) ? d(i.first) : `${d(i.first)} – ${d(i.last)}`) : '<span class="muted">no points left</span>')
  const paintRows = () => {
    const rows = [...imports].sort((a, b) => {
      const x = sortKey[sort.key](a), y = sortKey[sort.key](b)
      return (x < y ? -1 : x > y ? 1 : 0) * sort.dir
    })
    $("#import-rows").innerHTML = rows.map((i) => {
      const { people, none } = ownersOf(i)
      const owner = people.length === 1 ? people[0] : null
      const tip = i.files > 1 ? i.names.slice(0, 20).join(", ") + (i.files > 20 ? ", …" : "") : i.source
      const who = people.length
        ? `<span class="row-tight">${people.slice(0, 3).map((o) => `${avatar(o, "avatar-xs")}${esc(o.name)}`).join(", ")}${people.length > 3 ? ` +${people.length - 3}` : ""}${none ? ` <span class="muted">+ unassigned</span>` : ""}</span>`
        : `<span class="muted">unassigned</span>`
      const dup = dupCount(i)
      const label = i.files > 1 ? `these ${i.files} files` : `“${i.name}”`
      return `<tr><td class="truncate" title="${esc(tip)}">${icon(i.files > 1 ? "layers" : "file-json", "w-4 muted")} ${esc(i.name)}</td>
        <td>${i.format ? `<span class="badge">${esc(i.format)}</span>` : ""}</td>
        <td title="${people.length > 1 || (people.length && none) ? "The files of this batch went to different people" : ""}">${who}</td>
        <td class="text-sm">${rangeLabel(i)}</td>
        <td class="n">${num(i.points)}${dup ? `<small class="muted"> +${num(dup)} already there</small>` : ""}${i.skipped && i.skipped !== dup ? `<small class="muted"> +${num(i.skipped)} skipped</small>` : ""}</td>
        <td class="n">${i.places ? num(i.places) : ""}</td><td class="n">${d(i.created)}</td>
        <td class="n"><span class="row-tight">${i.first && owner ? `<button class="btn btn-ghost btn-xs" data-showimp="${i.first}:${i.last}:${owner.id}" title="Show ${esc(owner.name)}'s history for these dates on the map" aria-label="Show ${esc(i.name)} on the map">${icon("map-pin", "w-3")}</button>` : ""}<button class="btn btn-ghost btn-xs btn-error" data-delsrc="${esc(JSON.stringify(i.sources))}" data-delname="${esc(label)}" title="Delete these points" aria-label="Delete the points from ${esc(label)}">${icon("trash-2", "w-3")}</button></span></td></tr>`
    }).join("") || `<tr><td colspan="8" class="empty-row">No imports yet.</td></tr>`
    $$("#import-table th").forEach((th) => {
      const b = $(".th-sort", th)
      if (!b) return
      const on = b.dataset.sort === sort.key
      th.setAttribute("aria-sort", on ? (sort.dir > 0 ? "ascending" : "descending") : "none")
      $(".th-sort__arrow", b).textContent = on ? (sort.dir > 0 ? " ↑" : " ↓") : ""
    })
  }
  paintRows()
  $("#import-table thead").onclick = (e) => {
    const b = e.target.closest("[data-sort]")
    if (!b) return
    sort = { key: b.dataset.sort, dir: sort.key === b.dataset.sort ? -sort.dir : b.dataset.sort === "name" || b.dataset.sort === "format" || b.dataset.sort === "person" ? 1 : -1 }
    paintRows()
  }
  renderQueue()
  const dz = $("#dropzone")
  dz.onclick = () => $("#imp-file").click()
  dz.onkeydown = (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); $("#imp-file").click() } }
  dz.ondragover = (e) => { e.preventDefault(); dz.classList.add("over") }
  dz.ondragleave = () => dz.classList.remove("over")
  dz.ondrop = (e) => { e.preventDefault(); dz.classList.remove("over"); enqueue([...e.dataTransfer.files]) }
  $("#imp-file").onchange = (e) => { enqueue([...e.target.files]); e.target.value = "" }
  $("#imp-pick-dir").onclick = () => $("#imp-dir").click()
  $("#imp-dir").onchange = (e) => {
    const ok = /\.(json|geojson|gpx|kml|kmz|tcx|csv|tsv|rec|zip)$/i
    const files = [...e.target.files].filter((f) => ok.test(f.name)).sort((a, b) => a.name.localeCompare(b.name))
    e.target.value = ""
    if (!files.length) return toast("No location files in that folder", "error")
    enqueue(files)
  }
  body.onclick = deleteSourceHandler
}

let uidSeq = 0
function enqueue(files) {
  const user = $("#imp-user")?.value || ""
  const thin = $("#imp-thin") ? $("#imp-thin").checked : true
  const batch = uploadId() // everything picked or dropped at once is one batch
  files.forEach((file) => queue.push({ uid: ++uidSeq, file, user, thin, batch, status: "waiting", pct: 0 }))
  renderQueue()
  pump()
}

// What an import did and where it went: whose history, which dates, and a way to see it.
const range = (a, b) => (!a ? "" : d(a) === d(b) ? d(a) : `${d(a)} – ${d(b)}`)
function doneLine(r, q) {
  if (!r) return ""
  // Deleted since (from the history below): nothing left to look at.
  if (q?.deleted) return `<span class="muted">${icon("trash-2", "w-4")} Deleted</span>`
  const points = Number(r.points) || 0, skipped = Number(r.skipped) || 0, dup = dupCount(r)
  // A file in which nothing could be read is not a success, even if it didn't fail.
  if (!points && !skipped && !dup && !r.places) return `<span class="text-warning">${icon("circle-alert", "w-4")} No positions found in this file.</span> <small class="muted">Is it a location history export? The formats that work are listed above.</small>`
  const bits = [`${num(points)} new ${points === 1 ? "point" : "points"}`]
  if (r.places) bits.push(`${num(r.places)} ${r.places === 1 ? "place" : "places"}`)
  let tail = ""
  if (dup) {
    tail = ` <small class="muted">${num(dup)} already there.</small>`
    if (skipped && skipped !== dup) tail += ` <small class="muted">(${num(skipped)} skipped)</small>`
  } else if (!points && skipped) tail = ` <small class="muted">Nothing new: all ${num(skipped)} points were already here.</small>`
  else if (skipped) tail = ` <small class="muted">(${num(skipped)} already here or unusable)</small>`
  if (r.repeats) tail += ` <small class="muted">${num(r.repeats)} repeated positions skipped.</small>`
  const where = r.user_name ? ` for ${esc(r.user_name)}` : ""
  const dates = r.first ? ` · ${range(r.first, r.last)}` : ""
  const view = r.first && r.user_id ? ` <button type="button" class="btn btn-ghost btn-xs" data-showimp="${r.first}:${r.last}:${r.user_id}">${icon("map-pin", "w-3")} View on the map</button>` : ""
  const warn = points && !r.user_id ? ` <span class="text-warning">Not given to anyone yet, so it is on no one's map. <a href="#data/people">Assign it</a></span>` : ""
  // Nothing new because it was all there already: say so plainly, not as a green success.
  if (!points && !r.places) return `<span class="muted">${icon("info", "w-4")} Nothing new${where}${dates}</span>${view}${tail}`
  return `<span class="text-success">${icon("check", "w-4")} ${bits.join(", ")}${where}${dates}</span>${view}${warn}${tail}`
}
// An error that trying again can't fix (the file itself is the problem): no Retry for those.
const hopeless = (err) => /unsupported|not a valid|no positions|empty file/i.test(err || "")

const active = (q) => q.status === "waiting" || q.status === "uploading" || q.status === "processing"
const finished = (q) => q.status === "done" || q.status === "failed"

function renderQueue() {
  const ul = $("#import-queue")
  if (!ul) return
  const bar = [
    queue.some(active) ? `<button type="button" class="btn btn-ghost btn-xs" data-q="cancel-all">Cancel all pending</button>` : "",
    queue.some(finished) ? `<button type="button" class="btn btn-ghost btn-xs" data-q="clear">Clear finished</button>` : "",
  ].join("")
  const head = queue.length && bar ? `<li class="import-queue__bar">${bar}</li>` : ""
  if (queue.length > 12) {
    const done = queue.filter((q) => q.status === "done" && !q.deleted), failed = queue.filter((q) => q.status === "failed")
    const pts = done.reduce((n, q) => n + (q.result?.points || 0), 0)
    const dups = done.reduce((n, q) => n + dupCount(q.result), 0)
    const cur = queue.find((q) => q.status === "uploading" || q.status === "processing")
    const firsts = done.map((q) => q.result?.first).filter(Boolean), lasts = done.map((q) => q.result?.last).filter(Boolean)
    const owners = new Set(done.map((q) => q.result?.user_id || 0))
    const who = owners.size === 1 && [...owners][0] ? done.find((q) => q.result?.user_name)?.result.user_name : ""
    const ofRange = firsts.length ? ` · ${range(Math.min(...firsts), Math.max(...lasts))}` : ""
    const over = !cur && !queue.some(active)
    const view = over && firsts.length && who ? ` <button type="button" class="btn btn-ghost btn-xs" data-showimp="${Math.min(...firsts)}:${Math.max(...lasts)}:${[...owners][0]}">${icon("map-pin", "w-3")} View on the map</button>` : ""
    const finishedN = queue.filter(finished).length
    ul.innerHTML = head + `<li class="import-queue__item"><span>${cur ? `<span class="spinner"></span> ${cur.status === "uploading" ? "Uploading" : "Importing"} ${esc(cur.file.name)} · ` : ""}${num(finishedN)} of ${num(queue.length)} files</span><span class="import-queue__state"><span class="${pts ? "text-success" : "muted"}">${num(pts)} new points${who ? ` for ${esc(who)}` : ""}${ofRange}</span>${dups ? ` <small class="muted">${num(dups)} already there</small>` : ""}${view}</span></li>` +
      failed.slice(0, 20).map(failedRow).join("")
  } else {
    ul.innerHTML = head + queue.map((q) => {
      const r = q.result
      const state = {
        waiting: `<span class="muted">Waiting</span>`,
        uploading: `<progress max="100" value="${q.pct}"></progress><span class="muted text-sm">${Math.round(q.pct)}%</span>`,
        processing: `<span class="spinner"></span><span class="muted">${q.waiting ? "Waiting for another import…" : "Importing…"}</span>`,
        done: doneLine(r, q),
        failed: `<span class="text-error">${icon("circle-alert", "w-4")} ${esc(q.error)}</span>`,
      }[q.status]
      const acts = active(q) ? `<button type="button" class="btn btn-ghost btn-xs" data-q="cancel" data-uid="${q.uid}">Cancel</button>`
        : (q.status === "failed" && !hopeless(q.error) ? `<button type="button" class="btn btn-ghost btn-xs" data-q="retry" data-uid="${q.uid}">Retry</button>` : "") + `<button type="button" class="btn btn-ghost btn-xs btn-square" data-q="dismiss" data-uid="${q.uid}" title="Remove from the list" aria-label="Remove from the list">${icon("x", "w-3")}</button>`
      return `<li class="import-queue__item"><span class="truncate">${icon("file-json", "w-4 muted")} ${esc(q.file.name)} <small class="muted">${fileSize(q.file.size)}${r?.format ? " · " + esc(r.format) : ""}</small></span><span class="import-queue__state">${state}</span><span class="import-queue__acts">${acts}</span></li>`
    }).join("")
  }
  ul.onclick = queueClick
}
const failedRow = (q) => `<li class="import-queue__item"><span class="truncate">${icon("file-json", "w-4 muted")} ${esc(q.file.name)}</span><span class="import-queue__state"><span class="text-error">${icon("circle-alert", "w-4")} ${esc(q.error)}</span></span><span class="import-queue__acts">${hopeless(q.error) ? "" : `<button type="button" class="btn btn-ghost btn-xs" data-q="retry" data-uid="${q.uid}">Retry</button>`}<button type="button" class="btn btn-ghost btn-xs btn-square" data-q="dismiss" data-uid="${q.uid}" aria-label="Remove from the list">${icon("x", "w-3")}</button></span></li>`

function queueClick(e) {
  const b = e.target.closest("[data-q]")
  if (!b) return
  const q = queue.find((x) => x.uid === Number(b.dataset.uid))
  const drop = (pred) => { for (let i = queue.length - 1; i >= 0; i--) if (pred(queue[i])) queue.splice(i, 1) }
  switch (b.dataset.q) {
    case "cancel": if (q) cancelItem(q); break
    case "dismiss": if (q) drop((x) => x === q); break
    case "retry": if (q) { q.status = "waiting"; q.pct = 0; delete q.error; pump() } break
    case "clear": drop(finished); break
    case "cancel-all": queue.filter(active).forEach(cancelItem); break
  }
  renderQueue()
}

// Waiting items just leave. One that is uploading or being imported is told to stop: the partial upload is
// thrown away, and an import that had started is undone, so a cancel never leaves half a file behind.
function cancelItem(q) {
  if (q.status === "waiting") {
    queue.splice(queue.indexOf(q), 1)
  } else if (q.status === "uploading" || q.status === "processing") {
    q.canceled = true
    q.ctl?.abort()
    if (q.id) fetch("api/import/job?id=" + q.id, { method: "DELETE" }).catch(() => {})
  }
  renderQueue()
}

async function pump() {
  if (uploading) return
  const next = queue.find((q) => q.status === "waiting")
  if (!next) return
  uploading = true
  next.status = "uploading"
  renderQueue()
  try {
    next.result = await upload(next)
    next.status = "done"
    if (!queue.some((q) => q.status === "waiting")) await afterDataChange()
  } catch (e) {
    if (next.canceled) queue.splice(queue.indexOf(next), 1)
    else { next.status = "failed"; next.error = e.message }
  }
  uploading = false
  if (tab === "imports" && !$("#page-data").hidden && !queue.some((q) => q.status === "waiting")) {
    const keep = [...queue]
    const token = dataToken
    try { await renderImports($("#data-body"), () => token === dataToken && tab === "imports") } catch {}
    queue.splice(0, queue.length, ...keep)
    renderQueue()
  } else renderQueue()
  pump()
}

// Home Assistant's proxy refuses a request body above some size ("413 Content Too Large"), so a file goes up
// in pieces, each appended on the server. A piece that is refused as too large is halved and sent again; one
// that fails on the network is retried; if the answer to one got lost, the server says where it has got to.
const CHUNK = 4 << 20, MIN_CHUNK = 128 << 10
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
const uploadId = () => Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("") + Date.now().toString(36)

async function upload(q) {
  q.id = uploadId()
  q.ctl = new AbortController()
  const { signal } = q.ctl
  const size = q.file.size
  const query = (extra) => new URLSearchParams({ id: q.id, name: q.file.name, ...(q.user ? { user: q.user } : {}), thin: q.thin === false ? "0" : "1", batch: q.batch, ...extra })
  let off = 0, chunk = CHUNK, failures = 0
  for (;;) {
    const end = Math.min(size, off + chunk), last = end >= size
    let res
    try {
      res = await fetch("api/import/chunk?" + query({ offset: off, ...(last ? { last: "1" } : {}) }), { method: "POST", body: q.file.slice(off, end), signal, headers: { "Content-Type": "application/octet-stream" } })
    } catch {
      if (signal.aborted) throw new Error("canceled")
      if (++failures > 5) throw new Error("The connection keeps dropping. Check it and try again.")
      await sleep(1000 * failures)
      continue
    }
    const body = await res.json().catch(() => ({}))
    if (res.status === 413 && !body.error && chunk > MIN_CHUNK) { chunk = Math.max(MIN_CHUNK, chunk >> 1); continue } // the proxy's refusal has no JSON body
    if (res.status === 409 && typeof body.have === "number") { off = body.have; continue }
    if (res.status >= 500 && ++failures <= 5) { await sleep(1000 * failures); continue }
    if (!res.ok) throw new Error(body.error || res.statusText || `Upload failed (${res.status})`)
    failures = 0
    off = end
    q.pct = size ? (off / size) * 100 : 100
    renderQueue()
    if (last) break
  }
  q.status = "processing"
  renderQueue()
  let misses = 0
  for (;;) {
    await sleep(1200)
    let job
    try {
      const r = await fetch("api/import/job?id=" + q.id, { signal })
      if (!r.ok) throw new Error(String(r.status))
      job = await r.json()
      misses = 0
    } catch {
      if (signal.aborted) throw new Error("canceled")
      if (++misses > 20) throw new Error("Lost touch with the import. It may still finish: check the import list.")
      continue
    }
    if (q.waiting !== job.waiting) { q.waiting = job.waiting; renderQueue() }
    if (job.state === "done") return job.result
    if (job.state === "failed") throw new Error(job.error || "Import failed")
    if (job.state === "canceled") throw new Error("canceled")
  }
}

async function deleteSourceHandler(e) {
  const show = e.target.closest("[data-showimp]")
  if (show) {
    const [from, to, owner] = show.dataset.showimp.split(":")
    return showPeriod(+from, +to, owner ? +owner : null)
  }
  const del = e.target.closest("[data-delsrc]")
  if (!del || del.disabled) return
  let srcs = [del.dataset.delsrc]
  if (srcs[0].startsWith("[")) try { srcs = JSON.parse(srcs[0]) } catch {}
  // Name what goes as the user knows it: the file, not the internal source ("qa-small (3)").
  const named = del.dataset.delname || (srcs.length > 1 ? `these ${srcs.length} files` : `“${sourceLabel(srcs[0])}”`)
  if (!confirm(`Delete all points from ${named}? This cannot be undone.`)) return
  // Deleting a big import takes a few seconds: the button shows it is working, and a second click does nothing.
  const done = busyButton(del)
  if (!done) return
  const wait = setTimeout(() => toast(`Deleting the points from ${named}…`, "info"), 800)
  try {
    const q = new URLSearchParams(); srcs.forEach((x) => q.append("source", x))
    const r = await api("api/sources?" + q, { method: "DELETE" })
    clearTimeout(wait)
    // The uploads above that brought these files in have nothing left to show on the map.
    queue.forEach((it) => { if (it.result?.source && srcs.includes(it.result.source)) it.deleted = true })
    toast(`Deleted ${num(r.deleted)} ${r.deleted === 1 ? "point" : "points"}`, "success")
    await afterDataChange()
    renderData()
  } catch (err) { clearTimeout(wait); toast(`Couldn't delete: ${err.message}`, "error"); done() }
}

// ---------------------------------------------------------------- places
async function renderPlaces(body, live = () => true) {
  const [zones, haZones] = await Promise.all([api("api/zones"), api("api/ha/zones").catch(() => [])])
  if (!live()) return
  const places = zones.filter((z) => z.id.startsWith("place:"))
  const origin = { user: "named by you", google: "from Google", swarm: "from Swarm" }
  // "Add home" and "Add work" make a place in that group; once there is one, the button has done its job.
  const inGroup = (g) => places.some((p) => (p.group || "").toLowerCase() === g)
  const groupNames = [...new Set([...places.map((p) => p.group).filter(Boolean), "Home", "Work"])]
  body.innerHTML = `
  <div class="card">
    <div class="card-head"><h2>Your places</h2>
      <div class="row-tight"><span class="muted text-sm">${num(places.length)} ${places.length === 1 ? "place" : "places"}</span>
        ${inGroup("home") ? "" : `<button type="button" class="btn btn-sm" data-newplace="Home" data-newgroup="Home">${icon("house", "w-4")} Add home</button>`}
        ${inGroup("work") ? "" : `<button type="button" class="btn btn-sm" data-newplace="Work" data-newgroup="Work">${icon("building-2", "w-4")} Add work</button>`}
        <button type="button" class="btn btn-sm btn-primary" data-newplace="" data-newgroup="">${icon("map-pin-plus", "w-4")} Create place</button></div></div>
    <p class="hint">Names for stops on the timeline. Name one with ✎ on a visit; Google and Swarm imports add the places they know. Your names win over Home Assistant zones and addresses.</p>
    <form class="place-form" id="place-form" hidden>
      <label class="field"><span>Name</span><input class="input input-sm" id="pf-name" required maxlength="80" placeholder="Gym, Grandma's, …"></label>
      <label class="field field--grow"><span>Address or place</span><input class="input input-sm" id="pf-q" type="search" autocomplete="off" placeholder="Search for an address, a shop, a station…"></label>
      <label class="field"><span>Group</span><input class="input input-sm" id="pf-group" list="pf-groups" maxlength="40" placeholder="None" style="width:8rem"></label>
      <datalist id="pf-groups">${groupNames.map((g) => `<option value="${esc(g)}">`).join("")}</datalist>
      <label class="field"><span>Radius</span><span class="row-tight"><input class="input input-sm" id="pf-radius" type="number" min="${lenFromM(10)}" max="${lenFromM(2000)}" value="${lenFromM(75)}" style="width:5.5rem"> ${lenUnit()}</span></label>
      <ul class="search-results place-form__results" id="pf-results"></ul>
      <p class="hint" id="pf-picked">Pick a result, or <button type="button" class="link-btn" id="pf-onmap">choose the spot on the map</button> instead.</p>
      <div class="row-tight"><button class="btn btn-primary btn-sm" type="submit" id="pf-save" disabled>Save place</button><button type="button" class="btn btn-ghost btn-sm" id="pf-cancel">Cancel</button></div>
    </form>
    <div class="chip-list place-groups" id="place-groups">${(() => {
      const gs = [...places.reduce((m, p) => (p.group ? m.set(p.group.toLowerCase(), { name: p.group, n: (m.get(p.group.toLowerCase())?.n || 0) + 1 }) : m), new Map()).values()]
      return gs.length ? `<button type="button" class="chip chip--on" data-gfilter="">All <small class="muted">${places.length}</small></button>` + gs.map((g) => `<button type="button" class="chip" data-gfilter="${esc(g.name.toLowerCase())}" data-gname="${esc(g.name)}"><span class="group-dot" style="background:${groupColor(g.name)}"></span>${esc(g.name)} <small class="muted">${g.n}</small></button>`).join("") + `<span class="row-tight" id="group-tools" hidden><button type="button" class="btn btn-ghost btn-xs" id="group-rename">${icon("pencil", "w-3")} Rename group</button><button type="button" class="btn btn-ghost btn-xs btn-error" id="group-remove">Take places out of this group</button></span>` : ""
    })()}</div>
    <div class="row-tight place-tools">
      <div class="search-wrap"><span>${icon("search")}</span><input class="input input-sm" type="search" id="place-filter" placeholder="Filter places…" aria-label="Filter places"></div>
      <label class="row-tight muted text-sm">Sort by <select class="select select-sm" id="place-sort"><option value="name">Name</option><option value="newest">Newest</option><option value="radius">Radius</option></select></label>
    </div>
    <div class="table-wrap"><table class="table" id="place-table">
      <thead><tr><th>Name</th><th>Group</th><th class="place-loc">Location</th><th class="n">Radius</th><th class="place-acts"><span class="sr-only">Actions</span></th></tr></thead>
      <tbody>${places.map((p) => `<tr data-name="${esc(p.name.toLowerCase())}" data-group="${esc((p.group || "").toLowerCase())}" data-id="${parseInt(String(p.id).replace("place:", ""), 10) || 0}" data-radius="${Math.round(p.radius)}">
        <td><span class="row-tight">${icon("map-pin-check", "w-4 text-success")}<b>${esc(p.name)}</b>${p.origin && p.origin !== "user" ? `<span class="badge badge-sm">${esc(origin[p.origin] || p.origin)}</span>` : ""}</span></td>
        <td>${p.group ? `<span class="group-chip">${esc(p.group)}</span>` : '<span class="muted">–</span>'}</td>
        <td class="muted place-loc"><a class="link" href="https://www.openstreetmap.org/?mlat=${p.lat}&mlon=${p.lon}#map=17/${p.lat}/${p.lon}" target="_blank" rel="noopener">${p.lat.toFixed(5)}, ${p.lon.toFixed(5)}</a></td>
        <td class="n">${len(p.radius)}</td>
        <td class="n place-acts"><button class="btn btn-ghost btn-xs" data-showplace="${p.lat}:${p.lon}" title="Show on the map" aria-label="Show ${esc(p.name)} on the map">${icon("map-pin", "w-3")}</button>
          <button class="btn btn-ghost btn-xs" data-renplace="${esc(p.id)}" data-name="${esc(p.name)}" title="Edit" aria-label="Edit ${esc(p.name)}">${icon("pencil", "w-3")}</button>
          <button class="btn btn-ghost btn-xs btn-error" data-delplace="${esc(p.id)}" data-name="${esc(p.name)}" title="Delete" aria-label="Delete ${esc(p.name)}">${icon("trash-2", "w-3")}</button></td></tr>`).join("")
        || `<tr><td colspan="5" class="empty-row">No named places yet. Use ✎ on a timeline stop.</td></tr>`}</tbody>
    </table></div>
  </div>
  <div class="card">
    <div class="card-head"><h2>Home Assistant zones</h2><span class="muted text-sm">${num(haZones.filter((z) => !z.ignored).length)} of ${num(haZones.length)} in use</span></div>
    <p class="hint">Edit these in Home Assistant under Settings → Areas, labels & zones. Use the eye to ignore a zone you only use for Home Assistant's own purposes: Moonpebble then acts as if it did not exist (people are still tracked normally).</p>
    <div class="chip-list">${haZones.map((z) => `<span class="chip${z.ignored ? " chip--off" : ""}">${icon("house", "w-3")} <span>${esc(z.name)}</span> <small class="muted">${len(z.radius)}${z.ignored ? " · ignored" : ""}</small>${S.me?.is_admin ? `<button type="button" class="chip__btn" data-togzone="${esc(z.id)}" title="${z.ignored ? "Use this zone again" : "Ignore this zone"}" aria-label="${z.ignored ? "Use" : "Ignore"} ${esc(z.name)}">${icon(z.ignored ? "eye-off" : "eye", "w-3")}</button>` : ""}</span>`).join("") || `<span class="muted">No zones (Home Assistant not connected?)</span>`}</div>
  </div>`
  body.dataset.ignored = JSON.stringify(haZones.filter((z) => z.ignored).map((z) => z.id))
  let groupOnly = ""
  const filterPlaces = () => {
    const q = $("#place-filter").value.toLowerCase()
    $$("#place-table tbody tr[data-name]").forEach((tr) => (tr.hidden = !((tr.dataset.name + " " + (tr.dataset.group || "")).includes(q) && (!groupOnly || tr.dataset.group === groupOnly))))
  }
  $("#place-filter").oninput = filterPlaces
  // Groups: filter the table by one, rename it (renaming to an existing group merges them), or empty it.
  $("#place-groups").onclick = async (e) => {
    const chip = e.target.closest("[data-gfilter]")
    if (chip) {
      groupOnly = chip.dataset.gfilter
      $$("#place-groups [data-gfilter]").forEach((c) => c.classList.toggle("chip--on", c === chip))
      const tools = $("#group-tools")
      if (tools) { tools.hidden = !groupOnly || !S.me?.is_admin; tools.dataset.name = chip.dataset.gname || "" }
      return filterPlaces()
    }
    const name = $("#group-tools")?.dataset.name
    if (!name) return
    try {
      if (e.target.closest("#group-rename")) {
        const to = prompt(`Rename the group “${name}” to (an existing group's name merges them):`, name)
        if (!to?.trim() || to.trim() === name) return
        await api("api/groups/rename", { method: "POST", body: { from: name, to: to.trim() } })
        toast(`Renamed to “${to.trim()}”`, "success")
      } else if (e.target.closest("#group-remove")) {
        if (!confirm(`Take every place out of the group “${name}”? The places stay; they just are not in a group.`)) return
        await api("api/groups/rename", { method: "POST", body: { from: name, to: "" } })
        toast("Group removed", "success")
      } else return
      await afterDataChange(); renderData()
    } catch (err) { toast(err.message, "error") }
  }
  // Sorting reorders the rows in place.
  $("#place-sort").onchange = (e) => {
    const tb = $("#place-table tbody")
    const rows = $$("tr[data-name]", tb)
    const by = { name: (a, b) => a.dataset.name.localeCompare(b.dataset.name), newest: (a, b) => b.dataset.id - a.dataset.id, radius: (a, b) => b.dataset.radius - a.dataset.radius }[e.target.value]
    rows.sort(by).forEach((r) => tb.appendChild(r))
  }
  $("#place-sort").onchange({ target: $("#place-sort") })
  // Create a place by name, from an address search (or a spot picked on the map).
  const form = $("#place-form")
  let picked = null, searchT
  const pickReset = () => { picked = null; $("#pf-save").disabled = true; $("#pf-results").innerHTML = "" }
  form.onsubmit = async (e) => {
    e.preventDefault()
    if (!picked) return
    const done = busyButton($("#pf-save"))
    if (!done) return
    try {
      await api("api/places", { method: "POST", body: { name: $("#pf-name").value.trim(), lat: picked.lat, lon: picked.lon, radius: Math.round(lenToM(Number($("#pf-radius").value))) || 75, group: $("#pf-group").value.trim() } })
      toast("Place saved", "success")
      await afterDataChange(); renderData()
    } catch (err) { toast(err.message, "error"); done() }
  }
  $("#pf-cancel").onclick = () => { form.hidden = true; pickReset() }
  $("#pf-onmap").onclick = () => {
    location.hash = "#map"
    setTimeout(() => { $("#tool-place")?.click() }, 150)
  }
  $("#pf-q").oninput = (e) => {
    clearTimeout(searchT)
    const q = e.target.value.trim()
    pickReset()
    if (q.length < 3) return
    searchT = setTimeout(async () => {
      const box = $("#pf-results")
      box.innerHTML = `<li class="muted text-sm">Searching…</li>`
      try {
        const seen = new Set()
        const res = (await api("api/geocode/search?" + new URLSearchParams({ q }))).filter((r) => { const k = r.label + "|" + (r.secondary || ""); return !seen.has(k) && seen.add(k) }).slice(0, 6)
        box.innerHTML = res.length ? res.map((r, i) => `<li><button type="button" class="search-result" data-i="${i}">${icon("map-pin", "w-4")}<span><b>${esc(r.label)}</b>${r.secondary ? `<small>${esc(r.secondary)}</small>` : ""}</span></button></li>`).join("") : `<li class="muted text-sm">Nothing found.</li>`
        box.onclick = (ev) => {
          const b = ev.target.closest(".search-result")
          if (!b) return
          picked = res[+b.dataset.i]
          box.innerHTML = ""
          // The field now says what was picked, not the half-typed search (setting it doesn't fire input).
          $("#pf-q").value = [picked.label, picked.secondary].filter(Boolean).join(", ")
          $("#pf-picked").innerHTML = `${icon("check", "w-4 text-success")} <b>${esc(picked.label)}</b>${picked.secondary ? ` <span class="muted">${esc(picked.secondary)}</span>` : ""}`
          if (!$("#pf-name").value.trim()) $("#pf-name").value = picked.label
          $("#pf-save").disabled = false
        }
      } catch (err) { box.innerHTML = `<li class="muted text-sm">Search failed: ${esc(err.message)}</li>` }
    }, 350)
  }
  body.onclick = async (e) => {
    const np = e.target.closest("[data-newplace]")
    if (np) {
      form.hidden = false
      $("#pf-name").value = np.dataset.newplace
      $("#pf-group").value = np.dataset.newgroup || ""
      ;($("#pf-name").value ? $("#pf-q") : $("#pf-name")).focus()
      return
    }
    const sp = e.target.closest("[data-showplace]")
    if (sp) { const [lat, lon] = sp.dataset.showplace.split(":").map(Number); return showPlace(lat, lon) }
    const dp = e.target.closest("[data-delplace]")
    if (dp) {
      if (dp.disabled || !confirm(`Delete the place “${dp.dataset.name || "this place"}”? Visits there go back to their address.`)) return
      const done = busyButton(dp)
      if (!done) return
      try {
        await api(`api/places/${encodeURIComponent(dp.dataset.delplace)}`, { method: "DELETE" })
        toast("Place deleted", "success")
        await afterDataChange(); renderData()
      } catch (err) { toast(`Couldn't delete the place: ${err.message}`, "error"); done() }
      return
    }
    const rp = e.target.closest("[data-renplace]")
    if (rp) {
      const p = places.find((x) => x.id === rp.dataset.renplace)
      if (p && await openPlaceEditor({ lat: p.lat, lon: p.lon, zone: p.id })) { await afterDataChange(); renderData() }
      return
    }
    const tz = e.target.closest("[data-togzone]")
    if (tz) {
      if (tz.disabled) return
      const ids = new Set(JSON.parse(body.dataset.ignored || "[]"))
      ids.has(tz.dataset.togzone) ? ids.delete(tz.dataset.togzone) : ids.add(tz.dataset.togzone)
      tz.disabled = true
      try {
        await api("api/ha/zones/ignored", { method: "PUT", body: { ids: [...ids] } })
        await afterDataChange(); renderData()
      } catch (err) { toast(err.message, "error"); tz.disabled = false }
    }
  }
}

// ---------------------------------------------------------------- notes
// Everything written down: a person's notes on visits and days, and the notes on places.
async function renderNotes(body, live = () => true) {
  const u = currentUser()
  if (!u) { body.innerHTML = `<div class="card"><p class="muted">No people yet.</p></div>`; return }
  let q = ""
  const label = { visit: "Visit", day: "Day", place: "Place" }
  let paintSeq = 0
  const paint = async () => {
    const seq = ++paintSeq
    let notes
    try { notes = await api("api/notes?" + new URLSearchParams({ user: u.id, ...(q ? { q } : {}) })) } catch (err) {
      const list = $("#notes-list")
      if (live() && seq === paintSeq && list) list.innerHTML = `<li class="empty-row text-error">${icon("circle-alert", "w-4")} Couldn't load the notes: ${esc(err.message)} <button type="button" class="link-btn" id="notes-retry">Try again</button></li>`
      if ($("#notes-retry")) $("#notes-retry").onclick = paint
      return
    }
    // Only the newest search, on the Notes tab still open, gets painted.
    if (!live() || seq !== paintSeq || !$("#notes-list")) return
    $("#notes-list").innerHTML = notes.length ? notes.map((n) => {
      const when = n.kind === "visit" ? fmt.full.format(new Date(n.start * 1000)) : n.kind === "day" ? n.ref : ""
      const go = n.kind === "visit" ? ymdOf(new Date(n.start * 1000)) : n.kind === "day" ? n.ref : ""
      return `<li class="note-item"><div class="note-item__head"><span class="badge badge-sm">${label[n.kind]}</span><b>${esc(n.label || when || "")}</b><span class="muted text-sm">${esc(n.kind === "visit" ? when : "")}</span>
        <span class="note-item__acts">${go ? `<a class="btn btn-ghost btn-xs" href="#map/day/${go}" title="Show this day">${icon("map-pin", "w-3")}</a>` : ""}<button class="btn btn-ghost btn-xs" data-note-edit="${n.id}" title="Edit">${icon("pencil", "w-3")}</button><button class="btn btn-ghost btn-xs btn-error" data-note-del="${n.id}" title="Delete">${icon("trash-2", "w-3")}</button></span></div>
        <p class="note-item__body">${esc(n.body)}</p></li>`
    }).join("") : `<li class="empty-row">${q ? "No notes match." : "No notes yet. Add one from a visit's ✎ on the timeline, from the note button on a day, or on a place."}</li>`
    $("#notes-list").onclick = async (e) => {
      const ed = e.target.closest("[data-note-edit]"), del = e.target.closest("[data-note-del]")
      const n = notes.find((x) => x.id === Number((ed || del)?.dataset.noteEdit || (ed || del)?.dataset.noteDel))
      if (!n || (ed || del).disabled) return
      let text = ""
      if (ed) {
        text = await noteDialog({ title: `${label[n.kind]} note`, sub: n.label || "", body: n.body })
        if (text === null) return
      } else if (!confirm("Delete this note? This cannot be undone.")) return
      if (del) del.disabled = true
      try {
        await api("api/notes", { method: "PUT", body: { kind: n.kind, user: n.user, ref: n.ref, start: n.start, end: n.end, label: n.label, body: text } })
        await afterDataChange(); paint()
      } catch (err) { toast(err.message, "error"); if (del) del.disabled = false }
    }
  }
  body.innerHTML = `<div class="card"><div class="card-head"><h2>Notes</h2><span class="muted text-sm">${esc(u.name)}'s, and the notes on places</span></div>
    <div class="search-wrap" style="max-width:24rem"><span>${icon("search")}</span><input class="input input-sm" type="search" id="notes-q" placeholder="Search notes…" aria-label="Search notes"></div>
    <ul class="note-list" id="notes-list"></ul></div>`
  let t
  $("#notes-q").oninput = (e) => { clearTimeout(t); t = setTimeout(() => { q = e.target.value.trim(); paint() }, 250) }
  paint()
}

// ---------------------------------------------------------------- people
async function renderPeople(body, live = () => true) {
  // api/persons is empty or fails while Home Assistant can't be reached; that must not look like "no link".
  const [haPersons, unassigned, sources, imports] = await Promise.all([api("api/persons").catch(() => null), api("api/sources/unassigned"), api("api/sources"), api("api/imports")])
  const users = await api("api/users")
  if (!live()) return
  S.users = users
  const persons = haPersons || []
  const admin = S.me?.is_admin
  // Every source except the ones that are someone's linked HA person (those
  // come with the person, not as an attachment).
  const linked = new Set(S.users.map((u) => u.person).filter(Boolean))
  const allSources = sources.map((s) => s.source).filter((s) => !linked.has(s))
  const personName = (ent) => persons.find((p) => p.entity === ent)?.name
  body.innerHTML = `
  <div class="card">
    <div class="card-head"><h2>Everyone</h2>${admin ? `<button class="btn btn-primary btn-sm" id="add-user">${icon("user-plus", "w-4")} Add person</button>` : ""}</div>
    <p class="hint">Everyone who can open Home Assistant can see everyone here. ${admin ? "Link each person to a Home Assistant person so their phone records automatically; attach imports to them too." : "Only Home Assistant administrators can change people."}</p>
    <div class="people-grid">${S.users.map((u) => `
      <div class="person-card${u.id === S.userId ? " person-card--current" : ""}" data-uid="${u.id}">
        <div class="person-card__head">${avatar(u, "avatar-lg")}
          <div><b>${esc(u.name)}</b>${u.id === S.me?.user_id ? ' <span class="badge badge-sm">you</span>' : ""}
            <small>${u.person ? `${icon("house", "w-3")} ${esc(personName(u.person) || u.person)}${u.ha_user_id ? "" : ' <span class="muted">(no HA login)</span>'}` : `<span class="muted">Not linked to Home Assistant</span>`}</small></div>
        </div>
        <div class="person-card__stats"><span>Last seen <b>${d(u.last)}</b></span></div>
        <div class="person-card__actions">
          <button class="btn btn-sm" data-view="${u.id}">${icon("map", "w-4")} View history</button>
          ${admin ? `<button class="btn btn-ghost btn-sm" data-edit="${u.id}">${icon("pencil", "w-4")} Edit</button>` : ""}
        </div>
      </div>`).join("") || `<p class="muted">No people yet.${admin ? " Add one, or they appear automatically from Home Assistant." : ""}</p>`}
    </div>
  </div>
  ${unassigned.length ? `<div class="card">
    <div class="card-head"><h2>Unassigned data</h2><span class="muted text-sm">${num(unassigned.length)} ${unassigned.length === 1 ? "file" : "files"}</span></div>
    <p class="hint">Points nobody owns yet. ${admin ? "Give them to a person to see them on their timeline." : ""}</p>
    <div class="table-wrap"><table class="table"><thead><tr><th>Source</th><th class="n">Points</th><th>Range</th><th></th></tr></thead><tbody>
    ${batchesOf(unassigned.map((x) => x.source), imports, Object.fromEntries(unassigned.map((x) => [x.source, x.count]))).map((g) => {
      const rows = unassigned.filter((x) => g.sources.includes(x.source))
      const n = rows.reduce((t, x) => t + x.count, 0), first = Math.min(...rows.map((x) => x.first)), last = Math.max(...rows.map((x) => x.last))
      const list = esc(JSON.stringify(g.sources))
      const label = g.files > 1 ? `these ${g.files} files` : `“${g.name || sourceLabel(g.source)}”`
      return `<tr><td>${g.files > 1 ? `${num(g.files)} files` : esc(g.name || sourceLabel(g.source))}</td><td class="n">${num(n)}</td><td>${d(first)} – ${d(last)}</td>
      <td class="n">${admin ? `<select class="select select-sm" data-assign="${list}" aria-label="Give ${esc(label)} to a person"><option value="">Give to…</option>${userOptions()}</select>` : ""}
      <button class="btn btn-ghost btn-xs btn-error" data-delsrc="${list}" data-delname="${esc(label)}" title="Delete these points" aria-label="Delete the points from ${esc(label)}">${icon("trash-2", "w-3")}</button></td></tr>`}).join("")}
    </tbody></table></div></div>` : ""}
  <dialog class="modal" id="user-dialog"><form class="modal-box" method="dialog" id="user-form"></form><form method="dialog" class="modal-backdrop"><button>Close</button></form></dialog>`

  const openForm = (u) => {
    const takenPersons = new Set(S.users.filter((x) => x.id !== u?.id).map((x) => x.person).filter(Boolean))
    const owned = new Set(S.users.filter((x) => x.id !== u?.id).flatMap((x) => x.sources))
    // The person's current link is always offered, and chosen, even when Home Assistant doesn't list it right
    // now (not reachable, or the person was renamed there): saving must never unlink them by accident.
    const missing = u?.person && !persons.some((p) => p.entity === u.person)
    const personOpts = (missing ? `<option value="${esc(u.person)}" selected>${esc(u.person)} (not found in Home Assistant right now)</option>` : "")
      + persons.map((p) => `<option value="${esc(p.entity)}" ${u?.person === p.entity ? "selected" : ""} ${takenPersons.has(p.entity) ? "disabled" : ""}>${esc(p.name)} (${esc(p.entity)})${takenPersons.has(p.entity) ? " · taken" : ""}</option>`).join("")
    // On a phone the dialog opens on its title, so the keyboard doesn't pop up over it straight away.
    const touch = document.documentElement.dataset.dl === "phone" || matchMedia("(pointer: coarse)").matches
    $("#user-form").innerHTML = `
      <h3 class="modal-title" ${touch ? 'tabindex="-1" autofocus' : ""}>${u ? "Edit " + esc(u.name) : "Add person"}</h3>
      <label class="form-row form-row--stack"><span class="label-text">Name</span><input class="input" name="name" required value="${esc(u?.name || "")}"></label>
      <label class="form-row form-row--stack"><span class="label-text">Home Assistant person</span>
        <select class="select" name="person"><option value="" ${u?.person ? "" : "selected"}>None</option>${personOpts}</select>
        <small class="muted">${persons.length ? "" : `Home Assistant lists no people right now (it may not be reachable)${u?.person ? "; the current link is kept" : ""}. `}Their phone's location is recorded, and when they open Moonpebble from Home Assistant it starts on their history.</small></label>
      <div class="form-row form-row--stack"><span class="label-text">Color</span><div class="swatches">${["#6366f1", "#ec4899", "#14b8a6", "#f59e0b", "#8b5cf6", "#ef4444", "#22c55e", "#0ea5e9"].map((c) => `<label class="swatch" style="--c:${c}"><input type="radio" name="color" value="${c}" ${(u?.color || "#6366f1") === c ? "checked" : ""}><span></span></label>`).join("")}</div></div>
      <div class="form-row form-row--stack"><span class="label-text">Imported data</span>
        <div class="check-list">${batchesOf(allSources, imports).map((g) => `<label><input type="checkbox" name="sources" value="${esc(JSON.stringify(g.sources))}" ${g.sources.every((x) => u?.sources.includes(x)) ? "checked" : ""}> ${g.files > 1 ? `${g.files} files` : esc(sourceLabel(g.source))}${g.files > 1 && g.first ? ` <small class="muted">${d(g.first)} – ${d(g.last)}</small>` : ""}${g.sources.some((x) => owned.has(x)) ? ` <small class="muted">(moves from ${esc(ownerOf(g.sources.find((x) => owned.has(x)))?.name || "")})</small>` : ""}</label>`).join("") || `<span class="muted text-sm">No imports yet.</span>`}</div></div>
      <div class="modal-action">
        ${u ? `<button type="button" class="btn btn-ghost btn-error btn-sm" id="del-user" style="margin-right:auto">${icon("trash-2", "w-4")} Delete</button>` : ""}
        <button type="button" class="btn btn-sm" value="cancel" id="cancel-user">Cancel</button>
        <button class="btn btn-primary btn-sm" value="save" id="save-user">${u ? "Save" : "Add"}</button>
      </div>`
    const dlg = $("#user-dialog")
    dlg.showModal()
    $("#cancel-user").onclick = () => dlg.close()
    const del = $("#del-user")
    if (del) del.onclick = async () => {
      if (del.disabled || !confirm(`Delete ${u.name}? Their points stay and become unassigned.`)) return
      const done = busyButton(del)
      if (!done) return
      try {
        await api(`api/users/${u.id}`, { method: "DELETE" })
        dlg.close()
        toast(`Deleted ${u.name}`, "success")
        await afterDataChange(); renderData()
      } catch (err) { toast(`Couldn't delete ${u.name}: ${err.message}`, "error"); done() }
    }
    let saving = false
    $("#user-form").onsubmit = async (e) => {
      e.preventDefault()
      if (saving) return
      const f = new FormData(e.target)
      const person = f.get("person") ?? (u?.person || "")
      const payload = { name: f.get("name"), person, color: f.get("color"), sources: f.getAll("sources").flatMap((v) => JSON.parse(v)) }
      saving = true
      const done = busyButton($("#save-user"))
      try {
        if (u) await api(`api/users/${u.id}`, { method: "PUT", body: payload })
        else await api("api/users", { method: "POST", body: payload })
        dlg.close(); await afterDataChange(); renderData()
        toast("Saved", "success")
      } catch (err) { toast(err.message, "error"); done?.() } finally { saving = false }
    }
  }
  body.onclick = async (e) => {
    if (e.target.closest("#add-user")) return openForm(null)
    const ed = e.target.closest("[data-edit]")
    if (ed) return openForm(S.users.find((u) => u.id === Number(ed.dataset.edit)))
    const v = e.target.closest("[data-view]")
    if (v) {
      $(`#user-list [data-user="${v.dataset.view}"]`)?.click()
      location.hash = "#map"
      return
    }
    deleteSourceHandler(e)
  }
  body.onchange = async (e) => {
    const sel = e.target.closest("[data-assign]")
    if (!sel || !sel.value) return
    const u = S.users.find((x) => x.id === Number(sel.value))
    if (!u) { sel.value = ""; return }
    sel.disabled = true
    try {
      await api(`api/users/${u.id}`, { method: "PUT", body: { name: u.name, person: u.person, color: u.color, sources: [...new Set([...u.sources, ...JSON.parse(sel.dataset.assign)])] } })
      toast(`Given to ${u.name}`, "success")
      await afterDataChange(); renderData()
    } catch (err) {
      // Put the select back, so it doesn't look as if the data went to them.
      toast(`Couldn't give it to ${u.name}: ${err.message}`, "error")
      sel.value = ""
      sel.disabled = false
    }
  }
}

// ---------------------------------------------------------------- export
async function renderExport(body, live = () => true) {
  const [st, users, vehicles] = await Promise.all([api("api/export/status"), api("api/users"), api("api/vehicles").then((r) => r.vehicles).catch(() => [])])
  if (!live()) return
  const admin = S.me?.is_admin
  const sel = users.map((u) => `<option value="${u.id}" ${u.id === S.userId ? "selected" : ""}>${esc(u.name)}</option>`).join("")
  const when = (t) => (t ? fmt.full.format(new Date(t * 1000)) : "not yet")
  body.innerHTML = `
  <div class="card">
    <div class="card-head"><h2>Your data, as plain files</h2></div>
    <p class="hint">Everything here is an ordinary file you can open without Moonpebble. GeoJSON and GPX open in almost any mapping tool, and Moonpebble can import its own exports again.</p>
    <div class="export-form">
      <label class="form-row form-row--stack"><span class="label-text">Whose data</span>
        <select class="select" id="ex-user"><option value="">Everyone</option>${sel}</select></label>
      <label class="form-row form-row--stack"><span class="label-text">From</span><input class="input" type="date" id="ex-from"></label>
      <label class="form-row form-row--stack"><span class="label-text">To</span><input class="input" type="date" id="ex-to"></label>
    </div>
    <p class="muted text-sm">Leave the dates empty for everything.</p>
    ${vehicles.length ? `<div class="export-form">
      <label class="form-row form-row--stack"><span class="label-text">Mileage log: vehicle</span>
        <select class="select" id="ex-veh"><option value="">All vehicles</option>${vehicles.map((v) => `<option value="${v.id}">${esc(v.display_text || v.name)}</option>`).join("")}<option value="other">Another vehicle</option></select></label>
      <label class="form-row form-row--stack"><span class="label-text">Mileage log: seat</span>
        <select class="select" id="ex-seat"><option value="">Either seat</option><option value="driver">Only journeys I drove (as the driver)</option><option value="passenger">Only journeys as a passenger</option></select></label>
    </div>` : ""}
    <div class="export-grid">
      <a class="export-tile" id="ex-daily" href="#">${icon("layers", "w-5")}<b>Daily files</b><span>A zip with one GeoJSON file per day (<code>2026/2026-05-31.geojson</code>).</span><em class="export-tile__go">${icon("download", "w-4")} Download .zip</em></a>
      <a class="export-tile" id="ex-geojson" href="#">${icon("download", "w-5")}<b>One GeoJSON file</b><span>Every point in the range, in one file.</span><em class="export-tile__go">${icon("download", "w-4")} Download .geojson</em></a>
      <a class="export-tile" id="ex-mileage" href="#">${icon("car", "w-5")}<b>Mileage log</b><span>A CSV with one row per journey in a vehicle: date, places, distance, vehicle, seat. For a spreadsheet or a business mileage claim. Shows one person's journeys: the one picked above, or you.</span><em class="export-tile__go">${icon("download", "w-4")} Download .csv</em></a>
      <a class="export-tile" id="ex-gpx" href="#">${icon("route", "w-5")}<b>GPX</b><span>For GPS apps and Strava-style tools. Tracks are split where there is a long gap.</span><em class="export-tile__go">${icon("download", "w-4")} Download .gpx</em></a>
    </div>
  </div>
  <div class="card">
    <div class="card-head"><h2>Full backup</h2></div>
    <p class="hint">One zip with every point (a GeoJSON file per month) plus your people, places, imports, trips, reviews and settings. To restore, drop the zip on <a href="#data/imports">Imports</a> on a new install; on an existing one it only adds what is missing and never overwrites.</p>
    <p>${admin ? `<a class="btn btn-primary btn-sm" href="api/backup.zip" download>${icon("download", "w-4")} Download backup</a>` : `<span class="muted text-sm">Only Home Assistant administrators can download a backup.</span>`}</p>
  </div>
  <div class="card">
    <div class="card-head"><h2>Copy in the share folder</h2>${st.dir ? `<span class="status-badge ${st.error ? "status-badge--warn" : "status-badge--ok"}">${st.running ? "writing…" : st.error ? "problem" : "on"}</span>` : `<span class="status-badge">off</span>`}</div>
    ${st.dir ? `<p class="hint">A plain GeoJSON file per person per day is kept up to date in <code>${esc(st.dir)}/&lt;name&gt;/&lt;year&gt;/</code>, refreshed hourly, so your history exists outside Moonpebble's database too${st.dir.startsWith("/share") ? " and is reachable over Samba from <code>share/moonpebble/export</code>" : ""}.</p>
      <dl class="kv"><dt>Last run</dt><dd>${when(st.last)}${st.last ? ` · ${num(st.files)} day files, ${num(st.points)} points` : ""}</dd>${st.error ? `<dt>Problem</dt><dd class="text-error">${esc(st.error)}</dd>` : ""}</dl>
      ${admin ? `<p class="row-tight"><button class="btn btn-sm" id="ex-now">${icon("refresh-cw", "w-4")} Update now</button><button class="btn btn-sm btn-ghost" id="ex-full">Rewrite everything</button></p>` : ""}`
    : `<p class="hint">Off. As a Home Assistant add-on, turn on <b>Keep a copy of your data in the share folder</b> in the add-on's Configuration tab. Standalone, set <code>EXPORT_DIR</code>.</p>`}
  </div>`
  const q = () => {
    const p = new URLSearchParams()
    const u = $("#ex-user").value, f = $("#ex-from").value, t = $("#ex-to").value
    if (u) p.set("user", u)
    // Whole days in the display time zone (23 or 25 hours across a DST change), to the end of the last one.
    if (f) p.set("from", Math.floor(dayBounds(f)[0].getTime() / 1000))
    if (t) p.set("to", Math.floor(dayBounds(t)[1].getTime() / 1000) + 1)
    return p.toString()
  }
  const wire = (id, path, name) => {
    const a = $(id)
    const set = () => { a.href = path + "?" + q(); a.setAttribute("download", name) }
    set()
    ;["#ex-user", "#ex-from", "#ex-to"].forEach((x) => $(x).addEventListener("change", set))
  }
  wire("#ex-daily", "api/export/daily.zip", "moonpebble-daily-files.zip")
  wire("#ex-geojson", "api/export.geojson", "moonpebble-export.geojson")
  wire("#ex-gpx", "api/export.gpx", "moonpebble-export.gpx")
  {
    // The mileage log is one person's: the one picked above, or whoever is looking.
    const a = $("#ex-mileage")
    const set = () => {
      const p = new URLSearchParams(q())
      if (!p.get("user") && S.userId) p.set("user", S.userId)
      if ($("#ex-veh")?.value) p.set("vehicle", $("#ex-veh").value)
      if ($("#ex-seat")?.value) p.set("seat", $("#ex-seat").value)
      a.href = "api/export/mileage.csv?" + p
      a.setAttribute("download", "moonpebble-mileage.csv")
    }
    set()
    ;["#ex-user", "#ex-from", "#ex-to", "#ex-veh", "#ex-seat"].forEach((x) => $(x)?.addEventListener("change", set))
  }
  const run = (full) => async (e) => {
    if (full && !confirm("Rewrite every day file in the share folder from the database? Files you changed there by hand are overwritten.")) return
    const done = busyButton(e.currentTarget)
    if (!done) return
    try {
      await api("api/export/run" + (full ? "?full=1" : ""), { method: "POST" })
      toast(full ? "Rewriting every day file…" : "Updating…", "success")
      const token = dataToken
      setTimeout(() => { if (tab === "export" && token === dataToken) renderExport($("#data-body"), () => token === dataToken).catch(() => {}) }, 2500)
    } catch (err) { toast(err.message, "error"); done() }
  }
  if ($("#ex-now")) { $("#ex-now").onclick = run(false); $("#ex-full").onclick = run(true) }
}

// ---------------------------------------------------------------- Home Assistant
