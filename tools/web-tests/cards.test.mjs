// Run with: node --test tools/web-tests/*.test.mjs
import test from "node:test"
import assert from "node:assert/strict"

// The card file registers custom elements when it loads; give it a page to register in.
globalThis.HTMLElement = class {}
globalThis.customElements = { define() {}, get() {} }
globalThis.window = globalThis
globalThis.customCards = []
globalThis.document = { createElement: () => ({ style: {}, appendChild() {}, setAttribute() {}, addEventListener() {} }) }
const { appUrl } = await import("../../moonpebble/web/ha/moonpebble-cards.js")

test("the card opens the add-on's own sidebar panel when Home Assistant has one", () => {
  const hass = { panels: { lovelace: { url_path: "lovelace" }, local_moonpebble: { url_path: "local_moonpebble", config: { ingress: "local_moonpebble" } } } }
  assert.equal(appUrl(hass, "/local_moonpebble"), "/local_moonpebble")
  // The panel's address is found by what it opens, even if the hint is a different spelling.
  const odd = { panels: { custom_x: { url_path: "custom_x", config: { ingress: "a1b2c3_moonpebble" } } } }
  assert.equal(appUrl(odd, "/a1b2c3_moonpebble"), "/custom_x")
})

test("without the sidebar entry, it opens the app through ingress instead of landing on the default dashboard", () => {
  assert.equal(appUrl({ panels: { lovelace: { url_path: "lovelace" } } }, "/local_moonpebble"), "/hassio/ingress/local_moonpebble")
  assert.equal(appUrl({}, "/a1b2c3_moonpebble"), "/hassio/ingress/a1b2c3_moonpebble")
  assert.equal(appUrl(undefined, "/hassio/ingress/moonpebble"), "/hassio/ingress/moonpebble")
  assert.equal(appUrl({}, ""), null)
})
