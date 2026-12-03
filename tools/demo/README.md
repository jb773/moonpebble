# Demo data and screenshots

Made-up history for two people in Lisbon (Ana cycles, Sam drives) from January to December 2026. It includes
weekends out, a weekend in Porto, a flight to Barcelona and a hike in Sintra. The README screenshots come from it.

1. `node tools/demo/make.mjs` writes `out/ana.csv` and `out/sam.csv`. Street routes come from
   routing.openstreetmap.de the first time and are kept in `routes.json` after that.
2. Start an empty Moonpebble with `TZ=Europe/Lisbon`, then run `node tools/demo/load.mjs http://127.0.0.1:3581`.
   It adds the people, named places, the imports and the trips.
3. For the Home Assistant cards, run `node tools/cards-dev/make.mjs --url=http://127.0.0.1:3581 --at=1795890600`
   (28 Nov 2026, 18:30 in Lisbon). Then serve the repo root on port 8770, for example with
   `python -m http.server 8770`.
4. `node tools/demo/shoot.mjs http://127.0.0.1:3581 [shot]` saves `docs/screenshots/*.webp` using headless
   Edge or Chrome, on Lisbon time, at 2x. Set `BROWSER` to point at another browser.

Restart Moonpebble after loading and before shooting, so every page computes from the full history.
