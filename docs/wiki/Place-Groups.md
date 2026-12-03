# Place groups

Several places can count together while each keeps its own name and its own visits. Give each of
two offices its own name ("Downtown office", "Lakeview office") and put both in the group **Work**;
give two homes ("Flat", "Cabin") the group **Home**. Then:

- **Stats** has *At work* next to *At home* in the time shares (Home and Work are the two special
  groups), and a *Places by group* card: the group's total, with each place's visits and time under
  it. *Top places* still lists every place on its own.
- **The timeline** shows each visit under its own name, with the group as a small tag.
- **Home Assistant** gets the group on the place sensor (`group` attribute) and in the arrived and
  departed events, so an automation can mean "got to work" whichever office it was.

Groups are shown in several places, in their own color:

- **The timeline** has a chip for each group in the day (or period) at the top of the left panel; click one or more
  to show only the visits in those groups. Named places are chips there too.
- **The map** draws places in their group's color, and *Layers → Places* has a switch for each group to show or hide it.
- **My data → Places** has a chip for each group, with the number of places in it: click one to see just those
  places, and (administrators) **Rename group**, which merges two groups if the new name already exists (rename
  "Office" to "Work" and the offices join the Work group), or **Take places out of this group**.

Set the group in the place dialog (the pencil on a visit, in Top places, or under My data → Places;
the Places table has a Group column you can search). Home Assistant zones are grouped in
*Settings → Home Assistant → Zones*, and Home Assistant's own home zone is in Home already. The
name of a group is free text; capitals don't matter ("work" and "Work" are one group).
If you only want one name for both ("Work" everywhere), the dialog's *same place as…* does that too.
