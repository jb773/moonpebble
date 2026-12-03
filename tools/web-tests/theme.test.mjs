// Run with: node --test tools/web-tests
import test from "node:test"
import assert from "node:assert/strict"

const mem = new Map()
globalThis.localStorage = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, String(v)), removeItem: (k) => mem.delete(k) }
Object.defineProperty(globalThis, "navigator", { value: { language: "en-US" }, configurable: true })
let systemIsDark = false
globalThis.matchMedia = () => ({ matches: systemIsDark, addEventListener() {} })
// Not inside Home Assistant: the window is its own parent.
const alone = {}
alone.parent = alone
globalThis.window = alone
const t = await import("../../moonpebble/web/theme.js")

const inHomeAssistant = (vars) => {
  globalThis.window = {
    parent: { document: { documentElement: {} }, getComputedStyle: () => ({ getPropertyValue: (v) => vars[v] || "" }) },
  }
}

test("colors are read as the page would paint them", () => {
  assert.deepEqual(t.parseColor("#fff"), [255, 255, 255])
  assert.deepEqual(t.parseColor("#1c1c1c"), [28, 28, 28])
  assert.deepEqual(t.parseColor("rgb(17, 17, 17)"), [17, 17, 17])
  assert.deepEqual(t.parseColor("rgba(17 17 17 / .5)"), [17, 17, 17])
  assert.equal(t.parseColor("hsl(0 0% 10%)"), null)
  assert.equal(t.isDarkColor(t.parseColor("#111111")), true)
  assert.equal(t.isDarkColor(t.parseColor("#fafafa")), false)
  assert.equal(t.isDarkColor(t.parseColor("#1c1c1c")), true) // Home Assistant's dark
  assert.equal(t.isDarkColor(t.parseColor("#fafafa")), false) // its light
})

test("an old saved theme becomes an explicit choice once; the cache is never read as a choice", () => {
  mem.clear()
  mem.set("bc.theme", "dawarich-dark") // what the old navbar button stored
  t.migrateLegacyTheme()
  assert.equal(t.themeMode(), "dark")
  // Later the page caches what it showed; that must not turn auto into a choice.
  mem.clear()
  t.migrateLegacyTheme()
  assert.equal(t.themeMode(), "auto")
  mem.set("bc.theme", "dawarich-dark")
  assert.equal(t.themeMode(), "auto")
  // Done once: a stale cache does not migrate again.
  mem.clear(); mem.set("bc.themeMigrated", "1"); mem.set("bc.theme", "dawarich")
  t.migrateLegacyTheme()
  assert.equal(t.themeMode(), "auto")
})

test("matching Home Assistant: its colors decide, then the system's setting", () => {
  mem.clear()
  inHomeAssistant({ "--primary-background-color": "#111111" })
  assert.deepEqual(t.resolveTheme(), { theme: t.DARK, source: "Home Assistant" })
  inHomeAssistant({ "--primary-background-color": "#fafafa" })
  assert.deepEqual(t.resolveTheme(), { theme: t.LIGHT, source: "Home Assistant" })
  // Without Home Assistant's variables, the card color is the next best thing.
  inHomeAssistant({ "--card-background-color": "#1c1c1c" })
  assert.equal(t.resolveTheme().theme, t.DARK)

  // Not inside Home Assistant (or it won't let us look): the system.
  globalThis.window = alone
  systemIsDark = true
  assert.deepEqual(t.resolveTheme(), { theme: t.DARK, source: "your system" })
  systemIsDark = false
  assert.deepEqual(t.resolveTheme(), { theme: t.LIGHT, source: "your system" })
  globalThis.window = { get parent() { throw new Error("cross-origin") } }
  assert.equal(t.resolveTheme().source, "your system")
})

test("a choice of your own beats Home Assistant", () => {
  inHomeAssistant({ "--primary-background-color": "#111111" })
  mem.set("bc.themeMode", JSON.stringify("light"))
  assert.deepEqual(t.resolveTheme(), { theme: t.LIGHT, source: "you" })
  mem.set("bc.themeMode", JSON.stringify("dark"))
  assert.deepEqual(t.resolveTheme(), { theme: t.DARK, source: "you" })
})
