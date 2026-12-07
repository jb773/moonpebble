// A place's own page: one place, or a group such as Work, over all time or any stretch of it.
// The range arrives in the address (#place/p/Gym/2026) so the page carries the stats page's filter,
// and zooming in or out only changes the address.
import { $, esc, api, icon, fmt, durShort, currentUser, hmSpan, loader, S, clockText, ymdOf, num, toast } from "./util.js"

const WEEKDAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
// The server sends weekdays Monday first; with Sunday as the first day of the week (Settings → General) it leads.
const weekOrder = () => (S.prefs?.week === "sunday" ? [6, 0, 1, 2, 3, 4, 5] : [0, 1, 2, 3, 4, 5, 6])
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
const pad = (n) => String(n).padStart(2, "0")
// Today in the display time zone, like every other day on these pages.
const today = () => ymdOf(new Date())
const href = (kind, name, range) => `#place/${kind}/${encodeURIComponent(name)}/${range}`
const dayText = (s) => fmt.short.format(new Date(s + "T12:00:00Z"))

// "all", "2026", or "2026-03-01_2026-03-31".
export function parseRange(range) {
  if (/^\d{4}$/.test(range || "")) return { from: `${range}-01-01`, to: `${range}-12-31`, kind: "year" }
  const m = /^(\d{4}-\d{2}-\d{2})_(\d{4}-\d{2}-\d{2})$/.exec(range || "")
  if (m) return { from: m[1], to: m[2], kind: m[1] === m[2] ? "day" : "custom" }
  return { from: "", to: "", kind: "all" }
}
const monthRange = (key) => {
  const [y, m] = key.split("-").map(Number)
  return `${key}-01_${key}-${pad(new Date(y, m, 0).getDate())}`
}
// The range one step wider than this one.
function zoomedOut(range, r) {
  if (r.kind === "day") return monthRange(r.from.slice(0, 7))
  if (r.kind === "custom" && r.from.slice(0, 7) === r.to.slice(0, 7) && r.from.endsWith("-01")) return r.from.slice(0, 4)
  if (r.kind === "year") return "all"
  return "all"
}
const describe = (r) => (r.kind === "all" ? "All time" : r.kind === "year" ? r.from.slice(0, 4) : r.kind === "day" ? dayText(r.from) : `${dayText(r.from)} – ${dayText(r.to)}`)

// What a page can be about: #place/<p|g|c|t>/<name>/<range>.
const PARAM = { p: "place", g: "group", c: "country", t: "city" }
const NOUN = { p: "Place", g: "Group", c: "Country", t: "City" }

let metric = "time"
let shown = 50
let placeToken = 0 // a newer render (another place, range or person) makes an older answer stale

export async function renderPlace(kind, rawName, range = "all") {
  const root = $("#page-place")
  const token = ++placeToken
  const current = () => token === placeToken && location.hash.split("/")[0] === "#place"
  const u = currentUser()
  const name = decodeURIComponent(rawName || "")
  const isGroup = kind === "g"
  const r = parseRange(range)
  const back = r.kind === "all" || r.kind === "year" ? `#stats/${range}` : "#stats"
  if (!u || !name) { root.innerHTML = `<div class="data-inner"><div class="card"><p class="muted">Nothing to show.</p><a class="link" href="#stats">Back to Stats</a></div></div>`; return }
  root.innerHTML = `<div class="data-inner"><div class="page-head"><h1>${esc(name)}</h1></div><div class="card">${loader("Gathering visits…")}</div></div>`
  const q = new URLSearchParams({ user: u.id, [PARAM[kind] || "place"]: name })
  if (r.from) { q.set("from", r.from); q.set("to", r.to) }
  let d
  q.set("list", "50") // the newest visits first; the rest comes with "Show more"
  try { d = await api("api/place?" + q) } catch (e) {
    if (!current()) return
    root.innerHTML = `<div class="data-inner"><div class="card"><p class="muted">${esc(e.message)}</p><p><button type="button" class="btn btn-sm" id="place-retry">${icon("refresh-cw", "w-4")} Try again</button> <a class="link" href="#stats">Back to Stats</a></p></div></div>`
    $("#place-retry").onclick = () => renderPlace(kind, rawName, range)
    return
  }
  if (!current()) return
  shown = 50
  const title = d.name || name
  const here = kind === "c" || kind === "t"
  const mine = isGroup || here // pages that gather several places: say which one on each visit

  const years = d.years || []
  const chip = (label, rng, on) => `<a class="tab ${on ? "tab-active" : ""}" href="${href(kind, name, rng)}">${label}</a>`
  const rangeBar = `<div class="place-range">
    <div class="tabs">${chip("All time", "all", r.kind === "all")}${years.map((y) => chip(y, String(y), r.kind === "year" && r.from.startsWith(y))).join("")}</div>
    <form class="place-range__custom" data-range-form>
      <label><span class="sr-only">From</span><input type="date" class="input input-xs input-bordered" name="from" value="${r.from}" max="${today()}"></label>
      <span aria-hidden="true">–</span>
      <label><span class="sr-only">To</span><input type="date" class="input input-xs input-bordered" name="to" value="${r.to}" max="${today()}"></label>
      <button class="btn btn-xs btn-outline" type="submit">Apply</button>
      ${r.kind !== "all" ? `<a class="btn btn-xs btn-ghost" href="${href(kind, name, zoomedOut(range, r))}">${icon("chevron-up", "w-3")} Zoom out</a>` : ""}
    </form></div>`

  const sub = isGroup
    ? `Group · ${d.spots.length} ${d.spots.length === 1 ? "place" : "places"}`
    : kind === "c" ? `Country${d.cities.length ? ` · ${d.cities.length} ${d.cities.length === 1 ? "city" : "cities"}` : ""}`
      : kind === "t" ? `City${d.country ? ` in <a class="link" href="${href("c", d.country, range)}">${esc(d.country)}</a>` : ""}`
        : d.group ? `Place in <a class="group-chip" href="${href("g", d.group, range)}">${esc(d.group)}</a>` : "Place"
  const head = `<div class="page-head"><div><a class="link text-sm" href="${back}">← Stats</a><h1>${esc(title)}</h1>
    <p class="muted">${sub} · ${esc(describe(r))}</p></div></div>${rangeBar}`

  if (!d.visits) {
    root.innerHTML = `<div class="data-inner place-page">${head}<div class="card empty-card"><p><b>No visits${r.kind === "all" ? " yet" : " in this range"}</b></p>
      <p class="muted text-sm">${r.kind === "all" ? (here ? "Nothing has been tracked here yet, or its addresses are still being looked up." : "Nothing has been tracked at this place.") : "Try zooming out, or pick another range."}</p></div></div>`
    bindRange(root, kind, name)
    return
  }

  const tile = (label, value, small = "") => `<div class="stat-tile"><span class="stat-tile__label">${label}</span><b>${value}</b>${small ? `<small>${small}</small>` : ""}</div>`
  const when = (ts) => fmt.short.format(new Date(ts * 1000))
  const tiles = `<div class="stat-tiles stat-tiles--6">
    ${tile("Visits", num(d.visits), `${num(d.days)} ${d.days === 1 ? "day" : "days"} · ${d.per_week.toFixed(1)} a week`)}
    ${tile("Time there", durShort(d.duration_s))}
    ${tile("Average stay", durShort(d.avg_s), `shortest ${durShort(d.shortest_s)}`)}
    ${tile("Longest stay", durShort(d.longest_s), d.longest_date ? `<a class="link" href="#map/day/${d.longest_date}">${dayText(d.longest_date)}</a>` : "")}
    ${tile("First visit", when(d.first))}
    ${tile("Latest visit", when(d.last))}
  </div>`

  const pending = d.geocoding_pending ? `<div class="alert">${icon("loader-circle", "w-4 spin")} ${num(d.geocoding_pending)} stops are still waiting for an address; they join this page once found.</div>` : ""
  const bar = (v, of) => `<span class="group-card__bar"><i style="width:${Math.max(3, Math.round((v / Math.max(1, of)) * 100))}%"></i></span>`
  const spotList = (title2, list, k, hint = "") => `<div class="card"><div class="card-head"><h2>${title2}</h2>${hint ? `<span class="muted text-sm">${hint}</span>` : ""}</div>
      <ul class="place-spots">${list.slice(0, 60).map((p) => `<li><a class="link" href="${href(k, p.name, range)}">${esc(p.name)}</a>${bar(p.duration_s, d.duration_s)}
        <span class="muted">${num(p.visits)}× · ${durShort(p.duration_s)}</span></li>`).join("")}</ul></div>`
  const yearTable = yearByYear(d, kind, name)
  const stints = here && d.stints.length ? `<div class="card"><div class="card-head"><h2>${kind === "c" ? "Trips here" : "Stays here"}</h2><span class="muted text-sm">runs of days, newest first</span></div>
      <ul class="place-stints">${d.stints.slice(0, 80).map((s) => `<li><a class="place-stints__when" href="${href(kind, name, `${s.from}_${s.to}`)}" title="Look at just this stretch">${s.from === s.to ? dayText(s.from) : `${dayText(s.from)} – ${dayText(s.to)}`}</a>
        <span class="muted">${num(s.days)} ${s.days === 1 ? "day" : "days"} · ${num(s.visits)}× · ${durShort(s.duration_s)}</span>
        <span class="place-stints__where">${s.places.map(esc).join(", ")}</span></li>`).join("")}</ul></div>` : ""

  root.innerHTML = `<div class="data-inner place-page">${head}${pending}${tiles}
    <div class="card">
      <div class="card-head"><h2>${{ day: "By day", month: "By month", year: "By year" }[d.granularity]}</h2>
        <div class="trip-by" role="group" aria-label="What the bars show">
          ${[["time", "Time"], ["visits", "Visits"]].map(([k, l]) => `<button type="button" class="btn btn-xs ${metric === k ? "btn-primary" : "btn-ghost"}" data-metric="${k}" aria-pressed="${metric === k}">${l}</button>`).join("")}
        </div></div>
      <div id="place-bars"></div>
      <div id="place-bands" class="place-bands"></div>
      <p class="hint">${d.granularity === "year" ? "Click a bar to zoom into that year." : d.granularity === "month" ? "Click a bar to zoom into that month." : "Click a bar to open that day."}</p>
    </div>
    <div class="grid-2">
      <div class="card"><div class="card-head"><h2>When you're there</h2><span class="muted text-sm">time by weekday and hour</span></div>${heatmap(d.heat)}</div>
      <div class="card"><div class="card-head"><h2>By weekday</h2></div>${weekdayBars(d.weekday)}</div>
    </div>
    ${yearTable}
    ${stints}
    ${kind === "c" && d.cities.length ? spotList("Cities", d.cities, "t") : ""}
    ${d.spots.length > 1 || mine ? spotList(isGroup ? "Places in this group" : here ? "Places visited" : "Where", d.spots, "p") : ""}
    <div class="card"><div class="card-head"><h2>Visits</h2><span class="muted text-sm">${d.list_total.toLocaleString()} in this range, newest first</span></div>
      <table class="table"><thead><tr><th>Date</th><th>Time</th>${mine ? "<th>Place</th>" : ""}<th class="n">Stayed</th></tr></thead><tbody id="place-visits"></tbody></table>
      <button type="button" class="btn btn-ghost btn-sm w-full" id="place-more" hidden>Show more</button>
    </div>
  </div>`

  const drawBars = () => {
    const key = metric === "time" ? "duration_s" : "visits"
    const max = Math.max(1, ...d.buckets.map((b) => b[key]))
    const label = (k) => (k.length === 10 ? k.slice(8) : k.length === 7 ? MONTHS[Number(k.slice(5)) - 1] : k)
    const full = (k) => (k.length === 10 ? dayText(k) : k.length === 7 ? `${MONTHS[Number(k.slice(5)) - 1]} ${k.slice(0, 4)}` : k)
    const every = Math.ceil(d.buckets.length / 24)
    // With several months (or years) in view, a thin line marks where each one starts, and each is named beneath
    // its bars. (Tinting alternate columns looked like a page still loading.)
    const group = (k) => (d.granularity === "month" ? k.slice(0, 4) : d.granularity === "day" ? k.slice(0, 7) : "")
    const order = [...new Set(d.buckets.map((b) => group(b.key)))]
    $("#place-bars").innerHTML = `<div class="vbars place-bars" role="img" aria-label="Visits over time">${d.buckets.map((b, i) => {
      const tip = `${full(b.key)}: ${num(b.visits)} ${b.visits === 1 ? "visit" : "visits"} · ${durShort(b.duration_s)}`
      const sep = order.length > 1 && i > 0 && group(b.key) !== group(d.buckets[i - 1].key) ? " vbars__col--sep" : ""
      return `<a class="vbars__col${b[key] ? "" : " vbars__col--empty"}${sep}" href="#" data-bucket="${b.key}" title="${esc(tip)}" aria-label="${esc(tip)}">
        <span class="vbars__bar" style="height:${(b[key] / max) * 100}%"></span><span class="vbars__label">${i % every === 0 ? label(b.key) : ""}</span></a>`
    }).join("")}</div>`
    const bands = $("#place-bands")
    if (order.length > 1) {
      const count = order.map((g) => d.buckets.filter((b) => group(b.key) === g).length)
      const text = (g) => (g.length === 4 ? g : `${MONTHS[Number(g.slice(5)) - 1]} ${g.slice(0, 4)}`)
      const click = (g) => (g.length === 4 ? g : monthRange(g))
      bands.style.gridTemplateColumns = count.map((c) => `${c}fr`).join(" ")
      bands.innerHTML = order.map((g, i) => `<a href="${href(kind, name, click(g))}" class="place-band${i % 2 ? " place-band--alt" : ""}" title="Look at ${text(g)}">${count[i] > 1 || order.length < 14 ? text(g) : text(g).slice(-2)}</a>`).join("")
    } else bands.innerHTML = ""
  }
  const drawVisits = () => {
    $("#place-visits").innerHTML = d.list.slice(0, shown).map((v) => `<tr>
      <td><a class="link" href="#map/day/${v.date}">${dayText(v.date)}</a></td><td class="place-when">${hmSpan(v.start, v.end)}</td>
      ${mine ? `<td>${esc(v.place)}</td>` : ""}<td class="n">${durShort(v.duration_s)}</td></tr>`).join("")
    $("#place-more").hidden = shown >= d.list_total
  }
  drawBars()
  drawVisits()

  root.onclick = async (e) => {
    const m = e.target.closest("[data-metric]")
    if (m) { metric = m.dataset.metric; root.querySelectorAll("[data-metric]").forEach((b) => { const on = b.dataset.metric === metric; b.classList.toggle("btn-primary", on); b.classList.toggle("btn-ghost", !on); b.setAttribute("aria-pressed", on) }); return drawBars() }
    if (e.target.closest("#place-more")) {
      shown += 100
      if (shown > d.list.length && d.list.length < d.list_total) {
        // Only the first few came with the page; the whole list is one more request, from the same cached answer.
        q.set("list", "1000")
        const more = $("#place-more")
        more.disabled = true
        try {
          const list = (await api("api/place?" + q)).list
          if (token !== placeToken) return
          d.list = list
        } catch (err) { shown -= 100; more.disabled = false; toast(`Couldn't load more visits: ${err.message}`, "error"); return }
        more.disabled = false
      }
      return drawVisits()
    }
    const bar = e.target.closest("[data-bucket]")
    if (bar) {
      e.preventDefault()
      const k = bar.dataset.bucket
      if (k.length === 4) location.hash = href(kind, name, k)
      else if (k.length === 7) location.hash = href(kind, name, monthRange(k))
      else location.hash = `#map/day/${k}`
    }
  }
  bindRange(root, kind, name)
}

// Several years in view: one row each, so the years can be compared and opened.
function yearByYear(d, kind, name) {
  if (d.granularity === "day") return ""
  const by = {}
  for (const b of d.buckets) {
    const y = b.key.slice(0, 4)
    by[y] ??= { visits: 0, duration_s: 0 }
    by[y].visits += b.visits
    by[y].duration_s += b.duration_s
  }
  const ys = Object.keys(by).sort().reverse()
  if (ys.length < 2) return ""
  const max = Math.max(1, ...ys.map((y) => by[y].duration_s))
  return `<div class="card"><div class="card-head"><h2>Year by year</h2><span class="muted text-sm">click a year to look closer</span></div>
    <ul class="place-spots">${ys.map((y) => `<li><a class="link" href="${href(kind, name, y)}">${y}</a><span class="group-card__bar"><i style="width:${by[y].duration_s ? Math.max(3, Math.round((by[y].duration_s / max) * 100)) : 0}%"></i></span>
      <span class="muted">${num(by[y].visits)}× · ${durShort(by[y].duration_s)}</span></li>`).join("")}</ul></div>`
}

function bindRange(root, kind, name) {
  const form = root.querySelector("[data-range-form]")
  if (!form) return
  form.onsubmit = (e) => {
    e.preventDefault()
    let [a, b] = [form.from.value, form.to.value]
    if (!a && !b) return (location.hash = href(kind, name, "all"))
    a ||= b
    b ||= a
    if (a > b) [a, b] = [b, a]
    if (b > today()) b = today()
    location.hash = href(kind, name, `${a}_${b}`)
  }
}

// Seven rows (the first day of the week first) by 24 hours; the darker, the more time spent there.
// Hours are written in the user's clock style: "3p" or "15".
function heatmap(heat) {
  const max = Math.max(1, ...heat.flat())
  const level = (v) => (v <= 0 ? 0 : Math.min(5, 1 + Math.ceil((Math.sqrt(v) / Math.sqrt(max)) * 4)))
  const h12 = !/^13/.test(clockText(13 * 60))
  const hour = (h) => (!h12 ? pad(h) : h === 0 ? "12a" : h < 12 ? `${h}a` : h === 12 ? "12p" : `${h - 12}p`)
  return `<div class="place-heat" role="img" aria-label="Time at this place by weekday and hour">
    <div class="place-heat__hours"><span></span>${Array.from({ length: 24 }, (_, h) => `<span>${h % 3 === 0 ? hour(h) : ""}</span>`).join("")}</div>
    ${weekOrder().map((i) => [heat[i] || [], i]).map(([row, i]) => `<div class="place-heat__row"><span class="place-heat__day">${WEEKDAYS[i]}</span>${row.map((v, h) => `<i class="heat-${level(v)}" title="${WEEKDAYS[i]} ${esc(clockText(h * 60))}: ${v ? durShort(v) : "nothing"}"></i>`).join("")}</div>`).join("")}
  </div>`
}

function weekdayBars(days) {
  const max = Math.max(1, ...days.map((d) => d.visits))
  return `<ul class="place-weekdays">${weekOrder().filter((i) => days[i]).map((i) => [days[i], i]).map(([d, i]) => `<li><span>${WEEKDAYS[i]}</span><span class="group-card__bar"><i style="width:${d.visits ? Math.max(3, Math.round((d.visits / max) * 100)) : 0}%"></i></span><span class="muted">${num(d.visits)}× · ${durShort(d.duration_s)}</span></li>`).join("")}</ul>`
}

