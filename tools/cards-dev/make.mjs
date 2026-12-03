// Generates .gen/: the MDI icon paths the cards use, Leaflet, and a snapshot of
// what the running Moonpebble would tell Home Assistant (GET /api/ha/preview).
//
//   npm install && node make.mjs [--at=<unix>] [--url=http://127.0.0.1:3581]
//   then serve the repo root, e.g. `python -m http.server 8770`, and open
//   http://127.0.0.1:8770/tools/cards-dev/harness.html
import { readFileSync, writeFileSync, mkdirSync, cpSync } from "node:fs"
import * as mdi from "@mdi/js"

const arg = (k, d) => process.argv.find((a) => a.startsWith(`--${k}=`))?.slice(k.length + 3) ?? d
const out = new URL("./.gen/", import.meta.url)
mkdirSync(out, { recursive: true })

const src = readFileSync(new URL("../../moonpebble/web/ha/moonpebble-cards.js", import.meta.url), "utf8")
const harness = readFileSync(new URL("./harness.html", import.meta.url), "utf8")
// Names built in a template (`mdi:battery-charging-${tens}`) end in "-" here: skip those.
const names = [...new Set([...(src + harness).matchAll(/mdi:([a-z0-9-]+)/g)].map((m) => m[1]))].filter((n) => !n.endsWith("-"))
const camel = (n) => "mdi" + n.split("-").map((p) => p[0].toUpperCase() + p.slice(1)).join("")
const icons = {}
const missing = []
for (const n of names) (mdi[camel(n)] ? (icons[`mdi:${n}`] = mdi[camel(n)]) : missing.push(n))
writeFileSync(new URL("icons.json", out), JSON.stringify(icons))
console.log(`${names.length - missing.length} icons`, missing.length ? `missing: ${missing.join(", ")}` : "")

cpSync(new URL("./node_modules/leaflet/dist/leaflet.js", import.meta.url), new URL("leaflet.js", out))
cpSync(new URL("./node_modules/leaflet/dist/leaflet.css", import.meta.url), new URL("leaflet.css", out))

const base = arg("url", "http://127.0.0.1:3581")
// Default: an evening on the last day with demo data (Europe/Berlin, CET), so there is a
// full day to look at. The harness pins its clock to this moment.
let at = arg("at", "auto")
if (at === "auto") {
  const [y, m, d] = arg("day", "2026-11-30").split("-").map(Number)
  const [hh, mm] = arg("time", "19:40").split(":").map(Number)
  at = String(Date.UTC(y, m - 1, d) / 1000 - 3600 + hh * 3600 + mm * 60)
}
const res = await fetch(`${base}/api/ha/preview${at ? `?at=${at}` : ""}`)
if (!res.ok) throw new Error(`${base}/api/ha/preview: ${res.status}`)
writeFileSync(new URL("data.json", out), JSON.stringify(await res.json()))
console.log("snapshot saved")
