/* Pure page model for the team hub: server sections, room and person entries,
   room title and usage rules, and the room header actions. No DOM, no fetch,
   no timers, no module state: inputs in, values and HTML strings out. */
import { esc } from "./format.js";
import { guestName, compare, sharedActivityId, deliveryLabelSuffix, SHARED_CHAT_REMOVE_MESSAGE } from "./team-guest.js";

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
  const plus = `<button class="hub-new" data-hub-new="${esc(section.server)}" aria-label="${esc(label)}" title="${esc(reason)}"${disabled}>${icons.ICON_PLUS || ""}</button>`;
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
  const aria = isGroup ? entry.label + ", " + entry.memberCount + " members" : entry.label + ", direct chat";
  const chip = unjoined ? '<span class="hub-join">Join</span>' : "";
  const text = unjoined ? "Join " + aria : aria;
  return `<button class="hub-open" data-hub-open="${esc(entry.kind + ":" + entry.id)}" data-hub-kind="${esc(entry.kind)}" data-hub-id="${esc(entry.id)}" data-hub-server="${esc(entry.server)}" aria-label="${esc(text)}">${icon}<span class="hub-name">${esc(entry.label)}</span>${chip}</button>`;
}

// validRoomTitle applies the server's title rule (protocol §10) and answers its
// word, or "" when the title is allowed.
export function validRoomTitle(title, others) {
  if (title === "") return "empty";
  if (new TextEncoder().encode(title).length > 80) return "too_long";
  if (/[\u0000-\u001f\u007f-\u009f]/.test(title)) return "control";
  if (title !== title.trim()) return "spaces";
  const folded = title.toLowerCase();
  if ((others || []).some(other => String(other).toLowerCase() === folded)) return "taken";
  return "";
}

// roomUsage is the highest of the three measures, in whole percent, with its
// level and the word for what is full. A zero or missing max is not a measure.
export function roomUsage(usage) {
  const measures = [
    ["messages", usage?.log_bytes, usage?.log_max],
    ["files", usage?.blob_bytes, usage?.blob_max],
    ["file count", usage?.blobs, usage?.blobs_max],
  ];
  let best = null;
  for (const [what, used, max] of measures) {
    if (!(max > 0)) continue;
    const percent = Math.floor(((used || 0) * 100) / max);
    if (!best || percent > best.percent) best = { percent, what };
  }
  if (!best) return { level: "ok", percent: 0, what: "" };
  const level = best.percent >= 100 ? "full" : best.percent >= 95 ? "high" : best.percent >= 80 ? "near" : "ok";
  return { level, percent: best.percent, what: best.what };
}

// roomUsageText is the line shown for a level; "" when there is nothing to say.
export function roomUsageText(title, u) {
  if (u.level === "near") return `${title} is ${u.percent} % full (${u.what})`;
  if (u.level === "high") return `${title} is ${u.percent} % full (${u.what}) — ask the server operator`;
  if (u.level === "full") return "This group is full — ask the server operator";
  return "";
}

// roomActions is the chat header for a room view: a group can be renamed and
// left; general and a live direct chat have no leave; an ended chat or group is
// only a local copy to remove. An ordinary view has none (null).
export function roomActions(view) {
  if (!view || !view.kind) return null;
  if (view.state === "ended") {
    return { rename: false, leave: { label: "Remove local copy", confirm: () => SHARED_CHAT_REMOVE_MESSAGE } };
  }
  if (view.kind === "group") {
    return {
      rename: true,
      leave: {
        label: "Leave group",
        confirm: lastMember => lastMember
          ? `You are the last member. Leaving deletes ${view.title} and its messages for everyone.`
          : `Leave ${view.title}?`,
      },
    };
  }
  return { rename: false, leave: null };
}

// hubStatusText is the status line of a hub card: what the entry is, its
// members or its server, and the limit words when the room is high or full
// (G6, C1).
export function hubStatusText(section, entry) {
  let text;
  if (entry.ended) text = "Ended";
  else if (entry.kind === "direct") text = "Direct chat";
  else if (entry.kind === "general") text = "Everyone on " + section.serverName;
  else text = "Group · " + entry.memberCount + " members";
  if (entry.usage && entry.usage.level === "high") text += " · " + entry.usage.percent + " % full";
  if (entry.usage && entry.usage.level === "full") text += " · Full";
  return text;
}
