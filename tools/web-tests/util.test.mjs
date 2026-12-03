// Run with: node --test tools/web-tests
// The page code reads the browser's storage and language at load; give it stand-ins.
import test from "node:test"
import assert from "node:assert/strict"

const mem = new Map()
globalThis.localStorage = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, String(v)) }
Object.defineProperty(globalThis, "navigator", { value: { language: "en-US" }, configurable: true })
const u = await import("../../moonpebble/web/util.js")

// 2026-08-02 14:05 in New York (18:05 UTC), and 00:09 the next morning.
const afternoon = Date.UTC(2026, 7, 2, 18, 5) / 1000
const justAfterMidnight = Date.UTC(2026, 7, 3, 4, 9) / 1000

for (const time of ["auto", "12h", "24h"]) {
  test(`minutes of day do not depend on the clock style (${time})`, () => {
    u.S.tz = "America/New_York"
    u.S.prefs = { ...u.PREF_DEFAULTS, time }
    u.setupFormatters()
    assert.equal(u.minutesOfDay(afternoon), 14 * 60 + 5)
    assert.equal(u.minutesOfDay(justAfterMidnight), 9)
    assert.ok(!Number.isNaN(u.minutesOfDay(afternoon)))
  })
}

test("a minute of the day is written in the user's clock style", () => {
  u.S.tz = "UTC"
  u.S.prefs = { ...u.PREF_DEFAULTS, time: "24h" }
  u.setupFormatters()
  assert.equal(u.clockText(14 * 60 + 5), "14:05")
  assert.equal(u.clockText(0), "00:00")
  u.S.prefs = { ...u.PREF_DEFAULTS, time: "12h" }
  u.setupFormatters()
  assert.match(u.clockText(14 * 60 + 5), /^2:05\s?PM$/i)
  assert.match(u.clockText(0), /^12:00\s?AM$/i)
})

test("every date format writes a date", () => {
  u.S.tz = "UTC"
  u.S.prefs = { ...u.PREF_DEFAULTS }
  u.setupFormatters()
  const d = new Date(Date.UTC(2026, 0, 5, 14, 5))
  const out = Object.fromEntries(u.DATE_FORMATS.filter((f) => f[2]).map(([k]) => [k, u.formatDate(k, d, "UTC")]))
  assert.deepEqual(out, {
    "mm/dd/yyyy": "01/05/2026", "m/d/yyyy": "1/5/2026", "mon d, yyyy": "Jan 5, 2026", "month d, yyyy": "January 5, 2026",
    "ddd, mon d, yyyy": "Mon, Jan 5, 2026", "dd/mm/yyyy": "05/01/2026", "dd.mm.yyyy": "05.01.2026", "d mon yyyy": "5 Jan 2026", "yyyy-mm-dd": "2026-01-05",
  })
})

test("units: miles for US, feet for short lengths", () => {
  u.S.unit = "mi"
  assert.equal(u.speed(100), "62 mph")
  assert.equal(u.len(100), "328 ft")
  u.S.unit = "km"
  assert.equal(u.speed(100), "100 km/h")
  assert.equal(u.len(100), "100 m")
  u.S.unit = null
})

// What time it was somewhere else, and how far ahead or behind that is.
test("a place in another time zone says its local time and how far ahead it is", () => {
  u.S.tz = "America/New_York"
  u.S.prefs = { ...u.PREF_DEFAULTS, time: "12h" }
  u.setupFormatters()
  const july = Date.UTC(2026, 6, 4, 4, 47) / 1000 // 12:47 AM in New York
  const vilnius = u.localNote(july, "Europe/Vilnius")
  assert.equal(vilnius.label, "7 h ahead")
  assert.match(vilnius.text, /^7:47\s?AM$/i)
  // Half hours and quarter hours, and behind.
  assert.equal(u.localNote(july, "Asia/Kolkata").label, "9 h 30 min ahead")
  assert.equal(u.localNote(july, "Asia/Kathmandu").label, "9 h 45 min ahead")
  assert.equal(u.localNote(july, "Pacific/Honolulu").label, "6 h behind")
  // The same clock as home, under another name, or no zone at all, has nothing to say.
  assert.equal(u.localNote(july, "America/Toronto"), null)
  assert.equal(u.localNote(july, "America/New_York"), null)
  assert.equal(u.localNote(july, ""), null)
  assert.equal(u.localNote(july, "Not/AZone"), null)
})

test("daylight saving is respected on the day it happened", () => {
  u.S.tz = "America/New_York"
  u.S.prefs = { ...u.PREF_DEFAULTS, time: "24h" }
  u.setupFormatters()
  // Sydney is 14 hours ahead of New York in July and 16 in January (they change at opposite times of year).
  assert.equal(u.localNote(Date.UTC(2026, 6, 4) / 1000, "Australia/Sydney").label, "14 h ahead")
  assert.equal(u.localNote(Date.UTC(2026, 0, 15) / 1000, "Australia/Sydney").label, "16 h ahead")
  // In the weeks when the US has changed and Europe has not, the gap is a different size.
  assert.equal(u.localNote(Date.UTC(2026, 2, 15) / 1000, "Europe/Berlin").label, "5 h ahead") // 15 March: New York is on summer time already, Berlin is not
  assert.equal(u.localNote(Date.UTC(2026, 3, 15) / 1000, "Europe/Berlin").label, "6 h ahead")
  assert.equal(u.localNote(Date.UTC(2026, 6, 4, 4, 47) / 1000, "Europe/Vilnius").text, "07:47")
})

test("the chip reads like the example, and goes away with the setting", () => {
  u.S.tz = "America/New_York"
  u.S.prefs = { ...u.PREF_DEFAULTS, time: "12h" }
  u.setupFormatters()
  const t = Date.UTC(2026, 6, 4, 4, 47) / 1000
  assert.match(u.localChip(t, "Europe/Vilnius"), /7:47\s?AM local · 7 h ahead/i)
  assert.match(u.localChip(t, "Europe/Vilnius", "left "), /left 7:47/i)
  assert.equal(u.localChip(t, "America/New_York"), "")
  u.S.prefs = { ...u.PREF_DEFAULTS, localTime: false }
  assert.equal(u.localChip(t, "Europe/Vilnius"), "")
})

test("each group has one color, always the same, and Home and Work keep theirs", () => {
  assert.equal(u.groupColor("Home"), "#2a78d6")
  assert.equal(u.groupColor("work"), u.groupColor("WORK"))
  assert.equal(u.groupColor("School"), u.groupColor("school"))
  assert.match(u.groupColor("Gym"), /^#[0-9a-f]{6}$/)
  assert.notEqual(u.groupColor("Home"), u.groupColor("Work"))
})

test("trips are grouped newest first by year and by the month they started in", () => {
  const at = (y, m, d) => new Date(y, m - 1, d, 12).getTime() / 1000
  const trips = [
    { id: 1, start: at(2025, 12, 28), end: at(2026, 1, 3), distance_m: 10 },
    { id: 2, start: at(2026, 3, 2), end: at(2026, 3, 9), distance_m: 20 },
    { id: 3, start: at(2026, 3, 20), end: at(2026, 3, 22), distance_m: 30 },
    { id: 4, start: at(2026, 11, 5), end: at(2026, 11, 8), distance_m: 40 },
  ]
  const g = u.groupTrips(trips, "month")
  assert.deepEqual(g.map((y) => y.title), ["2026", "2025"])
  assert.deepEqual(g[0].months.map((m) => m.title), ["November", "March"])
  assert.deepEqual(g[0].months[1].trips.map((t) => t.id), [3, 2])
  assert.deepEqual(g[1].months.map((m) => m.title), ["December"]) // a trip that runs into January stays in December
  assert.equal(g[0].trips.length, 3)
  const flat = u.groupTrips(trips, "all")
  assert.equal(flat.length, 1)
  assert.deepEqual(flat[0].trips.map((t) => t.id), [4, 3, 2, 1])
  assert.deepEqual(u.groupTrips([], "month"), [])
})
