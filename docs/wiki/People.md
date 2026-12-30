# People

Moonpebble has a single shared view. **Anyone who can open Home Assistant can open
Moonpebble and see everyone.**

- **People are profiles, not accounts.** Each one links a Home Assistant person (whose
  phone is then recorded) with any imported files.
- **On first start, every HA person becomes a person here.** After that, an admin adds,
  edits and removes people under *My data → People*. Admin means a Home Assistant
  administrator; the add-on asks HA.
- **The user menu (top right) switches whose history you see.** It starts on *you*: when
  you open Moonpebble from the HA sidebar, HA tells it which HA user you are.
- **Imports are filed under a person.** Data nobody owns shows up as *Unassigned data*, so
  an admin can hand it out.

## Incognito

Select a person, open the person menu and choose **Go incognito**. You can do this for yourself, and administrators can do it for anyone. Choose **Resume showing locations** to end it. The setting survives restarts.

Moonpebble continues to store GPS fixes locally. For linked sources, fixes dated during this interval stay out of the map, timeline, statistics and exports, even after you resume. The last visible location may still appear. Home Assistant and independent vehicle signals continue as usual. Anyone with database access can read the retained fixes. Moonpebble ZIP backups omit private fixes and incognito settings. After a restore, enable incognito again if needed before reconnecting sources. Historical imports can fill gaps on a restored installation.
