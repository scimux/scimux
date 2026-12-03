/* Pure page model for the team hub: server sections, room and person entries,
   room title and usage rules, and the room header actions. No DOM, no fetch,
   no timers, no module state: inputs in, values and HTML strings out. */
import { esc } from "./format.js";
import { guestName, compare, sharedActivityId, deliveryLabelSuffix } from "./team-guest.js";
import { validRoomTitle, roomUsage, roomUsageText, roomActions } from "./team-room.js";
export { validRoomTitle, roomUsage, roomUsageText, roomActions } from "./team-room.js";

function membersText(count) {
  return count === 1 ? "1 member" : count + " members";
}

const UNREAD_DOT = '<span class="activity-unread" aria-label="unread"></span>';
const UNREAD_UNKNOWN = '<span title="Unread status unavailable" aria-label="Unread status unavailable">?</span>';

// hubSections builds one section per capable server in the list, ordered by
// server name then id (protocol §10 rooms; plan §2.4).
export function hubSections(directory, subs, servers, people) {
  const serverList = servers || [];
  const views = subs || [];
  const names = people || {};
  const sections = [];
  for (const dir of directory || []) {
    const server = serverList.find(item => item.id === dir.server);
    if (!server) continue;
    const mine = views.filter(view => view.server === dir.server);
    const serverName = (mine.find(view => view.server_name) || {}).server_name || dir.server;
    sections.push(buildSection(dir, server, mine, serverName, names));
  }
  sections.sort((a, b) => compare(a.serverName, b.serverName) || a.server.localeCompare(b.server));
  return sections;
}

function buildSection(dir, server, views, serverName, names) {
  const rooms = roomEntries(dir, views);
  const people = personEntries(dir, views, names);
  const all = [...rooms, ...people];
  return {
    key: "server/" + dir.server,
    server: dir.server,
    serverName,
    label: "Server · " + serverName + deliveryLabelSuffix(server.delivery),
    offline: server.delivery === "offline",
    rooms,
    people,
    unread: all.some(entry => entry.unread),
    unreadUnknown: all.some(entry => entry.unreadUnknown),
  };
}

// pickSubscription is the subscription that stands for a room or a person when
// several match: the live one, then the newest first_seen (G4 fix-up V3).
function pickSubscription(matches) {
  let best = null;
  for (const view of matches) {
    if (!best) {
      best = view;
    } else if ((view.state === "live") !== (best.state === "live")) {
      if (view.state === "live") best = view;
    } else if ((view.first_seen || "") > (best.first_seen || "")) {
      best = view;
    }
  }
  return best;
}

function roomEntries(dir, views) {
  const rooms = (dir.rooms || []).map(room => {
    const sub = pickSubscription(views.filter(view => view.chat === room.chat));
    return {
      server: dir.server,
      kind: room.kind,
      id: room.chat,
      label: room.title,
      joined: Boolean(room.joined),
      memberCount: room.member_count || 0,
      activityId: sub ? sharedActivityId(sub) : null,
      unread: Boolean(sub && sub.unread),
      unreadUnknown: Boolean(sub && sub.unreadUnknown),
      ended: Boolean(sub && sub.state === "ended"),
      usage: roomUsage(room.usage),
    };
  });
  const byTitle = (a, b) => compare(a.label, b.label) || a.id.localeCompare(b.id);
  return [
    ...rooms.filter(room => room.kind === "general"),
    ...rooms.filter(room => room.kind !== "general" && room.joined).sort(byTitle),
    ...rooms.filter(room => room.kind !== "general" && !room.joined).sort(byTitle),
  ];
}

// personEntries lists the roster, self included, A–Z by display name, then the
// ended direct chats whose other seat is no longer on the roster, as "· left".
function personEntries(dir, views, names) {
  const self = dir.self;
  const roster = (dir.seats || []).map(seat => ({ seat: seat.id, name: guestName(dir.server, seat.id, seat.name, names) }));
  roster.sort((a, b) => compare(a.name, b.name) || a.seat.localeCompare(b.seat));
  const onRoster = new Set(roster.map(person => person.seat));
  const present = roster.map(person => {
    const sub = pickSubscription(views.filter(view => view.kind === "direct" && view.peer && view.peer.seat === person.seat));
    return {
      server: dir.server,
      kind: "direct",
      id: person.seat,
      label: person.seat === self ? person.name + " (you)" : person.name,
      joined: Boolean(sub && sub.state === "live"),
      memberCount: person.seat === self ? 1 : 2,
      activityId: sub ? sharedActivityId(sub) : null,
      unread: Boolean(sub && sub.unread),
      unreadUnknown: Boolean(sub && sub.unreadUnknown),
      ended: Boolean(sub && sub.state === "ended"),
      needsUpdate: Array.isArray(dir.capable_seats) && person.seat !== self && !dir.capable_seats.includes(person.seat),
    };
  });
  // A left chat is an ended direct chat whose peer is gone or unknown; one per
  // peer (or per chat when the peer is unknown), so it stays reachable.
  const groups = new Map();
  for (const view of views) {
    if (view.kind !== "direct" || view.state !== "ended") continue;
    if (view.peer && onRoster.has(view.peer.seat)) continue;
    const key = view.peer ? "seat/" + view.peer.seat : "chat/" + view.chat;
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(view);
  }
  const left = [...groups.values()]
    .map(group => {
      const view = pickSubscription(group);
      const name = (view.peer && view.peer.name) || (view.owner !== dir.server ? view.owner_name : "") || "Someone";
      return {
        server: dir.server,
        kind: "direct",
        id: view.peer ? view.peer.seat : view.chat,
        label: name + " · left",
        joined: false,
        memberCount: 2,
        activityId: sharedActivityId(view),
        unread: Boolean(view.unread),
        unreadUnknown: Boolean(view.unreadUnknown),
        ended: true,
      };
    })
    .sort((a, b) => compare(a.label, b.label));
  return [...present, ...left];
}

// hubHeaderHTML is the section row: the fold button and the (+) button as two
// sibling buttons. (+) is disabled, with its reason, when the server is offline.
export function hubHeaderHTML(section, folded, options = {}) {
  const icons = options.icons || {};
  const unread = section.unread ? UNREAD_DOT : section.unreadUnknown ? UNREAD_UNKNOWN : "";
  const fold = `<button class="attnfold activity-group${folded ? "" : " open"}" data-activity-group="${esc(section.key)}" aria-expanded="${folded ? "false" : "true"}"><span class="foldlabel">${esc(section.label)}</span>${unread}<span class="foldchev">&#8250;</span></button>`;
  const label = "New group on " + section.serverName;
  const reason = section.offline ? "Server offline — a group cannot be created" : label;
  const disabled = section.offline ? " disabled" : "";
  const plus = `<button class="plus hub-new" data-hub-new="${esc(section.server)}" aria-label="${esc(label)}" title="${esc(reason)}"${disabled}>${icons.ICON_PLUS || ""}</button>`;
  return `<div class="hub-header">${fold}${plus}</div>`;
}

// hubEntryHTML renders an entry that has no subscription: an unjoined group
// (with a Join chip) or a person without a direct chat. An entry with a
// subscription is rendered by the card model instead, so it gives "".
export function hubEntryHTML(entry, options = {}) {
  if (entry.activityId) return "";
  const icons = options.icons || {};
  const isGroup = entry.kind !== "direct";
  const icon = isGroup ? (icons.ICON_USERS || "") : (icons.ICON_PERSON || "");
  const unjoined = isGroup && !entry.joined;
  const aria = isGroup ? entry.label + ", " + membersText(entry.memberCount) : entry.label + ", direct chat" + (entry.needsUpdate ? ", needs to update" : "");
  const chip = unjoined ? '<span class="hub-join">Join</span>' : "";
  const text = unjoined ? "Join " + aria : aria;
  return `<button class="hub-open" data-hub-open="${esc(entry.kind + ":" + entry.id)}" data-hub-kind="${esc(entry.kind)}" data-hub-id="${esc(entry.id)}" data-hub-server="${esc(entry.server)}" aria-label="${esc(text)}"><span class="agent-logo">${icon}</span><span class="hub-name">${esc(entry.label)}</span>${entry.needsUpdate ? '<span class="hub-update">· needs to update</span>' : ""}${chip}</button>`;
}

// hubKindText says what a hub entry is; cards show it as the icon title and in the aria-label.
export function hubKindText(section, entry) {
  if (entry.kind === "direct") return "Direct chat";
  if (entry.kind === "general") return "Everyone on " + section.serverName;
  return "Group · " + membersText(entry.memberCount);
}

// Flags only: ended, needs update, high or full. Empty when none apply.
export function hubStatusText(section, entry) {
  const flags = [];
  if (entry.ended) flags.push("Ended");
  else if (entry.needsUpdate) flags.push("Needs to update");
  if (entry.usage && entry.usage.level === "high") flags.push(entry.usage.percent + " % full");
  if (entry.usage && entry.usage.level === "full") flags.push("Full");
  return flags.join(" · ");
}
