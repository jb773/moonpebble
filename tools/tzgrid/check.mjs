// How good is the grid? Compares it with tz-lookup at random places, and counts disagreements.
//   node check.mjs [samples]
import tz from "tz-lookup"
import fs from "node:fs"
const b = fs.readFileSync(new URL("../../moonpebble/tzgrid.bin", import.meta.url))
const step = b.readUInt16LE(4) / 10000, n = b.readUInt16LE(6)
let o = 8
const names = []
for (let i = 0; i < n; i++) { const l = b[o]; names.push(b.toString("utf8", o + 1, o + 1 + l)); o += 1 + l }
const rows = Math.round(180 / step), runs = []
for (let r = 0; r < rows; r++) {
  const k = b.readUInt16LE(o); o += 2
  const row = []; let col = 0
  for (let i = 0; i < k; i++) { col += b.readUInt16LE(o); row.push([col, b.readUInt16LE(o + 2)]); o += 4 }
  runs.push(row)
}
const at = (lat, lon) => { const r = Math.min(rows - 1, Math.floor((90 - lat) / step)), c = Math.floor((lon + 180) / step); return names[runs[r].find(([end]) => end > c)[1]] }
const N = Number(process.argv[2] || 200000)
let diff = 0, offDiff = 0
const off = (z, t) => { try { const p = new Intl.DateTimeFormat("en-US", { timeZone: z, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }).formatToParts(t); const g = (x) => Number(p.find((q) => q.type === x).value); return Date.UTC(g("year"), g("month") - 1, g("day"), g("hour"), g("minute"), g("second")) - Math.floor(t / 1000) * 1000 } catch { return NaN } }
const t0 = Date.UTC(2026, 6, 1), t1 = Date.UTC(2026, 0, 15)
let seed = 12345
const rnd = () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff)
for (let i = 0; i < N; i++) {
  const lat = (process.env.LAT0 ? Number(process.env.LAT0) : -60) + rnd() * (process.env.LATS ? Number(process.env.LATS) : 130), lon = (process.env.LON0 ? Number(process.env.LON0) : -180) + rnd() * (process.env.LONS ? Number(process.env.LONS) : 360)
  let want = ""
  try { want = tz(lat, lon) } catch {}
  const got = at(lat, lon)
  if (got !== want) { diff++; if (off(got, t0) !== off(want, t0) || off(got, t1) !== off(want, t1)) offDiff++ }
}
console.log(`${N} random places between 60S and 70N: ${diff} in a different zone (${(100 * diff / N).toFixed(3)}%), ${offDiff} with a different UTC offset (${(100 * offDiff / N).toFixed(3)}%)`)
