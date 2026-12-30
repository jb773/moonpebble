# Trip vehicles and visit corrections

Approved · 15 December 2026

## Measure multi-day trips from home to home

For saved and suggested multi-day trips, use the last departure from home
on the first day and first return home on the last day. Apply these bounds
to routes, distances, durations, modes, places, day summaries and vehicle
edits. Keep the selected dates and respect any narrower explicit times.
Keep the selected boundary when evidence for that side is missing.
Single-day trips retain their selected range.

Example: a grocery run before Friday's departure and a dinner drive after
Sunday's return count toward everyday history but neither belongs to the
weekend trip or receives its vehicle correction.

## Assign a vehicle to a trip

From a saved trip, I want to pick the car I used once, even if the trip
contains several days of driving interspersed with walks and stops.

1. Show **Set vehicle for drives** beside **How you moved**. Show the
   person, dates, eligible driving segment count and current vehicle names.
   Explain when there are no drives or no compatible vehicles.
2. Offer configured vehicles compatible with driving and the existing seat
   choices (driver, passenger, unsure). Selecting a vehicle must preserve
   travel modes. Do not offer a vehicle that would force a different mode.
3. Use each segment's displayed mode after manual corrections. Include all
   driving segments for the trip's person across its local days, including
   drives within mixed journeys. Exclude every other mode and all stays.
   Respect the inclusive start and exclusive end. Preserve any portion of
   a correction outside the applicable driving intervals.
4. Replace automatic assignments. Show how many drives have manual vehicle
   or seat corrections, including explicit exclusions. Keep these by default.
   Offer **Replace existing corrections** to include them. Update the count
   before confirmation. Cancel writes nothing.
5. Apply all changes together. Reject stale selections and show a fresh
   preview if the trip, vehicle or eligible segments changed. On failure
   leave all assignments intact. Report the number changed on success.
6. Save ordinary person-specific corrections. Each leg remains editable
   through the timeline, including **Detected**. Recalculation retains
   corrections. Changing or deleting the trip later leaves them in place.
   This is a one-time edit of recorded drives, with no rule for future data.

## Correct a visit

From a timeline stop labeled Bakery, I want to choose the café next door
without changing genuine bakery visits. If the same mistake recurs, I want
to correct nearby visits together.

1. Open **Change place** directly from the visit editor. Show the current
   match, its source, the visit time and the person. Keep global rename,
   radius editing, merging and deletion separate from correcting a visit.
2. List nearby saved places and Home Assistant zones by distance from
   the recorded stop. Search by name, including places outside their
   matching radius. Show distance and an address or other distinguishing
   detail where available. Mark the current match. Keep distinct results
   with identical names selectable.
3. Include nearby venue suggestions when address lookup is enabled.
   Search the suggestions as well. Allow a typed name. Local search and
   manual entry must work with lookup disabled, unavailable or empty.
   Never send typed private labels to a provider. Choosing a result previews
   it. Only **Save** commits it.
4. Default to **This visit only** each time. Change this person's selected
   stay, including both sides of midnight, even inside a zone. A typed
   name here creates no shared place. Leave other visits, future matches,
   saved radii, zone definitions and location points unchanged.
5. Offer **Also correct nearby visits**. Start at 75 m and accept 10–5,000 m
   in the user's distance units. Explain that distance is measured from
   this visit, independent of the venue's saved radius. Reject invalid
   values and show the chosen distance before saving.
6. Proposed scope for nearby corrections is existing visits by the same
   person with the same original match and a stop center within or on
   the chosen circle. Match saved places and zones by ID. For an address
   use the same resolved address. Never group unknown stops by a blank
   label. Skip other manually corrected visits. Show dates, original names,
   distances and count. Let the user exclude individual visits. Recompute
   the preview when the radius changes. Apply only the confirmed set.
7. Explain that future matches still use the existing place rules. Link
   to **Edit saved place** for permanent radius changes and warn that
   these can affect past and future visits for everyone.
8. Allow **Use automatic match** on any corrected visit. Resolve linked
   places by identity so renames follow the destination. Fall back to
   automatic matching when a linked destination disappears. Preserve
   visit notes and review decisions. Place notes stay with their place.

## Shared requirements

- Enforce existing permissions for the affected person on preview and save.
  Never expose another person's history in counts or candidates.
- Refresh affected timeline, map, trip summaries, place histories, stats
  and mileage reports without requiring a reload. Keep historical edits
  from generating live vehicle events.
- Preserve corrections through restart, recalculation and backup/restore.
  Remove person-specific corrections on person deletion. Never rewrite fixes.
- Limit drive queries to the trip. Run nearby history searches only on
  request, with bounded memory and paged results. Cancel or failed saves
  must leave no partial changes. Make controls usable by keyboard and touch.

## Acceptance examples

| Scenario | Expected result |
|---|---|
| Two days with three drives, a walk and a train ride. One drive has a manually assigned rental. | Preview two drives by default and three with replacement enabled. The walk and train never change. |
| A manually corrected drive crosses the trip boundary. | Replacing it preserves the portion outside the trip. Another person's overlapping drive is untouched. |
| A visit to Café is labeled Bakery, 25 m away. | Choosing Café for this visit leaves yesterday's Bakery visit and tomorrow's automatic match alone. Undo restores automatic matching. |
| Other Bakery stops are 15, 20, 40 and 90 m away. A Pharmacy stop is 8 m away. | A 20 m radius offers the first two additional Bakery visits, 75 m offers three and 100 m offers all four. Pharmacy is always excluded. |
| Two Bakery visits have nearly identical coordinates. | Deselecting the genuine Bakery visit preserves it even inside the circle. |
| Lookup is disabled or fails. | Saved places and zones remain searchable. A typed one-off name works offline. |
| A target is deleted between preview and save. | Nothing is written. The editor explains the change and offers a refresh. |
