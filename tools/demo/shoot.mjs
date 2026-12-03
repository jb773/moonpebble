// Screenshots of a running Moonpebble (loaded with load.mjs) in headless Edge or Chrome, on Lisbon time, at 2x.
//
//   node tools/demo/shoot.mjs http://127.0.0.1:3581 [only-this-shot]
//
// Each shot opens a fresh page with its own localStorage, runs its steps and saves docs/screenshots/<name>.webp.
import { spawn } from "node:child_process"
import { mkdirSync, writeFileSync, existsSync, mkdtempSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const HERE = dirname(fileURLToPath(import.meta.url))
const OUT = join(HERE, "..", "..", "docs", "screenshots")
const BASE = (process.argv[2] || "http://127.0.0.1:3581").replace(/\/$/, "")
const ONLY = process.argv[3]
const W = 1440, H = 900

const BROWSERS = [
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "C:/Program Files/Google/Chrome/Application/chrome.exe",
  "/usr/bin/chromium", "/usr/bin/google-chrome",
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
]
const exe = process.env.BROWSER || BROWSERS.find(existsSync)
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

// ---------------------------------------------------------------- the shots
// prefs: localStorage (without the "bc." prefix) set before the page loads. steps: run in order;
// a string is JavaScript evaluated in the page (awaited), a number is a pause in ms.
// The test environment: ?shot=1 makes Home Assistant show as connected and uses Figtree (see web/util.js).
const withShot = (u) => {
  if (/[?&]shot=1(&|#|$)/.test(u)) return u
  const [path, ...hash] = u.split("#")
  return path + (path.includes("?") ? "&" : "?") + "shot=1" + (hash.length ? "#" + hash.join("#") : "")
}

const pickRange = (a, b) => `
  const $ = (s) => document.querySelector(s), wait = (ms) => new Promise((r) => setTimeout(r, ms))
  $("#period-picker").open = true; await wait(400)
  const nav = (dir) => $('#period-calendar .air-datepicker-nav--action[data-action="' + dir + '"]').click()
  const cell = ([y, m, d]) => $('#period-calendar .air-datepicker-cell.-day-[data-year="' + y + '"][data-month="' + (m - 1) + '"][data-date="' + d + '"]')
  for (let i = 0; i < 24 && !cell(${JSON.stringify(a)}); i++) { nav("prev"); await wait(150) }
  cell(${JSON.stringify(a)}).click(); await wait(200)
  for (let i = 0; i < 24 && !cell(${JSON.stringify(b)}); i++) { nav("next"); await wait(150) }
  cell(${JSON.stringify(b)}).click(); await wait(300)
  $("#period-picker").open = false`
const scrub = (min) => `const s = document.querySelector("#replay-scrubber"); s.value = ${min}; s.dispatchEvent(new Event("input", { bubbles: true })); s.dispatchEvent(new Event("change", { bubbles: true }))`

const SHOTS = [
  // A Saturday: coffee, a walk up to the viewpoint, lunch at the market, a ride to Belém, a car home.
  { name: "timeline", url: "/#map/day/2026-11-28", prefs: { panel: "timeline" }, steps: [6000] },
  // A trip: the flight, the days, the places, with the local time abroad.
  { name: "trip", url: "/#trips/2", steps: [6000] },
  // The year at a glance.
  { name: "stats", url: "/#stats/2026", steps: [5000] },
  // Two months of commuting as a heatmap.
  { name: "heatmap", url: "/#map", prefs: { layers: { routes: false, points: false, heatmap: true, visits: false, places: false } }, steps: [2500, pickRange([2026, 10, 1], [2026, 12, 2]), 5000, { wheel: [1230, 470, -1500] }, 6000] },
  // A place over the year: when you are there, by month, weekday and hour.
  { name: "place", url: "/#place/p/Ana's%20studio/2026", steps: [5000, "window.scrollTo(0, 330)", 800] },
  // Replay of a day in Barcelona, scrubbed to the afternoon ride, with the clock there.
  { name: "replay", url: "/#map/day/2026-09-19", prefs: { replay: true }, steps: [5000, scrub(11 * 60 + 55), 3000] },
  // Imports: the formats it reads, and what came in.
  { name: "imports", url: "/#data/imports", steps: [4000] },
  // Home Assistant dashboard cards (tools/cards-dev/harness.html served from the repo root).
  { name: "ha-cards", url: "http://127.0.0.1:8770/tools/cards-dev/harness.html?shot=1&dark=1&tz=Europe/Lisbon", steps: [6000] },
  { name: "ha-cards-light", url: "http://127.0.0.1:8770/tools/cards-dev/harness.html?shot=1&tz=Europe/Lisbon", steps: [6000] },
  // Light theme: a day hiking in Sintra.
  { name: "sintra-light", url: "/#map/day/2026-06-13", theme: "light", prefs: { panel: "timeline" }, steps: [5000, { wheel: [1370, 700, 250] }, 4000] },
]

// ---------------------------------------------------------------- a tiny CDP client
async function launch() {
  const profile = mkdtempSync(join(tmpdir(), "mp-shot-"))
  const port = 9300 + Math.floor(Math.random() * 500)
  const proc = spawn(exe, ["--headless=new", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--no-first-run",
    "--hide-scrollbars", "--force-color-profile=srgb", `--window-size=${W},${H}`, "about:blank"], { stdio: "ignore" })
  for (let i = 0; i < 50; i++) {
    try { const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json(); const page = list.find((t) => t.type === "page"); if (page) return { proc, ws: page.webSocketDebuggerUrl } } catch {}
    await sleep(200)
  }
  throw new Error("browser did not start")
}

function client(url) {
  const ws = new WebSocket(url)
  let id = 0
  const waiting = new Map()
  ws.onmessage = (m) => { const msg = JSON.parse(m.data); if (msg.id && waiting.has(msg.id)) { const { res, rej } = waiting.get(msg.id); waiting.delete(msg.id); msg.error ? rej(new Error(msg.error.message)) : res(msg.result) } }
  const ready = new Promise((r) => (ws.onopen = r))
  return {
    ready,
    send: (method, params = {}) => new Promise((res, rej) => { const n = ++id; waiting.set(n, { res, rej }); ws.send(JSON.stringify({ id: n, method, params })) }),
    close: () => ws.close(),
  }
}

async function evaluate(c, expr) {
  const r = await c.send("Runtime.evaluate", { expression: `(async () => { ${expr} })()`, awaitPromise: true, returnByValue: true })
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text)
  return r.result.value
}

// ---------------------------------------------------------------- run
mkdirSync(OUT, { recursive: true })
const { proc, ws } = await launch()
const c = client(ws)
await c.ready
try {
  await c.send("Page.enable"); await c.send("Runtime.enable")
  await c.send("Emulation.setTimezoneOverride", { timezoneId: "Europe/Lisbon" })
  await c.send("Emulation.setLocaleOverride", { locale: "en-GB" }).catch(() => {})
  await c.send("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: 2, mobile: false })
  // Each app shot also in light mode, as <name>-light (the harness cards and the shots already light are left out).
  const LIGHT = SHOTS.filter((s) => !s.url.startsWith("http") && s.theme !== "light").map((s) => ({ ...s, name: s.name + "-light", theme: "light" }))
  for (const shot of [...SHOTS, ...LIGHT]) {
    if (ONLY && shot.name !== ONLY) continue
    const theme = shot.theme || "dark"
    const prefs = { onboarded: true, user: 1, themeMode: theme, theme: theme === "dark" ? "dawarich-dark" : "dawarich", style: theme, replay: false, ...shot.prefs }
    await c.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value: theme }] })
    // Start each shot clean: blank page on the app's origin, reset storage, then the shot's own.
    const abs = shot.url.startsWith("http")
    if (!abs) await c.send("Page.navigate", { url: BASE + "/healthz" }), await sleep(400)
    if (!abs) await evaluate(c, `localStorage.clear(); ${Object.entries(prefs).map(([k, v]) => `localStorage.setItem(${JSON.stringify(k === "theme" ? "bc.theme" : "bc." + k)}, ${JSON.stringify(k === "theme" ? v : JSON.stringify(v))});`).join(" ")}`)
    await c.send("Page.navigate", { url: withShot(abs ? shot.url : BASE + shot.url) })
    await sleep(2500)
    for (const step of shot.steps || []) {
      if (typeof step === "number") await sleep(step)
      else if (step.wheel) {
        // Zoom the map around a point (CSS pixels), as a mouse wheel would, in small notches.
        const [x, y, dy] = step.wheel
        for (let i = 0; i < Math.abs(dy) / 100; i++) { await c.send("Input.dispatchMouseEvent", { type: "mouseWheel", x, y, deltaX: 0, deltaY: Math.sign(dy) * 100 }); await sleep(60) }
      }
      else await evaluate(c, step)
    }
    const { data } = await c.send("Page.captureScreenshot", { format: "webp", quality: 90 })
    writeFileSync(join(OUT, shot.name + ".webp"), Buffer.from(data, "base64"))
    console.log("saved", shot.name + ".webp")
  }
} finally {
  c.close(); proc.kill()
}
