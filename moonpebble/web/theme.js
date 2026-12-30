// Light or dark: your choice, or whatever Home Assistant is showing.
//
// Moonpebble runs inside Home Assistant (an ingress iframe on the same address), so it can read the
// colors Home Assistant has applied to its own page and follow it when you switch theme or when it
// changes with the time of day. Anywhere that is not possible (a direct link, another origin) it
// follows the system's light/dark setting instead.
import { store, storageError } from "./util.js"

export const LIGHT = "dawarich", DARK = "dawarich-dark"

/** "auto" (match Home Assistant, else the system), "light" or "dark". */
export function themeMode() {
  const m = store.get("themeMode", null)
  return m === "light" || m === "dark" ? m : "auto"
}

/**
 * Before the theme setting existed, the navbar button stored the theme it chose in "bc.theme" (and
 * nothing was stored otherwise). That one value becomes an explicit choice, once. From then on
 * "bc.theme" is only a cache of what was last shown, so the page can paint right before this
 * script has run, and it is never read as a choice again.
 */
export function migrateLegacyTheme() {
  // Storage may be blocked (private modes, policies): the page must still start.
  try {
    if (store.get("themeMode", null) !== null || localStorage.getItem("bc.themeMigrated")) return
    const old = localStorage.getItem("bc.theme")
    if (!store.set("themeMode", old === DARK ? "dark" : old === LIGHT ? "light" : "auto")) return
    localStorage.setItem("bc.themeMigrated", "1")
  } catch {}
}
migrateLegacyTheme()

/** "#1c1c1c", "rgb(28, 28, 28)" or "rgba(…)" as [r, g, b], else null. */
export function parseColor(s) {
  s = String(s || "").trim().toLowerCase()
  let m = /^#([0-9a-f]{3})$/.exec(s)
  if (m) return [...m[1]].map((c) => parseInt(c + c, 16))
  m = /^#([0-9a-f]{6})([0-9a-f]{2})?$/.exec(s)
  if (m) return [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16))
  m = /^rgba?\(\s*(\d+(?:\.\d+)?)[ ,]+(\d+(?:\.\d+)?)[ ,]+(\d+(?:\.\d+)?)/.exec(s)
  return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null
}
/** True when a background color is dark enough that the text on it must be light. */
export const isDarkColor = (rgb) => (0.299 * rgb[0] + 0.587 * rgb[1] + 0.114 * rgb[2]) / 255 < 0.5

const systemDark = () => matchMedia("(prefers-color-scheme: dark)").matches

// Home Assistant's page: is it dark right now? null when we cannot look.
function haPage() {
  try {
    if (window.parent === window) return null
    const doc = window.parent.document // throws when the parent is another origin
    return doc ? { doc, win: window.parent } : null
  } catch {
    return null
  }
}
export function haDark() {
  const p = haPage()
  if (!p) return null
  const cs = p.win.getComputedStyle(p.doc.documentElement)
  for (const v of ["--primary-background-color", "--card-background-color", "--lovelace-background"]) {
    const raw = cs.getPropertyValue(v).trim()
    if (!raw) continue
    let rgb = parseColor(raw)
    if (!rgb) {
      // hsl(), a named color, a gradient…: let the browser turn it into rgb().
      const probe = document.createElement("span")
      probe.style.color = raw
      document.body.appendChild(probe)
      rgb = parseColor(getComputedStyle(probe).color)
      probe.remove()
    }
    if (rgb) return isDarkColor(rgb)
  }
  return null
}

/** What Moonpebble should look like now, and why. */
export function resolveTheme() {
  const mode = themeMode()
  if (mode === "light") return { theme: LIGHT, source: "you" }
  if (mode === "dark") return { theme: DARK, source: "you" }
  const ha = haDark()
  if (ha !== null) return { theme: ha ? DARK : LIGHT, source: "Home Assistant" }
  return { theme: systemDark() ? DARK : LIGHT, source: "your system" }
}

let listeners = []
/** Applies the theme to the page; true when it changed. */
export function applyThemeNow() {
  const { theme } = resolveTheme()
  const root = document.documentElement
  try { localStorage.setItem("bc.theme", theme) } catch {} // read before first paint next time
  if (root.dataset.theme === theme) return false
  root.dataset.theme = theme
  listeners.forEach((fn) => fn(theme))
  return true
}

export function setThemeMode(mode) {
  if (!store.set("themeMode", mode)) return storageError()
  applyThemeNow()
  document.dispatchEvent(new CustomEvent("theme:mode")) // the navbar icon and menu follow the choice
  return true
}

/** Follow changes for as long as the page is open. fn(theme) is called when the look changes. */
export function initTheme(fn) {
  listeners = fn ? [fn] : []
  applyThemeNow()
  const recheck = () => { if (themeMode() === "auto") applyThemeNow() }
  matchMedia("(prefers-color-scheme: dark)").addEventListener?.("change", recheck)
  // Home Assistant switches theme by changing variables on its root element.
  const p = haPage()
  if (p) {
    try {
      new p.win.MutationObserver(recheck).observe(p.doc.documentElement, { attributes: true, attributeFilter: ["style", "class", "data-theme"] })
    } catch {}
  }
  setInterval(recheck, 5000) // a safety net for themes that change another way
}
