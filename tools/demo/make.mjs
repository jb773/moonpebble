// Synthetic location history for screenshots and demos: two people in Lisbon (Ana cycles, Sam drives)
// from January to early December 2026, with weekends out, a train weekend in Porto, a flight to
// Barcelona and a hike in Sintra. Routes are real streets from the public OSRM servers of
// routing.openstreetmap.de, fetched once and kept in routes.json, so later runs work offline.
//
//   node tools/demo/make.mjs          writes out/ana.csv and out/sam.csv
//   node tools/demo/load.mjs <url>    loads them, with people, places and trips, into a running Moonpebble
//
// Everyone and everything here is made up.
import { readFileSync, writeFileSync, existsSync, mkdirSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const HERE = dirname(fileURLToPath(import.meta.url))
const CACHE = join(HERE, "routes.json")
const OUT = join(HERE, "out")

// ---------------------------------------------------------------- places
export const P = {
  home: [38.7185, -9.1665], anaWork: [38.7290, -9.1480], samWork: [38.7660, -9.0960],
  gym: [38.7230, -9.1610], cafe: [38.7167, -9.1486], market: [38.7068, -9.1459],
  lxf: [38.7037, -9.1786], belem: [38.6975, -9.2030], miradouro: [38.7194, -9.1327],
  estrela: [38.7139, -9.1597], monsanto: [38.7300, -9.1870], beach: [38.6410, -9.2390],
  parents: [38.7010, -9.4170], sintra: [38.7979, -9.3880], regaleira: [38.7963, -9.3961], pena: [38.7876, -9.3906],
  stApolonia: [38.7140, -9.1226], lisAirport: [38.7700, -9.1281],
  campanha: [41.1486, -8.5853], portoHotel: [41.1488, -8.6110], ribeira: [41.1405, -8.6134],
  lello: [41.1469, -8.6149], serralves: [41.1595, -8.6598], foz: [41.1500, -8.6760],
  bcnAirport: [41.2890, 2.0730], bcnHotel: [41.3850, 2.1820], sagrada: [41.4036, 2.1744],
  guell: [41.4145, 2.1527], barceloneta: [41.3790, 2.1920], montjuic: [41.3634, 2.1663], bunkers: [41.4192, 2.1617],
}

// ---------------------------------------------------------------- randomness (seeded, so runs agree)
let seed = 20260101
const rnd = () => { seed |= 0; seed = (seed + 0x6d2b79f5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296 }
const between = (a, b) => a + (b - a) * rnd()
const gauss = () => { let u = 0, v = 0; while (!u) u = rnd(); while (!v) v = rnd(); return Math.sqrt(-2 * Math.log(u)) * Math.cos(2 * Math.PI * v) }
const chance = (p) => rnd() < p

// ---------------------------------------------------------------- routes
const routes = existsSync(CACHE) ? JSON.parse(readFileSync(CACHE, "utf8")) : {}
const PROFILE = { foot: "routed-foot", bike: "routed-bike", car: "routed-car" }
async function fetchRoute(a, b, profile) {
  const key = `${profile}:${a}>${b}`
  if (routes[key]) return
  const [la, lo] = P[a], [lb, lob] = P[b]
  const url = `https://routing.openstreetmap.de/${PROFILE[profile]}/route/v1/driving/${lo},${la};${lob},${lb}?overview=full&geometries=geojson`
  for (let i = 0; i < 4; i++) {
    try {
      const r = await fetch(url, { headers: { "User-Agent": "moonpebble-demo-data/1.0" } })
      if (r.ok) {
        const j = await r.json()
        routes[key] = j.routes[0].geometry.coordinates.map(([x, y]) => [+y.toFixed(6), +x.toFixed(6)])
        writeFileSync(CACHE, JSON.stringify(routes))
        console.log("route", key, routes[key].length, "vertices")
        await new Promise((res) => setTimeout(res, 1100))
        return
      }
    } catch {}
    await new Promise((res) => setTimeout(res, 3000))
  }
  throw new Error("could not route " + key)
}
const wanted = new Set()
const route = (a, b, profile) => { const k = `${profile}:${a}>${b}`; wanted.add(k); return routes[k] }

// ---------------------------------------------------------------- time zones (Lisbon/Porto WET, Barcelona CET)
const DST_START = Date.UTC(2026, 2, 29, 1), DST_END = Date.UTC(2026, 9, 25, 1)
const offsetH = (zone, utcMs) => (zone === "cet" ? 1 : 0) + (utcMs >= DST_START && utcMs < DST_END ? 1 : 0)
const localToUTC = (zone, y, m, d, hh, mm) => { const guess = Date.UTC(y, m - 1, d, hh, mm); return (guess - offsetH(zone, guess - 3600e3) * 3600e3) / 1000 }

// ---------------------------------------------------------------- geometry
const R = 6371008.8, rad = Math.PI / 180
const dist = ([a, b], [c, d]) => { const x = Math.sin(((c - a) * rad) / 2) ** 2 + Math.cos(a * rad) * Math.cos(c * rad) * Math.sin(((d - b) * rad) / 2) ** 2; return 2 * R * Math.asin(Math.sqrt(x)) }
// Rails are smoother than roads: keep a vertex every couple of kilometres.
const smooth = (line, m) => { const out = [line[0]]; for (const p of line) if (dist(out[out.length - 1], p) >= m) out.push(p); out.push(line[line.length - 1]); return out }
const jitter = ([lat, lon], m) => [lat + (gauss() * m) / 111320, lon + (gauss() * m) / (111320 * Math.cos(lat * rad))]

// ---------------------------------------------------------------- one person's day-by-day simulation
class Person {
  constructor(name) { this.name = name; this.rows = []; this.t = 0; this.pos = P.home; this.zone = "wet"; this.cutoff = Infinity }
  emit(p, acc) { if (this.t < this.cutoff) this.rows.push([this.t, p[0], p[1], Math.round(acc)]) }
  at(y, m, d, hh, mm) { return localToUTC(this.zone, y, m, d, hh, mm) }
  // Still at a place until a time: a fix every 5-15 minutes, every half hour or so at night.
  stay(place, until) {
    const p = P[place] || place
    this.pos = p
    while (this.t < until) {
      this.emit(jitter(p, 9), between(8, 30))
      const h = (new Date((this.t + offsetH(this.zone, this.t * 1000) * 3600) * 1000)).getUTCHours()
      this.t += h < 7 ? between(1500, 3000) : between(300, 900)
    }
    this.t = Math.max(this.t, until)
  }
  // Along a polyline at a speed (km/h), a fix every few seconds, with traffic stops when driving.
  follow(line, kmh, { step = [12, 22], noise = 5, stops = 0, wobble = 0.12 } = {}) {
    let i = 0, along = 0
    this.emit(jitter(line[0], noise), between(4, 12))
    while (i < line.length - 1) {
      const dt = between(...step)
      if (stops && chance(stops)) { const w = between(20, 70); this.t += w; this.emit(jitter(this.pos, noise), between(4, 12)); continue }
      let go = (kmh / 3.6) * dt * (1 + gauss() * wobble)
      while (go > 0 && i < line.length - 1) {
        const seg = dist(line[i], line[i + 1]) - along
        if (go < seg) { along += go; go = 0 } else { go -= seg; i++; along = 0 }
      }
      const a = line[i], b = line[Math.min(i + 1, line.length - 1)], f = Math.max(0, along / (dist(a, b) || 1))
      this.pos = [a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f]
      this.t += dt
      this.emit(jitter(this.pos, noise), between(4, 12))
    }
    this.pos = line[line.length - 1]
  }
  go(a, b, mode) {
    const profile = mode === "walk" ? "foot" : mode === "bike" ? "bike" : "car"
    const line = route(a, b, profile)
    if (!line) return false
    if (mode === "walk") this.follow(line, between(4.4, 5.4), { step: [20, 35], noise: 6 })
    else if (mode === "bike") this.follow(line, between(14, 18), { step: [10, 18], noise: 5, stops: 0.04 })
    else if (mode === "train") this.follow(smooth(line, 2500), between(165, 185), { step: [30, 50], noise: 8, wobble: 0.03 })
    else this.follow(line, between(38, 46) * (dist(P[a], P[b]) > 15000 ? 2.2 : 1), { step: [8, 15], noise: 5, stops: 0.02 })
    return true
  }
  // A flight: the plane's path as a great circle, a fix every few minutes at cruise.
  fly(a, b) {
    const [A, B] = [P[a], P[b]], n = 24
    const line = Array.from({ length: n + 1 }, (_, k) => [A[0] + (B[0] - A[0]) * (k / n) + Math.sin((Math.PI * k) / n) * 0.9, A[1] + (B[1] - A[1]) * (k / n)])
    this.follow(line, 760, { step: [200, 320], noise: 30 })
  }
}

// ---------------------------------------------------------------- the year
const pick = (xs) => xs[Math.floor(rnd() * xs.length)]
const hm = (h, spreadMin = 0) => { const m = h * 60 + between(-spreadMin, spreadMin); return [Math.floor(m / 60), Math.floor(m % 60)] }

function weekday(p, Y, M, D, dow) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  if (p.name === "Ana") {
    p.stay("home", at(8.4, 15)); p.go("home", "anaWork", "bike")
    p.stay("anaWork", at(17.6, 30))
    if (dow === 2 || dow === 4) { p.go("anaWork", "gym", "bike"); p.stay("gym", p.t + between(3600, 5400)); p.go("gym", "home", "bike") }
    else if (dow === 3 && chance(0.6)) { p.go("anaWork", "cafe", "bike"); p.stay("cafe", p.t + between(2700, 4500)); p.go("cafe", "home", "bike") }
    else p.go("anaWork", "home", "bike")
  } else {
    p.stay("home", at(8.5, 15)); p.go("home", "samWork", "car")
    p.stay("samWork", at(18, 30)); p.go("samWork", "home", "car")
  }
}

function saturday(p, Y, M, D, k) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  const summer = M >= 6 && M <= 9
  const plan = summer && k % 2 === 0 ? "beach" : pick(["lxf", "belem", "market", "miradouro", "monsanto"])
  p.stay("home", at(10.5, 40))
  if (plan === "beach") { p.go("home", "beach", "car"); p.stay("beach", at(17, 45)); p.go("beach", "home", "car") }
  else if (plan === "lxf") { p.go("home", "lxf", "walk"); p.stay("lxf", p.t + between(5400, 9000)); p.go("lxf", "home", "walk") }
  else if (plan === "belem") { p.go("home", "belem", "bike"); p.stay("belem", p.t + between(4000, 7000)); p.go("belem", "home", "bike") }
  else if (plan === "market") { p.go("home", "market", "walk"); p.stay("market", p.t + between(4000, 6000)); p.go("market", "home", "walk") }
  else if (plan === "miradouro") { p.go("home", "cafe", "walk"); p.stay("cafe", p.t + between(2400, 3600)); p.go("cafe", "miradouro", "walk"); p.stay("miradouro", p.t + between(1800, 3000)); p.go("miradouro", "home", "car") }
  else { p.go("home", "monsanto", "bike"); p.stay("monsanto", p.t + between(3600, 6000)); p.go("monsanto", "home", "bike") }
}

function sunday(p, Y, M, D, k) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  p.stay("home", at(11, 45))
  if (k % 2 === 1) { p.go("home", "parents", "car"); p.stay("parents", at(18, 40)); p.go("parents", "home", "car") }
  else { p.go("home", "estrela", "walk"); p.stay("estrela", p.t + between(2400, 4800)); p.go("estrela", "home", "walk") }
}

// The day for the screenshots: coffee, a walk up to the viewpoint, the market, a ride to Belém, a car home.
function showcase(p, Y, M, D) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  p.stay("home", at(9.6, 5)); p.go("home", "cafe", "walk"); p.stay("cafe", at(10.7, 5))
  p.go("cafe", "miradouro", "walk"); p.stay("miradouro", at(12.1, 5))
  p.go("miradouro", "market", "walk"); p.stay("market", at(14, 5))
  p.go("market", "belem", "bike"); p.stay("belem", at(16.4, 5))
  p.go("belem", "home", "car")
}

function sintra(p, Y, M, D) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  p.stay("home", at(8.8, 10)); p.go("home", "sintra", "car"); p.stay("sintra", p.t + 900)
  p.go("sintra", "regaleira", "walk"); p.stay("regaleira", p.t + between(4000, 5000))
  p.go("regaleira", "pena", "walk"); p.stay("pena", p.t + between(5000, 6000))
  p.go("pena", "sintra", "walk"); p.stay("sintra", p.t + 2400); p.go("sintra", "home", "car")
}

function porto(p, Y, M, D, day) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  if (day === 0) { p.stay("home", at(15.5, 5)); p.go("home", "stApolonia", "car"); p.stay("stApolonia", at(16.9, 3)); p.go("stApolonia", "campanha", "train"); p.stay("campanha", p.t + 600); p.go("campanha", "portoHotel", "car") }
  else if (day === 1) {
    p.stay("portoHotel", at(9.8, 15)); p.go("portoHotel", "lello", "walk"); p.stay("lello", p.t + 2700)
    p.go("lello", "ribeira", "walk"); p.stay("ribeira", p.t + between(7000, 9000))
    p.go("ribeira", "foz", "bike"); p.stay("foz", p.t + 5400); p.go("foz", "portoHotel", "car")
  } else {
    p.stay("portoHotel", at(10.2, 15)); p.go("portoHotel", "serralves", "car"); p.stay("serralves", p.t + 9000)
    p.go("serralves", "campanha", "car"); p.stay("campanha", at(16.4, 5)); p.go("campanha", "stApolonia", "train"); p.stay("stApolonia", p.t + 600); p.go("stApolonia", "home", "car")
  }
}

function barcelona(p, Y, M, D, day) {
  const at = (h, s) => p.at(Y, M, D, ...hm(h, s))
  if (day === 0) {
    p.stay("home", at(7.2, 5)); p.go("home", "lisAirport", "car"); p.stay("lisAirport", at(9.4, 3))
    p.fly("lisAirport", "bcnAirport"); p.zone = "cet"; p.stay("bcnAirport", p.t + 1800); p.go("bcnAirport", "bcnHotel", "car")
    p.stay("bcnHotel", p.at(Y, M, D, 16, 30)); p.go("bcnHotel", "barceloneta", "walk"); p.stay("barceloneta", p.t + 7200); p.go("barceloneta", "bcnHotel", "walk")
  } else if (day === 1) { p.stay("bcnHotel", at(9.5, 15)); p.go("bcnHotel", "sagrada", "walk"); p.stay("sagrada", p.t + 7000); p.go("sagrada", "guell", "walk"); p.stay("guell", p.t + 5400); p.go("guell", "bcnHotel", "car") }
  else if (day === 2) { p.stay("bcnHotel", at(10, 15)); p.go("bcnHotel", "montjuic", "bike"); p.stay("montjuic", p.t + 7200); p.go("montjuic", "bcnHotel", "bike"); p.stay("bcnHotel", at(19.3, 10)); p.go("bcnHotel", "bunkers", "car"); p.stay("bunkers", p.t + 3600); p.go("bunkers", "bcnHotel", "car") }
  else if (day === 3) { p.stay("bcnHotel", at(11, 15)); p.go("bcnHotel", "barceloneta", "walk"); p.stay("barceloneta", p.t + 9000); p.go("barceloneta", "bcnHotel", "walk") }
  else { p.stay("bcnHotel", at(13, 10)); p.go("bcnHotel", "bcnAirport", "car"); p.stay("bcnAirport", at(16.2, 3)); p.fly("bcnAirport", "lisAirport"); p.zone = "wet"; p.stay("lisAirport", p.t + 1500); p.go("lisAirport", "home", "car") }
}

export const TRIPS = [
  { name: "Weekend in Porto", from: [2026, 5, 15], days: 3 },
  { name: "Barcelona", from: [2026, 9, 17], days: 5 },
]
const SHOWCASE = "2026-11-28", SINTRA = "2026-06-13"

function simulate(name) {
  seed = name === "Ana" ? 1001 : 2002
  const p = new Person(name)
  p.t = localToUTC("wet", 2026, 1, 5, 0, 0)
  p.cutoff = Date.UTC(2026, 11, 3, 11, 30) / 1000
  let k = 0
  for (let day = Date.UTC(2026, 0, 5); day <= Date.UTC(2026, 11, 3); day += 86400e3) {
    const d = new Date(day), Y = d.getUTCFullYear(), M = d.getUTCMonth() + 1, D = d.getUTCDate(), dow = d.getUTCDay()
    const iso = d.toISOString().slice(0, 10)
    const trip = TRIPS.find((t) => { const s = Date.UTC(t.from[0], t.from[1] - 1, t.from[2]); return day >= s && day < s + t.days * 86400e3 })
    if (trip) { const n = Math.round((day - Date.UTC(trip.from[0], trip.from[1] - 1, trip.from[2])) / 86400e3); (trip.name === "Barcelona" ? barcelona : porto)(p, Y, M, D, n) }
    else if (iso === SHOWCASE) showcase(p, Y, M, D)
    else if (iso === SINTRA) sintra(p, Y, M, D)
    else if (dow === 6) saturday(p, Y, M, D, k++)
    else if (dow === 0) sunday(p, Y, M, D, k)
    else weekday(p, Y, M, D, dow)
    const [ny, nm, nd] = new Date(day + 86400e3).toISOString().slice(0, 10).split("-").map(Number)
    const place = p.zone === "cet" ? "bcnHotel" : p.pos === P.portoHotel || p.pos === P.campanha ? "portoHotel" : p.pos
    p.stay(place, p.at(ny, nm, nd, 0, 0))
  }
  return p
}

// First pass collects the routes the year needs; fetch what is missing, then run it for real.
simulate("Ana"); simulate("Sam")
for (const k of wanted) { const [profile, ab] = k.split(":"); const [a, b] = ab.split(">"); await fetchRoute(a, b, profile) }
mkdirSync(OUT, { recursive: true })
for (const name of ["Ana", "Sam"]) {
  const p = simulate(name)
  const csv = ["timestamp,latitude,longitude,accuracy", ...p.rows.map(([t, la, lo, acc]) => `${new Date(Math.round(t) * 1000).toISOString()},${la.toFixed(6)},${lo.toFixed(6)},${acc}`)].join("\n")
  writeFileSync(join(OUT, name.toLowerCase() + ".csv"), csv + "\n")
  console.log(name, p.rows.length, "points")
}
