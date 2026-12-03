// Builds ../../moonpebble/tzgrid.bin, the grid the app uses to say which time zone a place is in.
//
//   npm install && node make.mjs [step-in-degrees]      (default 0.025, about 3 km: 1 MB)
//
// The zones come from tz-lookup (CC0), which is itself built from the Timezone Boundary Builder data
// (https://github.com/evansiroky/timezone-boundary-builder, ODbL, © OpenStreetMap contributors).
//
// File format, little endian:
//   "TZG1"  uint16 step in 1/10000 degree  uint16 zoneCount
//   zoneCount x (uint8 length, name bytes)
//   rows x (uint16 runCount, runCount x (uint16 cells, uint16 zone))     rows run from 90N to 90S, columns from 180W
import tz from "tz-lookup"
import fs from "node:fs"

const step = Number(process.argv[2] || 0.025)
const cols = Math.round(360 / step), rows = Math.round(180 / step)
const names = [], index = new Map()
const zoneOf = (lat, lon) => {
  let z = ""
  try { z = tz(lat, lon) } catch { z = "" }
  if (!index.has(z)) { index.set(z, names.length); names.push(z) }
  return index.get(z)
}
const rowRuns = []
let totalRuns = 0
for (let r = 0; r < rows; r++) {
  const lat = Math.max(-89.9999, Math.min(89.9999, 90 - (r + 0.5) * step))
  const runs = []
  for (let c = 0; c < cols; c++) {
    const lon = -180 + (c + 0.5) * step
    const z = zoneOf(lat, lon)
    const last = runs[runs.length - 1]
    if (last && last[1] === z && last[0] < 65535) last[0]++
    else runs.push([1, z])
  }
  rowRuns.push(runs)
  totalRuns += runs.length
}
const nameBytes = names.map((n) => Buffer.from(n, "utf8"))
const size = 4 + 2 + 2 + nameBytes.reduce((n, b) => n + 1 + b.length, 0) + rowRuns.reduce((n, r) => n + 2 + r.length * 4, 0)
const buf = Buffer.alloc(size)
let o = 0
buf.write("TZG1", o); o += 4
buf.writeUInt16LE(Math.round(step * 10000), o); o += 2
buf.writeUInt16LE(names.length, o); o += 2
for (const b of nameBytes) { buf.writeUInt8(b.length, o++); b.copy(buf, o); o += b.length }
for (const runs of rowRuns) {
  buf.writeUInt16LE(runs.length, o); o += 2
  for (const [n, z] of runs) { buf.writeUInt16LE(n, o); buf.writeUInt16LE(z, o + 2); o += 4 }
}
const out = new URL("../../moonpebble/tzgrid.bin", import.meta.url)
fs.writeFileSync(out, buf)
console.log(`step ${step}°: ${cols}x${rows} cells, ${names.length} zones, ${totalRuns} runs, ${(size / 1024).toFixed(0)} KB`)
