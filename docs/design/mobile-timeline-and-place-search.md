# Mobile timeline and nearby place search requirements

**Status:** Implemented with revised edit controls

Tapping a row selects the stop on the map. Only the edit icon opens the
visit actions. Typed suggestions include the selected person’s prior visits
and custom labels alongside saved places, zones and online results.

**Related design:** [Trip, vehicle, and visit corrections](trip-vehicle-and-visit-corrections.md) · [Place names](../wiki/Place-Names.md)

## Goals

- Make the mobile day timeline easy to scan, with the previous and next stops still visible when practical.
- Make correcting a visit a short flow: tap the visit’s pencil, choose **Change place**, select a match, and save.
- Let people find businesses, landmarks, and addresses near the recorded stop, including places missing from Moonpebble and Home Assistant.
- Preserve existing correction, merge, note, confirmation, and saved-place behavior through the revised controls.

## Day timeline

- Keep the date picker and previous/next day arrows together. Give the arrows accessible names that specify the day direction and preserve the existing disabled state at the date boundary.
- Remove the separate previous/next visit buttons and the three icon shortcuts above the list from the mobile timeline. Verify what each shortcut acts on before removing it. Retain any action that operates on the entire day in a labeled day menu, and put visit actions in visit details.
- Make each visit row selectable with a separate edit button with an accessible name that identifies the place and arrival time. Keep arrival time, place name, and duration scannable. Allow long names to wrap. Keep journeys independently expandable and show mode, vehicle when available, distance, and duration.
- On mobile, put the day menu beside the date and omit the summary. On desktop, summarize the day from the displayed visits. For example, Home → Café → Home reads **3 visits · Round trip from Home**. Use the displayed first and last stops for a one-way day. Handle empty and single-visit days without showing a route.
- Keep the active date, person, and list position when the user opens or closes visit details. Ensure the selected visit is visible again on return. Preserve map access and existing map/timeline navigation.

## Visit details

- Open compact visit details from the row’s edit button. On mobile, use a dismissible sheet with a visible close control. Show place name, arrival time, and duration. Show **Change place** as the primary action and one **More actions** control.
- Group **Confirm visit**, **Notes**, **Merge with next**, **Save or join place**, and **Delete visit** in the menu wherever applicable. Use text labels and preserve current availability and permissions. If an action involves the next visit, identify that visit by name and time before applying the merge. Omit Merge when there is no eligible next visit.
- Keep destructive actions visually separated and retain the existing confirmation behavior. Put shared-place impact copy next to the action that edits a shared saved place.
- After a successful edit, refresh the affected timeline rows and summary. After a deletion or merge removes the selected row, return to the list near that position. Preserve the current visit and edits when an operation fails so the user can retry.

## Change place

### Opening and layout

- Show the current assignment separately from candidate results. Include the visit time and whether the assignment is automatic or manually corrected. Offer **Use automatic match** for an existing manual correction.
- Open without forcing the mobile keyboard. Show suggestions immediately when available. Let the results scroll independently with **Cancel** and **Save** reachable when the keyboard is open or closed, including in Home Assistant ingress. Keep the heading and dismissal control available.
- Use one field labeled **Search nearby places**. Accept a business name, category, landmark, or address. When text can be used as a custom label, offer an explicit **Use “…” as the visit name** result separate from fetched matches.

### Search behavior

- Base suggestions, typed online search, and displayed distances on the selected visit's recorded location. Reuse the existing visit location used for nearby corrections. Leave the search origin fixed when the user's device moves or the map is panned.
- Search saved places, Home Assistant zones, and configured online place search through one result list. An empty query shows relevant nearby suggestions. A typed query searches by name, category, or address where supported, beyond the initial suggestion set.
- Limit empty-query results to 500 metres and rank by visit count, then distance. For typed queries, prefer strong text matches and use distance to break ties or prioritize closer branches. Nearby online matches should be able to rank above distant saved places. Use a stable ordering for equal results. If online results arrive after local ones, preserve the user's selection and avoid jumping the scroll position.
- Show a name, distance in the user's units, address when available, and a readable source label such as **Saved place**, **Home Assistant zone**, or **Online listing**. Hide database and entity IDs. Keep genuinely distinct results selectable when their names match, and distinguish them using address and source.
- Offer a secondary **Map view** within the picker. Show the visit's recorded pin and candidate pins with distinct markers. Selecting a pin selects the corresponding list result. Switching views preserves the query, selection, and correction scope. Keep the list fully usable if map tiles fail.
- Show local results while online lookup runs. Debounce typed network requests and disregard responses for superseded queries or a closed picker. Distinguish loading, no matches, and online lookup unavailable. When lookup is disabled or fails, keep saved places, zones, and custom names available. Surface a retry for transient lookup failures.
- Use the configured provider or adapter and send only the query and location context needed for the lookup. Querying by name, category, and address requires a provider that supports text search near a coordinate. Confirm provider capabilities and terms before choosing the implementation. Honor disabled lookup settings and avoid sending person names, visit times, or history to the provider.

### Apply and save

- Default to **This visit only** on each open. Enable Save once the user selects a result, enters a valid custom name, or chooses to return to automatic matching. Highlight the selected result. Selecting a result or pin does not save it.
- Put **Also correct nearby visits** under a collapsed **Apply to other visits** control. Preserve existing eligibility rules, radius defaults and limits, and older-date search. Show eligible visits for review and let the user deselect any. Keep the original visit in scope and show the exact save count, including it.
- Preserve saved-place linking when the user selects a saved result. Applying an online result or custom label must leave shared saved places unchanged unless the user separately chooses to save or join a place. Keep the existing correction storage and automatic matching semantics.
- While saving, prevent duplicate submissions. On success, return to the timeline with the updated visit visible. On failure, keep the candidate and scope selections and show a readable error. Cancel or dismiss before saving leaves the timeline unchanged.

## Acceptance checks

| Scenario | Expected result |
| --- | --- |
| Three-stop round trip on a narrow phone | The menu shares the date row and the stops appear without a summary. Tapping the middle visit selects it without opening a dialog. Its edit button opens details with **Change place** and **More actions**. Closing details returns to the same timeline position. |
| Existing visit and day actions | All applicable actions remain reachable at their original scope. Menu labels identify what they act on, including the target of a merge. |
| Android keyboard in Home Assistant ingress | Suggestions appear before the keyboard opens. While typing and after dismissing the keyboard, users can reach results, Save, and Cancel without clipping. |
| Nearby online listing and distant saved match | A relevant listing tens of feet away can appear above a saved place half a mile away. Duplicate business names can be distinguished by distance, address, or source. |
| Named search away from the visit | The query returns matches near the historical visit even when the device is elsewhere. Opening the map preserves the same results and selection. |
| Offline or disabled lookup | Saved places and zones remain searchable. Users can apply a custom name without online results. |
| Bulk correction | A new picker starts with one visit selected. The user can review nearby matches, uncheck a visit, and verify the exact count before Save. |
| Save failure or rapid search typing | A save failure preserves selections for retry. Late responses for an older query do not replace current results. |
| Keyboard and assistive technology | Rows and menus have accessible names. The sheet and picker manage focus, support keyboard dismissal, and restore focus to the initiating control when closed. |
| Desktop regression | Existing desktop timeline, map, and correction workflows remain usable. The place picker works with a mouse and keyboard. |
