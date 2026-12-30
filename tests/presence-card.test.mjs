import test from "node:test"
import assert from "node:assert/strict"

const elements = new Map()
globalThis.HTMLElement = class {}
globalThis.customElements = elements
elements.define = (name, constructor) => elements.set(name, constructor)
globalThis.window = globalThis
globalThis.document = { createElement: () => ({ style: {}, appendChild() {}, setAttribute() {}, addEventListener() {} }) }
await import("../moonpebble/web/ha/moonpebble-cards.js")

test("Open timeline carries the card's person and day through both HA routes", () => {
  const card = Object.create(elements.get("moonpebble-person-card").prototype)
  card._p = { a: { app_path: "/local_moonpebble", moonpebble_user: 7, date: "2026-10-05" } }
  const paths = []
  globalThis.history = { pushState: (_, __, path) => paths.push(path) }
  globalThis.dispatchEvent = e => assert.equal(e.type, "location-changed")
  card._hass = { panels: { custom: { url_path: "custom", config: { ingress: "local_moonpebble" } } } }
  card.onAct("open")
  card._hass = {}
  card.onAct("open")
  assert.deepEqual(paths, ["/custom#moonpebble/timeline/7/2026-10-05", "/hassio/ingress/local_moonpebble#moonpebble/timeline/7/2026-10-05"])
})

test("address history follows the displayed source and rejects another user's sensor", () => {
  const card = Object.create(elements.get("moonpebble-person-card").prototype)
  card._p = { id: "sensor.demo_timeline", a: { moonpebble_user: 7 } }
  card._cfg = { address_entity: "sensor.custom" }
  const address = id => ({ attributes: { person: null, latitude: null, longitude: null, place: "", moonpebble_user: id } })
  card._hass = { states: { "sensor.demo_address": address(8), "sensor.renamed": address(7), "sensor.custom": { state: "Office" } } }
  const ids = []
  card.dispatchEvent = e => ids.push(e.detail.entityId)
  card.onAct("ent:address")
  card.onAct("ent:custom-address")
  assert.deepEqual(ids, ["sensor.renamed", "sensor.custom"])
})

test("person header uses Moonpebble's zone and arrival even if HA disagrees", () => {
  const card = Object.create(elements.get("moonpebble-person-card").prototype)
  card._cfg = { show_since: true }
  const now = new Date()
  const person = "person.test"
  const ha = { state: "not_home", last_changed: new Date(now.getTime() - 60000).toISOString() }
  const hass = { states: { [person]: ha } }
  const t = (key, args) => args?.time || key
  const f = { tz: "UTC", time: { format: d => d.toISOString() } }
  const a = { zone: "zone.home", place_since: now.toISOString() }
  const render = () => card._status(hass, t, f, { person, a }, null, { text: "Office" }, false)
  assert.match(render(), /at_home/)
  assert.match(render(), /data-act="ent:place"/)
  assert.ok(render().includes(a.place_since))
  ha.state = "home"
  assert.ok(render().includes(a.place_since))
  a.zone = "zone.office"
  assert.match(render(), /Office/)
  delete a.zone
  assert.match(render(), /at_home/)
})

test("status tap opens the person's Place history even with independent entity names", () => {
  const card = Object.create(elements.get("moonpebble-person-card").prototype)
  const person = "person.test"
  const timeline = "sensor.daily_visits_2"
  const place = "sensor.current_location"
  const attrs = { kind: "zone", zone: "zone.home", since: null }
  card._p = { id: timeline, person, a: { moonpebble_user: 7, person } }
  const states = {
    [timeline]: { attributes: card._p.a },
    "sensor.other_place": { attributes: { ...attrs, person: "person.other", moonpebble_user: 8 } },
    [place]: { attributes: { ...attrs, person } },
  }
  card._hass = { states }
  const events = []
  card.dispatchEvent = e => events.push([e.type, e.detail.entityId])
  function tap() {
    card.onAct("ent:place")
    assert.deepEqual(events.splice(0), [["hass-more-info", place]])
  }
  tap() // legacy Place with person
  card._p.person = null
  states[place].attributes = { ...attrs, moonpebble_user: 7 }
  tap() // no HA person linked
  states[place].attributes = attrs
  card._hass.entities = { [timeline]: { device_id: "one" }, [place]: { device_id: "one" } }
  tap() // same device
  delete states[place]
  card.onAct("ent:place")
  assert.deepEqual(events, [["hass-notification", undefined]])
})

test("standard Place ID still works without registry or person metadata", () => {
  const card = Object.create(elements.get("moonpebble-person-card").prototype)
  card._p = { id: "sensor.moonpebble_test_timeline", a: { moonpebble_user: 1 } }
  const id = "sensor.moonpebble_test_place"
  card._hass = { states: { [id]: { attributes: { kind: "unknown", zone: null, since: null } } } }
  const events = []
  card.dispatchEvent = e => events.push(e.detail.entityId)
  card.onAct("ent:place")
  assert.deepEqual(events, [id])
})

test("default person, people and day taps select the displayed person and respect configured actions", () => {
  const paths = []
  globalThis.history = { pushState: (_, __, path) => paths.push(path) }
  globalThis.dispatchEvent = () => {}
  const people = [3, 7].map(id => ({ id: "sensor.demo" + id, a: { app_path: "/demo", moonpebble_user: id, date: "2026-10-05" } }))
  for (const type of ["person", "people", "day"]) {
    const card = Object.create(elements.get("moonpebble-" + type + "-card").prototype)
    Object.assign(card, { _p: people[1], _ppl: people, _cfg: {}, _hass: {} })
    const tap = () => card.onAct(type === "person" ? "head" : "p:sensor.demo7")
    tap()
    assert.deepEqual(paths.splice(0), ["/hassio/ingress/demo#moonpebble/timeline/7/2026-10-05"])
    card._cfg.tap_action = { action: "none" }
    tap()
    assert.deepEqual(paths, [])
  }
})
