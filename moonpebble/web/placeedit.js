// One dialog for naming and tidying places, used from the timeline, Stats,
// Places and the map. Two jobs:
//   - name a spot (an address that keeps showing up), or edit a saved place;
//   - say "this is the same place as Home": adds this spot under Home's name
//     (or widens Home to cover it), so stats and the timeline count it as one.
import { $, api, esc, icon, toast, S, len, lenUnit, lenFromM, lenToM } from "./util.js"

const R = 6371000, rad = Math.PI / 180
const meters = (a, b) => {
  const dLat = (b.lat - a.lat) * rad, dLon = (b.lon - a.lon) * rad
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * Math.sin(dLon / 2) ** 2
  return 2 * R * Math.asin(Math.min(1, Math.sqrt(h)))
}
const distLabel = len

/**
 * @param {{lat:number, lon:number, label?:string, zone?:string, name?:string}} o
 *   zone: "place:7" to edit that saved place; omit to name/join a spot.
 * @returns {Promise<boolean>} true when something changed
 */
export function openPlaceEditor(o) {
  return new Promise(async (resolve) => {
    let zones = []
    try { zones = await api("api/zones") } catch (e) { toast(e.message, "error"); return resolve(false) }
    // Groups in use, then the usual ones.
    const inUse = await api("api/groups").catch(() => [])
    const groups = [...(inUse || [])]
    for (const g of ["Home", "Work", "School", "Family", "Gym"]) if (!groups.some((x) => x.toLowerCase() === g.toLowerCase())) groups.push(g)
    const here = { lat: o.lat, lon: o.lon }
    const editing = o.zone ? zones.find((z) => z.id === o.zone) : null
    const near = zones
      .filter((z) => z.id !== o.zone)
      .map((z) => ({ z, d: meters(here, z) }))
      .sort((a, b) => a.d - b.d)
      .slice(0, 15)
    const closest = near[0] && near[0].d < Math.max(500, near[0].z.radius * 4) ? near[0] : null

    // A saved place can carry a note too ("gate code 4471"), shown on every visit there.
    let placeNote = ""
    if (editing) {
      try { placeNote = (await api("api/notes?user=" + (S.userId || 0))).find((n) => n.kind === "place" && n.ref === editing.id)?.body || "" } catch {}
    }
    const dlg = document.createElement("dialog")
    dlg.className = "modal place-editor"
    dlg.setAttribute("aria-labelledby", "pe-title")
    dlg.innerHTML = `<form class="modal-box" method="dialog">
      <h3 class="modal-title" id="pe-title">${editing ? "Edit place" : "Name this place"}</h3>
      <p class="hint">${o.label ? `<b>${esc(o.label)}</b> · ` : ""}<span class="muted">${o.lat.toFixed(5)}, ${o.lon.toFixed(5)}</span></p>
      <div class="place-editor__row">
        <label class="form-row form-row--stack place-editor__grow"><span class="label-text">Name</span><input class="input" id="pe-name" maxlength="80" value="${esc(editing?.name || o.name || "")}" placeholder="Home, Gym, Grandma's…"></label>
        <label class="form-row form-row--stack"><span class="label-text">Radius</span><span class="row-tight"><input class="input" id="pe-radius" type="number" min="${lenFromM(10)}" max="${lenFromM(5000)}" value="${lenFromM(editing?.radius || 75)}" style="width:5.5rem"> ${lenUnit()}</span></label>
      </div>
      <label class="form-row form-row--stack"><span class="label-text">Group <small class="muted">(optional)</small></span>
        <input class="input" id="pe-group" list="pe-groups" maxlength="40" value="${esc(editing?.group || "")}" placeholder="Work, Home, School…" autocomplete="off">
        <datalist id="pe-groups">${groups.map((g) => `<option value="${esc(g)}">`).join("")}</datalist>
        <small class="muted">Places in a group count together as "at work" or "at home" in Stats and Home Assistant, while each keeps its own name and visits. Two offices? Name each one and put both in Work.</small></label>
      ${editing ? `<label class="form-row form-row--stack"><span class="label-text">Note <small class="muted">(optional)</small></span><textarea class="textarea" id="pe-note" rows="3" maxlength="5000" placeholder="Gate code, opening hours, what it is…">${esc(placeNote)}</textarea><small class="muted">Shows on every visit to this place.</small></label>` : ""}
      <div class="modal-action place-editor__actions">
        ${editing ? `<button type="button" class="btn btn-ghost btn-error btn-sm" id="pe-delete" style="margin-right:auto">${icon("trash-2", "w-4")} Delete</button>` : ""}
        <button type="button" class="btn btn-sm" id="pe-cancel">Cancel</button>
        <button type="button" class="btn btn-primary btn-sm" id="pe-save">${editing ? "Save" : "Save as a new place"}</button>
      </div>
      ${editing ? "" : `<div class="place-editor__join">
        <h4>Or: this is the same place as…</h4>
        <p class="hint">Your home address showing up separately from Home? Pick it here. Every visit at this spot then counts as that place.</p>
        ${near.length ? `<select class="select w-full" id="pe-join">${near.map(({ z, d }) => `<option value="${esc(z.id)}" ${closest && z.id === closest.z.id ? "selected" : ""}>${esc(z.name)} · ${distLabel(d)} away${z.id.startsWith("place:") ? "" : " (Home Assistant zone)"}</option>`).join("")}</select>
        <div class="place-editor__actions" style="margin-top:.6rem">
          <button type="button" class="btn btn-sm" id="pe-add-spot" title="Saves a place with the same name (and group) at this spot">${icon("map-pin-plus", "w-4")} Add this spot to it</button>
          <button type="button" class="btn btn-sm" id="pe-widen" title="Makes the saved place's radius reach this spot">${icon("scaling", "w-4")} Widen it to cover this spot</button>
        </div>
        <p class="hint" id="pe-join-hint"></p>` : `<p class="muted text-sm">No places or zones to join yet.</p>`}
      </div>`}
    </form>
    <form method="dialog" class="modal-backdrop"><button>Close</button></form>`
    document.body.appendChild(dlg)
    let changed = false
    const done = () => { dlg.close(); dlg.remove(); resolve(changed) }
    dlg.addEventListener("cancel", (e) => { e.preventDefault(); done() })
    dlg.querySelector(".modal-backdrop").onclick = (e) => { e.preventDefault(); done() }
    const call = async (fn, msg) => {
      try { const result = await fn(); changed = true; if (result?.id) o.onCreated?.(result.id); toast(msg, "success"); done() } catch (err) { toast(err.message, "error") }
    }
    const nameVal = () => $("#pe-name", dlg).value.trim()
    const groupVal = () => $("#pe-group", dlg).value.trim()
    const radiusVal = () => Math.min(5000, Math.max(10, Math.round(lenToM(Number($("#pe-radius", dlg).value))) || 75))
    $("#pe-cancel", dlg).onclick = done
    $("#pe-save", dlg).onclick = () => {
      if (!nameVal()) return $("#pe-name", dlg).focus()
      call(
        async () => editing
          ? (await api(`api/places/${encodeURIComponent(editing.id)}`, { method: "PATCH", body: { name: nameVal(), radius: radiusVal(), group: groupVal() } }),
            ($("#pe-note", dlg).value.trim() !== placeNote.trim()) && await api("api/notes", { method: "PUT", body: { kind: "place", ref: editing.id, label: nameVal(), body: $("#pe-note", dlg).value } }))
          : api("api/places", { method: "POST", body: { name: nameVal(), lat: o.lat, lon: o.lon, radius: radiusVal(), group: groupVal() } }),
        `Saved “${nameVal()}”`)
    }
    if (editing) {
      $("#pe-delete", dlg).onclick = () => {
        if (!confirm(`Delete “${editing.name}”? Visits there go back to their address.`)) return
        call(() => api(`api/places/${encodeURIComponent(editing.id)}`, { method: "DELETE" }), "Place deleted")
      }
    } else if (near.length) {
      const pick = () => near.find((n) => n.z.id === $("#pe-join", dlg).value)
      const refresh = () => {
        const n = pick()
        const user = n.z.id.startsWith("place:")
        $("#pe-widen", dlg).hidden = !user
        const inside = n.d <= n.z.radius
        $("#pe-join-hint", dlg).textContent = inside
          ? `This spot is already inside ${n.z.name} (${distLabel(n.d)} from its center, radius ${len(n.z.radius)}).`
          : `${n.z.name} is ${distLabel(n.d)} from here; its radius is ${len(n.z.radius)}.`
      }
      $("#pe-join", dlg).onchange = refresh
      refresh()
      $("#pe-add-spot", dlg).onclick = () => {
        const n = pick()
        call(() => api("api/places", { method: "POST", body: { name: n.z.name, lat: o.lat, lon: o.lon, radius: radiusVal(), group: n.z.group || "" } }), `Added this spot to “${n.z.name}”`)
      }
      $("#pe-widen", dlg).onclick = () => {
        const n = pick()
        const r = Math.min(5000, Math.ceil((n.d + 20) / 5) * 5)
        if (r > 500 && !confirm(`That makes “${n.z.name}” ${len(r)} wide. Continue?`)) return
        call(() => api(`api/places/${encodeURIComponent(n.z.id)}`, { method: "PATCH", body: { radius: r } }), `“${n.z.name}” is now ${len(r)} wide`)
      }
    }
    dlg.showModal()
    // On a touch screen, focusing the name would pop the keyboard over the dialog before it was read.
    if (!matchMedia("(hover: none)").matches) $("#pe-name", dlg).focus()
    $("#pe-name", dlg).select()
  })
}
