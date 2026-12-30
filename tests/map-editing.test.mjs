import test from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import vm from "node:vm"

const source = readFileSync(new URL("../moonpebble/web/app.js", import.meta.url), "utf8")
const gestures = source.slice(source.indexOf("function pointHits("), source.indexOf("// ---------------------------------------------------------------- layers tab"))

function editor() {
  const handlers = {}, calls = []
  const surface = { style: {}, clientWidth: 800 }, focus = { style: { setProperty() {} }, dataset: {}, setAttribute() {} }
  const map = {
    getCanvas: () => surface,
    project: () => ({ x: 12, y: 20 }),
    on(event, ...args) { handlers[[event, ...args.slice(0, -1)].join(":")] = args.at(-1) },
    getCanvasContainer: () => ({ append() {} }),
    dragPan: { enable() {}, disable() {} },
  }
  vm.runInNewContext(gestures + "\nbindEditing()", {
    document: { createElement: () => focus }, fmt: { hm: { format: () => "12:30" } },
    map, window: { addEventListener() {} }, S: { editing: true }, $: () => ({}),
    EMPTY: {}, setData() {}, dismissPoint() {},
    pointPopup: f => calls.push(["inspect", f.properties.id]),
    previewMove: (f, pos) => calls.push(["preview", f.properties.id, pos.lng]),
  })
  const start = { features: [{ properties: { id: 42 }, geometry: { coordinates: [12, 34] } }], point: {}, points: [{}], originalEvent: { button: 0 }, preventDefault() {} }
  const move = pixels => ({ point: { dist: () => pixels }, lngLat: { wrap: () => ({ lng: 12, toArray: () => [12, 34] }) } })
  return { handlers, calls, start, move, surface, focus }
}

test("hover highlights the editable fix and leaving the dot mid-drag keeps the grabbing cursor", () => {
  const { handlers, start, surface, focus } = editor()
  handlers["mousemove:points"](start)
  assert.equal(surface.style.cursor, "move")
  assert.equal(focus.hidden, false)
  handlers["mousedown:points"](start)
  handlers["mouseleave:points"]()
  assert.equal(focus.hidden, true)
  assert.equal(surface.style.cursor, "grabbing")
  handlers.mouseup()
  assert.equal(surface.style.cursor, "")
})

test("small mouse movements inspect the original fix, deliberate drags only preview", () => {
  const { handlers, calls, start, move } = editor()
  for (const distance of [2, 30]) {
    handlers["mousedown:points"](start)
    handlers.mousemove(move(distance))
    handlers.mouseup()
  }
  assert.deepEqual(calls, [["inspect", 42], ["preview", 42, 12]])
})

test("a second finger cancels point movement", () => {
  const { handlers, calls, start, move } = editor()
  handlers["touchstart:points"](start)
  handlers.touchmove(move(20))
  handlers.touchstart({ points: [{}, {}] })
  handlers.touchend()
  assert.deepEqual(calls, [])
})

test("overlapping fixes are deduplicated by ID, never by time or position", () => {
  const hits = vm.runInNewContext(gestures + "\npointHits")
  const a = { properties: { id: 3, ts: 100 } }
  const b = { properties: { id: 7, ts: 100 } }
  assert.deepEqual(Array.from(hits([a, b, a]), f => f.properties.id), [3, 7])
})
