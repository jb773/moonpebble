import test from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import vm from "node:vm"

// Exercise the native module's camera functions without booting the DOM or WebGL.
const source = readFileSync(new URL("../moonpebble/web/app.js", import.meta.url), "utf8")
const block = (start, end) => {
  const a = source.indexOf(start), b = source.indexOf(end, a)
  assert.ok(a >= 0 && b > a)
  return source.slice(a, b)
}
const camera = [
  block("let fitting =", "// ---------------------------------------------------------------- badge"),
  block("function refitAfterCollapse()", "// The part of the map"),
  block("let wantInset =", "function cycleTl"),
  block("let fitTimer", "\n}"),
].join("\n") + "\n}"

for (const phase of ["queued", "moving", "finished", "manual zoom"]) {
  test("collapse during " + phase, () => {
    let bottom = 0, zoom = 10, end, scheduled
    const map = {
      once(_, callback) { end = callback },
      off() { end = undefined },
      stop() { end?.() },
      resize() {},
      fitBounds(_, options) {
        zoom = bottom > 100 ? 8 : 10
        this.moving = !!options.duration
      },
      isMoving() { return this.moving },
      getZoom: () => zoom,
      getCenter: () => ({ x: 0, y: 0 }),
      project: c => c,
      getPadding: () => ({ bottom, left: 0 }),
      easeTo(options) { bottom = options.padding.bottom },
    }
    const ctx = vm.createContext({
      map, maplibregl: { LngLatBounds: class { extend() {} } },
      slideUntil: 0, performance, pts: [[1, 2, 3]],
      setTimeout(fn) { scheduled = fn; return fn },
      clearTimeout(fn) { if (fn === scheduled) scheduled = null },
    })
    const run = js => vm.runInContext(js, ctx)
    run(camera)
    run("setMapInset(60); fitToPoints(pts,60,0); setMapInset(400); scheduleFit(pts)")
    if (phase !== "queued") scheduled()
    if (phase === "moving") zoom = 9
    if (phase === "finished" || phase === "manual zoom") map.stop()
    if (phase === "manual zoom") zoom = 12
    run("setMapInset(60); refitAfterCollapse()")
    scheduled?.()
    map.stop()
    assert.equal(bottom, 60)
    assert.equal(zoom, phase === "manual zoom" ? 12 : 10)
  })
}
