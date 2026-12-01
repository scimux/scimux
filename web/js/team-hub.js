/* Pure page model for the team hub: server sections, room and person entries,
   room title and usage rules, and the room header actions. G4 red stub. */

export function hubSections(directory, subs, servers, people) {
  return [];
}

export function hubHeaderHTML(section, folded, options = {}) {
  return "";
}

export function hubEntryHTML(entry, options = {}) {
  return "";
}

export function validRoomTitle(title, others) {
  return "";
}

export function roomUsage(usage) {
  return { level: "ok", percent: 0, what: "" };
}

export function roomUsageText(title, u) {
  return "";
}

export function roomActions(view) {
  return null;
}
