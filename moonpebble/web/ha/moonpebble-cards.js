// Moonpebble dashboard cards for Home Assistant.
//
//   custom:moonpebble-person-card    one person: where, today's numbers, day bar, route map, timeline
//   custom:moonpebble-people-card    everyone at a glance: who is where, since when (list or grid)
//   custom:moonpebble-day-card       the household's day as 24-hour strips, like HA's history
//   custom:moonpebble-activity-card  distance (or time moving, visits, trips) per day, per person
//   custom:moonpebble-map-card       everyone's routes today on one map, with person toggles
//   custom:moonpebble-vehicle-card   one vehicle: in use or parked, who drives it, a map pin, distances
//   custom:moonpebble-status-card    how Moonpebble itself is doing, with refresh / backfill buttons
//
//   strategy: { type: custom:moonpebble }   a complete dashboard, kept up to date as people change
//
// The cards read the entities the Moonpebble add-on publishes (the
// sensor.moonpebble_<person>_timeline sensor carries the day), use HA's own
// <ha-card>, <ha-icon> and <ha-map> plus its theme variables, follow HA's
// language, time format and time zone, and have visual editors.
//
// Nothing is hard-wired to entity ids: people are found by what the sensor
// says it is, so renamed entities keep working.
const VERSION = "0.7.0"

// ------------------------------------------------------------------ strings
const STRINGS = {
  en: {
    history: "Show history", at_home: "At home", wifi: "Wi-Fi", no_wifi: "Not connected", charging: "Charging", from_home_short: "from home", coords: "Coordinates", from_home: "{d} from home", open_in: "Open in {app}", center: "Center on {name}", accuracy: "± {d}",
    distance: "Distance", visits: "Visits", trips: "Trips", moving: "Moving", month: "This month", points: "Points",
    since: "since {time}", since_on: "since {when}", ago: "{t} ago", last_fix: "Last location {t}", no_location: "No location yet",
    open_timeline: "Open timeline", earlier: "{n} earlier", nothing: "Nothing recorded today yet.", no_route: "No route today yet",
    not_found: "{entity} was not found. Is the Moonpebble add-on running?", no_people: "No Moonpebble people found yet. Is the Moonpebble add-on running?",
    traveling: "Traveling", unknown_place: "Unknown place", home_n: "{n} home", away_n: "{n} away", now: "Now", live: "Live",
    total: "{n} in total", per_day: "{n} / day", best: "Best day", no_data: "No data", where_day: "Where the day went",
    battery: "Battery", stale: "No location for {t}", moving_label: "On the move", stopped: "Stopped",
    refresh: "Refresh", import_history: "Import history", confirm_import: "Pull the last 10 days from Home Assistant's recorder?",
    points_stored: "Points stored", people: "People", places: "Named places", last_import: "Last import", geocoder: "Addresses waiting",
    never: "Never", all_good: "Everything is up to date", stale_people: "{names} has not reported for a while",
    fit: "Show everything", show: "Show {name}", hide: "Hide {name}", trip_so_far: "{dist} · {dur} so far",
    metric_distance: "Distance", metric_moving: "Time moving", metric_visits: "Visits", metric_trips: "Trips", today: "Today",
    m_walking: "Walking", m_running: "Running", m_cycling: "Cycling", m_driving: "Driving", m_bus: "On a bus", m_train: "On a train",
    m_boat: "On a boat", m_motorcycle: "Riding", m_flying: "Flying", m_unknown: "On the move", m_stationary: "Stopped",
    v_walking: "Walked", v_running: "Ran", v_cycling: "Cycled", v_driving: "Drove", v_bus: "Took the bus", v_train: "Took the train",
    v_boat: "Sailed", v_motorcycle: "Rode", v_flying: "Flew", v_unknown: "Traveled", v_stationary: "Waited",
    m_passenger: "Riding", v_passenger: "Rode along",
    veh_in_use: "In use", veh_parked: "Parked", veh_unknown: "Unknown", driven_by: "Driven by {name}", last_driven_by: "Last driven by {name}", no_driver: "No driver recorded", last_used: "Last used {t}", no_use: "Not used yet", all_time: "All time", away: "Away", in_vehicle: "In {name}", vehicles: "Vehicles",
    vehicle_not_found: "{entity} was not found. Is the vehicle's Home Assistant device switched on in Moonpebble?", no_vehicles: "No Moonpebble vehicles found yet. Switch on the Home Assistant device for a vehicle in Moonpebble.",
  },
  de: {
    at_home: "Zu Hause", wifi: "WLAN", no_wifi: "Nicht verbunden", charging: "Lädt", from_home_short: "von zu Hause", coords: "Koordinaten", from_home: "{d} von zu Hause", open_in: "In {app} öffnen", center: "Auf {name} zentrieren", accuracy: "± {d}",
    distance: "Strecke", visits: "Besuche", trips: "Fahrten", moving: "Unterwegs", month: "Dieser Monat", points: "Punkte",
    since: "seit {time}", since_on: "seit {when}", ago: "vor {t}", last_fix: "Letzter Standort {t}", no_location: "Noch kein Standort",
    open_timeline: "Zeitleiste öffnen", earlier: "{n} früher", nothing: "Heute noch nichts aufgezeichnet.", no_route: "Noch keine Route heute",
    not_found: "{entity} wurde nicht gefunden. Läuft das Moonpebble-Add-on?", no_people: "Noch keine Moonpebble-Personen gefunden. Läuft das Moonpebble-Add-on?",
    traveling: "Unterwegs", unknown_place: "Unbekannter Ort", home_n: "{n} zu Hause", away_n: "{n} unterwegs", now: "Jetzt", live: "Live",
    total: "{n} insgesamt", per_day: "{n} / Tag", best: "Bester Tag", no_data: "Keine Daten", where_day: "Wo der Tag verging",
    battery: "Akku", stale: "Seit {t} kein Standort", moving_label: "Unterwegs", stopped: "Pause",
    refresh: "Aktualisieren", import_history: "Verlauf importieren", confirm_import: "Die letzten 10 Tage aus dem Recorder von Home Assistant holen?",
    points_stored: "Gespeicherte Punkte", people: "Personen", places: "Benannte Orte", last_import: "Letzter Import", geocoder: "Wartende Adressen",
    never: "Nie", all_good: "Alles auf dem neuesten Stand", stale_people: "{names} hat sich länger nicht gemeldet",
    fit: "Alles anzeigen", show: "{name} anzeigen", hide: "{name} ausblenden", trip_so_far: "{dist} · {dur} bisher",
    metric_distance: "Strecke", metric_moving: "Zeit unterwegs", metric_visits: "Besuche", metric_trips: "Fahrten", today: "Heute",
    m_walking: "Zu Fuß", m_running: "Laufen", m_cycling: "Radfahren", m_driving: "Autofahrt", m_bus: "Im Bus", m_train: "Im Zug",
    m_boat: "Auf dem Boot", m_motorcycle: "Motorrad", m_flying: "Flug", m_unknown: "Unterwegs", m_stationary: "Pause",
    v_walking: "Gelaufen", v_running: "Gerannt", v_cycling: "Rad gefahren", v_driving: "Gefahren", v_bus: "Bus genommen", v_train: "Zug genommen",
    v_boat: "Gesegelt", v_motorcycle: "Motorrad gefahren", v_flying: "Geflogen", v_unknown: "Unterwegs", v_stationary: "Gewartet",
    m_passenger: "Mitfahrt", v_passenger: "Mitgefahren",
    veh_in_use: "In Benutzung", veh_parked: "Geparkt", veh_unknown: "Unbekannt", driven_by: "Gefahren von {name}", last_driven_by: "Zuletzt gefahren von {name}", no_driver: "Kein Fahrer erfasst", last_used: "Zuletzt benutzt {t}", no_use: "Noch nicht benutzt", all_time: "Insgesamt", away: "Unterwegs", in_vehicle: "In {name}", vehicles: "Fahrzeuge",
    vehicle_not_found: "{entity} wurde nicht gefunden. Ist das Home-Assistant-Gerät des Fahrzeugs in Moonpebble eingeschaltet?", no_vehicles: "Noch keine Moonpebble-Fahrzeuge gefunden. Schalte in Moonpebble das Home-Assistant-Gerät eines Fahrzeugs ein.",
  },
  fr: {
    at_home: "À la maison", wifi: "Wi-Fi", no_wifi: "Non connecté", charging: "En charge", from_home_short: "de la maison", coords: "Coordonnées", from_home: "À {d} de la maison", open_in: "Ouvrir dans {app}", center: "Centrer sur {name}", accuracy: "± {d}",
    distance: "Distance", visits: "Visites", trips: "Trajets", moving: "En déplacement", month: "Ce mois-ci", points: "Points",
    since: "depuis {time}", since_on: "depuis {when}", ago: "il y a {t}", last_fix: "Dernière position {t}", no_location: "Pas encore de position",
    open_timeline: "Ouvrir la chronologie", earlier: "{n} plus tôt", nothing: "Rien d'enregistré aujourd'hui.", no_route: "Pas encore d'itinéraire aujourd'hui",
    not_found: "{entity} est introuvable. Le module Moonpebble est-il lancé ?", no_people: "Aucune personne Moonpebble trouvée. Le module Moonpebble est-il lancé ?",
    traveling: "En déplacement", unknown_place: "Lieu inconnu", home_n: "{n} à la maison", away_n: "{n} absent(s)", now: "Maintenant", live: "En direct",
    total: "{n} au total", per_day: "{n} / jour", best: "Meilleur jour", no_data: "Aucune donnée", where_day: "Où est passée la journée",
    battery: "Batterie", stale: "Pas de position depuis {t}", moving_label: "En route", stopped: "Arrêt",
    refresh: "Actualiser", import_history: "Importer l'historique", confirm_import: "Récupérer les 10 derniers jours de l'enregistreur de Home Assistant ?",
    points_stored: "Points enregistrés", people: "Personnes", places: "Lieux nommés", last_import: "Dernier import", geocoder: "Adresses en attente",
    never: "Jamais", all_good: "Tout est à jour", stale_people: "{names} n'a pas donné signe de vie depuis un moment",
    fit: "Tout afficher", show: "Afficher {name}", hide: "Masquer {name}", trip_so_far: "{dist} · {dur} jusqu'ici",
    metric_distance: "Distance", metric_moving: "Temps en déplacement", metric_visits: "Visites", metric_trips: "Trajets", today: "Aujourd'hui",
    m_walking: "À pied", m_running: "Course", m_cycling: "À vélo", m_driving: "En voiture", m_bus: "En bus", m_train: "En train",
    m_boat: "En bateau", m_motorcycle: "À moto", m_flying: "En avion", m_unknown: "En route", m_stationary: "Arrêt",
    v_walking: "Marché", v_running: "Couru", v_cycling: "Fait du vélo", v_driving: "Conduit", v_bus: "Pris le bus", v_train: "Pris le train",
    v_boat: "Navigué", v_motorcycle: "Roulé à moto", v_flying: "Volé", v_unknown: "Voyagé", v_stationary: "Attendu",
    m_passenger: "En passager", v_passenger: "Fait en passager",
    veh_in_use: "En service", veh_parked: "Garé", veh_unknown: "Inconnu", driven_by: "Conduit par {name}", last_driven_by: "Dernier conducteur : {name}", no_driver: "Aucun conducteur enregistré", last_used: "Dernière utilisation {t}", no_use: "Pas encore utilisé", all_time: "Au total", away: "Absent", in_vehicle: "Dans {name}", vehicles: "Véhicules",
    vehicle_not_found: "{entity} est introuvable. L'appareil Home Assistant du véhicule est-il activé dans Moonpebble ?", no_vehicles: "Aucun véhicule Moonpebble trouvé. Activez l'appareil Home Assistant d'un véhicule dans Moonpebble.",
  },
  es: {
    at_home: "En casa", wifi: "Wi-Fi", no_wifi: "Sin conexión", charging: "Cargando", from_home_short: "de casa", coords: "Coordenadas", from_home: "A {d} de casa", open_in: "Abrir en {app}", center: "Centrar en {name}", accuracy: "± {d}",
    distance: "Distancia", visits: "Visitas", trips: "Viajes", moving: "En movimiento", month: "Este mes", points: "Puntos",
    since: "desde las {time}", since_on: "desde {when}", ago: "hace {t}", last_fix: "Última ubicación {t}", no_location: "Aún sin ubicación",
    open_timeline: "Abrir cronología", earlier: "{n} anteriores", nothing: "Aún no hay nada registrado hoy.", no_route: "Aún no hay ruta hoy",
    not_found: "No se encontró {entity}. ¿Está en marcha el complemento Moonpebble?", no_people: "Aún no hay personas de Moonpebble. ¿Está en marcha el complemento?",
    traveling: "De camino", unknown_place: "Lugar desconocido", home_n: "{n} en casa", away_n: "{n} fuera", now: "Ahora", live: "En vivo",
    total: "{n} en total", per_day: "{n} / día", best: "Mejor día", no_data: "Sin datos", where_day: "Dónde pasó el día",
    battery: "Batería", stale: "Sin ubicación desde hace {t}", moving_label: "En ruta", stopped: "Parada",
    refresh: "Actualizar", import_history: "Importar historial", confirm_import: "¿Traer los últimos 10 días del registrador de Home Assistant?",
    points_stored: "Puntos guardados", people: "Personas", places: "Lugares con nombre", last_import: "Última importación", geocoder: "Direcciones en espera",
    never: "Nunca", all_good: "Todo al día", stale_people: "{names} lleva un rato sin informar",
    fit: "Mostrar todo", show: "Mostrar {name}", hide: "Ocultar {name}", trip_so_far: "{dist} · {dur} hasta ahora",
    metric_distance: "Distancia", metric_moving: "Tiempo en movimiento", metric_visits: "Visitas", metric_trips: "Viajes", today: "Hoy",
    m_walking: "Andando", m_running: "Corriendo", m_cycling: "En bici", m_driving: "En coche", m_bus: "En autobús", m_train: "En tren",
    m_boat: "En barco", m_motorcycle: "En moto", m_flying: "Volando", m_unknown: "En ruta", m_stationary: "Parada",
    v_walking: "Caminó", v_running: "Corrió", v_cycling: "Fue en bici", v_driving: "Condujo", v_bus: "Cogió el autobús", v_train: "Cogió el tren",
    v_boat: "Navegó", v_motorcycle: "Fue en moto", v_flying: "Voló", v_unknown: "Viajó", v_stationary: "Esperó",
    m_passenger: "De pasajero", v_passenger: "Fue de pasajero",
    veh_in_use: "En uso", veh_parked: "Aparcado", veh_unknown: "Desconocido", driven_by: "Conduce {name}", last_driven_by: "Último conductor: {name}", no_driver: "Sin conductor registrado", last_used: "Último uso {t}", no_use: "Aún sin usar", all_time: "En total", away: "Fuera", in_vehicle: "En {name}", vehicles: "Vehículos",
    vehicle_not_found: "No se encontró {entity}. ¿Está activado el dispositivo de Home Assistant del vehículo en Moonpebble?", no_vehicles: "Aún no hay vehículos de Moonpebble. Activa el dispositivo de Home Assistant de un vehículo en Moonpebble.",
  },
  nl: {
    at_home: "Thuis", wifi: "Wifi", no_wifi: "Niet verbonden", charging: "Laadt op", from_home_short: "van huis", coords: "Coördinaten", from_home: "{d} van huis", open_in: "Openen in {app}", center: "Centreren op {name}", accuracy: "± {d}",
    distance: "Afstand", visits: "Bezoeken", trips: "Ritten", moving: "Onderweg", month: "Deze maand", points: "Punten",
    since: "sinds {time}", since_on: "sinds {when}", ago: "{t} geleden", last_fix: "Laatste locatie {t}", no_location: "Nog geen locatie",
    open_timeline: "Tijdlijn openen", earlier: "{n} eerder", nothing: "Vandaag nog niets vastgelegd.", no_route: "Vandaag nog geen route",
    not_found: "{entity} is niet gevonden. Draait de Moonpebble-add-on?", no_people: "Nog geen Moonpebble-personen gevonden. Draait de Moonpebble-add-on?",
    traveling: "Onderweg", unknown_place: "Onbekende plek", home_n: "{n} thuis", away_n: "{n} weg", now: "Nu", live: "Live",
    total: "{n} totaal", per_day: "{n} / dag", best: "Beste dag", no_data: "Geen gegevens", where_day: "Waar de dag heen ging",
    battery: "Batterij", stale: "Al {t} geen locatie", moving_label: "Onderweg", stopped: "Gestopt",
    refresh: "Vernieuwen", import_history: "Geschiedenis importeren", confirm_import: "De laatste 10 dagen ophalen uit de recorder van Home Assistant?",
    points_stored: "Opgeslagen punten", people: "Personen", places: "Benoemde plaatsen", last_import: "Laatste import", geocoder: "Wachtende adressen",
    never: "Nooit", all_good: "Alles is bijgewerkt", stale_people: "{names} heeft al een tijd niets laten weten",
    fit: "Alles tonen", show: "{name} tonen", hide: "{name} verbergen", trip_so_far: "{dist} · {dur} tot nu toe",
    metric_distance: "Afstand", metric_moving: "Tijd onderweg", metric_visits: "Bezoeken", metric_trips: "Ritten", today: "Vandaag",
    m_walking: "Lopend", m_running: "Hardlopen", m_cycling: "Fietsend", m_driving: "Autorijden", m_bus: "In de bus", m_train: "In de trein",
    m_boat: "Op de boot", m_motorcycle: "Motorrijden", m_flying: "Vliegend", m_unknown: "Onderweg", m_stationary: "Gestopt",
    v_walking: "Gelopen", v_running: "Gerend", v_cycling: "Gefietst", v_driving: "Gereden", v_bus: "De bus genomen", v_train: "De trein genomen",
    v_boat: "Gevaren", v_motorcycle: "Motor gereden", v_flying: "Gevlogen", v_unknown: "Gereisd", v_stationary: "Gewacht",
    m_passenger: "Meerijden", v_passenger: "Meegereden",
    veh_in_use: "In gebruik", veh_parked: "Geparkeerd", veh_unknown: "Onbekend", driven_by: "Bestuurd door {name}", last_driven_by: "Laatst bestuurd door {name}", no_driver: "Geen bestuurder vastgelegd", last_used: "Laatst gebruikt {t}", no_use: "Nog niet gebruikt", all_time: "Totaal", away: "Weg", in_vehicle: "In {name}", vehicles: "Voertuigen",
    vehicle_not_found: "{entity} is niet gevonden. Staat het Home Assistant-apparaat van het voertuig aan in Moonpebble?", no_vehicles: "Nog geen Moonpebble-voertuigen gevonden. Zet in Moonpebble het Home Assistant-apparaat van een voertuig aan.",
  },
}

function translator(hass) {
  const lang = String(hass?.locale?.language || hass?.language || "en").toLowerCase().split("-")[0]
  const dict = { ...STRINGS.en, ...(STRINGS[lang] || {}) }
  return (k, v) => String(dict[k] ?? k).replace(/\{(\w+)\}/g, (_, n) => v?.[n] ?? "")
}

// ------------------------------------------------------------------ modes, places, colors
const MODE_ICON = {
  walking: "mdi:walk", running: "mdi:run", cycling: "mdi:bike", driving: "mdi:car", bus: "mdi:bus", train: "mdi:train",
  boat: "mdi:ferry", motorcycle: "mdi:motorbike", flying: "mdi:airplane", stationary: "mdi:timer-sand", unknown: "mdi:map-marker-path",
}
// The same colors as the add-on's map and timeline, stepped for each theme.
const MODE_COLOR = {
  light: { driving: "#2a78d6", bus: "#eb6834", walking: "#1baf7a", cycling: "#eda100", flying: "#e87ba4", running: "#008300", train: "#6250d6", boat: "#e34948", motorcycle: "#6b6b6b", unknown: "#9a9a9a", stationary: "#c4c4c4" },
  dark: { driving: "#3987e5", bus: "#d95926", walking: "#199e70", cycling: "#c98500", flying: "#d55181", running: "#0ca30c", train: "#9085e9", boat: "#e66767", motorcycle: "#8f8f8f", unknown: "#7a7a7a", stationary: "#4a4a4a" },
}
const modeKey = (m) => (MODE_ICON[m] ? m : "unknown")
const modeIcon = (m) => MODE_ICON[modeKey(m)]
const modeColor = (m, dark) => (dark ? MODE_COLOR.dark : MODE_COLOR.light)[modeKey(m)]

const KIND_ICON = { zone: "mdi:map-marker-radius", place: "mdi:map-marker-star", address: "mdi:map-marker", unknown: "mdi:map-marker-question" }
const KIND_COLOR = { zone: "var(--success-color, #43a047)", place: "var(--success-color, #43a047)", address: "#38bdf8", unknown: "var(--warning-color, #ffa600)" }
const PLACE_PALETTE = ["#4c9be8", "#f2994a", "#ab47bc", "#26a69a", "#ec407a", "#8d6e63", "#7e57c2", "#c0ca33", "#ef5350", "#5c6bc0"]
const PLACE_WORDS = [
  [/\b(home|house|haus|zuhause|maison|casa|huis|thuis)\b/i, "mdi:home"],
  [/\b(work|office|büro|buero|arbeit|bureau|trabajo|oficina|werk|kantoor)\b/i, "mdi:briefcase"],
  [/\b(school|schule|école|ecole|escuela|colegio|kita|nursery|university|uni|campus)\b/i, "mdi:school"],
  [/\b(gym|fitness|sport|pool|swim)\b/i, "mdi:dumbbell"],
  [/\b(supermarket|market|store|shop|aldi|lidl|rewe|edeka|tesco|mall|laden)\b/i, "mdi:cart"],
  [/\b(restaurant|café|cafe|bar|pub|bakery|bäckerei|diner)\b/i, "mdi:silverware-fork-knife"],
  [/\b(hospital|clinic|doctor|arzt|dentist|pharmacy|apotheke|klinik)\b/i, "mdi:hospital-building"],
  [/\b(airport|flughafen|aéroport|aeropuerto)\b/i, "mdi:airplane"],
  [/\b(station|bahnhof|gare|estación|stazione)\b/i, "mdi:train"],
  [/\b(church|kirche|park|garden|garten)\b/i, "mdi:tree"],
]

const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c])
const clamp = (v, a, b) => Math.min(b, Math.max(a, v))
const hashOf = (s) => { let h = 0; for (const c of String(s)) h = (h * 31 + c.charCodeAt(0)) | 0; return Math.abs(h) }
const isDark = (hass) => !!hass?.themes?.darkMode

// An icon for a place: HA's own zone icon when a zone has this name, then a
// guess from the name, then the kind of place.
function placeIcon(hass, name, kind) {
  const n = String(name || "").toLowerCase()
  if (n) {
    for (const id in hass.states) {
      if (!id.startsWith("zone.")) continue
      const a = hass.states[id].attributes
      if (a?.icon && String(a.friendly_name || "").toLowerCase() === n) return a.icon
    }
    for (const [re, icon] of PLACE_WORDS) if (re.test(n)) return icon
  }
  return KIND_ICON[kind] || KIND_ICON.unknown
}
function placeColor(hass, name, kind) {
  const home = hass.states["zone.home"]?.attributes?.friendly_name
  if (home && name === home) return "var(--success-color, #43a047)"
  if (kind === "unknown") return "var(--warning-color, #ffa600)"
  return PLACE_PALETTE[hashOf(name || "?") % PLACE_PALETTE.length]
}

// ------------------------------------------------------------------ formatting
function formats(hass) {
  const tz = hass?.config?.time_zone
  const lang = hass?.locale?.language || hass?.language || undefined
  const tf = hass?.locale?.time_format
  const hc = tf === "12" ? "h12" : tf === "24" ? "h23" : undefined
  const mk = (o) => { try { return new Intl.DateTimeFormat(lang, o) } catch { return new Intl.DateTimeFormat(undefined, o) } }
  let rel
  try { rel = new Intl.RelativeTimeFormat(lang, { numeric: "auto", style: "short" }) } catch { rel = new Intl.RelativeTimeFormat("en", { numeric: "auto", style: "short" }) }
  return {
    lang,
    tz,
    time: mk({ hour: "numeric", minute: "2-digit", hourCycle: hc, timeZone: tz }),
    hour: mk({ hour: "numeric", hourCycle: hc, timeZone: "UTC" }), // axis labels: hours of a day, not instants
    wd: mk({ weekday: "short", timeZone: "UTC" }),
    wdLong: mk({ weekday: "long", month: "short", day: "numeric", timeZone: "UTC" }),
    rel,
    num: (v, d = 1) => new Intl.NumberFormat(lang, { maximumFractionDigits: d, minimumFractionDigits: 0 }).format(v),
  }
}
// "since 9:42 PM" today; "since yesterday 9:42 PM" or "since Tue 9:42 PM" within the week; a date beyond that.
// A stay that began on an earlier day says so, rather than the midnight the day-by-day view cuts it at.
function sinceText(t, f, ms) {
  const tz = f.tz
  const key = (d) => new Intl.DateTimeFormat("en-CA", { timeZone: tz }).format(d)
  const at = new Date(ms), now = new Date()
  if (key(at) === key(now)) return t("since", { time: f.time.format(at) })
  const days = Math.round((Date.parse(key(now)) - Date.parse(key(at))) / 86400000)
  let when
  if (days === 1) {
    let y = "yesterday"
    try { y = new Intl.RelativeTimeFormat(f.lang, { numeric: "auto" }).format(-1, "day") } catch {}
    when = `${y} ${f.time.format(at)}`
  } else if (days < 7) {
    when = `${new Intl.DateTimeFormat(f.lang, { weekday: "short", timeZone: tz }).format(at)} ${f.time.format(at)}`
  } else {
    when = new Intl.DateTimeFormat(f.lang, { month: "short", day: "numeric", timeZone: tz }).format(at)
  }
  return t("since_on", { when })
}
const dur = (s) => {
  s = Math.max(0, Math.round(s))
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60)
  return h ? `${h}h ${String(m).padStart(2, "0")}m` : s < 60 ? "<1m" : `${m}m`
}
function distance(f, m, unit) {
  const v = unit === "mi" ? m / 1609.344 : m / 1000
  return `${f.num(v, v >= 100 ? 0 : 1)} ${unit || "km"}`
}
function ago(f, t, seconds) {
  const s = Math.max(0, seconds)
  if (s < 60) return f.rel.format(0, "second")
  if (s < 3600) return t("ago", { t: `${Math.round(s / 60)} min` })
  if (s < 86400) return t("ago", { t: `${Math.floor(s / 3600)} h` })
  return t("ago", { t: `${Math.floor(s / 86400)} d` })
}
const span = (s) => (s < 3600 ? `${Math.max(1, Math.round(s / 60))} min` : s < 172800 ? `${Math.round(s / 360) / 10} h` : `${Math.round(s / 86400)} d`)

// Midnight of a calendar day in a time zone, as epoch seconds.
function tzOffsetMs(ms, tz) {
  const p = new Intl.DateTimeFormat("en-US", { timeZone: tz, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }).formatToParts(new Date(ms))
  const g = (k) => +p.find((x) => x.type === k).value
  return Date.UTC(g("year"), g("month") - 1, g("day"), g("hour"), g("minute"), g("second")) - Math.floor(ms / 1000) * 1000
}
function zonedMidnight(date, tz) {
  const [y, m, d] = date.split("-").map(Number)
  const guess = Date.UTC(y, m - 1, d)
  if (!tz) return new Date(y, m - 1, d).getTime() / 1000
  let t = guess - tzOffsetMs(guess, tz)
  t = guess - tzOffsetMs(t, tz)
  return t / 1000
}
const addDay = (date, n) => { const [y, m, d] = date.split("-").map(Number); return new Date(Date.UTC(y, m - 1, d + n)).toISOString().slice(0, 10) }

function decodePolyline(str) {
  const out = []
  let i = 0, lat = 0, lon = 0
  while (str && i < str.length) {
    for (const which of [0, 1]) {
      let shift = 0, result = 0, b
      do { b = str.charCodeAt(i++) - 63; result |= (b & 0x1f) << shift; shift += 5 } while (b >= 0x20 && i <= str.length)
      const d = result & 1 ? ~(result >> 1) : result >> 1
      if (which === 0) lat += d; else lon += d
    }
    out.push([lat / 1e5, lon / 1e5])
  }
  return out
}

// ------------------------------------------------------------------ people
const isTimeline = (st) => !!st && Array.isArray(st.attributes?.entries) && "moonpebble_user" in st.attributes
function timelineIds(hass) {
  const out = []
  for (const id in hass.states) if (id.startsWith("sensor.") && isTimeline(hass.states[id])) out.push(id)
  return out.sort()
}
// Accepts the timeline sensor, a person entity, or any other entity Moonpebble
// publishes for someone, and returns the timeline sensor's id.
function resolveTimeline(hass, ref, all) {
  if (!ref) return null
  const st = hass.states[ref]
  if (isTimeline(st)) return ref
  all ??= timelineIds(hass)
  const user = st?.attributes?.moonpebble_user
  const person = ref.startsWith("person.") ? ref : st?.attributes?.person
  return all.find((id) => {
    const a = hass.states[id].attributes
    return user != null ? a.moonpebble_user === user : person && a.person === person
  }) || null
}

function personFrom(hass, id) {
  const st = hass.states[id]
  if (!isTimeline(st)) return null
  const a = st.attributes
  const dark = isDark(hass)
  const entries = a.entries || []
  const personSt = a.person ? hass.states[a.person] : null
  const tracker = personSt?.attributes?.source ? hass.states[personSt.attributes.source] : null
  return {
    id, st, a,
    name: a.name || st.attributes.friendly_name || id,
    color: a.color || "var(--primary-color)",
    person: a.person || null,
    picture: personSt?.attributes?.entity_picture || tracker?.attributes?.entity_picture || a.entity_picture || null,
    battery: tracker?.attributes?.battery_level ?? personSt?.attributes?.battery_level ?? null,
    charging: tracker?.attributes?.battery_charging ?? personSt?.attributes?.battery_charging ?? null,
    route: decodePolyline(a.route || ""),
    entries,
    visits: entries.filter((e) => e.k === "stay" && e.la).map((e) => ({ ...e, color: placeColor(hass, e.n, e.t) })),
    week: Array.isArray(a.week) ? a.week : [],
    unit: a.unit || (hass.config?.unit_system?.length === "mi" ? "mi" : "km"),
    dark,
    lastSeenS: a.last_seen ? (Date.now() - Date.parse(a.last_seen)) / 1000 : null,
  }
}
// A value safe inside CSS url('…') within an HTML attribute.
const cssUrl = (u) => `url('${esc(String(u).replace(/['\\\n]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase().padStart(2, "0")}`))}')`
const initials = (name) => String(name || "?").split(/\s+/).map((s) => s[0]).slice(0, 2).join("").toUpperCase()

// Where someone is this second: the person entity's live fix when it has
// one, else where Moonpebble last placed them.
function livePos(hass, p) {
  // The person entity follows their phone a beat late, so the phone's own tracker counts too: whichever moved last.
  const ps = p.person ? hass.states[p.person] : null
  const tr = ps?.attributes?.source ? hass.states[ps.attributes.source] : null
  const fix = (s) => (s?.attributes && s.attributes.latitude != null && s.attributes.longitude != null && Number.isFinite(+s.attributes.latitude) && Number.isFinite(+s.attributes.longitude) ? s : null)
  const best = [fix(ps), fix(tr)].filter(Boolean).sort((x, y) => Date.parse(y.last_updated) - Date.parse(x.last_updated))[0]
  if (best) {
    const a = best.attributes
    return { lat: +a.latitude, lon: +a.longitude, acc: Number.isFinite(+a.gps_accuracy) ? +a.gps_accuracy : null }
  }
  if (p.a.latitude != null && p.a.longitude != null) return { lat: +p.a.latitude, lon: +p.a.longitude, acc: null }
  return null
}
const meters = (a, b) => {
  const r = Math.PI / 180, dLat = (b.lat - a.lat) * r, dLon = (b.lon - a.lon) * r
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(dLon / 2) ** 2
  return 2 * 6371008 * Math.asin(Math.min(1, Math.sqrt(h)))
}
// Entity IDs can be renamed independently. Resolve on tap so we also pick up
// changes made since the card rendered. Older Place sensors lack the user ID.
function historyEntity(hass, p, address = false) {
  const device = hass.entities?.[p.id]?.device_id
  const expected = p.id.replace(/_timeline$/, address ? "_address" : "_place")
  let best = null, score = 0
  for (const id in hass.states) {
    if (!id.startsWith("sensor.") || id === p.id) continue
    const a = hass.states[id].attributes
    if (!a) continue
    if (address) {
      if (!("place" in a && "latitude" in a && "longitude" in a && "person" in a) || "entries" in a) continue
    } else if (!("kind" in a && "zone" in a && "since" in a)) continue
    const other = hass.entities?.[id]?.device_id
    if (device && other && other !== device) continue
    if (a.moonpebble_user != null && a.moonpebble_user !== p.a.moonpebble_user) continue
    if (p.person && a.person && a.person !== p.person) continue
    const rank = device && device === other ? 4 : a.moonpebble_user != null ? 3 :
      p.person && a.person === p.person ? 2 : id === expected ? 1 : 0
    if (rank > score) { best = id; score = rank }
    else if (rank === score) best = null
  }
  return best
}

// Older timeline entities lack zone. Only then defer to HA's person state.
function atHome(hass, p) {
  if (p.a.moving) return false
  if ("zone" in p.a) return p.a.zone === "zone.home"
  const state = hass.states[p.person]?.state
  return state && !["unknown", "unavailable"].includes(state) ? state === "home" : null
}
function homeDistance(hass, pos, p) {
  const home = hass.states["zone.home"]?.attributes
  if (!pos || home?.latitude == null) return null
  const m = meters(pos, { lat: +home.latitude, lon: +home.longitude })
  const here = atHome(hass, p)
  return { m, away: here == null ? m - (pos.acc || 0) > (+home.radius || 100) : !here }
}
const MAP_APPS = {
  google: ["Google Maps", (q) => `https://www.google.com/maps/search/?api=1&query=${q.lat},${q.lon}`],
  apple: ["Apple Maps", (q) => `https://maps.apple.com/?ll=${q.lat},${q.lon}&q=${q.lat},${q.lon}`],
  osm: ["OpenStreetMap", (q) => `https://www.openstreetmap.org/?mlat=${q.lat}&mlon=${q.lon}#map=17/${q.lat}/${q.lon}`],
}

// The one-line "where" of a person: icon, text, color.
// The word for a journey's mode: in a car, a passenger rides along, they do not drive. prefix is m (now) or v (done).
const modeWord = (t, prefix, mode, seat) => t(mode === "driving" && seat === "passenger" ? `${prefix}_passenger` : `${prefix}_${modeKey(mode)}`)
// Their seat in what they are doing now: the vehicle of the journey that is under way.
const seatNow = (p) => [...p.entries].reverse().find((e) => e.k === "move")?.vs || ""
function whereOf(hass, p, t, f) {
  const a = p.a
  if (a.moving) return { icon: modeIcon(a.mode), color: modeColor(a.mode, p.dark), text: modeWord(t, "m", a.mode, seatNow(p)), strong: true, moving: true }
  if (a.place && a.place !== "Unknown") {
    const since = a.place_since ? sinceText(t, f, new Date(a.place_since).getTime()) : ""
    return { icon: placeIcon(hass, a.place, a.place_kind), color: placeColor(hass, a.place, a.place_kind), text: a.place, since, strong: true }
  }
  return { icon: "mdi:map-marker-off", color: "var(--disabled-text-color, #9e9e9e)", text: p.lastSeenS != null ? t("last_fix", { t: ago(f, t, p.lastSeenS) }) : t("no_location") }
}

// The day laid out for the strips: one segment per stay or trip, as fractions of the day.
function dayModel(hass, p) {
  const f = formats(hass)
  const date = p.a.date || new Date().toISOString().slice(0, 10)
  const start = zonedMidnight(date, f.tz), end = zonedMidnight(addDay(date, 1), f.tz)
  const len = end - start
  const nowS = Date.now() / 1000
  const today = nowS >= start && nowS < end
  const last = p.entries[p.entries.length - 1]
  const segs = p.entries.map((e, i) => {
    let en = e.e
    // The stop someone is at right now carries on until now.
    if (today && i === p.entries.length - 1 && e.k === "stay" && !p.a.moving && nowS - e.e < 20 * 60) en = nowS
    const s = clamp(e.s, start, end), x = clamp(en, start, end)
    return { ...e, en, left: (s - start) / len, width: Math.max(0, (x - s) / len), place: e.k === "stay" }
  }).filter((s) => s.width > 0)
  const totals = new Map()
  let moving = 0
  for (const s of segs) {
    if (s.k === "stay") {
      const cur = totals.get(s.n) || { name: s.n, kind: s.t, secs: 0 }
      cur.secs += s.en - s.s
      totals.set(s.n, cur)
    } else moving += s.en - s.s
  }
  return { start, end, len, today, now: today ? (nowS - start) / len : null, segs, totals: [...totals.values()].sort((a, b) => b.secs - a.secs), moving, last }
}

// ------------------------------------------------------------------ actions
function fire(node, type, detail) { node.dispatchEvent(new CustomEvent(type, { detail, bubbles: true, composed: true })) }
// Where the app's panel really is in this Home Assistant. The add-on's page in the sidebar lives at
// /<add-on slug>, but only while "Show in sidebar" is on; without it that address is unknown to Home Assistant,
// which shows the default dashboard instead. /hassio/ingress/<slug> opens the app either way (for admins).
export function appUrl(hass, hint) {
  const slug = String(hint || "").replace(/^\/+/, "").replace(/^hassio\/ingress\//, "")
  if (!slug) return null
  const panels = hass?.panels || {}
  const own = Object.values(panels).find((p) => p && p.url_path && (p.url_path === slug || JSON.stringify(p.config || {}).includes(`"ingress":"${slug}"`)))
  return own ? `/${own.url_path}` : `/hassio/ingress/${slug}`
}
function openTimeline(hass, a) {
  const path = appUrl(hass, a.app_path)
  if (!path) return
  const user = Number(a.moonpebble_user)
  if (!Number.isSafeInteger(user) || user <= 0) return navigate(path)
  const day = /^\d{4}-\d{2}-\d{2}$/.test(a.date) ? a.date : ""
  const hash = `#moonpebble/timeline/${user}/${day}`
  // The Supervisor may redirect before mounting the same-origin ingress frame.
  try { sessionStorage.setItem("moonpebble:timeline", JSON.stringify({ hash, at: Date.now() })) } catch {}
  navigate(path + hash)
}
function tapPerson(card, p) {
  const action = card._cfg.tap_action
  if (!action?.action && p.a.app_path && Number(p.a.moonpebble_user) > 0) {
    return openTimeline(card._hass, p.a)
  }
  runAction(card, card._hass, action, { action: "more-info", entity: p.person || p.id })
}
function navigate(path) {
  if (!path) return
  history.pushState(null, "", path)
  window.dispatchEvent(new CustomEvent("location-changed", { detail: { replace: false } }))
}
function runAction(node, hass, cfg, fallback) {
  const a = cfg && cfg.action ? cfg : fallback
  if (!a || a.action === "none") return
  switch (a.action) {
    case "more-info": return fire(node, "hass-more-info", { entityId: a.entity || fallback?.entity })
    case "navigate": return navigate(a.navigation_path)
    case "url": return window.open(a.url_path, "_blank", "noopener")
    case "call-service": case "perform-action": {
      const [d, s] = String(a.perform_action || a.service || "").split(".")
      return hass.callService(d, s, a.data || a.service_data || {}, a.target)
    }
  }
}

// ------------------------------------------------------------------ ha-map
// ha-map is lazy-loaded by HA; creating a map card pulls it in.
let haMapReady
function ensureHaMap() {
  haMapReady ??= (async () => {
    if (customElements.get("ha-map")) return true
    try {
      const helpers = await window.loadCardHelpers?.()
      if (helpers) await helpers.createCardElement({ type: "map", entities: [] })
    } catch { /* fall back to the drawing */ }
    await Promise.race([customElements.whenDefined("ha-map"), new Promise((r) => setTimeout(r, 5000))])
    return !!customElements.get("ha-map")
  })()
  return haMapReady
}

// One map for one or many people: HA's own map with each route as a path,
// people as their person markers, and visits as small dots. The map element
// is kept between updates; only a changed route moves the view.
async function drawMap(host, hass, people, height, opts = {}) {
  host.style.height = `${height}px`
  const t = translator(hass)
  const withRoute = people.filter((p) => p.route.length > 1 || p.visits.length)
  // opts.live: where the person is now, so a day with no route yet still has a map to show.
  const live = opts.live || null
  if (!withRoute.length && !live) {
    host.innerHTML = `<div class="map-empty"><ha-icon icon="mdi:map-marker-path"></ha-icon>${esc(t("no_route"))}</div>`
    host._bcKey = null
    return
  }
  // Following someone, the view moves with them (to ~10 m); otherwise only a new route moves it.
  const follow = opts.focus === "location" && live
  const key = people.map((p) => `${p.id}|${p.a.route}|${p.entries.length}`).join(";") +
    (follow ? `|${live.lat.toFixed(4)},${live.lon.toFixed(4)}` : live ? "|live" : "")
  if (await ensureHaMap()) {
    let map = host.querySelector("ha-map")
    if (!map) {
      host.innerHTML = ""
      map = document.createElement("ha-map")
      map.style.height = "100%"
      map.zoom = 14
      host.appendChild(map)
      host._bcKey = null
    }
    map.hass = hass
    map.themeMode = isDark(hass) ? "dark" : "light"
    map.entities = people.filter((p) => p.person && hass.states[p.person]).map((p) => ({ entity_id: p.person, color: p.color }))
    if (host._bcKey === key) return
    host._bcKey = key
    map.paths = people.filter((p) => p.route.length > 1).map((p) => ({
      points: p.route.map((pt) => ({ point: pt, timestamp: new Date() })),
      color: p.color,
      name: p.name,
      gradualOpacity: 0.85,
    }))
    try {
      await map.updateComplete
      const L = map.Leaflet, lm = map.leafletMap
      if (L && lm) {
        map._bcLayer?.remove()
        if (opts.visits !== false) {
          const f = formats(hass)
          map._bcLayer = L.layerGroup(people.flatMap((p) => p.visits.map((v) =>
            L.circleMarker([v.la, v.lo], { radius: 6, weight: 2, color: "#fff", fillColor: v.color, fillOpacity: 1 })
              .bindTooltip(`${esc(v.n)} · ${f.time.format(new Date(v.s * 1000))}`, { direction: "top" })))).addTo(lm)
        }
        const pts = people.flatMap((p) => [...p.route, ...p.visits.map((v) => [v.la, v.lo])])
        if (live) pts.push([live.lat, live.lon])
        host._bcFit = follow
          ? () => lm.setView([live.lat, live.lon], opts.zoom || 15, { animate: true })
          : () => pts.length && lm.fitBounds(L.latLngBounds(pts).pad(0.15), { maxZoom: 16 })
        host._bcFit()
      }
    } catch { /* older HA: the paths still render */ }
    return
  }
  // Without ha-map: the routes alone, as a drawing.
  if (!withRoute.length) {
    host.innerHTML = `<div class="map-empty"><ha-icon icon="mdi:map-marker-path"></ha-icon>${esc(t("no_route"))}</div>`
    return
  }
  const all = withRoute.flatMap((p) => (p.route.length ? p.route : p.visits.map((v) => [v.la, v.lo])))
  const lats = all.map((q) => q[0]), lons = all.map((q) => q[1])
  const [a, b, c, d] = [Math.min(...lats), Math.max(...lats), Math.min(...lons), Math.max(...lons)]
  const w = 300, h = height, pad = 14, k = Math.cos(((a + b) / 2) * Math.PI / 180)
  const s = Math.min((w - 2 * pad) / Math.max(1e-9, (d - c) * k), (h - 2 * pad) / Math.max(1e-9, b - a))
  const X = (lon) => pad + (lon - c) * k * s, Y = (lat) => h - pad - (lat - a) * s
  host.innerHTML = `<svg viewBox="0 0 ${w} ${h}" preserveAspectRatio="xMidYMid meet" class="fallback">
    ${people.map((p) => `<polyline fill="none" stroke="${esc(p.color)}" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" points="${p.route.map((q) => `${X(q[1]).toFixed(1)},${Y(q[0]).toFixed(1)}`).join(" ")}"/>`).join("")}
    ${people.flatMap((p) => p.visits.map((v) => `<circle cx="${X(v.lo).toFixed(1)}" cy="${Y(v.la).toFixed(1)}" r="5" fill="${v.color}" stroke="#fff" stroke-width="2"/>`)).join("")}
  </svg>`
}

// The button over a map that brings the view back (to everything, or to the person).
// Added once the map is drawn, since drawing the first time clears the host.
function fitButton(host, icon, label) {
  if (!host?.querySelector("ha-map")) return
  let b = host.querySelector(".fit")
  if (!b) {
    b = document.createElement("button")
    b.className = "fit"
    b.dataset.act = "fit"
    host.appendChild(b)
  }
  b.title = label
  b.setAttribute("aria-label", label)
  if (b.dataset.icon !== icon) { b.dataset.icon = icon; b.innerHTML = `<ha-icon icon="${icon}"></ha-icon>` }
}

// ------------------------------------------------------------------ shared styles
const BASE_CSS = `
  :host { display: block; }
  * { box-sizing: border-box; }
  ha-card { overflow: hidden; position: relative; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
  [data-act] { cursor: pointer; }
  [role=button]:focus-visible, button:focus-visible, [tabindex]:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 2px; border-radius: 6px; }
  .title { padding: 16px 16px 4px; font-size: var(--ha-card-header-font-size, 1.25em); line-height: 1.3; color: var(--primary-text-color); }
  .muted { color: var(--secondary-text-color); }
  ha-alert { display: block; margin: 12px; }
  .empty { padding: 16px; color: var(--secondary-text-color); text-align: center; }

  /* a person: avatar with a status ring and a small badge */
  .avatar { position: relative; flex: none; width: 44px; height: 44px; border-radius: 50%; background: var(--c, var(--primary-color)); color: #fff;
    display: grid; place-items: center; font-weight: 600; font-size: 15px; background-size: cover; background-position: center;
    box-shadow: 0 0 0 2px var(--ha-card-background, var(--card-background-color, #fff)), 0 0 0 4px var(--ring, transparent); }
  .avatar.moving::after { content: ""; position: absolute; inset: -4px; border-radius: 50%; border: 2px solid var(--ring); animation: pulse 2s ease-out infinite; }
  .avatar .badge { position: absolute; right: -6px; bottom: -6px; width: 20px; height: 20px; border-radius: 50%; background: var(--ring, var(--primary-color)); color: #fff;
    display: grid; place-items: center; border: 2px solid var(--ha-card-background, var(--card-background-color, #fff)); z-index: 1; }
  .avatar .badge ha-icon { --mdc-icon-size: 12px; display: flex; }
  @keyframes pulse { from { transform: scale(1); opacity: .7; } to { transform: scale(1.35); opacity: 0; } }
  @media (prefers-reduced-motion: reduce) { .avatar.moving::after { animation: none; } * { transition: none !important; } }

  /* a tinted round icon, as on HA's tile card */
  .ic { flex: none; width: 36px; height: 36px; border-radius: 50%; display: grid; place-items: center; color: var(--c, var(--primary-color));
    background: rgba(var(--rgb-primary-color, 3, 169, 244), 0.15); background: color-mix(in srgb, var(--c, var(--primary-color)) 18%, transparent); }
  .ic ha-icon { --mdc-icon-size: 20px; display: flex; }

  .chip { display: inline-flex; align-items: center; gap: 4px; padding: 4px 10px; border-radius: 16px; font-size: .8em; font-weight: 500; white-space: nowrap;
    background: rgba(var(--rgb-primary-color, 3, 169, 244), .15); background: color-mix(in srgb, var(--c, var(--primary-color)) 16%, transparent); color: var(--c, var(--primary-color)); }
  .chip ha-icon { --mdc-icon-size: 14px; display: flex; }
  .chip.idle { background: var(--secondary-background-color); color: var(--secondary-text-color); }
  .chip.warn { background: color-mix(in srgb, var(--warning-color, #ffa600) 20%, transparent); color: var(--warning-color, #ffa600); }

  .where { display: flex; align-items: center; gap: 4px; color: var(--secondary-text-color); font-size: .92em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0; }
  .where ha-icon { --mdc-icon-size: 16px; flex: none; display: flex; color: var(--c); }
  .where b { color: var(--primary-text-color); font-weight: 500; overflow: hidden; text-overflow: ellipsis; }
  .where span { overflow: hidden; text-overflow: ellipsis; }

  .btn { background: none; border: 0; color: var(--primary-color); font: inherit; font-weight: 500; padding: 8px 12px; border-radius: 8px; cursor: pointer; font-size: .85em; text-transform: uppercase; letter-spacing: .05em; display: inline-flex; align-items: center; gap: 6px; }
  .btn:hover { background: rgba(var(--rgb-primary-color, 3, 169, 244), .08); }
  .btn ha-icon { --mdc-icon-size: 18px; display: flex; }
  .foot { display: flex; justify-content: flex-end; gap: 4px; padding: 4px 8px 8px; border-top: 1px solid var(--divider-color); }

  .map { position: relative; border-top: 1px solid var(--divider-color); border-bottom: 1px solid var(--divider-color); background: var(--secondary-background-color); }
  .map-empty { height: 100%; display: flex; flex-direction: column; gap: 6px; align-items: center; justify-content: center; color: var(--secondary-text-color); font-size: .9em; }
  .map-empty ha-icon { --mdc-icon-size: 28px; opacity: .6; }
  svg.fallback { width: 100%; height: 100%; display: block; }
  .fit { position: absolute; top: 10px; right: 10px; z-index: 500; width: 34px; height: 34px; border-radius: 8px; border: 0; background: var(--card-background-color); color: var(--primary-text-color);
    box-shadow: var(--ha-card-box-shadow, 0 1px 4px rgba(0,0,0,.3)); display: grid; place-items: center; cursor: pointer; }
  .fit ha-icon { --mdc-icon-size: 20px; display: flex; }

  /* 24 hour strips */
  .strip { position: relative; height: 22px; border-radius: 6px; background: repeating-linear-gradient(90deg, transparent 0 calc(100% / 24 - 1px), var(--divider-color) calc(100% / 24 - 1px) calc(100% / 24)); background-color: var(--secondary-background-color); overflow: hidden; }
  .seg { position: absolute; top: 0; bottom: 0; min-width: 2px; background: var(--c); }
  .seg.move { top: 7px; bottom: 7px; border-radius: 3px; background: var(--c); opacity: .9; }
  .seg:hover, .seg:focus-visible { filter: brightness(1.15); outline: none; box-shadow: inset 0 0 0 2px rgba(255,255,255,.55); }
  .nowline { position: absolute; top: -2px; bottom: -2px; width: 2px; margin-left: -1px; background: var(--primary-text-color); border-radius: 1px; opacity: .85; z-index: 2; pointer-events: none; }
  .axis { position: relative; height: 16px; margin-top: 4px; font-size: .7em; color: var(--secondary-text-color); font-variant-numeric: tabular-nums; }
  .axis span { position: absolute; transform: translateX(-50%); }
  .axis span:first-child { transform: none; } .axis span:last-child { transform: translateX(-100%); }
  .legend { display: flex; flex-wrap: wrap; gap: 4px 14px; font-size: .85em; color: var(--primary-text-color); }
  .legend span { display: inline-flex; align-items: center; gap: 6px; }
  .legend i { width: 10px; height: 10px; border-radius: 3px; background: var(--c); display: inline-block; flex: none; }
  .legend small { color: var(--secondary-text-color); font-size: 1em; }
  .tip { position: absolute; z-index: 5; pointer-events: none; padding: 6px 10px; border-radius: 8px; font-size: .8em; line-height: 1.35; max-width: 220px;
    background: var(--primary-text-color); color: var(--card-background-color, #fff); box-shadow: 0 2px 8px rgba(0,0,0,.3); opacity: 0; transition: opacity .12s; }
  .tip.on { opacity: 1; }
  .tip b { display: block; font-weight: 600; }
`

// ------------------------------------------------------------------ base card
// Cards draw once and then update regions in place, so maps and focus
// survive state changes. Events are delegated: elements carry data-act.
class BcCard extends HTMLElement {
  constructor() {
    super()
    this.attachShadow({ mode: "open" })
    this._cfg = null
    this._hass = null
    this._key = null
    this._built = false
    this._regions = {}
    this._cache = {}
    this.shadowRoot.addEventListener("click", (e) => {
      const el = e.target.closest("[data-act]")
      if (el) this.onAct(el.dataset.act, el, e)
    })
    this.shadowRoot.addEventListener("keydown", (e) => {
      if (e.key !== "Enter" && e.key !== " ") return
      const el = e.target.closest("[data-act][role=button]")
      if (el) { e.preventDefault(); this.onAct(el.dataset.act, el, e) }
    })
  }
  get css() { return "" }
  setConfig(config) {
    this._cfg = this.normalize(config || {})
    this._built = false
    this._key = null
    if (this._hass) this._refresh()
  }
  set hass(hass) {
    this._hass = hass
    if (!this._cfg) return
    const key = `${this.keyFor(hass)}|${isDark(hass)}|${hass.locale?.language || hass.language}|${hass.locale?.time_format}`
    if (key === this._key) return this.onHass(hass)
    this._key = key
    this._refresh()
  }
  get hass() { return this._hass }
  connectedCallback() {
    this._timer = setInterval(() => this._refresh(), 60000)
    if (this._hass && this._cfg) this._refresh()
  }
  disconnectedCallback() { clearInterval(this._timer) }
  onHass() {}
  onAct() {}
  _refresh() {
    if (!this._hass || !this._cfg) return
    try {
      if (!this._built) {
        this.shadowRoot.innerHTML = `<style>${BASE_CSS}${this.css}</style><ha-card>${this.skeleton()}</ha-card>`
        this._regions = {}
        this._cache = {}
        this._built = true
      }
      this.update(this._hass, translator(this._hass), formats(this._hass))
    } catch (e) {
      console.error("moonpebble card:", e)
      this._built = false
      this.shadowRoot.innerHTML = `<style>${BASE_CSS}</style><ha-card><ha-alert alert-type="error">${esc(e.message || e)}</ha-alert></ha-card>`
    }
  }
  // Sets a region's markup only when it changed.
  set(name, html) {
    const el = (this._regions[name] ??= this.shadowRoot.querySelector(`[data-r="${name}"]`))
    if (!el || this._cache[name] === html) return el
    this._cache[name] = html
    el.innerHTML = html
    return el
  }
  region(name) { return (this._regions[name] ??= this.shadowRoot.querySelector(`[data-r="${name}"]`)) }
  warn(html) { this.shadowRoot.querySelector("ha-card").innerHTML = `<ha-alert alert-type="info">${html}</ha-alert>`; this._built = false }
  // A tooltip shown over a strip segment or bar.
  tip(el, html) {
    const tip = this.shadowRoot.querySelector(".tip")
    if (!tip) return
    if (!html) { tip.classList.remove("on"); return }
    tip.innerHTML = html
    const card = this.shadowRoot.querySelector("ha-card").getBoundingClientRect()
    const r = el.getBoundingClientRect()
    tip.classList.add("on")
    const w = tip.offsetWidth
    tip.style.left = `${clamp(r.left + r.width / 2 - card.left - w / 2, 6, Math.max(6, card.width - w - 6))}px`
    tip.style.top = `${Math.max(4, r.top - card.top - tip.offsetHeight - 8)}px`
  }
  bindTips(root) {
    root.querySelectorAll("[data-tip]").forEach((el) => {
      el.onpointerenter = el.onfocus = () => this.tip(el, el.dataset.tip)
      el.onpointerleave = el.onblur = () => this.tip(el, null)
    })
  }
}

// What a people-based card depends on, without decoding any routes: used on every
// Home Assistant state change, so it has to be cheap.
const peopleKey = (hass, cfg) => {
  const all = timelineIds(hass)
  const ids = cfg.entities?.length ? cfg.entities.map((e) => resolveTimeline(hass, e, all)).filter(Boolean) : all
  return ids.map((id) => {
    const st = hass.states[id], ps = st.attributes.person && hass.states[st.attributes.person]
    return `${id}:${st.last_updated}:${ps?.last_updated}:${ps?.attributes?.entity_picture}`
  }).join("|")
}
const peopleOf = (hass, cfg) => {
  const all = timelineIds(hass)
  const ids = cfg.entities?.length ? cfg.entities.map((e) => resolveTimeline(hass, e, all)).filter(Boolean) : all
  return [...new Set(ids)].map((id) => personFrom(hass, id)).filter(Boolean)
}
const stub = (hass) => timelineIds(hass)[0]

// ------------------------------------------------------------------ person card
const PERSON_STATS = ["distance", "visits", "trips", "moving", "month"]

class MoonpebblePersonCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "entity", selector: { entity: { domain: "sensor" } } },
        { name: "person", selector: { entity: { domain: "person" } } },
        { name: "name", selector: { text: {} } },
        {
          type: "grid", name: "", schema: [
            { name: "show_location", selector: { boolean: {} } },
            { name: "show_home_distance", selector: { boolean: {} } },
            { name: "show_stats", selector: { boolean: {} } },
            { name: "show_day", selector: { boolean: {} } },
            { name: "show_map", selector: { boolean: {} } },
            { name: "show_timeline", selector: { boolean: {} } },
          ],
        },
        {
          type: "grid", name: "", schema: [
            { name: "size", selector: { select: { mode: "dropdown", options: [{ value: "small", label: "Compact" }, { value: "medium", label: "Standard" }, { value: "large", label: "Large" }] } } },
            { name: "show_since", selector: { boolean: {} } },
            { name: "show_battery", selector: { boolean: {} } },
            { name: "show_wifi", selector: { boolean: {} } },
          ],
        },
        {
          type: "grid", name: "", schema: [
            { name: "battery_entity", selector: { entity: {} } },
            { name: "wifi_entity", selector: { entity: {} } },
          ],
        },
        { name: "picture", selector: { text: {} } },
        { name: "address_entity", selector: { entity: { domain: "sensor" } } },
        { name: "map_link", selector: { select: { mode: "dropdown", options: [{ value: "google", label: "Google Maps" }, { value: "apple", label: "Apple Maps" }, { value: "osm", label: "OpenStreetMap" }, { value: "none", label: "None" }] } } },
        { name: "entities", selector: { entity: { multiple: true } } },
        { name: "stats", selector: { select: { multiple: true, mode: "list", options: PERSON_STATS.map((v) => ({ value: v, label: v[0].toUpperCase() + v.slice(1) })) } } },
        {
          type: "grid", name: "", schema: [
            { name: "map_focus", selector: { select: { mode: "dropdown", options: [{ value: "route", label: "Today's route" }, { value: "location", label: "Where they are now" }] } } },
            { name: "map_zoom", selector: { number: { min: 3, max: 19, mode: "box" } } },
          ],
        },
        { name: "map_height", selector: { number: { min: 120, max: 600, step: 10, unit_of_measurement: "px", mode: "box" } } },
        { name: "max_entries", selector: { number: { min: 2, max: 40, mode: "box" } } },
        { name: "stale_hours", selector: { number: { min: 1, max: 72, mode: "box", unit_of_measurement: "h" } } },
        { name: "tap_action", selector: { ui_action: {} } },
      ],
      computeLabel: (s) => ({
        entity: "Moonpebble timeline sensor", person: "Person (finds their Moonpebble sensor)", name: "Name", show_stats: "Numbers", show_day: "Day bar",
        show_map: "Map", show_timeline: "Timeline", stats: "Numbers to show", map_height: "Map height (px)", max_entries: "Timeline rows",
        stale_hours: "Warn when there is no location for", tap_action: "Tap action (header)", show_location: "Address and coordinates", show_home_distance: "Home pill (at home, or how far)", size: "Card size", show_since: "Say since when", show_battery: "Battery chip", show_wifi: "Wi-Fi chip",
        battery_entity: "Battery % (optional)", wifi_entity: "Wi-Fi connection (optional)", picture: "Picture (optional)", address_entity: "Address from (optional)", map_link: "Open location in", entities: "Extra rows", map_focus: "Map shows", map_zoom: "Zoom when following",
      })[s.name],
      computeHelper: (s) => ({
        entity: "sensor.moonpebble_<person>_timeline, or leave empty and pick the person", stats: "Order is kept",
        address_entity: "A sensor whose state is an address, such as the companion app's geocoded location. Without one, Moonpebble's own address is used",
        entities: "Shown as rows under the address, like an entities card",
        battery_entity: "A battery level sensor, such as the companion app's. Without one, the phone Home Assistant tracks them by is used when it reports a battery",
        wifi_entity: "The companion app's Wi-Fi connection sensor, or any sensor or binary sensor for Wi-Fi. Left out of the card when empty",
        picture: "Overrides the picture of their Home Assistant person",
      })[s.name],
    }
  }
  static getStubConfig(hass) { return { entity: stub(hass) || "sensor.moonpebble_me_timeline" } }
  normalize(c) {
    if (!c.entity && !c.person) throw new Error("Choose a person or a Moonpebble timeline sensor (sensor.moonpebble_<person>_timeline)")
    const rows = (Array.isArray(c.entities) ? c.entities : []).map((r) => (typeof r === "string" ? { entity: r } : r)).filter((r) => r && r.entity)
    return {
      show_location: false, show_home_distance: true, show_since: true, show_battery: true, show_wifi: true, size: "medium", show_stats: false, show_day: true, show_map: true, show_timeline: true, max_entries: 10, map_height: 220, stale_hours: 6,
      stats: ["distance", "visits", "trips", "moving"], map_focus: "route", map_zoom: 15, map_link: "google", ...c, rows,
    }
  }
  keyFor(h) {
    const id = resolveTimeline(h, this._cfg.entity || this._cfg.person)
    const st = h.states[id], pst = st?.attributes?.person && h.states[st.attributes.person]
    // Where they are, so a new fix redraws the card even when no sensor of ours has changed.
    const here = livePos(h, { person: st?.attributes?.person, a: st?.attributes || {} })
    const fix = here ? `${here.lat.toFixed(6)},${here.lon.toFixed(6)},${here.acc ?? ""}` : ""
    const extra = [fix, h.states["zone.home"]?.last_updated, this._cfg.address_entity, this._cfg.battery_entity, this._cfg.wifi_entity, ...this._cfg.rows.map((r) => r.entity)].map((e) => e && h.states[e]?.last_updated).join(",")
    return `${id}|${st?.last_updated}|${pst?.last_updated}|${pst?.attributes?.entity_picture}|${extra}`
  }
  onHass(h) { const m = this.region("map")?.querySelector("ha-map"); if (m) m.hass = h }
  getCardSize() { return (this._cfg?.show_map ? 4 : 0) + (this._cfg?.show_timeline ? 4 : 0) + (this._cfg?.show_location ? 2 : 0) + (this._cfg?.rows?.length || 0) + 3 }
  getGridOptions() { return { columns: 12, min_columns: 6, rows: "auto" } }
  get css() {
    return `
    .head { display: flex; align-items: center; gap: 14px; padding: 16px 16px 10px; container: head / inline-size; }
    .head .avatar { width: 58px; height: 58px; font-size: 20px; }
    .head .avatar .badge { width: 22px; height: 22px; right: -5px; bottom: -5px; }
    .head[data-act] { cursor: pointer; }
    .who { flex: 1; min-width: 0; display: grid; gap: 2px; }
    .name { font-size: 1.1em; font-weight: 500; color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    /* name on top, one quiet status line under it; battery and Wi-Fi as plain icons on the right */
    .head .who { flex: 1 1 0; }
    .status { display: flex; flex-wrap: wrap; align-items: center; gap: 0 5px; min-width: 0; margin-top: 1px; font-size: .92em; color: var(--secondary-text-color); white-space: nowrap; }
    .status ha-icon { --mdc-icon-size: 16px; display: flex; flex: none; color: var(--c); }
    .status .sv { color: var(--c); font-weight: 500; flex: none; }
    /* "since yesterday 9:42 PM" moves whole to a second line when it does not fit beside "At home"; it ellipsises only if even a line of its own is too narrow */
    .status .sl { overflow: hidden; text-overflow: ellipsis; max-width: 100%; }
    .status[data-act]:hover .sv { text-decoration: underline; }
    .status .chip { padding: 1px 8px; font-size: .85em; }
    .vit { display: grid; gap: 3px; justify-items: end; flex: 0 1 auto; min-width: 0; max-width: 46%; font-size: .85em; color: var(--secondary-text-color); }
    .vi { display: inline-flex; align-items: center; gap: 4px; min-width: 0; max-width: 100%; white-space: nowrap; font-variant-numeric: tabular-nums; }
    .vi ha-icon { --mdc-icon-size: 16px; display: flex; flex: none; color: var(--c); }
    .vi span { overflow: hidden; text-overflow: ellipsis; min-width: 0; }
    .vi.fit1 { font-size: .92em; } .vi.fit2 { font-size: .82em; }
    .vi[data-act]:hover { color: var(--primary-text-color); }
    .vi.off { --c: var(--disabled-text-color, #9e9e9e); }
    @container head (max-width: 340px) { .vit { max-width: 40%; } .vi.fit1 { font-size: .85em; } .vi.fit2 { font-size: .75em; } }
    ha-card[data-size="small"] .head { padding: 10px 14px 6px; gap: 10px; }
    ha-card[data-size="small"] .head .avatar { width: 40px; height: 40px; font-size: 15px; }
    ha-card[data-size="small"] .head .avatar .badge { width: 18px; height: 18px; }
    ha-card[data-size="small"] .name { font-size: 1em; }
    ha-card[data-size="large"] .head { padding: 20px 20px 12px; gap: 18px; }
    ha-card[data-size="large"] .head .avatar { width: 76px; height: 76px; font-size: 26px; }
    ha-card[data-size="large"] .head .avatar .badge { width: 26px; height: 26px; }
    ha-card[data-size="large"] .name { font-size: 1.4em; }
    ha-card[data-size="large"] .vit { font-size: .92em; }
    .trip { margin: 0 16px 10px; padding: 7px 14px 7px 10px; border-radius: 999px; display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; color: var(--c); width: fit-content; max-width: calc(100% - 32px); box-sizing: border-box;
      background: rgba(var(--rgb-primary-color, 3, 169, 244), .12); background: color-mix(in srgb, var(--c) 14%, transparent); font-size: .9em; }
    .trip ha-icon { --mdc-icon-size: 20px; display: flex; animation: bob 1.6s ease-in-out infinite; }
    .trip b { color: var(--primary-text-color); font-weight: 600; }
    .trip span { color: var(--primary-text-color); font-variant-numeric: tabular-nums; }
    .trip span::before { content: "·"; margin-right: 8px; color: var(--secondary-text-color); }
    @keyframes bob { 50% { transform: translateX(2px); } }
    @media (prefers-reduced-motion: reduce) { .trip ha-icon { animation: none; } }
    .stats { display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; gap: 4px; padding: 6px 16px 12px; }
    .stat { text-align: center; min-width: 0; }
    .stat .v { font-size: 1.2em; font-weight: 500; color: var(--primary-text-color); white-space: nowrap; }
    .stat .l { font-size: .72em; color: var(--secondary-text-color); text-transform: uppercase; letter-spacing: .04em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .day { padding: 4px 16px 14px; position: relative; display: grid; gap: 8px; }
    .day .legend { font-size: .8em; }
    ol { list-style: none; margin: 0; padding: 8px 8px 4px; }
    li { display: grid; grid-template-columns: 50px 20px 1fr auto; gap: 8px; align-items: start; padding: 5px 8px; position: relative; }
    li::before { content: ""; position: absolute; left: calc(8px + 50px + 8px + 10px); top: 0; bottom: 0; width: 2px; margin-left: -1px; background: var(--divider-color); }
    li:first-child::before { top: 14px; } li:last-child::before { bottom: calc(100% - 14px); }
    li.move::before { background: var(--c); opacity: .55; }
    .t { text-align: right; font-size: .78em; color: var(--secondary-text-color); font-variant-numeric: tabular-nums; line-height: 20px; }
    .dot { width: 12px; height: 12px; border-radius: 50%; margin: 4px auto 0; background: var(--c); box-shadow: 0 0 0 3px var(--ha-card-background, var(--card-background-color, #fff)); position: relative; z-index: 1; }
    li.now .dot { box-shadow: 0 0 0 3px var(--ha-card-background, var(--card-background-color, #fff)), 0 0 0 5px color-mix(in srgb, var(--c) 35%, transparent); }
    .mi { width: 20px; height: 20px; border-radius: 50%; background: var(--c); color: #fff; display: grid; place-items: center; position: relative; z-index: 1; box-shadow: 0 0 0 3px var(--ha-card-background, var(--card-background-color, #fff)); }
    .mi ha-icon { --mdc-icon-size: 12px; display: flex; }
    .n { font-size: .93em; font-weight: 500; color: var(--primary-text-color); line-height: 20px; overflow-wrap: anywhere; display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
    .n em { font-style: normal; font-size: .72em; font-weight: 600; text-transform: uppercase; letter-spacing: .05em; color: var(--c); }
    li.move .n { font-weight: 400; font-size: .85em; color: var(--secondary-text-color); }
    .n .veh { display: inline-flex; align-items: center; gap: 3px; font-size: .92em; }
    .n .veh::before { content: "·"; margin-right: 3px; }
    .n .veh ha-icon { --mdc-icon-size: 14px; display: flex; }
    .d { font-size: .78em; color: var(--secondary-text-color); line-height: 20px; white-space: nowrap; }
    .more { padding: 0 16px 4px 82px; font-size: .78em; color: var(--secondary-text-color); }
    .empty { padding: 8px 16px 16px; }
    .loc { display: grid; gap: 6px; padding: 2px 16px 12px; font-size: .95em; color: var(--primary-text-color); }
    .loc .pname[data-act], .loc .addr[data-act] { cursor: pointer; border-radius: 8px; margin: -3px -6px; padding: 3px 6px; }
    .loc .pname[data-act]:hover, .loc .addr[data-act]:hover { background: var(--secondary-background-color); }
    .loc .pname { display: flex; gap: 8px; align-items: center; font-size: 1.08em; color: var(--primary-text-color); }
    .loc .pname ha-icon { --mdc-icon-size: 20px; display: flex; flex: none; color: var(--c); }
    .loc .pname b { font-weight: 500; }
    .loc .addr { display: flex; gap: 8px; align-items: flex-start; line-height: 1.35; overflow-wrap: anywhere; }
    .loc .addr ha-icon { --mdc-icon-size: 18px; display: flex; flex: none; margin-top: 1px; color: var(--secondary-text-color); }
    .loc .co { display: flex; gap: 8px; align-items: center; color: var(--secondary-text-color); font-size: .88em; font-variant-numeric: tabular-nums; flex-wrap: wrap; }
    .loc .co > ha-icon { --mdc-icon-size: 18px; display: flex; }
    .loc .co .chip { font-size: .9em; padding: 2px 8px; }
    .loc a { margin-left: auto; display: inline-flex; align-items: center; gap: 4px; color: var(--primary-color); text-decoration: none; font-weight: 500; white-space: nowrap; }
    .loc a:hover { text-decoration: underline; }
    .loc a ha-icon { --mdc-icon-size: 14px; display: flex; }
    .rows { padding: 0 8px 8px; }
    .erow { display: grid; grid-template-columns: 40px 1fr auto; align-items: center; gap: 8px; min-height: 44px; padding: 0 8px; border-radius: 10px; cursor: pointer; }
    .erow:hover { background: var(--secondary-background-color); }
    .erow .ri { display: grid; place-items: center; color: var(--state-icon-color, var(--paper-item-icon-color, #44739e)); }
    .erow .rn { color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0; }
    .erow .rs { color: var(--primary-text-color); text-align: right; white-space: nowrap; }
    .erow.off .rs { color: var(--secondary-text-color); }
    `
  }
  skeleton() {
    const c = this._cfg
    return `<div data-r="head"></div><div data-r="trip"></div>${c.show_location ? `<div data-r="loc"></div>` : ""}${c.rows.length ? `<div class="rows" data-r="rows"></div>` : ""}
      ${c.show_stats ? `<div data-r="stats"></div>` : ""}${c.show_day ? `<div data-r="day"></div>` : ""}
      ${c.show_map ? `<div class="map" data-r="map"></div>` : ""}${c.show_timeline ? `<div data-r="timeline"></div>` : ""}<div class="foot" data-r="foot"></div><div class="tip"></div>`
  }
  update(hass, t, f) {
    const cfg = this._cfg
    const id = resolveTimeline(hass, cfg.entity || cfg.person)
    const p = id && personFrom(hass, id)
    if (!p) return this.warn(esc(t("not_found", { entity: cfg.entity || cfg.person })))
    this._p = p
    const a = p.a, w = whereOf(hass, p, t, f)
    const name = cfg.name || p.name
    const pic = cfg.picture || p.picture
    const stale = p.lastSeenS != null && p.lastSeenS > cfg.stale_hours * 3600
    const ring = a.moving ? w.color : stale ? "var(--disabled-text-color, #9e9e9e)" : w.color
    const pos = livePos(hass, p)
    const hd = cfg.show_home_distance ? homeDistance(hass, pos, p) : null
    this.shadowRoot.querySelector("ha-card")?.setAttribute("data-size", cfg.size)
    const status = this._status(hass, t, f, p, hd, w, stale)
    const chips = this._vitals(hass, t, f, p, hd, w)
    this.set("head", `<div class="head"${cfg.tap_action?.action !== "none" ? `data-act="head" role="button" tabindex="0" aria-label="${esc(name)}"` : ""}>
      <div class="avatar ${a.moving ? "moving" : ""}" style="--c:${esc(p.color)};--ring:${w.color};${pic ? `background-image:${cssUrl(pic)}` : ""}">${pic ? "" : esc(initials(name))}<span class="badge"><ha-icon icon="${w.icon}"></ha-icon></span></div>
      <div class="who"><div class="name">${esc(name)}</div>${status}</div>${chips}
    </div>`)
    // While someone is on a trip, say so with how far they've got.
    // While someone is on a trip it is one pill: what they are doing, how fast, since when, and how far so far.
    if (a.moving) {
      const leg = [...p.entries].reverse().find((e) => e.k === "move")
      const nowS = Date.now() / 1000
      // The phone's own speed when it is fresh; otherwise the average of the trip so far.
      const tr = p.person && hass.states[hass.states[p.person]?.attributes?.source]
      const fresh = tr && Date.now() - Date.parse(tr.last_updated) < 3 * 60 * 1000 && Number.isFinite(+tr.attributes.speed) && +tr.attributes.speed > 0.5
      const ms = fresh ? +tr.attributes.speed : leg && nowS - leg.s > 60 && leg.d > 100 ? leg.d / (nowS - leg.s) : null
      const speed = ms != null ? (p.unit === "mi" ? `${f.num(ms * 2.236936, 0)} mph` : `${f.num(ms * 3.6, 0)} km/h`) : ""
      const bits = [a.vehicle || "", speed, leg ? t("since", { time: f.time.format(new Date(leg.s * 1000)) }) : "", leg && leg.d > 0 ? distance(f, leg.d, p.unit) : ""].filter(Boolean)
      this.set("trip", `<div class="trip" style="--c:${w.color}" role="status"><ha-icon icon="${w.icon}"></ha-icon><b>${esc(w.text)}</b>${bits.map((x) => `<span>${esc(x)}</span>`).join("")}</div>`)
    } else this.set("trip", "")
    if (cfg.show_location) this.set("loc", this._location(hass, t, f, p, pos))
    if (cfg.rows.length) this._rows(hass)
    if (cfg.show_stats) {
      const S = {
        distance: [distance(f, a.distance_m || 0, p.unit), t("distance")],
        visits: [p.st.state, t("visits")], trips: [a.trips ?? 0, t("trips")],
        moving: [dur(a.moving_s || 0), t("moving")], month: [distance(f, a.month_m || 0, p.unit), t("month")],
      }
      this.set("stats", `<div class="stats">${cfg.stats.filter((k) => S[k]).map((k) => `<div class="stat"><div class="v">${esc(S[k][0])}</div><div class="l" title="${esc(S[k][1])}">${esc(S[k][1])}</div></div>`).join("")}</div>`)
    }
    if (cfg.show_day) {
      const day = dayModel(hass, p)
      this.set("day", day.segs.length ? `<div class="day"><div class="strip" role="img" aria-label="${esc(t("where_day"))}">
          ${day.segs.map((s, i) => this._seg(hass, t, f, s, p)).join("")}${day.now != null ? `<i class="nowline" style="left:${day.now * 100}%"></i>` : ""}</div>
        <div class="legend">${day.totals.slice(0, 3).map((x) => `<span style="--c:${placeColor(hass, x.name, x.kind)}"><i></i>${esc(x.name)} <small>${dur(x.secs)}</small></span>`).join("")}
          ${day.moving ? `<span style="--c:${modeColor("unknown", p.dark)}"><i></i>${esc(t("moving_label"))} <small>${dur(day.moving)}</small></span>` : ""}</div></div>` : "")
      this.bindTips(this.region("day"))
    }
    if (cfg.show_map) {
      const host = this.region("map")
      drawMap(host, hass, [p], cfg.map_height, { live: pos, focus: cfg.map_focus, zoom: cfg.map_zoom })
        .then(() => fitButton(host, cfg.map_focus === "location" && pos ? "mdi:crosshairs-gps" : "mdi:fit-to-screen-outline",
          cfg.map_focus === "location" && pos ? t("center", { name: cfg.name || p.name }) : t("fit")))
    }
    if (cfg.show_timeline) {
      const rows = p.entries.slice(-cfg.max_entries), hidden = p.entries.length - rows.length
      const nowS = Date.now() / 1000
      const li = rows.map((e, i) => {
        if (e.k === "stay") {
          const live = i === rows.length - 1 && !a.moving && a.place_since && nowS - e.e < 20 * 60
          const col = placeColor(hass, e.n, e.t)
          return `<li class="${live ? "now" : ""}" style="--c:${col}"><div class="t">${f.time.format(new Date(e.s * 1000))}</div><div><div class="dot"></div></div>
            <div class="n">${esc(e.n)}${live ? `<em>${esc(t("now"))}</em>` : ""}</div><div class="d">${dur((live ? nowS : e.e) - e.s)}</div></li>`
        }
        const col = modeColor(e.t, p.dark)
        return `<li class="move" style="--c:${col}"><div class="t">${f.time.format(new Date(e.s * 1000))}</div><div><div class="mi"><ha-icon icon="${modeIcon(e.t)}"></ha-icon></div></div>
          <div class="n">${esc(modeWord(t, "v", e.t, e.vs))} ${esc(distance(f, e.d || 0, p.unit))}${e.v ? `<span class="veh"><ha-icon icon="mdi:car-side"></ha-icon>${esc(e.v)}</span>` : ""}</div><div class="d">${dur(e.e - e.s)}</div></li>`
      }).join("")
      this.set("timeline", rows.length ? `${hidden > 0 ? `<div class="more">${esc(t("earlier", { n: hidden }))}</div>` : ""}<ol>${li}</ol>` : `<div class="empty">${esc(t("nothing"))}</div>`)
    }
    this.set("foot", a.app_path ? `<button class="btn" data-act="open"><ha-icon icon="mdi:open-in-new"></ha-icon>${esc(t("open_timeline"))}</button>` : "")
    this.shadowRoot.querySelector(".foot").style.display = a.app_path ? "" : "none"
  }
  // Use the same arrival as the Place sensor even if HA's person briefly went away.
  // Elsewhere: what they are doing, with how far from home. A tap opens Place history.
  _status(hass, t, f, p, hd, w, stale) {
    const a = p.a
    const isHome = atHome(hass, p) ?? (!!hd && !hd.away)
    const sinceMs = Date.parse("zone" in a ? a.place_since : hass.states[p.person]?.last_changed || a.place_since)
    const since = isHome && Number.isFinite(sinceMs) && this._cfg.show_since ? sinceText(t, f, sinceMs) : ""
    const warn = stale ? `<span class="chip warn"><ha-icon icon="mdi:clock-alert-outline"></ha-icon>${esc(ago(f, t, p.lastSeenS))}</span>` : ""
    let icon, v, l
    if (isHome) { icon = "mdi:home-heart"; v = t("at_home"); l = since }
    else {
      icon = w.icon; v = w.text; l = w.since || ""
      if (hd?.away) l = [l, `${distance(f, hd.m, p.unit)} ${t("from_home_short")}`].filter(Boolean).join(" · ")
    }
    const c = isHome ? "var(--success-color, #43a047)" : w.color
    return `<div class="status" style="--c:${c}" data-act="ent:place" role="button" tabindex="0" title="${esc(t("history"))}"><ha-icon icon="${icon}"></ha-icon><span class="sv">${esc(v)}</span>${l ? `<span class="sl">${esc(l)}</span>` : ""}${warn}</div>`
  }
  // Small chips under the name: the battery and the Wi-Fi. Each is there only when it has something to say.
  _vitals(hass, t, f, p, hd, w) {
    const cfg = this._cfg
    const cells = []
    this._vit = {}
    // Battery: the entity given, else the phone Home Assistant tracks them by.
    const be = cfg.battery_entity && hass.states[cfg.battery_entity]
    let level = be ? parseFloat(be.state) : NaN
    if (!Number.isFinite(level)) level = p.battery != null && p.battery !== "" ? parseFloat(p.battery) : NaN
    if (cfg.show_battery && Number.isFinite(level)) {
      const b = Math.max(0, Math.min(100, Math.round(level)))
      const charging = [be?.attributes?.battery_charging, p.charging].some((x) => x === true || x === "true" || x === "on") || (be && /charging/i.test(be.attributes?.charging_status || ""))
      const tens = b >= 95 ? "100" : String(Math.max(10, Math.floor(b / 10) * 10))
      const icon = charging ? `mdi:battery-charging-${tens}` : b <= 10 ? "mdi:battery-alert-variant-outline" : `mdi:battery${b >= 95 ? "" : `-${tens}`}`
      const c = b <= 15 ? "var(--error-color, #db4437)" : b <= 30 ? "var(--warning-color, #ffa600)" : "var(--success-color, #43a047)"
      cells.push({ small: true, icon, v: `${b}%`, l: charging ? t("charging") : t("battery"), c, bar: b, ent: be ? cfg.battery_entity : null })
    }
    const we = cfg.wifi_entity && hass.states[cfg.wifi_entity]
    if (cfg.show_wifi && cfg.wifi_entity) {
      const st = we?.state
      const gone = !we || ["unknown", "unavailable", "", "off", "none", "disconnected", "not connected", "<not connected>", "not_connected"].includes(String(st).trim().toLowerCase())
      const binary = cfg.wifi_entity.startsWith("binary_sensor.")
      const v = gone ? t("no_wifi") : binary && hass.formatEntityState ? hass.formatEntityState(we) : st
      // A long network name gets a smaller type instead of an ellipsis.
      const fit = String(v).length > 22 ? " fit2" : String(v).length > 13 ? " fit1" : ""
      cells.push({ wide: true, fit, icon: gone ? "mdi:wifi-off" : "mdi:wifi", v, l: t("wifi"), c: "var(--primary-color)", off: gone, ent: cfg.wifi_entity })
    }
    cells.forEach((c, i) => { if (c.ent) this._vit[i] = c.ent })
    return cells.length ? `<div class="vit">${cells.map((c, i) => `<span class="vi${c.off ? " off" : ""}${c.fit || ""}" style="--c:${c.c}" title="${esc(`${c.l}: ${c.v}`)}"${c.ent ? ` data-act="vit:${i}" role="button" tabindex="0"` : ""}><ha-icon icon="${c.icon}"></ha-icon><span>${esc(c.v)}</span></span>`).join("")}</div>` : ""
  }
  _seg(hass, t, f, s, p) {
    const col = s.k === "stay" ? placeColor(hass, s.n, s.t) : modeColor(s.t, p.dark)
    const label = s.k === "stay" ? s.n : `${t(`m_${modeKey(s.t)}`)} · ${distance(f, s.d || 0, p.unit)}`
    const tip = `<b>${esc(label)}</b>${f.time.format(new Date(s.s * 1000))} – ${f.time.format(new Date(s.en * 1000))} · ${dur(s.en - s.s)}`
    return `<i class="seg ${s.k === "move" ? "move" : ""}" tabindex="0" style="left:${s.left * 100}%;width:${s.width * 100}%;--c:${col}" data-tip="${esc(tip)}" aria-label="${esc(label)}"></i>`
  }
  // The address, the coordinates, how far from home, and a link to open the spot in a maps app.
  _location(hass, t, f, p, pos) {
    const cfg = this._cfg
    const ae = cfg.address_entity && hass.states[cfg.address_entity]
    const own = ae && !["unknown", "unavailable", ""].includes(ae.state) ? ae.state : null
    const address = own || p.a.address || (p.a.place_kind === "address" ? p.a.place : null)
    // The name of the place, when it has one (an address is not a name): right above the address.
    const named = !p.a.moving && p.a.place && ["place", "zone"].includes(p.a.place_kind) && p.a.place !== address ? p.a.place : null
    if (!address && !pos && !named) return ""
    const parts = []
    if (named) parts.push(`<div class="pname" data-act="ent:place" role="button" tabindex="0" title="${esc(t("history"))}" style="--c:${placeColor(hass, named, p.a.place_kind)}"><ha-icon icon="${placeIcon(hass, named, p.a.place_kind)}"></ha-icon><b>${esc(named)}</b></div>`)
    if (address) parts.push(`<div class="addr" data-act="${own ? "ent:custom-address" : "ent:address"}" role="button" tabindex="0" title="${esc(t("history"))}"><ha-icon icon="mdi:map-marker-outline"></ha-icon><span>${esc(address)}</span></div>`)
    if (pos) {
      // One line of facts: coordinates, how sure, how far from home (left out at home, where it says nothing).
      const acc = pos.acc ? (p.unit === "mi" ? `${f.num(pos.acc * 3.28084, 0)} ft` : `${f.num(pos.acc, 0)} m`) : ""
      // Distance from home is in the header when that is on; here only when it is not.
      const hd = cfg.show_home_distance ? null : homeDistance(hass, pos, p)
      const away = hd?.away, fromHome = hd?.m
      const app = MAP_APPS[cfg.map_link]
      parts.push(`<div class="co"><ha-icon icon="mdi:crosshairs-gps" title="${esc(t("coords"))}"></ha-icon>
        <span title="${esc(t("coords"))}">${pos.lat.toFixed(5)}, ${pos.lon.toFixed(5)}</span>${acc ? `<span>${esc(t("accuracy", { d: acc }))}</span>` : ""}
        ${away ? `<span class="chip idle"><ha-icon icon="mdi:home-outline"></ha-icon>${esc(t("from_home", { d: distance(f, fromHome, p.unit) }))}</span>` : ""}
        ${app ? `<a href="${esc(app[1](pos))}" target="_blank" rel="noopener noreferrer">${esc(t("open_in", { app: app[0] }))}<ha-icon icon="mdi:open-in-new"></ha-icon></a>` : ""}</div>`)
    }
    return `<div class="loc">${parts.join("")}</div>`
  }
  // Extra entities as rows, as on an entities card: icon, name, state; a tap opens more-info.
  _rows(hass) {
    const html = this._cfg.rows.map((r, i) => {
      const st = hass.states[r.entity]
      const name = r.name || st?.attributes?.friendly_name || r.entity
      const state = !st ? "—" : hass.formatEntityState ? hass.formatEntityState(st) : `${st.state}${st.attributes.unit_of_measurement ? ` ${st.attributes.unit_of_measurement}` : ""}`
      const off = !st || ["unknown", "unavailable", "off", "not_home"].includes(st.state)
      return `<div class="erow ${off ? "off" : ""}" data-act="row:${i}" role="button" tabindex="0" aria-label="${esc(name)}"><span class="ri" data-ri="${i}"></span><span class="rn">${esc(name)}</span><span class="rs">${esc(state)}</span></div>`
    }).join("")
    const root = this.set("rows", html)
    // HA's own state icon (it knows each domain and device class); a set icon wins.
    root?.querySelectorAll("[data-ri]").forEach((el) => {
      const r = this._cfg.rows[+el.dataset.ri], st = hass.states[r.entity]
      let ic = el.firstElementChild
      if (!ic) {
        ic = document.createElement(r.icon || !customElements.get("ha-state-icon") ? "ha-icon" : "ha-state-icon")
        el.appendChild(ic)
      }
      if (ic.localName === "ha-icon") ic.icon = r.icon || st?.attributes?.icon || "mdi:information-outline"
      else { ic.hass = hass; ic.stateObj = st }
    })
  }
  onAct(act) {
    const p = this._p
    if (!p) return
    if (act === "head") tapPerson(this, p)
    if (act === "open") openTimeline(this._hass, p.a)
    if (act === "fit") this.region("map")?._bcFit?.()
    if (act === "ent:custom-address") {
      runAction(this, this._hass, undefined, { action: "more-info", entity: this._cfg.address_entity })
    }
    if (act === "ent:place" || act === "ent:address") {
      const entity = (act === "ent:address" && historyEntity(this._hass, p, true)) || historyEntity(this._hass, p)
      if (!entity) return fire(this, "hass-notification", {
        message: translator(this._hass)("not_found", { entity: "Moonpebble Place" }),
      })
      runAction(this, this._hass, undefined, { action: "more-info", entity })
    }
    if (act.startsWith("vit:")) {
      const ent = this._vit?.[act.slice(4)]
      if (ent) runAction(this, this._hass, undefined, { action: "more-info", entity: ent })
    }
    if (act.startsWith("row:")) {
      const r = this._cfg.rows[+act.slice(4)]
      if (r) runAction(this, this._hass, r.tap_action, { action: "more-info", entity: r.entity })
    }
  }
}

// ------------------------------------------------------------------ people card
class MoonpebblePeopleCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "title", selector: { text: {} } },
        { name: "entities", selector: { entity: { domain: ["sensor", "person"], multiple: true } } },
        { name: "layout", selector: { select: { mode: "box", options: [{ value: "list", label: "List" }, { value: "grid", label: "Grid" }] } } },
        {
          type: "grid", name: "", schema: [
            { name: "show_summary", selector: { boolean: {} } },
            { name: "show_route", selector: { boolean: {} } },
            { name: "show_distance", selector: { boolean: {} } },
            { name: "show_travel", selector: { boolean: {} } },
          ],
        },
        { name: "tap_action", selector: { ui_action: {} } },
      ],
      computeLabel: (s) => ({ title: "Title", entities: "People (empty = everyone)", layout: "Layout", show_summary: "Home / away summary", show_route: "Small route", show_distance: "Distance today", show_travel: "Travel mode", tap_action: "Tap action" })[s.name],
    }
  }
  static getStubConfig() { return { layout: "list" } }
  normalize(c) { return { layout: "list", show_summary: true, show_route: true, show_distance: true, show_travel: true, ...c } }
  keyFor(h) { return peopleKey(h, this._cfg) }
  getCardSize() { return 1 + Math.ceil((this._ppl?.length || 2) * (this._cfg?.layout === "grid" ? 1 : 1.1)) }
  getGridOptions() { return { columns: 12, min_columns: 4, rows: "auto" } }
  get css() {
    return `
    .sum { padding: 0 16px 6px; display: flex; gap: 6px; flex-wrap: wrap; }
    .list { display: grid; padding: 4px 8px 10px; }
    .row { display: grid; grid-template-columns: auto 1fr auto; gap: 14px; align-items: center; padding: 8px; border-radius: 12px; min-width: 0; }
    .row:hover { background: var(--secondary-background-color); }
    .who { min-width: 0; display: grid; gap: 2px; }
    .name { font-weight: 500; color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .right { display: grid; justify-items: end; gap: 2px; }
    .dist { font-size: .85em; font-weight: 500; color: var(--primary-text-color); white-space: nowrap; }
    .spark { width: 64px; height: 24px; display: block; }
    .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(112px, 1fr)); gap: 6px; padding: 8px 12px 14px; }
    .tile { display: grid; justify-items: center; gap: 8px; text-align: center; padding: 14px 8px 12px; border-radius: 14px; background: var(--secondary-background-color); min-width: 0; }
    .tile .where { justify-content: center; max-width: 100%; }
    .where ha-icon.veh { --mdc-icon-size: 15px; margin-left: 2px; color: var(--secondary-text-color); }
    .tile .name { max-width: 100%; }
    .tile .avatar { width: 52px; height: 52px; }
    .tile .meta { font-size: .78em; color: var(--secondary-text-color); }
    `
  }
  skeleton() { return `${this._cfg.title ? `<div class="title">${esc(this._cfg.title)}</div>` : ""}<div data-r="sum"></div><div data-r="list"></div>` }
  update(hass, t, f) {
    const cfg = this._cfg
    const ppl = this._ppl = peopleOf(hass, cfg)
    if (!ppl.length) return this.warn(esc(t("no_people")))
    const homeByName = hass.states["zone.home"]?.attributes?.friendly_name
    const nHome = ppl.filter((p) => atHome(hass, p) ?? (homeByName && p.a.place === homeByName)).length
    this.set("sum", cfg.show_summary && ppl.length > 1 ? `<div class="sum"><span class="chip" style="--c:var(--success-color,#43a047)"><ha-icon icon="mdi:home"></ha-icon>${esc(t("home_n", { n: nHome }))}</span><span class="chip idle"><ha-icon icon="mdi:walk"></ha-icon>${esc(t("away_n", { n: ppl.length - nHome }))}</span></div>` : "")
    const item = (p) => {
      const w = whereOf(hass, p, t, f), a = p.a
      const stale = p.lastSeenS != null && p.lastSeenS > 6 * 3600
      const av = `<div class="avatar ${a.moving ? "moving" : ""}" style="--c:${esc(p.color)};--ring:${stale ? "var(--disabled-text-color,#9e9e9e)" : w.color};${p.picture ? `background-image:${cssUrl(p.picture)}` : ""}">${p.picture ? "" : esc(initials(p.name))}<span class="badge"><ha-icon icon="${w.icon}"></ha-icon></span></div>`
      const veh = a.vehicle ? `<ha-icon class="veh" icon="mdi:car-side" title="${esc(t("in_vehicle", { name: a.vehicle }))}" aria-label="${esc(t("in_vehicle", { name: a.vehicle }))}"></ha-icon>` : ""
      const where = `<div class="where" style="--c:${w.color}"><ha-icon icon="${w.icon}"></ha-icon>${w.strong ? `<b>${esc(w.text)}</b>` : `<span>${esc(w.text)}</span>`}${w.since && cfg.layout === "list" ? `<span>· ${esc(w.since)}</span>` : ""}${veh}</div>`
      if (cfg.layout === "grid") return `<div class="tile" data-act="p:${esc(p.id)}" role="button" tabindex="0" aria-label="${esc(p.name)}">${av}<div class="name">${esc(p.name)}</div>${where}${cfg.show_distance ? `<div class="meta">${esc(distance(f, a.distance_m || 0, p.unit))}</div>` : ""}</div>`
      return `<div class="row" data-act="p:${esc(p.id)}" role="button" tabindex="0" aria-label="${esc(p.name)}">${av}<div class="who"><div class="name">${esc(p.name)}</div>${where}</div>
        <div class="right">${cfg.show_distance ? `<div class="dist">${esc(distance(f, a.distance_m || 0, p.unit))}</div>` : ""}${cfg.show_route && p.route.length > 1 ? this._spark(p) : ""}</div></div>`
    }
    this.set("list", `<div class="${cfg.layout === "grid" ? "grid" : "list"}">${ppl.map(item).join("")}</div>`)
  }
  _spark(p) {
    const lats = p.route.map((q) => q[0]), lons = p.route.map((q) => q[1])
    const [a, b, c, d] = [Math.min(...lats), Math.max(...lats), Math.min(...lons), Math.max(...lons)]
    const W = 64, H = 24, pad = 2, k = Math.cos(((a + b) / 2) * Math.PI / 180)
    const s = Math.min((W - 2 * pad) / Math.max(1e-9, (d - c) * k), (H - 2 * pad) / Math.max(1e-9, b - a))
    const ox = (W - (d - c) * k * s) / 2, oy = (H - (b - a) * s) / 2
    const pts = p.route.map((q) => `${(ox + (q[1] - c) * k * s).toFixed(1)},${(H - oy - (q[0] - a) * s).toFixed(1)}`).join(" ")
    return `<svg class="spark" viewBox="0 0 ${W} ${H}" aria-hidden="true"><polyline points="${pts}" fill="none" stroke="${esc(p.color)}" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" opacity=".9"/></svg>`
  }
  onAct(act) {
    if (!act.startsWith("p:")) return
    const p = this._ppl?.find((x) => x.id === act.slice(2))
    if (p) tapPerson(this, p)
  }
}

// ------------------------------------------------------------------ day card
class MoonpebbleDayCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "title", selector: { text: {} } },
        { name: "entities", selector: { entity: { domain: ["sensor", "person"], multiple: true } } },
        {
          type: "grid", name: "", schema: [
            { name: "show_legend", selector: { boolean: {} } },
            { name: "show_names", selector: { boolean: {} } },
          ],
        },
      ],
      computeLabel: (s) => ({ title: "Title", entities: "People (empty = everyone)", show_legend: "Place legend", show_names: "Names" })[s.name],
    }
  }
  static getStubConfig() { return { title: "Today" } }
  normalize(c) { return { show_legend: true, show_names: true, ...c } }
  keyFor(h) { return peopleKey(h, this._cfg) }
  getCardSize() { return 2 + (this._n || 2) }
  getGridOptions() { return { columns: 12, min_columns: 6, rows: "auto" } }
  get css() {
    return `
    .wrap { padding: 8px 16px 14px; display: grid; gap: 10px; position: relative; }
    .who { display: grid; grid-template-columns: ${this._cfg?.show_names ? "64px" : "28px"} 1fr; gap: 10px; align-items: center; }
    .who .nm { font-size: .85em; color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; display: flex; align-items: center; gap: 6px; }
    .who .dotp { width: 10px; height: 10px; border-radius: 50%; background: var(--c); flex: none; }
    .axisrow { display: grid; grid-template-columns: ${this._cfg?.show_names ? "64px" : "28px"} 1fr; gap: 10px; }
    .strips { position: relative; display: grid; gap: 10px; }
    .strips .nowline { top: -4px; bottom: -4px; }
    `
  }
  skeleton() { return `${this._cfg.title ? `<div class="title">${esc(this._cfg.title)}</div>` : ""}<div class="wrap" data-r="body"></div><div class="tip"></div>` }
  update(hass, t, f) {
    const cfg = this._cfg
    const ppl = this._ppl = peopleOf(hass, cfg)
    this._n = ppl.length
    if (!ppl.length) return this.warn(esc(t("no_people")))
    const models = ppl.map((p) => ({ p, d: dayModel(hass, p) }))
    const ref = models[0].d
    const hours = [0, 6, 12, 18, 24]
    const legend = [...models.flatMap(({ d }) => d.totals).reduce((m, x) => m.set(x.name, { ...x, secs: (m.get(x.name)?.secs || 0) + x.secs }), new Map()).values()].sort((a, b) => b.secs - a.secs).slice(0, 6)
    const nowLeft = models.find((m) => m.d.now != null)?.d.now
    this.set("body", `
      <div class="strips">${models.map(({ p, d }) => `<div class="who" data-act="p:${esc(p.id)}" role="button" tabindex="0" aria-label="${esc(p.name)}" style="--c:${esc(p.color)}">${cfg.show_names ? `<div class="nm"><span class="dotp"></span>${esc(p.name)}</div>` : `<div class="avatar" style="width:28px;height:28px;font-size:11px;--c:${esc(p.color)}">${esc(initials(p.name))}</div>`}
          <div class="strip">${d.segs.map((s) => this._seg(hass, t, f, s, p)).join("")}</div></div>`).join("")}
        ${nowLeft != null ? `<div style="position:absolute;left:calc(${cfg.show_names ? 64 : 28}px + 10px);right:0;top:0;bottom:0;pointer-events:none"><i class="nowline" style="left:${nowLeft * 100}%"></i></div>` : ""}</div>
      <div class="axisrow"><span></span><div class="axis">${hours.map((h) => `<span style="left:${(h / 24) * 100}%">${esc(f.hour.format(new Date(Date.UTC(2000, 0, 1, h % 24))).replace(/\s?(AM|PM)/i, (m) => m.trim().toLowerCase()))}</span>`).join("")}</div></div>
      ${cfg.show_legend && legend.length ? `<div class="legend">${legend.map((x) => `<span style="--c:${placeColor(hass, x.name, x.kind)}"><i></i>${esc(x.name)}</span>`).join("")}<span style="--c:${modeColor("unknown", isDark(hass))}"><i></i>${esc(t("moving_label"))}</span></div>` : ""}`)
    this.bindTips(this.region("body"))
  }
  onAct(act) {
    const p = this._ppl?.find(p => act === "p:" + p.id)
    if (p) tapPerson(this, p)
  }
  _seg(hass, t, f, s, p) { return MoonpebblePersonCard.prototype._seg.call(this, hass, t, f, s, p) }
}

// ------------------------------------------------------------------ activity card
class MoonpebbleActivityCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "title", selector: { text: {} } },
        { name: "entities", selector: { entity: { domain: ["sensor", "person"], multiple: true } } },
        { name: "metric", selector: { select: { mode: "dropdown", options: [{ value: "distance", label: "Distance" }, { value: "moving", label: "Time moving" }, { value: "visits", label: "Visits" }, { value: "trips", label: "Trips" }] } } },
        { name: "days", selector: { select: { mode: "dropdown", options: [{ value: "7", label: "7 days" }, { value: "14", label: "14 days" }, { value: "30", label: "30 days" }] } } },
        { name: "height", selector: { number: { min: 80, max: 400, step: 10, mode: "box", unit_of_measurement: "px" } } },
      ],
      computeLabel: (s) => ({ title: "Title", entities: "People (empty = everyone)", metric: "Show", days: "Period", height: "Chart height" })[s.name],
      computeHelper: (s) => (s.name === "days" ? "More than 7 days uses Home Assistant's long-term statistics of the distance sensors" : undefined),
    }
  }
  static getStubConfig() { return { title: "Last 7 days", metric: "distance", days: 7 } }
  normalize(c) { return { metric: "distance", days: 7, height: 140, ...c, days: +(c.days || 7) } }
  keyFor(h) { return peopleKey(h, this._cfg) }
  getCardSize() { return 4 }
  getGridOptions() { return { columns: 12, min_columns: 6, rows: "auto" } }
  get css() {
    return `
    .sumrow { display: flex; flex-wrap: wrap; gap: 8px 22px; padding: 6px 16px 4px; }
    .big { display: grid; gap: 0; min-width: 0; }
    .big .v { font-size: 1.5em; font-weight: 500; line-height: 1.2; color: var(--primary-text-color); white-space: nowrap; }
    .big .l { font-size: .78em; color: var(--secondary-text-color); display: flex; align-items: center; gap: 6px; }
    .big .l i { width: 8px; height: 8px; border-radius: 50%; background: var(--c); }
    .chart { position: relative; padding: 14px 16px 12px; }
    .plot { position: relative; display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; gap: ${this._cfg?.days > 14 ? 2 : 8}px; align-items: end;
      background: linear-gradient(var(--divider-color), var(--divider-color)) 0 0 / 100% 1px no-repeat, linear-gradient(var(--divider-color), var(--divider-color)) 0 50% / 100% 1px no-repeat, linear-gradient(var(--divider-color), var(--divider-color)) 0 100% / 100% 1px no-repeat; }
    .col { display: flex; align-items: flex-end; justify-content: center; gap: 2px; height: 100%; padding: 0 1px; border-radius: 6px; }
    .col:hover, .col:focus-visible { background: color-mix(in srgb, var(--primary-text-color) 6%, transparent); outline: none; }
    .bar { flex: 1 1 0; max-width: 22px; min-width: 3px; border-radius: 5px 5px 2px 2px; background: var(--c); opacity: .55; transition: height .3s ease; }
    .col.today .bar { opacity: 1; }
    .col .bar.zero { height: 2px !important; opacity: .25; }
    .lbls { display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; gap: ${this._cfg?.days > 14 ? 2 : 8}px; margin-top: 6px; font-size: .72em; color: var(--secondary-text-color); text-align: center; }
    .lbls .today { color: var(--primary-text-color); font-weight: 600; }
    .ymax { position: absolute; left: 16px; top: 2px; font-size: .68em; color: var(--secondary-text-color); }
    `
  }
  skeleton() { return `${this._cfg.title ? `<div class="title">${esc(this._cfg.title)}</div>` : ""}<div data-r="sum"></div><div class="chart" data-r="chart"></div><div class="tip"></div>` }
  _metric(w) {
    const m = this._cfg.metric
    return m === "moving" ? w.ms || 0 : m === "visits" ? w.v || 0 : m === "trips" ? w.t || 0 : w.m || 0
  }
  _fmt(f, p, v) {
    const m = this._cfg.metric
    return m === "moving" ? dur(v) : m === "distance" ? distance(f, v, p?.unit || this._unit) : f.num(v, 0)
  }
  async _stats(hass, ppl) {
    // Long-term statistics of the distance sensors: the daily change.
    const ids = ppl.map((p) => ({ p, sid: this._distanceSensor(hass, p) })).filter((x) => x.sid)
    if (!ids.length || !hass.callWS) return null
    const end = new Date(), start = new Date(end.getTime() - (this._cfg.days + 1) * 864e5)
    const res = await hass.callWS({ type: "recorder/statistics_during_period", start_time: start.toISOString(), end_time: end.toISOString(), statistic_ids: ids.map((x) => x.sid), period: "day", types: ["change"] })
    const f = formats(hass), out = {}
    for (const { p, sid } of ids) {
      out[p.id] = {}
      for (const r of res?.[sid] || []) {
        const day = new Intl.DateTimeFormat("en-CA", { timeZone: f.tz }).format(new Date(r.start))
        out[p.id][day] = (r.change || 0) * (p.unit === "mi" ? 1609.344 : 1000)
      }
    }
    return out
  }
  _distanceSensor(hass, p) {
    const slug = p.id.replace(/^sensor\./, "").replace(/_timeline$/, "")
    return [`sensor.${slug}_distance_today`].find((id) => hass.states[id])
  }
  update(hass, t, f) {
    const cfg = this._cfg
    const ppl = this._ppl = peopleOf(hass, cfg)
    if (!ppl.length) return this.warn(esc(t("no_people")))
    this._unit = ppl[0].unit
    const render = (series) => {
      const days = cfg.days
      const lastDate = ppl[0].a.date
      const dates = Array.from({ length: days }, (_, i) => addDay(lastDate, i - days + 1))
      const per = ppl.map((p) => ({ p, vals: dates.map((d) => series(p, d)) }))
      const max = Math.max(1, ...per.flatMap((x) => x.vals.map((v) => v ?? 0)))
      const nice = (() => { const e = 10 ** Math.floor(Math.log10(max)); const m = max / e; return (m <= 1 ? 1 : m <= 2 ? 2 : m <= 5 ? 5 : 10) * e })()
      const sums = per.map((x) => ({ ...x, total: x.vals.reduce((a, v) => a + (v ?? 0), 0), best: Math.max(...x.vals.map((v) => v ?? 0)) }))
      this.set("sum", `<div class="sumrow">${sums.map((x) => `<div class="big" style="--c:${esc(x.p.color)}"><div class="v">${esc(this._fmt(f, x.p, x.total))}</div><div class="l"><i></i>${esc(x.p.name)} · ${esc(t("per_day", { n: this._fmt(f, x.p, x.total / days) }))}</div></div>`).join("")}</div>`)
      this.set("chart", `<div class="ymax">${esc(this._fmt(f, ppl[0], nice))}</div><div class="plot" style="height:${cfg.height}px">${dates.map((d, i) => {
        const today = i === days - 1
        const label = `${f.wdLong.format(new Date(`${d}T12:00:00Z`))}`
        const tip = `<b>${esc(label)}</b>${per.map((x) => `<span style="display:block"><span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${esc(x.p.color)};margin-right:6px"></span>${esc(per.length > 1 ? x.p.name + ": " : "")}${esc(x.vals[i] == null ? t("no_data") : this._fmt(f, x.p, x.vals[i]))}</span>`).join("")}`
        return `<div class="col ${today ? "today" : ""}" tabindex="0" data-tip="${esc(tip)}" aria-label="${esc(label)}">${per.map((x) => { const v = x.vals[i] ?? 0; return `<i class="bar ${v ? "" : "zero"}" style="--c:${esc(x.p.color)};height:${Math.min(100, (v / nice) * 100).toFixed(1)}%"></i>` }).join("")}</div>`
      }).join("")}</div>
      <div class="lbls">${dates.map((d, i) => `<span class="${i === days - 1 ? "today" : ""}">${days <= 14 ? esc(f.wd.format(new Date(`${d}T12:00:00Z`))) : i % 5 === 0 || i === days - 1 ? d.slice(8) : ""}</span>`).join("")}</div>`)
      this.bindTips(this.region("chart"))
    }
    const fromWeek = (p, d) => { const w = p.week.find((x) => x.d === d); return w ? this._metric(w) : null }
    render(fromWeek)
    // Past a week the sensor attribute runs out; ask HA's statistics instead.
    if (cfg.days > 7 && cfg.metric === "distance") {
      const key = `${this._key}`
      if (this._statKey !== key) {
        this._statKey = key
        this._stats(hass, ppl).then((s) => { if (s && this._statKey === key) render((p, d) => (d in (s[p.id] || {}) ? s[p.id][d] : fromWeek(p, d))) }).catch(() => {})
      } else if (this._statData) render(this._statData)
    }
  }
}

// ------------------------------------------------------------------ map card
class MoonpebbleMapCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "title", selector: { text: {} } },
        { name: "entities", selector: { entity: { domain: ["sensor", "person"], multiple: true } } },
        { name: "height", selector: { number: { min: 150, max: 900, step: 10, unit_of_measurement: "px", mode: "box" } } },
        {
          type: "grid", name: "", schema: [
            { name: "show_visits", selector: { boolean: {} } },
            { name: "show_legend", selector: { boolean: {} } },
          ],
        },
      ],
      computeLabel: (s) => ({ title: "Title", entities: "People (empty = everyone)", height: "Height", show_visits: "Stops", show_legend: "Legend" })[s.name],
    }
  }
  static getStubConfig() { return { title: "Today", height: 320 } }
  normalize(c) { return { height: 320, show_visits: true, show_legend: true, ...c } }
  keyFor(h) { return peopleKey(h, this._cfg) }
  onHass(h) { const m = this.region("map")?.querySelector("ha-map"); if (m) m.hass = h }
  getCardSize() { return Math.ceil(this._cfg.height / 50) + 1 }
  getGridOptions() { return { columns: 12, min_columns: 6, rows: "auto" } }
  get css() {
    return `
    .legend { padding: 10px 16px 14px; gap: 6px 10px; }
    .leg { display: inline-flex; align-items: center; gap: 8px; padding: 4px 10px 4px 6px; border-radius: 16px; border: 1px solid var(--divider-color); background: none; font: inherit; color: var(--primary-text-color); cursor: pointer; }
    .leg i { width: 14px; height: 14px; border-radius: 50%; background: var(--c); display: grid; place-items: center; color: #fff; }
    .leg i ha-icon { --mdc-icon-size: 10px; display: flex; }
    .leg small { color: var(--secondary-text-color); }
    .leg.off { opacity: .5; } .leg.off i { background: var(--disabled-text-color, #9e9e9e); }
    .leg.off span { text-decoration: line-through; }
    `
  }
  skeleton() { return `${this._cfg.title ? `<div class="title">${esc(this._cfg.title)}</div>` : ""}<div class="map" data-r="map"></div><div class="legend" data-r="legend"></div>` }
  update(hass, t, f) {
    const cfg = this._cfg
    const all = this._all = peopleOf(hass, cfg)
    if (!all.length) return this.warn(esc(t("no_people")))
    this._off ??= new Set()
    const shown = all.filter((p) => !this._off.has(p.id))
    this.set("legend", cfg.show_legend ? `<div class="legend">${all.map((p) => {
      const w = whereOf(hass, p, t, f)
      return `<button class="leg ${this._off.has(p.id) ? "off" : ""}" data-act="t:${esc(p.id)}" aria-pressed="${!this._off.has(p.id)}" aria-label="${esc(t(this._off.has(p.id) ? "show" : "hide", { name: p.name }))}" style="--c:${esc(p.color)}"><i><ha-icon icon="${w.icon}"></ha-icon></i><span>${esc(p.name)}</span><small>${esc(distance(f, p.a.distance_m || 0, p.unit))}${p.a.moving ? " · " + esc(w.text) : p.a.place && p.a.place !== "Unknown" ? " · " + esc(p.a.place) : ""}</small></button>`
    }).join("")}</div>` : "")
    const m = this.region("map")
    drawMap(m, hass, shown, cfg.height, { visits: cfg.show_visits }).then(() => shown.length && fitButton(m, "mdi:fit-to-screen-outline", t("fit")))
  }
  onAct(act, el) {
    if (act === "fit") return this.region("map")._bcFit?.()
    if (act.startsWith("t:")) {
      const id = act.slice(2)
      this._off.has(id) ? this._off.delete(id) : this._off.add(id)
      this.region("map")._bcKey = null
      this._refresh()
    }
  }
}

// ------------------------------------------------------------------ status card
class MoonpebbleStatusCard extends BcCard {
  static getConfigForm() {
    return {
      schema: [
        { name: "title", selector: { text: {} } },
        { name: "stale_hours", selector: { number: { min: 1, max: 72, mode: "box", unit_of_measurement: "h" } } },
        { name: "show_buttons", selector: { boolean: {} } },
      ],
      computeLabel: (s) => ({ title: "Title", stale_hours: "Flag people without a location for", show_buttons: "Buttons" })[s.name],
    }
  }
  static getStubConfig() { return { title: "Moonpebble" } }
  normalize(c) { return { title: "Moonpebble", stale_hours: 6, show_buttons: true, ...c } }
  keyFor(h) {
    const ids = Object.keys(h.states).filter((id) => /^(sensor|button)\.moonpebble_(points|people|places|last_import|geocoder_queue|refresh|import_history)$/.test(id))
    return ids.map((id) => h.states[id].last_updated).join("|") + peopleKey(h, {})
  }
  getCardSize() { return 4 }
  getGridOptions() { return { columns: 12, min_columns: 4, rows: "auto" } }
  get css() {
    return `
    .hd { display: flex; align-items: center; gap: 12px; padding: 16px 16px 8px; }
    .hd .ttl { flex: 1; font-size: var(--ha-card-header-font-size, 1.25em); color: var(--primary-text-color); }
    .tiles { display: grid; grid-template-columns: repeat(auto-fit, minmax(110px, 1fr)); gap: 8px; padding: 8px 16px 12px; }
    .tilex { display: flex; align-items: center; gap: 10px; padding: 10px; border-radius: 12px; background: var(--secondary-background-color); min-width: 0; }
    .tilex .v { font-weight: 500; color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .tilex .l { font-size: .75em; color: var(--secondary-text-color); line-height: 1.25; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
    .tilex > div { min-width: 0; }
    .ppl { padding: 0 16px 8px; display: grid; gap: 4px; }
    .p { display: flex; align-items: center; gap: 10px; font-size: .9em; padding: 4px 0; }
    .p .nm { flex: 1; color: var(--primary-text-color); } .p small { color: var(--secondary-text-color); }
    .p .dotp { width: 8px; height: 8px; border-radius: 50%; background: var(--c); }
    .p.stale small { color: var(--warning-color, #ffa600); }
    `
  }
  skeleton() { return `<div class="hd" data-r="hd"></div><div class="tiles" data-r="tiles"></div><div class="ppl" data-r="ppl"></div><div class="foot" data-r="foot"></div>` }
  update(hass, t, f) {
    const cfg = this._cfg
    const st = (id) => hass.states[`sensor.moonpebble_${id}`]
    const ppl = this._ppl = peopleOf(hass, {})
    if (!ppl.length && !st("points")) return this.warn(esc(t("no_people")))
    const stale = ppl.filter((p) => p.lastSeenS != null && p.lastSeenS > cfg.stale_hours * 3600)
    this.set("hd", `<div class="ic" style="--c:${stale.length ? "var(--warning-color,#ffa600)" : "var(--success-color,#43a047)"}"><ha-icon icon="${stale.length ? "mdi:alert-circle-outline" : "mdi:check-circle-outline"}"></ha-icon></div>
      <div class="ttl">${esc(cfg.title)}<div class="muted" style="font-size:.6em">${esc(stale.length ? t("stale_people", { names: stale.map((p) => p.name).join(", ") }) : t("all_good"))}</div></div>`)
    const li = st("last_import")
    const tiles = [
      ["mdi:map-marker-path", t("points_stored"), st("points") ? f.num(+st("points").state, 0) : "–"],
      ["mdi:account-group", t("people"), st("people")?.state ?? ppl.length],
      ["mdi:map-marker-star", t("places"), st("places")?.state ?? "–"],
      ["mdi:file-import", t("last_import"), li && li.state !== "unavailable" && li.state !== "unknown" ? ago(f, t, (Date.now() - Date.parse(li.state)) / 1000) : t("never")],
      ["mdi:map-search", t("geocoder"), st("geocoder_queue")?.state ?? "–"],
    ]
    this.set("tiles", tiles.map(([ic, l, v]) => `<div class="tilex"><div class="ic" style="--c:var(--primary-color)"><ha-icon icon="${ic}"></ha-icon></div><div><div class="v">${esc(v)}</div><div class="l">${esc(l)}</div></div></div>`).join(""))
    this.set("ppl", ppl.map((p) => {
      const s = p.lastSeenS
      const bad = s != null && s > cfg.stale_hours * 3600
      return `<div class="p ${bad ? "stale" : ""}" style="--c:${esc(p.color)}"><span class="dotp"></span><span class="nm">${esc(p.name)}</span><small>${esc(s == null ? t("no_location") : t("last_fix", { t: ago(f, t, s) }))} · ${f.num(p.a.points || 0, 0)} ${esc(t("points").toLowerCase())}</small></div>`
    }).join(""))
    const refresh = hass.states["button.moonpebble_refresh"], backfill = hass.states["button.moonpebble_import_history"]
    const foot = cfg.show_buttons && (refresh || backfill) ? `${refresh ? `<button class="btn" data-act="press:button.moonpebble_refresh"><ha-icon icon="mdi:refresh"></ha-icon>${esc(t("refresh"))}</button>` : ""}${backfill ? `<button class="btn" data-act="press:button.moonpebble_import_history"><ha-icon icon="mdi:history"></ha-icon>${esc(t("import_history"))}</button>` : ""}` : ""
    this.set("foot", foot)
    this.region("foot").style.display = foot ? "" : "none"
  }
  onAct(act) {
    if (!act.startsWith("press:")) return
    const id = act.slice(6)
    const t = translator(this._hass)
    if (id.endsWith("import_history") && !window.confirm(t("confirm_import"))) return
    this._hass.callService("button", "press", { entity_id: id })
  }
}

// ------------------------------------------------------------------ vehicle card
// A vehicle's entities all carry its vehicle_id and what each one is (metric), so they are found whatever
// Home Assistant has named them. The person's own vehicle sensor has a moonpebble_user and is left out.
function vehiclesOf(hass) {
  const by = new Map()
  for (const id in hass.states) {
    if (!/^(sensor|device_tracker)\./.test(id)) continue
    const a = hass.states[id].attributes
    if (!a || a.vehicle_id == null || "moonpebble_user" in a || !a.metric) continue
    let v = by.get(a.vehicle_id)
    if (!v) by.set(a.vehicle_id, (v = { id: a.vehicle_id, name: a.vehicle, kind: a.kind, mode: a.mode, e: {} }))
    v.e[a.metric] = id
  }
  return [...by.values()].filter((v) => v.e.status || v.e.tracker).sort((x, y) => String(x.name).localeCompare(String(y.name)))
}
function vehicleFrom(hass, ref) {
  if (!ref) return null
  const a = hass.states[ref]?.attributes
  if (!a || a.vehicle_id == null) return null
  return vehiclesOf(hass).find((v) => v.id === a.vehicle_id) || null
}
const KIND_ICONS = { car: "mdi:car-side", suv: "mdi:car-estate", van: "mdi:van-utility", truck: "mdi:truck", motorcycle: "mdi:motorbike", bike: "mdi:bike", bicycle: "mdi:bike", bus: "mdi:bus", train: "mdi:train", boat: "mdi:sail-boat", scooter: "mdi:scooter", "e-bike": "mdi:bike-fast" }
const vehicleIcon = (v) => KIND_ICONS[String(v.kind || "").toLowerCase()] || (v.mode && MODE_ICON[v.mode]) || "mdi:car-side"

class MoonpebbleVehicleCard extends BcCard {
  static async getConfigElement() { return document.createElement("moonpebble-vehicle-card-editor") }
  static getStubConfig(hass) {
    const v = vehiclesOf(hass)[0]
    return { vehicle: v ? v.e.tracker || v.e.status : "device_tracker.moonpebble_vehicle_car" }
  }
  normalize(c) {
    if (!c.vehicle) throw new Error("Choose a vehicle (its device tracker, or any of its Moonpebble sensors)")
    return { show_map: true, show_stats: true, show_driver: true, map_height: 200, ...c }
  }
  keyFor(h) {
    const v = vehicleFrom(h, this._cfg.vehicle)
    return v ? Object.values(v.e).map((id) => h.states[id]?.last_updated).join(",") : `none:${Object.keys(h.states).length > 0}`
  }
  onHass(h) { const m = this.region("map")?.querySelector("ha-map"); if (m) m.hass = h }
  getCardSize() { return 3 + (this._cfg?.show_map ? 4 : 0) }
  getGridOptions() { return { columns: 12, min_columns: 6, rows: "auto" } }
  get css() {
    return `
    .head { display: flex; align-items: center; gap: 14px; padding: 16px 16px 10px; }
    .head .ic { width: 48px; height: 48px; }
    .head .ic ha-icon { --mdc-icon-size: 28px; }
    .head[data-act] { cursor: pointer; }
    .who { flex: 1; min-width: 0; display: grid; gap: 3px; }
    .name { font-size: 1.1em; font-weight: 500; color: var(--primary-text-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    .sub { font-size: .9em; color: var(--secondary-text-color); display: flex; flex-wrap: wrap; gap: 0 6px; align-items: center; min-width: 0; }
    .sub ha-icon { --mdc-icon-size: 16px; display: flex; flex: none; }
    .sub b { color: var(--primary-text-color); font-weight: 500; }
    .stats { display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; gap: 4px; padding: 10px 16px 14px; }
    .stat { text-align: center; min-width: 0; }
    .stat .v { font-size: 1.2em; font-weight: 500; color: var(--primary-text-color); white-space: nowrap; }
    .stat .l { font-size: .72em; color: var(--secondary-text-color); text-transform: uppercase; letter-spacing: .04em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    `
  }
  skeleton() { return `<div data-r="head"></div>${this._cfg.show_map ? `<div class="map" data-r="map"></div>` : ""}${this._cfg.show_stats ? `<div data-r="stats"></div>` : ""}` }
  update(hass, t, f) {
    const cfg = this._cfg
    const v = vehicleFrom(hass, cfg.vehicle)
    if (!v) return this.warn(esc(t("vehicle_not_found", { entity: cfg.vehicle })))
    const st = (m) => (v.e[m] ? hass.states[v.e[m]] : null)
    const known = (s) => s && !["unknown", "unavailable", ""].includes(s.state)
    const status = st("status")?.state
    const inUse = status === "in_use"
    const color = inUse ? "var(--primary-color)" : status === "parked" ? "var(--success-color, #43a047)" : "var(--disabled-text-color, #9e9e9e)"
    const name = cfg.name || v.name
    // Who drives: now when in use, else the last one.
    const driver = st("driver")
    const who = known(driver) && driver.state !== "unknown" ? driver.state : ""
    const driverLine = !cfg.show_driver ? "" : who
      ? `<span>${esc(t(inUse && driver.attributes.now !== false ? "driven_by" : "last_driven_by", { name: who }))}</span>`
      : `<span>${esc(t("no_driver"))}</span>`
    // Where it is: the zone or "Away", from Home Assistant's own words for the tracker.
    const tr = v.e.tracker ? hass.states[v.e.tracker] : null
    let where = ""
    if (known(tr)) where = hass.formatEntityState ? hass.formatEntityState(tr) : tr.state === "not_home" ? t("away") : tr.state === "home" ? hass.states["zone.home"]?.attributes?.friendly_name || "Home" : tr.state
    const lu = st("last_used")
    const used = known(lu) ? t("last_used", { t: ago(f, t, (Date.now() - Date.parse(lu.state)) / 1000) }) : t("no_use")
    const label = status === "in_use" ? t("veh_in_use") : status === "parked" ? t("veh_parked") : t("veh_unknown")
    this.set("head", `<div class="head" data-act="more" role="button" tabindex="0" aria-label="${esc(name)}" style="--c:${color}">
      <div class="ic"><ha-icon icon="${vehicleIcon(v)}"></ha-icon></div>
      <div class="who"><div class="name">${esc(name)}</div>
        <div class="sub"><span class="chip${inUse ? "" : " idle"}" style="--c:${color}">${esc(label)}</span>${where ? `<span><ha-icon icon="mdi:map-marker-outline"></ha-icon></span><b>${esc(where)}</b>` : ""}</div>
        <div class="sub">${driverLine}${driverLine ? "<span>·</span>" : ""}<span>${esc(used)}</span></div></div>
    </div>`)
    if (cfg.show_map) {
      const host = this.region("map")
      const hasPos = tr && tr.attributes?.latitude != null
      host.style.display = hasPos ? "" : "none"
      if (hasPos) this._pin(host, hass, v.e.tracker, color, cfg.map_height)
    }
    if (cfg.show_stats) {
      const num = (m) => { const s = st(m); return known(s) ? `${f.num(+s.state, +s.state >= 100 ? 0 : 1)} ${s.attributes.unit_of_measurement || ""}`.trim() : "–" }
      const cells = [["today", "today"], ["month", "month"], ["all", "all_time"]]
        .map(([m, label]) => [m === "all" ? "distance" : `distance_${m}`, label])
      this.set("stats", `<div class="stats">${cells.map(([m, label]) => `<div class="stat"><div class="v">${esc(num(m))}</div><div class="l" title="${esc(t(label))}">${esc(t(label))}</div></div>`).join("")}</div>`)
    }
  }
  // A pin where it is, on Home Assistant's own map.
  async _pin(host, hass, entity, color, height) {
    host.style.height = `${height}px`
    if (!(await ensureHaMap())) {
      host.innerHTML = ""
      return
    }
    let map = host.querySelector("ha-map")
    if (!map) {
      host.innerHTML = ""
      map = document.createElement("ha-map")
      map.style.height = "100%"
      map.zoom = 15
      host.appendChild(map)
    }
    map.hass = hass
    map.themeMode = isDark(hass) ? "dark" : "light"
    map.entities = [{ entity_id: entity, color: color.startsWith("var(") ? undefined : color }]
    map.autoFit = true
  }
  onAct(act) {
    if (act !== "more") return
    const v = vehicleFrom(this._hass, this._cfg.vehicle)
    runAction(this, this._hass, this._cfg.tap_action, { action: "more-info", entity: (v && (v.e.tracker || v.e.status)) || this._cfg.vehicle })
  }
}

// The visual editor lists the vehicles that have a device.
class MoonpebbleVehicleCardEditor extends HTMLElement {
  setConfig(c) { this._c = c; this._draw() }
  set hass(h) { this._hass = h; this._draw() }
  _draw() {
    if (!this._hass || !this._c) return
    if (!this._form) {
      this._form = document.createElement("ha-form")
      this._form.computeLabel = (s) => ({ vehicle: "Vehicle", name: "Name", show_map: "Map", show_stats: "Distance today, this month, all time", show_driver: "Driver", map_height: "Map height (px)", tap_action: "Tap action" })[s.name]
      this._form.addEventListener("value-changed", (e) => {
        e.stopPropagation()
        this._c = e.detail.value
        this.dispatchEvent(new CustomEvent("config-changed", { detail: { config: this._c }, bubbles: true, composed: true }))
      })
      this.appendChild(this._form)
    }
    const list = vehiclesOf(this._hass)
    const options = list.map((v) => ({ value: v.e.tracker || v.e.status, label: v.name }))
    // A vehicle chosen by some other entity of it still shows as itself.
    const cur = vehicleFrom(this._hass, this._c.vehicle)
    const value = cur ? cur.e.tracker || cur.e.status : this._c.vehicle
    if (value && !options.some((o) => o.value === value)) options.push({ value, label: value })
    this._form.hass = this._hass
    this._form.data = { ...this._c, vehicle: value }
    this._form.schema = [
      options.length ? { name: "vehicle", selector: { select: { mode: "dropdown", options } } } : { name: "vehicle", selector: { entity: { domain: ["device_tracker", "sensor"] } } },
      { name: "name", selector: { text: {} } },
      { type: "grid", name: "", schema: [{ name: "show_map", selector: { boolean: {} } }, { name: "show_stats", selector: { boolean: {} } }, { name: "show_driver", selector: { boolean: {} } }] },
      { name: "map_height", selector: { number: { min: 120, max: 600, step: 10, unit_of_measurement: "px", mode: "box" } } },
      { name: "tap_action", selector: { ui_action: {} } },
    ]
  }
}

// ------------------------------------------------------------------ dashboard strategy
// type: custom:moonpebble — an Overview, a page per person and a System page.
class MoonpebbleDashboardStrategy {
  static async generate(config, hass) {
    const people = timelineIds(hass).map((id) => personFrom(hass, id)).filter(Boolean)
    const ents = people.map((p) => p.id)
    const sections = (...cards) => cards.map((c) => ({ type: "grid", cards: Array.isArray(c) ? c : [c] }))
    const views = [{
      title: config.title || "Moonpebble", path: "overview", icon: "mdi:map-marker-path", type: "sections", max_columns: 3,
      sections: [
        ...sections(
          [{ type: "custom:moonpebble-people-card", title: "People", layout: people.length > 4 ? "list" : "list" }, { type: "custom:moonpebble-activity-card", title: "Last 7 days", days: 7 }],
          [{ type: "custom:moonpebble-map-card", title: "Today", height: 420 }],
          [{ type: "custom:moonpebble-day-card", title: "Where everyone was" }],
        ),
      ],
    }]
    for (const p of people) {
      views.push({
        title: p.name, path: p.id.replace(/^sensor\.moonpebble_/, "").replace(/_timeline$/, ""), icon: "mdi:account", type: "sections", max_columns: 3,
        sections: sections(
          [{ type: "custom:moonpebble-person-card", entity: p.id, show_location: true, map_height: 300, max_entries: 20 }],
          [{ type: "custom:moonpebble-activity-card", entities: [p.id], title: "Distance", days: 14 }, { type: "custom:moonpebble-activity-card", entities: [p.id], title: "Time moving", metric: "moving", days: 14 }],
        ),
      })
    }
    // A Vehicles page when at least one vehicle has a Home Assistant device.
    const vehicles = vehiclesOf(hass)
    if (vehicles.length) {
      views.push({
        title: translator(hass)("vehicles"), path: "vehicles", icon: "mdi:car-multiple", type: "sections", max_columns: 3,
        sections: sections(...vehicles.map((v) => [{ type: "custom:moonpebble-vehicle-card", vehicle: v.e.tracker || v.e.status }])),
      })
    }
    views.push({ title: "System", path: "system", icon: "mdi:heart-pulse", type: "sections", sections: sections({ type: "custom:moonpebble-status-card" }) })
    return { title: config.title || "Moonpebble", views }
  }
}

// ------------------------------------------------------------------ register
const define = (name, cls) => customElements.get(name) || customElements.define(name, cls)
define("moonpebble-person-card", MoonpebblePersonCard)
define("moonpebble-people-card", MoonpebblePeopleCard)
define("moonpebble-day-card", MoonpebbleDayCard)
define("moonpebble-activity-card", MoonpebbleActivityCard)
define("moonpebble-map-card", MoonpebbleMapCard)
define("moonpebble-status-card", MoonpebbleStatusCard)
define("moonpebble-vehicle-card", MoonpebbleVehicleCard)
define("moonpebble-vehicle-card-editor", MoonpebbleVehicleCardEditor)
define("ll-strategy-dashboard-moonpebble", MoonpebbleDashboardStrategy)

window.customCards = window.customCards || []
const reg = (type, name, description) => { if (!window.customCards.some((c) => c.type === type)) window.customCards.push({ type, name, description, preview: true, documentationURL: "https://github.com/jb773/moonpebble#dashboard-cards" }) }
reg("moonpebble-person-card", "Moonpebble person", "Where someone is, today's numbers, a day bar, their route and timeline.")
reg("moonpebble-people-card", "Moonpebble people", "Everyone at a glance: who is where and since when.")
reg("moonpebble-day-card", "Moonpebble day", "The household's day as 24-hour strips, like HA's history.")
reg("moonpebble-activity-card", "Moonpebble activity", "Distance, time moving, visits or trips per day.")
reg("moonpebble-map-card", "Moonpebble map", "Everyone's routes today on one map.")
reg("moonpebble-vehicle-card", "Moonpebble vehicle", "A vehicle: in use or parked, who drives it, where it is, and how far it has gone.")
reg("moonpebble-status-card", "Moonpebble status", "How Moonpebble is doing: points, imports, who has gone quiet.")
console.info(`%c MOONPEBBLE-CARDS %c ${VERSION} `, "color:#fff;background:#6366f1;font-weight:700", "color:#6366f1;background:#fff")
