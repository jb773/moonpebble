import { openPlaceEditor } from "./placeedit.js"
import * as maplibregl from "./vendor/maplibre-gl.mjs"
import { $, $$, api, esc, fmt, haversine, hm, len, lenFromM, lenToM, lenUnit, S, toast } from "./util.js"

// Match saved names even when the keyboard omits accents or punctuation.
const searchName = text => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase()
  .replace(/[’']/g, "").replace(/[^\p{L}\p{N}]+/gu, " ").trim()

const when = ts => fmt.short.format(new Date(ts * 1000)) + " " + hm(ts)
const post = (path, body) => api(path, { method: "POST", body })

function editor(title, content) {
  const dlg = document.createElement("dialog")
  dlg.className = "modal"
  dlg.setAttribute("aria-label", title)
  dlg.innerHTML = `<form class="modal-box correction">
    <h3 class="modal-title" tabindex="-1" autofocus>${title}</h3>${content}
    <div role="alert" class="text-error text-sm"></div>
    <div class="modal-action">
      <button type="button" class="btn btn-sm" data-cancel>Cancel</button>
      <button class="btn btn-primary btn-sm" type="submit" disabled>Save</button>
    </div></form>`
  document.body.appendChild(dlg)
  dlg.onclose = () => dlg.remove()
  dlg.oncancel = ev => { if (dlg.hasAttribute("aria-busy")) ev.preventDefault() }
  $("[data-cancel]", dlg).onclick = () => dlg.close()
  dlg.showModal()
  return dlg
}

export async function tripVehicle(t, refresh) {
  const path = `api/trips/${t.id}/vehicle?user=${t.user_id}`
  let p
  try { p = await post(path, {}) } catch (err) { toast(err.message, "error"); return }
  const dlg = editor("Set vehicle for drives", `
    <p class="text-sm">${esc(p.person)} · ${when(p.start)} – ${when(p.end)}</p>
    <p>${p.count ? `${p.count} driving segments · ${esc(p.current.join(", "))}` : "No driving segments in this trip."}</p>
    ${!p.choices.length ? '<p>No compatible vehicles. Add a car in Settings → Vehicles.</p>' : ""}
    <label>Vehicle<select class="select" name="vehicle" required><option value="">Choose a vehicle</option>
      ${p.choices.map(v => `<option value="${v.id}">${esc(v.name)}</option>`).join("")}</select></label>
    <label>Seat<select class="select" name="role"><option value="driver">Driver</option><option value="passenger">Passenger</option><option value="">Unsure</option></select></label>
    <label ${p.manual ? "" : "hidden"}><input type="checkbox" name="replace"> Replace ${p.manual} existing manual corrections</label>
    <p class="text-sm muted">Only recorded drives will change. You can edit each leg on the timeline.</p>`)
  let busy = false
  const form = $("form", dlg), save = $("[type=submit]", dlg), f = form.elements
  form.onchange = () => {
    const n = p.count - (f.replace.checked ? 0 : p.manual)
    save.textContent = `Apply to ${n} ${n === 1 ? "drive" : "drives"}`
    save.disabled = busy || !n || !f.vehicle.value
  }
  form.onchange()
  form.onsubmit = async ev => {
    ev.preventDefault()
    if (save.disabled) return
    busy = save.disabled = true
    dlg.setAttribute("aria-busy", "true")
    $("[data-cancel]", dlg).disabled = true
    try {
      const res = await post(path, { preview: p.preview, vehicle: +f.vehicle.value, role: f.namedItem("role").value, replace: f.replace.checked })
      dlg.close()
      toast(`Updated ${res.changed} driving segments`, "success")
      refresh()
    } catch (err) {
      dlg.close()
      toast(err.message, "error")
      if (err.message.includes("review again")) tripVehicle(t, refresh)
    }
  }
}

export function changeVisit(e, name, refresh) {
  const user = S.userId
  const path = "api/visits/place?" + new URLSearchParams({ user, tz: S.tz })
  const source = e.place_corrected ? "Manual correction" : "Automatic match"
  const dlg = editor("Change place", `
    <div class="picker-body">
    <div class="picker-current">
      <span>Current place</span>
      <strong>${esc(name)}</strong>
      <small>${when(e.start)} · ${source}</small>
    </div>
    ${e.place_corrected ? '<button type="button" class="btn btn-sm" data-undo>Use automatic match</button>' : ""}
    <label>Search nearby places<input class="input" type="search" autocomplete="off" maxlength="200" placeholder="Name, category or address"></label>
    <div class="picker-tools"><button type="button" class="btn btn-sm" data-map aria-expanded="false">Map view</button>
    <button type="button" class="btn btn-sm" data-online hidden>Search online</button></div>
    <small data-drop hidden>Tap empty map space to save a new shared place. Then save the visit to link it.</small>
    <small role="status"></small><small data-history aria-live="polite"></small>
    <div class="picker-matches">
      <div data-preview hidden></div>
      <div data-results role="group" aria-label="Place suggestions"></div>
    </div>
    <details data-scope><summary>Apply to other visits</summary>
    <label><input type="radio" name="scope" checked> This visit only</label>
    <label><input type="radio" name="scope" data-bulk> Also correct nearby visits</label>
    <section hidden>
      <label>Within <input type="number" class="input" style="width:6rem" min="${lenFromM(10)}" max="${lenFromM(5000)}" value="${lenFromM(75)}"> ${lenUnit()} of this stop</label>
      <p class="text-sm muted">Only this person's existing visits with the same original match. Other manual corrections and future visits stay unchanged.</p>
      <div class="visit-editor__suggestions" data-matches></div>
      <button type="button" class="btn btn-ghost btn-sm" data-more hidden>Search older dates</button>
    </section></details></div>
    <div class="text-sm" aria-live="polite" data-choice></div>`)
  dlg.classList.add("place-picker")
  const viewport = window.visualViewport
  function resize() {
    dlg.style.height = (viewport?.height || innerHeight) + "px"
    dlg.style.top = (viewport?.offsetTop || 0) + "px"
  }
  resize()
  viewport?.addEventListener("resize", resize)
  viewport?.addEventListener("scroll", resize)
  const find = s => $(s, dlg)
  const search = find("[type=search]"), results = find("[data-results]"), save = find("[type=submit]")
  const bulk = find("[data-bulk]"), radius = find("[type=number]"), matches = find("[data-matches]"), more = find("[data-more]")
  const error = find("[role=alert]")
  const retry = document.createElement("button")
  retry.type = "button"
  retry.className = "btn btn-sm"
  retry.hidden = true
  retry.textContent = "Review visits again"
  retry.onclick = () => reset()
  error.after(retry)
  let choice, preview = "", before = 0, meters = 0, seq = 0, timer, saving = false
  const selected = () => $$("input:checked", matches).map(box => box.ref)
  function update() {
    const n = selected().length + 1
    find("[data-choice]").textContent = [choice?.label, choice?.id?.startsWith("place:") ? "Saved place" : "", bulk.checked ? `${n} selected` : "This visit only"].filter(Boolean).join(" · ")
    save.textContent = `Save ${n} ${n === 1 ? "visit" : "visits"}`
    save.disabled = saving || !preview || !choice || more.disabled
  }
  const scope = find("[data-scope]")
  const undo = find("[data-undo]")
  function choose(item) {
    choice = item
    scope.hidden = !!item?.undo
    if (item?.undo && bulk.checked) { find("[name=scope]").checked = true; reset() }
    undo?.setAttribute("aria-pressed", String(!!item?.undo))
    for (const b of $$("[data-key]", dlg)) b.setAttribute("aria-pressed", String(b.dataset.key === item?.key))
    update()
  }
  if (undo) undo.onclick = () => choose({ undo: true, label: "Automatic match" })
  const online = find("[data-online]"), status = find("[role=status]")
  const mapBox = find("[data-preview]"), toggle = find("[data-map]")
  const provider = S.cfg.geocoder?.split(" ")[0]
  const origin = [0, e.lat, e.lon]
  const historyStatus = find("[data-history]")
  let past = [], sharedNames = [], historyDelay, historyRequest
  let zones = S.zones || [], venues = [], list = [], delay, request, map, markers = []
  function pins() {
    if (!map || mapBox.hidden) return
    markers.forEach(m => m.remove())
    markers = []
    const center = [e.lon, e.lat]
    const bounds = new maplibregl.LngLatBounds(center, center)
    for (const [i, item] of list.entries()) {
      const point = [item.lon, item.lat]
      bounds.extend(point)
      const pin = document.createElement("button")
      pin.type = "button"
      pin.className = "candidate-pin"
      pin.textContent = i + 1
      pin.dataset.key = item.key
      pin.title = item.label + " · " + item.info
      pin.setAttribute("aria-label", pin.title)
      pin.setAttribute("aria-pressed", String(choice?.key === item.key))
      pin.onclick = ev => {
        ev.stopPropagation()
        choose(item)
        $$("button", results).find(b => b.dataset.key === item.key)?.scrollIntoView({ block: "nearest" })
      }
      markers.push(new maplibregl.Marker({ element: pin, anchor: "bottom" }).setLngLat(point).addTo(map))
    }
    const spot = document.createElement("span")
    spot.className = "recorded-pin"
    spot.title = "Recorded visit"
    markers.push(new maplibregl.Marker({ element: spot }).setLngLat(center).addTo(map))
    map.resize()
    map.fitBounds(bounds, { padding: 35, maxZoom: 17, duration: 0 })
  }
  toggle.onclick = async () => {
    setMapVisible(mapBox.hidden)
    if (mapBox.hidden) return render()
    toggle.disabled = true
    try {
      if (!map) {
        const { makeMap } = await import("./app.js")
        map = (await makeMap(mapBox)).map
        if (!dlg.open) return map.remove()
        map.on("click", async ev => {
          if (ev.originalEvent.target.closest(".maplibregl-marker")) return
          const { lat, lng } = ev.lngLat.wrap()
          let created
          if (!await openPlaceEditor({ lat, lon: lng, label: search.value.trim(), onCreated: id => { created = id } })) return
          try {
            zones = S.zones = await api("api/zones", { cache: "no-store" })
            const z = zones.find(item => item.id === created)
            if (z) choose({ ...z, key: z.id, label: z.name })
            render()
            reset()
          } catch { error.textContent = "Place saved. Reopen to refresh places." }
        })
      }
      render()
    } catch {
      setMapVisible(false)
      error.textContent = "Map unavailable. Choose from the list."
    } finally { toggle.disabled = false }
  }
  function setMapVisible(visible) {
    find("[data-drop]").hidden = !visible
    mapBox.hidden = !visible
    toggle.textContent = visible ? "Hide map" : "Map view"
    toggle.setAttribute("aria-expanded", String(visible))
  }
  let hasResults = false
  function render() {
    const q = searchName(search.value)
    const words = q.split(" ")
    const local = zones.filter(z => {
      const name = searchName(z.name)
      return words.every(word => name.includes(word))
    }).map(z => ({
      ...z, label: z.name, key: z.id, source: z.id.startsWith("place:") ? "Saved place" : "Home Assistant zone"
    }))
    const visited = past.filter(h => {
      const match = local.find(z =>
        z.name.toLowerCase() === h.name.toLowerCase() &&
        haversine([0, h.lat, h.lon], [0, z.lat, z.lon]) <= (z.radius || 75)
      )
      if (match) match.visits = h.visits
      return !match
    }).map(h => ({
      visits: h.visits, key: "history:" + h.name, label: h.name, lat: h.lat, lon: h.lon,
      source: "Previously visited", secondary: h.visits === 1 ? "1 visit" : `${h.visits} visits`
    }))
    const candidates = venues.map(z => ({ ...z, key: JSON.stringify([z.lat,z.lon,z.label,z.secondary]), source: "Online listing" }))
    list = [...local, ...visited, ...candidates].map(z => {
      const d = haversine(origin, [0, z.lat, z.lon])
      const name = searchName(z.label)
      const rank = !q || name === q ? 0 : name.startsWith(q) ? 1 : name.includes(q) ? 2 : 3
      const info = [len(d), z.source, z.secondary || z.address?.label].filter(Boolean).join(" · ")
      return { ...z, d, rank, info }
    }).filter(z => q || z.d <= 500)
      .sort((a,b) => a.rank - b.rank || (!q && (b.visits || 0) - (a.visits || 0)) || a.d - b.d || a.label.localeCompare(b.label)).slice(0, q ? 50 : 12)
    const rows = [...list]
    // A reusable name has no coordinates of its own. Only real locations
    // belong on the map, and a saved link wins over an identical label.
    if (q) {
      const seen = new Set([...local, ...visited].map(z => z.label.toLowerCase()))
      const matches = sharedNames.filter(n => !seen.has(n.label.toLowerCase()) && words.every(word => n.name.includes(word)))
        .sort((a,b) => Number(b.name === q) - Number(a.name === q) || Number(b.name.startsWith(q)) - Number(a.name.startsWith(q)))
        .slice(0, 12)
      const insert = rows.findIndex(z => z.rank > 0)
      rows.splice(insert < 0 ? rows.length : insert, 0, ...matches)
    }
    hasResults = rows.length > 0
    if (hasResults && status.textContent === "No matches.") status.textContent = ""
    if (search.value.trim()) rows.push({ key: "custom", label: search.value.trim() })
    const top = results.scrollTop
    const focus = results.contains(document.activeElement) && document.activeElement.dataset.key
    results.innerHTML = rows.map(z => `<button type="button" aria-pressed="${z.key === choice?.key}">
      ${z.info ? `<b>${mapBox.hidden || z.nameOnly ? "" : (list.indexOf(z)+1) + ". "}${esc(z.label)}</b><small>${esc(z.info)}</small>` : `<b>Use “${esc(z.label)}”</b><small>Visit name only</small>`}</button>`).join("")
    $$("button", results).forEach((b,i) => {
      b.dataset.key = rows[i].key
      b.onclick = () => choose(rows[i])
      if (focus === b.dataset.key) b.focus({ preventScroll: true })
    })
    results.scrollTop = top
    pins()
  }
  // Scoped to this visit and person. Backspacing reuses previous results.
  const historyCache = new Map()
  function searchHistory(q) {
    clearTimeout(historyDelay)
    historyRequest?.abort()
    past = []
    historyStatus.textContent = ""
    if (!user) return
    if (historyCache.has(q)) { past = historyCache.get(q); return }
    historyStatus.textContent = "Searching past visits…"
    historyRequest = new AbortController()
    const { signal } = historyRequest
    historyDelay = setTimeout(async () => {
      try {
        const hits = await api("api/places/search?" + new URLSearchParams(q ? { user, q } : { user, lat: e.lat, lon: e.lon }), { signal })
        if (signal.aborted || !dlg.open) return
        past = hits.filter(h => h.kind === "p")
        if (historyCache.size >= 32) historyCache.delete(historyCache.keys().next().value)
        historyCache.set(q, past)
        historyStatus.textContent = ""
        render()
      } catch {
        if (!signal.aborted && dlg.open) historyStatus.textContent = "Past visits unavailable."
      }
    }, q ? 90 : 0)
  }
  function lookup(explicit = false) {
    clearTimeout(delay)
    request?.abort()
    venues = []
    const q = search.value.trim()
    if (!explicit) searchHistory(q)
    render()
    online.hidden = true
    online.textContent = "Search online"
    if (!provider || provider === "none") {
      status.textContent = "Online lookup disabled."
      return
    }
    if (q && provider === "nominatim" && !explicit) {
      online.hidden = false
      status.textContent = ""
      return
    }
    status.textContent = "Searching online…"
    request = new AbortController()
    const { signal } = request
    delay = setTimeout(async () => {
      try {
        const params = new URLSearchParams({ lat: e.lat, lon: e.lon, q })
        const data = await api("api/geocode/nearby?" + params, { signal })
        if (signal.aborted || !dlg.open) return
        venues = data
        render()
        status.textContent = hasResults ? "" : "No matches."
      } catch {
        if (signal.aborted || !dlg.open) return
        status.textContent = "Online lookup unavailable."
        online.hidden = false
        online.textContent = "Retry"
      }
    }, q && !explicit ? 450 : 0)
  }
  online.onclick = () => lookup(true)
  search.onkeydown = ev => {
    if (ev.key === "Enter") { ev.preventDefault(); if (!online.hidden) lookup(true) }
  }
  search.oninput = () => {
    const label = search.value.trim()
    // Only a unique exact saved name can be linked without choosing a branch.
    const exact = label && zones.filter(z => z.id.startsWith("place:") && z.name.toLowerCase() === label.toLowerCase())
    const match = exact?.length === 1 ? exact[0] : null
    choose(match ? { id: match.id, key: match.id, label: match.name } : label ? { label, key: "custom" } : null)
    results.scrollTop = 0
    lookup()
  }
  dlg.addEventListener("close", () => {
    clearTimeout(delay)
    clearTimeout(historyDelay)
    historyRequest?.abort()
    clearTimeout(timer)
    request?.abort()
    map?.remove()
    viewport?.removeEventListener("resize", resize)
    viewport?.removeEventListener("scroll", resize)
  })
  lookup()
  api("api/zones", { cache: "no-store" }).then(z => {
    if (dlg.open) { zones = z || []; render() }
  }).catch(() => { if (dlg.open) error.textContent = "Couldn’t refresh saved places." })
  api("api/visits/place-names", { cache: "no-store" }).then(names => {
    if (!dlg.open) return
    sharedNames = names.map(label => ({
      key: "label:" + label, label, name: searchName(label), info: "Visit name · all people", nameOnly: true
    }))
    render()
  }).catch(() => { if (dlg.open) error.textContent = "Couldn’t load shared visit names." })
  async function load(cursor, request) {
    try {
      const p = await post(path, { start: e.start, radius: meters, before: cursor })
      if (request !== seq || !dlg.open) return
      if (cursor && preview !== p.preview) return reset()
      preview = p.preview
      before = p.before
      if (!matches.children.length) matches.textContent = ""
      for (const m of p.matches) {
        const row = document.createElement("label")
        row.innerHTML = `<input type="checkbox" checked> ${when(m.start)} · ${esc(m.name)} · ${len(m.distance)}`
        $("input", row).ref = { start: m.start, end: m.end, key: m.key }
        matches.appendChild(row)
      }
      if (bulk.checked && !matches.children.length) matches.textContent = p.known ? "No other matches in the dates searched." : "This stop has no original place or address to match."
      more.hidden = !before
      more.disabled = false
      more.textContent = `Search before ${fmt.short.format(new Date(before * 1000))}`
      update()
    } catch (err) {
      if (request !== seq || !dlg.open) return
      retry.hidden = !!cursor
      more.disabled = false
      more.textContent = "Retry older dates"
      error.textContent = err.message
      update()
    }
  }
  function reset() {
    clearTimeout(timer)
    seq++
    retry.hidden = true
    preview = error.textContent = matches.textContent = ""
    more.disabled = false
    more.hidden = true
    find("section").hidden = radius.disabled = !bulk.checked
    update()
    if (bulk.checked && (!radius.value || !radius.validity.valid)) {
      error.textContent = `Enter a radius between ${radius.min} and ${radius.max} ${lenUnit()}.`
      return
    }
    if (bulk.checked) matches.textContent = "Looking for visits…"
    meters = bulk.checked ? Math.round(lenToM(+radius.value)) : 0
    timer = setTimeout(() => load(0, seq), bulk.checked ? 250 : 0)
  }
  more.onclick = () => { more.disabled = true; more.textContent = "Searching…"; update(); load(before, seq) }
  matches.onchange = update
  $$("[name=scope]", dlg).forEach(b => b.onchange = reset)
  radius.oninput = reset
  reset()
  async function commit() {
    if (save.disabled) return
    saving = true
    dlg.setAttribute("aria-busy", "true")
    find("form").inert = true
    update()
    const { undo = false, id: target = "", label } = choice
    try {
      const res = await post(path, { start: e.start, preview, undo, target, label: undo ? "" : label, radius: meters, include: selected() })
      dlg.close()
      toast(undo ? "Automatic match restored" : `Updated ${res.changed} ${res.changed === 1 ? "visit" : "visits"}`, "success")
      refresh()
    } catch (err) {
      dlg.removeAttribute("aria-busy")
      find("form").inert = saving = false
      update()
      save.focus()
      retry.hidden = !err.message.includes("review again")
      error.textContent = err.message
    }
  }
  find("form").onsubmit = ev => { ev.preventDefault(); commit() }
}
