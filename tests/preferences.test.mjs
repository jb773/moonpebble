// Run with node --test tests/preferences.test.mjs
import test from "node:test"
import assert from "node:assert/strict"

globalThis.location = { search: "" }
const data = new Map()
globalThis.localStorage = {
  getItem: key => data.get(key) ?? null,
  setItem: (key, value) => data.set(key, value),
}
const tab = name => import("../moonpebble/web/util.js?" + name)

test("an older tab changing the font preserves Sunday across reloads", async () => {
  const first = await tab("first")
  const other = await tab("other")
  assert.equal(other.S.prefs.week, "monday")
  assert.ok(first.store.patch("prefs", { week: "sunday", trips: false }))
  assert.ok(other.store.patch("prefs", { font: "inter" }))
  const { S } = await tab("reload")
  assert.equal(S.prefs.week, "sunday")
  assert.equal(S.prefs.font, "inter")
  assert.equal(S.prefs.trips, false)
})

test("map and layer changes preserve unrelated fields", async () => {
  const { store } = await tab("map")
  for (const key of ["settings", "layers"]) {
    store.set(key, { existing: false })
    assert.ok(store.patch(key, { added: 1 }))
    assert.deepEqual(store.get(key), { existing: false, added: 1 })
  }
})

test("failed reads and writes leave saved choices intact", async t => {
  const { store } = await tab("blocked")
  store.set("prefs", { week: "sunday" })
  for (const method of ["getItem", "setItem"]) {
    const mock = t.mock.method(localStorage, method, () => { throw Error("blocked") })
    assert.equal(store.patch("prefs", { font: "inter" }), false)
    mock.mock.restore()
    assert.deepEqual(store.get("prefs"), { week: "sunday" })
  }
})
