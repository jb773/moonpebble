// A small dialog for writing a note. Resolves with the new text ("" removes the note), or null if cancelled.
import { esc, icon } from "./util.js"

export function noteDialog({ title, sub = "", body = "", placeholder = "A few words…" }) {
  return new Promise((resolve) => {
    const dlg = document.createElement("dialog")
    dlg.className = "modal note-dialog"
    dlg.setAttribute("aria-labelledby", "note-dialog-title")
    dlg.innerHTML = `<form class="modal-box" method="dialog">
      <h3 class="modal-title" id="note-dialog-title">${icon("sticky-note", "w-5")} ${esc(title)}</h3>
      ${sub ? `<p class="hint">${esc(sub)}</p>` : ""}
      <textarea class="textarea note-dialog__text" rows="5" maxlength="5000" placeholder="${esc(placeholder)}" aria-label="Note">${esc(body)}</textarea>
      <div class="modal-action">
        ${body ? `<button type="button" class="btn btn-ghost btn-error btn-sm" data-act="delete" style="margin-right:auto">${icon("trash-2", "w-4")} Delete note</button>` : ""}
        <button type="button" class="btn btn-sm" data-act="cancel">Cancel</button>
        <button type="button" class="btn btn-primary btn-sm" data-act="save">Save</button>
      </div></form>
      <form method="dialog" class="modal-backdrop"><button>Close</button></form>`
    document.body.appendChild(dlg)
    const text = dlg.querySelector("textarea")
    const done = (v) => { dlg.close(); dlg.remove(); resolve(v) }
    dlg.addEventListener("cancel", (e) => { e.preventDefault(); done(null) })
    dlg.querySelector(".modal-backdrop").onclick = (e) => { e.preventDefault(); done(null) }
    dlg.querySelector('[data-act="cancel"]').onclick = () => done(null)
    dlg.querySelector('[data-act="save"]').onclick = () => done(text.value.trim())
    const del = dlg.querySelector('[data-act="delete"]')
    if (del) del.onclick = () => done("")
    // Ctrl/Cmd+Enter saves.
    text.addEventListener("keydown", (e) => { if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) done(text.value.trim()) })
    dlg.showModal()
    text.focus()
    text.setSelectionRange(text.value.length, text.value.length)
  })
}
