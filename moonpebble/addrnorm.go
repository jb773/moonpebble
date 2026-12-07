package main

import "strings"

// Tidying addresses as they come out of the geocoder and out of the cache (finish runs on both, so addresses
// looked up long ago are tidied too):
//   - countries are named in English from their ISO code ("Lietuva" is shown as "Lithuania", next to "United
//     States"), whatever language the service answered in;
//   - a county is not a city: Photon gives only a county ("Mecklenburg", "Towns") for places outside a town,
//     and that used to be filed as the city, so Stats listed counties among the cities;
//   - the nearest thing with a name is not always the place: a parking space ("Handicapped Parking Only"), a
//     charging point or a sign is not where you were, so the stop is named by its address instead.

// addrVersion marks addresses stored since the county was kept apart from the city.
const addrVersion = 2

// adminSuffixes mark a "city" that is really a county or a township.
var adminSuffixes = []string{" County", " Township", " Parish", " Borough", " Census Area", " Municipality"}

func looksAdmin(name string) bool {
	for _, s := range adminSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// countyLabel is how a county is written when it is all there is: "Towns County" for a US county Photon calls
// "Towns".
func (a *Address) countyLabel() string {
	if a.County == "" {
		return ""
	}
	if c := a.code(); (c == "us" || c == "") && !looksAdmin(a.County) {
		return a.County + " County"
	}
	return a.County
}

// junkKinds are OSM kinds whose name never names a stop: things in the street, not places.
var junkKinds = map[string]bool{
	"amenity/parking": true, "amenity/parking_space": true, "amenity/parking_entrance": true,
	"amenity/bicycle_parking": true, "amenity/motorcycle_parking": true, "amenity/charging_station": true,
	"amenity/vending_machine": true, "amenity/waste_basket": true, "amenity/waste_disposal": true,
	"amenity/recycling": true, "amenity/bench": true, "amenity/post_box": true, "amenity/telephone": true,
	"amenity/atm": true, "amenity/drinking_water": true, "amenity/toilets": true, "amenity/shelter": true,
	"amenity/fountain": true, "amenity/clock": true, "amenity/loading_dock": true, "amenity/letter_box": true,
	"amenity/parcel_locker": true, "amenity/bicycle_rental": true, "amenity/bicycle_repair_station": true,
	"amenity/compressed_air": true, "amenity/car_wash": true, "amenity/hunting_stand": true,
	"highway/bus_stop": true, "highway/street_lamp": true, "highway/crossing": true, "highway/traffic_signals": true,
	"highway/stop": true, "highway/give_way": true, "highway/turning_circle": true, "highway/speed_camera": true,
	"highway/milestone": true, "highway/elevator": true, "highway/emergency_access_point": true,
	"tourism/information": true, "office/lawyer": true, "office/notary": true, "office/insurance": true,
	"office/accountant": true, "office/tax_advisor": true, "office/estate_agent": true, "office/financial_advisor": true,
}

// junkKeys are OSM keys whose features never name a stop.
var junkKeys = map[string]bool{
	"information": true, "man_made": true, "power": true, "barrier": true, "emergency": true, "advertising": true,
	"entrance": true, "traffic_sign": true, "street_lamp": true, "telecom": true, "boundary": true,
}

func junkKind(kind string) bool {
	if junkKinds[kind] {
		return true
	}
	if i := strings.IndexByte(kind, '/'); i > 0 {
		return junkKeys[kind[:i]]
	}
	return false
}

// tidy is the part of finish that does not depend on how the label is put together.
func (a *Address) tidy() {
	if a.V < addrVersion && a.County == "" && looksAdmin(a.City) {
		a.County, a.City = a.City, "" // filed as the city before the county had a field of its own
	}
	if n := countryNames[a.code()]; n != "" {
		a.Country = n
	}
	if a.Name != "" && junkKind(a.Kind) {
		a.Name = ""
	}
}

// countryNames are the English short names of countries, by lower-case ISO 3166-1 alpha-2 code.
var countryNames = map[string]string{
	"ad": "Andorra", "ae": "United Arab Emirates", "af": "Afghanistan", "ag": "Antigua and Barbuda", "ai": "Anguilla",
	"al": "Albania", "am": "Armenia", "ao": "Angola", "aq": "Antarctica", "ar": "Argentina", "as": "American Samoa",
	"at": "Austria", "au": "Australia", "aw": "Aruba", "ax": "Åland Islands", "az": "Azerbaijan",
	"ba": "Bosnia and Herzegovina", "bb": "Barbados", "bd": "Bangladesh", "be": "Belgium", "bf": "Burkina Faso",
	"bg": "Bulgaria", "bh": "Bahrain", "bi": "Burundi", "bj": "Benin", "bl": "Saint Barthélemy", "bm": "Bermuda",
	"bn": "Brunei", "bo": "Bolivia", "bq": "Caribbean Netherlands", "br": "Brazil", "bs": "Bahamas", "bt": "Bhutan",
	"bw": "Botswana", "by": "Belarus", "bz": "Belize", "ca": "Canada", "cd": "DR Congo", "cf": "Central African Republic",
	"cg": "Republic of the Congo", "ch": "Switzerland", "ci": "Côte d'Ivoire", "ck": "Cook Islands", "cl": "Chile",
	"cm": "Cameroon", "cn": "China", "co": "Colombia", "cr": "Costa Rica", "cu": "Cuba", "cv": "Cape Verde",
	"cw": "Curaçao", "cy": "Cyprus", "cz": "Czechia", "de": "Germany", "dj": "Djibouti", "dk": "Denmark",
	"dm": "Dominica", "do": "Dominican Republic", "dz": "Algeria", "ec": "Ecuador", "ee": "Estonia", "eg": "Egypt",
	"eh": "Western Sahara", "er": "Eritrea", "es": "Spain", "et": "Ethiopia", "fi": "Finland", "fj": "Fiji",
	"fk": "Falkland Islands", "fm": "Micronesia", "fo": "Faroe Islands", "fr": "France", "ga": "Gabon",
	"gb": "United Kingdom", "gd": "Grenada", "ge": "Georgia", "gf": "French Guiana", "gg": "Guernsey", "gh": "Ghana",
	"gi": "Gibraltar", "gl": "Greenland", "gm": "Gambia", "gn": "Guinea", "gp": "Guadeloupe", "gq": "Equatorial Guinea",
	"gr": "Greece", "gt": "Guatemala", "gu": "Guam", "gw": "Guinea-Bissau", "gy": "Guyana", "hk": "Hong Kong",
	"hn": "Honduras", "hr": "Croatia", "ht": "Haiti", "hu": "Hungary", "id": "Indonesia", "ie": "Ireland",
	"il": "Israel", "im": "Isle of Man", "in": "India", "iq": "Iraq", "ir": "Iran", "is": "Iceland", "it": "Italy",
	"je": "Jersey", "jm": "Jamaica", "jo": "Jordan", "jp": "Japan", "ke": "Kenya", "kg": "Kyrgyzstan", "kh": "Cambodia",
	"ki": "Kiribati", "km": "Comoros", "kn": "Saint Kitts and Nevis", "kp": "North Korea", "kr": "South Korea",
	"kw": "Kuwait", "ky": "Cayman Islands", "kz": "Kazakhstan", "la": "Laos", "lb": "Lebanon", "lc": "Saint Lucia",
	"li": "Liechtenstein", "lk": "Sri Lanka", "lr": "Liberia", "ls": "Lesotho", "lt": "Lithuania", "lu": "Luxembourg",
	"lv": "Latvia", "ly": "Libya", "ma": "Morocco", "mc": "Monaco", "md": "Moldova", "me": "Montenegro",
	"mf": "Saint Martin", "mg": "Madagascar", "mh": "Marshall Islands", "mk": "North Macedonia", "ml": "Mali",
	"mm": "Myanmar", "mn": "Mongolia", "mo": "Macao", "mp": "Northern Mariana Islands", "mq": "Martinique",
	"mr": "Mauritania", "ms": "Montserrat", "mt": "Malta", "mu": "Mauritius", "mv": "Maldives", "mw": "Malawi",
	"mx": "Mexico", "my": "Malaysia", "mz": "Mozambique", "na": "Namibia", "nc": "New Caledonia", "ne": "Niger",
	"ng": "Nigeria", "ni": "Nicaragua", "nl": "Netherlands", "no": "Norway", "np": "Nepal", "nr": "Nauru", "nu": "Niue",
	"nz": "New Zealand", "om": "Oman", "pa": "Panama", "pe": "Peru", "pf": "French Polynesia", "pg": "Papua New Guinea",
	"ph": "Philippines", "pk": "Pakistan", "pl": "Poland", "pm": "Saint Pierre and Miquelon", "pr": "Puerto Rico",
	"ps": "Palestine", "pt": "Portugal", "pw": "Palau", "py": "Paraguay", "qa": "Qatar", "re": "Réunion",
	"ro": "Romania", "rs": "Serbia", "ru": "Russia", "rw": "Rwanda", "sa": "Saudi Arabia", "sb": "Solomon Islands",
	"sc": "Seychelles", "sd": "Sudan", "se": "Sweden", "sg": "Singapore", "sh": "Saint Helena", "si": "Slovenia",
	"sk": "Slovakia", "sl": "Sierra Leone", "sm": "San Marino", "sn": "Senegal", "so": "Somalia", "sr": "Suriname",
	"ss": "South Sudan", "st": "São Tomé and Príncipe", "sv": "El Salvador", "sx": "Sint Maarten", "sy": "Syria",
	"sz": "Eswatini", "tc": "Turks and Caicos Islands", "td": "Chad", "tg": "Togo", "th": "Thailand",
	"tj": "Tajikistan", "tl": "Timor-Leste", "tm": "Turkmenistan", "tn": "Tunisia", "to": "Tonga", "tr": "Türkiye",
	"tt": "Trinidad and Tobago", "tv": "Tuvalu", "tw": "Taiwan", "tz": "Tanzania", "ua": "Ukraine", "ug": "Uganda",
	"us": "United States", "uy": "Uruguay", "uz": "Uzbekistan", "va": "Vatican City",
	"vc": "Saint Vincent and the Grenadines", "ve": "Venezuela", "vg": "British Virgin Islands",
	"vi": "U.S. Virgin Islands", "vn": "Vietnam", "vu": "Vanuatu", "ws": "Samoa", "xk": "Kosovo", "ye": "Yemen",
	"yt": "Mayotte", "za": "South Africa", "zm": "Zambia", "zw": "Zimbabwe",
}
