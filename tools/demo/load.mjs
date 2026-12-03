// Loads the demo history from make.mjs into a running Moonpebble (an empty one: run it once).
//
//   node tools/demo/load.mjs http://127.0.0.1:3581
import { readFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const HERE = dirname(fileURLToPath(import.meta.url))
const BASE = (process.argv[2] || "http://127.0.0.1:3581").replace(/\/$/, "")

async function call(method, path, body, type = "application/json") {
  const r = await fetch(BASE + path, { method, body: typeof body === "string" || body instanceof Uint8Array ? body : JSON.stringify(body), headers: { "Content-Type": type } })
  const text = await r.text()
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`)
  return text ? JSON.parse(text) : null
}

// Named places, so the timeline reads like a real one. [name, lat, lon, radius m, group]
const PLACES = [
  ["Home", 38.7185, -9.1665, 60, "Home"],
  ["Ana's studio", 38.7290, -9.1480, 70, "Work"],
  ["Sam's office", 38.7660, -9.0960, 90, "Work"],
  ["Amoreiras gym", 38.7230, -9.1610, 60, "Sport"],
  ["Café in Príncipe Real", 38.7167, -9.1486, 50, "Food & drink"],
  ["Time Out Market", 38.7068, -9.1459, 80, "Food & drink"],
  ["LX Factory", 38.7037, -9.1786, 120, "Food & drink"],
  ["Belém riverside", 38.6975, -9.2030, 200, "Outdoors"],
  ["Miradouro da Senhora do Monte", 38.7194, -9.1327, 80, "Outdoors"],
  ["Jardim da Estrela", 38.7139, -9.1597, 150, "Outdoors"],
  ["Monsanto park", 38.7300, -9.1870, 300, "Outdoors"],
  ["Costa da Caparica", 38.6410, -9.2390, 400, "Outdoors"],
  ["Mum & Dad", 38.7010, -9.4170, 80, "Family"],
  ["Sintra", 38.7979, -9.3880, 200, "Sights"],
  ["Quinta da Regaleira", 38.7963, -9.3961, 200, "Sights"],
  ["Pena Palace", 38.7876, -9.3906, 250, "Sights"],
  ["Santa Apolónia station", 38.7140, -9.1226, 150, "Travel"],
  ["Lisbon airport", 38.7700, -9.1281, 600, "Travel"],
  ["Porto Campanhã station", 41.1486, -8.5853, 150, "Travel"],
  ["Hotel in Aliados", 41.1488, -8.6110, 60, "Travel"],
  ["Livraria Lello", 41.1469, -8.6149, 60, "Sights"],
  ["Ribeira", 41.1405, -8.6134, 200, "Sights"],
  ["Serralves", 41.1595, -8.6598, 300, "Sights"],
  ["Foz do Douro", 41.1500, -8.6760, 300, "Outdoors"],
  ["Barcelona airport", 41.2890, 2.0730, 700, "Travel"],
  ["Hotel in El Born", 41.3850, 2.1820, 60, "Travel"],
  ["Sagrada Família", 41.4036, 2.1744, 150, "Sights"],
  ["Park Güell", 41.4145, 2.1527, 250, "Sights"],
  ["Barceloneta beach", 41.3790, 2.1920, 300, "Outdoors"],
  ["Montjuïc", 41.3634, 2.1663, 300, "Sights"],
  ["Bunkers del Carmel", 41.4192, 2.1617, 150, "Sights"],
]

const TRIPS = [
  { name: "Weekend in Porto", start: [2026, 5, 15], days: 3, notes: "Train up on Friday, francesinhas, the sea at Foz." },
  { name: "Barcelona", start: [2026, 9, 17], days: 5, notes: "Gaudí, the beach and the Bunkers at sunset." },
]
// Local midnight in Lisbon (UTC+1 in summer, when both trips are).
const lisbonMidnight = ([y, m, d], plusDays = 0) => Date.UTC(y, m - 1, d + plusDays, 0, 0) / 1000 - 3600

const people = [{ name: "Ana", color: "#6366f1", file: "ana.csv" }, { name: "Sam", color: "#ec4899", file: "sam.csv" }]
for (const p of people) p.id = (await call("POST", "/api/users", { name: p.name, color: p.color })).id
for (const [name, lat, lon, radius, group] of PLACES) await call("POST", "/api/places", { name, lat, lon, radius, group })
for (const p of people) {
  const res = await call("POST", `/api/import?name=${p.file}&user=${p.id}&thin=0`, readFileSync(join(HERE, "out", p.file)), "text/csv")
  console.log(p.name, JSON.stringify(res).slice(0, 160))
}
for (const p of people) for (const t of TRIPS) {
  await call("POST", "/api/trips", { user_id: p.id, name: t.name, start: lisbonMidnight(t.start), end: lisbonMidnight(t.start, t.days) - 1, notes: t.notes })
}
console.log("loaded: people", people.map((p) => `${p.name}=${p.id}`).join(", "), "· places", PLACES.length, "· trips", TRIPS.length * people.length)
