// The Home Assistant icon in the navbar: lit when the connection is up, with a
// popover of what Moonpebble is doing with Home Assistant right now.
import { $, api, esc, icon, S, toast, len, SHOT } from "./util.js"

const ago = (ts, now = Date.now() / 1000) => {
  if (!ts) return "never"
  const s = Math.max(0, now - ts)
  if (s < 60) return "just now"
  if (s < 3600) return `${Math.floor(s / 60)} min ago`
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`
  return `${Math.floor(s / 86400)} d ago`
}

export function paintHAIcon() {
  // The test environment (?shot=1) always shows the connection as up, with no Home Assistant behind it.
  const st = SHOT ? "connected" : S.cfg?.ha_status || "disabled"
  const btn = $("#ha-pill")
  if (!btn) return
  btn.classList.toggle("ok", st === "connected")
  btn.classList.toggle("bad", st.startsWith("disconnected"))
  btn.classList.toggle("off", st === "disabled")
  btn.title = st === "disabled" ? "Home Assistant is not configured" : st === "connected" ? "Home Assistant connected" : `Home Assistant ${st}`
  btn.setAttribute("aria-label", btn.title)
}

let open = false
export function initHAStatus() {
  const btn = $("#ha-pill")
  $(".ha-btn__icon", btn).innerHTML = icon("house", "w-4")
  btn.onclick = () => (open ? close() : show())
  document.addEventListener("click", (e) => { if (open && !e.target.closest("#ha-wrap")) close() })
  // Esc closes the popover and nothing else (not the timeline behind it).
  document.addEventListener("keydown", (e) => { if (open && e.key === "Escape") { e.preventDefault(); e.stopImmediatePropagation(); close(); btn.focus() } })
  // It belongs to the page it was opened on.
  window.addEventListener("hashchange", () => { if (open) close() })
  paintHAIcon()
}

function close() {
  open = false
  $("#ha-pop").hidden = true
  $("#ha-pill").setAttribute("aria-expanded", "false")
}

async function show() {
  open = true
  const pop = $("#ha-pop")
  pop.hidden = false
  $("#ha-pill").setAttribute("aria-expanded", "true")
  // Without Home Assistant there is nothing to ask the server: say so straight away.
  if ((S.cfg?.ha_status || "disabled") === "disabled" && !SHOT) return paint(pop, { status: "disabled" })
  pop.innerHTML = `<div class="ha-pop__body"><div class="skeleton"></div></div>`
  try { paint(pop, await api("api/ha/status")) } catch (e) { pop.innerHTML = `<div class="ha-pop__body text-error">${esc(e.message)}</div>` }
}

function paint(pop, d) {
  const up = d.status === "connected", off = d.status === "disabled"
  const admin = S.me?.is_admin
  const badge = off ? ["Not configured", ""] : up ? ["Connected", "status-badge--ok"] : ["Disconnected", "status-badge--warn"]
  const mode = { integration: "Moonpebble integration", rest: "REST sensors", off: "Off" }[d.entities] || d.entities
  const ents = d.tracked || [], zones = d.zones || []
  const live = (ts) => ts && d.now - ts < 900
  pop.innerHTML = `
  <div class="ha-pop__head">${icon("house", "w-5")}<b>Home Assistant</b><span class="status-badge ${badge[1]}">${badge[0]}</span></div>
  <div class="ha-pop__body">
    ${off ? `<p class="muted text-sm">Run Moonpebble as the Home Assistant add-on, or set <code>HA_URL</code> and <code>HA_TOKEN</code>, to record people and publish sensors.</p>` : `
    <dl class="ha-pop__stats">
      <div><dt>${up ? "Connected for" : "Status"}</dt><dd>${up ? ago(d.since, d.now).replace(" ago", "") : esc(d.status.replace(/^disconnected: ?/, "") || "reconnecting")}</dd></div>
      <div><dt>Live fixes</dt><dd>${(d.received || 0).toLocaleString()}</dd></div>
      <div><dt>Last fix</dt><dd>${ago(d.last_point, d.now)}</dd></div>
      <div><dt>Sensors</dt><dd>${esc(mode)}</dd></div>
    </dl>
    <h5 class="ha-pop__h">Recording <small>${ents.length}</small></h5>
    <ul class="ha-pop__list">${ents.map((e) => `<li><span class="ha-pop__dot${live(e.last) ? " on" : ""}"></span><span class="truncate" title="${esc(e.entity)}">${esc(e.name)}</span><small>${ago(e.last, d.now)}</small></li>`).join("") || `<li class="muted text-sm">Nothing yet. Add people under My data → People.</li>`}</ul>
    <h5 class="ha-pop__h">Zones <small>${zones.filter((z) => !z.ignored).length} of ${zones.length} in use</small></h5>
    <ul class="ha-pop__list">${zones.map((z) => `<li class="${z.ignored ? "ha-pop__ignored" : ""}"><span class="truncate" title="${esc(z.id)}">${esc(z.name)}</span><small>${len(z.radius)}</small>${admin ? `<button type="button" class="btn btn-ghost btn-xs" data-zone="${esc(z.id)}" title="${z.ignored ? "Use this zone again" : "Ignore this zone: positions are still recorded, but it never names a place"}">${icon(z.ignored ? "eye-off" : "eye", "w-3")}</button>` : z.ignored ? `<small>ignored</small>` : ""}</li>`).join("") || `<li class="muted text-sm">No zones.</li>`}</ul>
    <div class="ha-pop__actions">
      ${admin ? `<button type="button" class="btn btn-sm" id="ha-backfill">${icon("history", "w-4")} Import recorder history</button>` : ""}
      <a class="btn btn-sm btn-ghost" href="#settings/home-assistant" id="ha-more">${icon("settings", "w-4")} Settings</a>
    </div>`}
  </div>`
  pop.onclick = async (e) => {
    const z = e.target.closest("[data-zone]")
    if (z) {
      const ignored = new Set(zones.filter((x) => x.ignored).map((x) => x.id))
      ignored.has(z.dataset.zone) ? ignored.delete(z.dataset.zone) : ignored.add(z.dataset.zone)
      try {
        await api("api/ha/zones/ignored", { method: "PUT", body: { ids: [...ignored] } })
        document.dispatchEvent(new CustomEvent("zones:changed"))
        paint(pop, await api("api/ha/status"))
      } catch (err) { toast(err.message, "error") }
      return
    }
    if (e.target.closest("#ha-more")) return close()
    if (e.target.closest("#ha-backfill")) {
      const b = e.target.closest("#ha-backfill")
      b.disabled = true
      try {
        const r = await api("api/ha/backfill?days=10", { method: "POST" })
        toast(`Imported ${r.points.toLocaleString()} points from the last 10 days`, "success")
        document.dispatchEvent(new CustomEvent("zones:changed"))
      } catch (err) { toast(err.message, "error") }
      b.disabled = false
    }
  }
}
