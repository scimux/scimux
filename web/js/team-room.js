/* Room rules shared by the hub page model and the room panel: the title
   rule, the usage levels and their text, and the header actions of a room.
   A leaf module: it imports nothing, so the guest feature and the hub model can
   both use it without an import cycle. */

// SHARED_CHAT_REMOVE_MESSAGE is the confirmation for removing a received chat's copy.
export const SHARED_CHAT_REMOVE_MESSAGE = "Leave this shared chat and remove its saved copy from this computer? The owner's chat will not be deleted.";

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
