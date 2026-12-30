import test from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import vm from "node:vm"

const app = readFileSync(new URL("../moonpebble/web/app.js", import.meta.url), "utf8")
const bind = app.slice(app.indexOf("function bindCardTimeline()"), app.indexOf("async function main()"))

test("nested ingress receives the first card and a later same-day switch in a retained frame", () => {
  const host = new EventTarget()
  host.parent = host
  host.location = { hash: "#moonpebble/timeline/7/2026-10-05" }
  const window = new EventTarget()
  window.parent = { parent: host, location: { hash: "" } }
  const S = { userId: 1, users: [{ id: 1 }, { id: 7 }] }
  const switches = [], hashes = []
  const ctx = { window, S, booted: false, renderUserMenu() {},
    history: { replaceState: (_, __, hash) => hashes.push(hash) },
    switchUser: (id, opts) => switches.push([id, opts.cardDay]),
  }
  vm.runInNewContext(bind + "\nbindCardTimeline()", ctx)
  assert.equal(S.userId, 7)
  ctx.booted = true
  host.location.hash = "#moonpebble/timeline/1/2026-10-05"
  host.dispatchEvent(new Event("location-changed"))
  host.dispatchEvent(new Event("hashchange"))
  assert.deepEqual(switches, [[1, "2026-10-05"]])
  assert.deepEqual(hashes, ["#map/day/2026-10-05", "#map/day/2026-10-05"])
})
