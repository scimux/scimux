/* Chat theme: one class on the document, plus the head every turn carries. */
import { esc } from "./format.js";

export const CHAT_THEMES = ["bubbles", "compact"];
export const CHAT_THEME_KEY = "scimux-chat-theme";
export const RUN_GAP_MS = 5 * 60 * 1000;

const CLOCK = new Intl.DateTimeFormat([], { timeStyle: "short" });

export function normalizeChatTheme(value) {
  return value === "compact" ? "compact" : "bubbles";
}

export function readChatTheme(storage) {
  try {
    return normalizeChatTheme(storage.getItem(CHAT_THEME_KEY));
  } catch {
    return "bubbles";
  }
}

export function writeChatTheme(storage, theme) {
  try {
    storage.setItem(CHAT_THEME_KEY, normalizeChatTheme(theme));
  } catch {
    /* a refused store leaves the previous choice */
  }
}

export function applyChatTheme(root, theme) {
  const next = normalizeChatTheme(theme);
  if (root) root.classList.toggle("theme-compact", next === "compact");
  return next;
}

export function clockText(iso, fmt) {
  /* A bare number parses as a year, so only a calendar string is a time. */
  const parsed = typeof iso === "string" && iso.includes("-") ? Date.parse(iso) : NaN;
  if (!Number.isFinite(parsed)) return "";
  return (fmt || CLOCK).format(new Date(parsed));
}

function initialOf(name, fallback) {
  const first = Array.from(String(name || ""))[0];
  return first ? esc(first.toLocaleUpperCase()) : fallback;
}

function seatColour(seat) {
  if (!seat) return "c0";
  /* A repeated seat's low bits stay put, so the colour is taken higher up. */
  let hash = 0x811c9dc5;
  for (let i = 0; i < seat.length; i++) {
    hash ^= seat.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return "c" + ((hash >>> 12) % 4);
}

export function turnHead({ kind, mine, name, seat, time, logoHTML, fmt, note } = {}) {
  const parsed = Date.parse(time);
  const t = Number.isFinite(parsed) ? parsed : null;
  const clock = clockText(time, fmt);
  const timeHTML = clock ? `<time>${clock}</time>` : "";
  const noted = note ? `<span class="tnote">${esc(note)}</span>` : "";
  if (kind === "agent") {
    const shown = name || "";
    const avatar = logoHTML
      ? `<span class="agent-logo">${logoHTML}</span>`
      : `<span class="tinitial">${initialOf(shown, "A")}</span>`;
    const label = shown ? `<span class="tname">${esc(shown)}</span>` : "";
    return { avatarHTML: avatar, headHTML: `${label}<span class="ttag">AGENT</span>${noted}${timeHTML}`, sender: `agent:${shown}`, t };
  }
  const you = !!mine;
  const prompt = kind === "user";
  const sender = prompt ? (you ? "user:me" : `user:${seat || ""}`) : (you ? "person:me" : `person:${seat || ""}`);
  const shown = you ? "You" : (name ? String(name) : "Someone");
  const seatHTML = !you && seat ? ` data-head-seat="${esc(seat)}"` : "";
  const tag = prompt ? `<span class="ttag">PROMPT</span>` : "";
  const mark = seat ? ` data-head-initial="${esc(seat)}"` : "";
  return {
    avatarHTML: `<span class="${you ? "you" : seatColour(seat)}"${mark}>${initialOf(you ? name : shown, you ? "Y" : "S")}</span>`,
    headHTML: `<span class="tname"${seatHTML}>${esc(shown)}</span>${tag}${noted}${timeHTML}`,
    sender,
    t,
  };
}

export function turnChrome(head) {
  if (!head) return { cls: "", attrs: "", before: "", inner: "" };
  const sender = String(head.sender);
  return {
    cls: sender.startsWith("user:") ? " prompt-row" : "",
    attrs: ` data-sender="${esc(sender)}"` + (Number.isFinite(head.t) ? ` data-t="${head.t}"` : ""),
    before: `<span class="tav" aria-hidden="true">${head.avatarHTML}</span>`,
    inner: `<div class="thead">${head.headHTML}</div>`,
  };
}

export function runFlags(items) {
  const flags = [];
  for (let i = 0; i < items.length; i++) {
    const prev = items[i - 1];
    const item = items[i];
    if (!prev) { flags.push(false); continue; }
    const gap = item.t - prev.t;
    flags.push(!item.breakBefore && item.sender === prev.sender && Number.isFinite(item.t) && Number.isFinite(prev.t) && gap >= 0 && gap <= RUN_GAP_MS);
  }
  return flags;
}

function runItem(node) {
  return node.classList && node.classList.contains("turn") && node.dataset.sender;
}

/* Per container. Replaced each pass, so only turns still on screen are kept.
   The first remembered turn is the anchor; the speaker rule paints the rest. */
const shades = new WeakMap();

function turnKey(node) {
  const data = node.dataset;
  /* Segment and record restart per log, so the uid keeps two chats apart. */
  if (data.segment !== undefined) return "s\0" + (data.uid || "") + "\0" + data.segment + "\0" + data.record;
  if (data.gkey !== undefined) return "g\0" + data.gkey + "\0" + data.cseq;
  return data.seq !== undefined ? "q\0" + data.seq : "e\0" + data.sender + "\0" + data.t;
}

function copiedShade(turns, on, index, from) {
  return turns[index].dataset.sender === turns[from].dataset.sender ? on[from] : !on[from];
}

function paintShades(container, turns) {
  const memory = shades.get(container) || new Map();
  const on = turns.map(node => memory.get(turnKey(node)));
  const known = on.findIndex(value => value !== undefined);
  if (known < 0) {
    for (let i = 0; i < turns.length; i++) on[i] = i ? copiedShade(turns, on, i, i - 1) : true;
  } else {
    for (let i = known + 1; i < turns.length; i++) on[i] = copiedShade(turns, on, i, i - 1);
    for (let i = known - 1; i >= 0; i--) on[i] = copiedShade(turns, on, i, i + 1);
  }
  const next = new Map();
  turns.forEach((node, i) => next.set(turnKey(node), node.classList.toggle("spk-on", on[i] === true)));
  shades.set(container, next);
}

export function markRuns(container) {
  const items = [], turns = [];
  let breakBefore = false;
  for (const node of container.children) {
    if (runItem(node)) {
      items.push({ sender: node.dataset.sender, t: Number(node.dataset.t), breakBefore });
      breakBefore = false;
      turns.push(node);
    } else if (!(node.classList && node.classList.contains("bubactions"))) breakBefore = true;
  }
  const flags = runFlags(items);
  for (let i = 0; i < turns.length; i++) {
    const prev = items[i - 1], next = items[i + 1], node = turns[i];
    node.classList.toggle("cont", flags[i]);
    node.classList.add("spk");
    node.classList.toggle("spk-first", !prev || items[i].breakBefore || prev.sender !== items[i].sender);
    node.classList.toggle("spk-last", !next || next.breakBefore || next.sender !== items[i].sender);
  }
  paintShades(container, turns);
}

const BUBBLES_NOTE = "Your prompts on the right, replies on the left.";
const COMPACT_NOTE = "Every message left-aligned in rows, with name and time. More messages fit on screen.";

export function themeMenuState(theme) {
  const current = normalizeChatTheme(theme);
  return CHAT_THEMES.map(value => ({
    value,
    label: value === "bubbles" ? "Bubbles" : "Compact",
    note: value === "bubbles" ? BUBBLES_NOTE : COMPACT_NOTE,
    checked: value === current,
  }));
}

export function bindThemeMenu(section, { storage, root, onChange } = {}) {
  const apply = theme => {
    const next = applyChatTheme(root, theme);
    const radio = section.querySelector(`input[value="${next}"]`);
    if (radio) radio.checked = true;
    return next;
  };
  apply(readChatTheme(storage));
  section.addEventListener("change", event => {
    const next = apply(event.target.value);
    writeChatTheme(storage, next);
    if (typeof onChange === "function") onChange(next);
  });
}

export function selfNameFrom(answer) {
  const servers = answer && Array.isArray(answer.servers) ? answer.servers : [];
  for (const server of servers) {
    const raw = typeof server.seat_name === "string" ? server.seat_name.trim() : "";
    if (raw) return raw;
  }
  return "";
}
