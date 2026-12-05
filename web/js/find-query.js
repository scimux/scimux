/* find-query.js — the Universal Find presentation lexer and token model.
 *
 * Pure: no DOM, no fetch, no storage, no timers. The shell injects what a
 * decision needs (the origin flag, the chat titles, the locale and zone).
 *
 * Go (internal/findquery) is authoritative for grammar and time resolution.
 * This module reads the same grammar so the token editor can show keys, spans
 * and statuses while the user types, and so a pasted or chooser-built
 * expression becomes the same tokens as typed text. It never resolves a
 * from:/until: value to an instant: the server's answer carries that instant
 * and its precision, and the interval label is formatted from those (see
 * intervalLabel). The only checks here that Go makes against the zone (a
 * nonexistent local clock time in a spring-forward gap, DST) are left to the
 * server; the browser reports "ok" for those and the answer corrects it.
 */

/* Correction codes, the same strings internal/findquery uses. */
export const CODES = Object.freeze({
  inputTooLong: "input_too_long",
  tooManyTokens: "too_many_tokens",
  termsTooLong: "terms_too_long",
  unsupportedValue: "unsupported_value",
  noCurrentChat: "no_current_chat",
  invalidDate: "invalid_date",
  outOfRange: "out_of_range",
  reversedRange: "reversed_range",
  duplicateBound: "duplicate_bound",
  duplicateScope: "duplicate_scope",
  ambiguousPrecision: "ambiguous_precision",
});

export const MAX_INPUT = 256;
export const MAX_TOKENS = 8;
export const MAX_TERMS = 128;
export const MAX_RELATIVE = 9999;
export const MAX_SUGGESTIONS = 12; /* the full type:/kind: set is ten choices (U-15) */

const WHITE = /\p{White_Space}/u;
const isSpace = (c) => WHITE.test(c);
const trim = (s) => s.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
const isASCIILetter = (c) => /^[A-Za-z]$/.test(c);
const has = (obj, k) => Object.prototype.hasOwnProperty.call(obj, k);

/* Category keys: type:<kind>, files:... and the bare-word shortcuts. */
const KEY_SHORTCUTS = { files: "file", chats: "chat", messages: "message", notes: "note", bookmarks: "bookmark" };
const RECOGNISED = new Set(["type", "kind", "in", "from", "until"]);
/* U-15/U-16a: the People scope keys and the scope each names; groups: wins over people:
   (group: is its alias), and a value is free text. */
const PEOPLE_SCOPE = { people: "people", groups: "group", group: "group" };
const PLANNED_FIND_KEYS = new Set(["ask", "web", "re", "word", "or", "new"]);
const TYPE_VALUES = {
  file: { kind: "file" }, files: { kind: "file" },
  chat: { kind: "chat" }, chats: { kind: "chat" },
  message: { kind: "message" }, messages: { kind: "message" },
  note: { kind: "note" }, notes: { kind: "note" },
  bookmark: { kind: "bookmark" }, bookmarks: { kind: "bookmark" },
  comment: { kind: "comment" }, comments: { kind: "comment" },
  pdf: { kind: "file", format: "pdf" },
  image: { kind: "file", format: "image" }, images: { kind: "file", format: "image" },
  md: { kind: "file", format: "md" }, markdown: { kind: "file", format: "md" },
  csv: { kind: "file", format: "csv" },
};
const KIND_ORDER = ["chat", "message", "note", "bookmark", "file", "comment"];
const FORMAT_ORDER = ["pdf", "image", "md", "csv"];

/* Genie settings uses the same browser-side recognition tables as parsing.
   Keep this set check in one place; the shared keys fixture pins Go parity. */
export function reservedFindWord(word){
  const key = String(word || "").toLowerCase();
  return Object.prototype.hasOwnProperty.call(KEY_SHORTCUTS, key)
    || RECOGNISED.has(key)
    || Object.prototype.hasOwnProperty.call(PEOPLE_SCOPE, key)
    || PLANNED_FIND_KEYS.has(key);
}

const RE_ISO = /^(\d{4})-(\d{2})-(\d{2})$/;
const RE_CLOCK = /^(\d{2}):(\d{2})$/;
const RE_DATETIME = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?(Z|[+-]\d{2}:\d{2}(?::\d{2})?)?$/;
const RE_SHORT = /^(\d+)([smhdw])$/;
const RE_SPELLED_PREFIX = /^(\d+) (second|minute|hour|day|week)s? ago/i;
const RE_SPELLED = /^(\d+) (second|minute|hour|day|week)s? ago$/i;
const UNIT_MS = { s: 1000, m: 60000, h: 3600000, d: 86400000, w: 604800000 };
const SPELLED_UNIT = { second: "s", minute: "m", hour: "h", day: "d", week: "w" };

/* Quote openers and their closers. Double quotes, straight or curly, delimit
   free text and every value. Single quotes delimit only an in: value. */
function closerFor(c, singles) {
  if (c === '"') return '"';
  if (c === "“") return "”";
  if (singles) {
    if (c === "‘") return "’";
    if (c === "'") return "'";
  }
  return null;
}

/* Day-of-month and calendar checks, zone-free. */
function daysIn(y, m) {
  if (m === 2) return (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0 ? 29 : 28;
  return [4, 6, 9, 11].includes(m) ? 30 : 31;
}
function validCalendar(y, m, d) {
  return m >= 1 && m <= 12 && d >= 1 && d <= daysIn(y, m);
}
function validClock(h, mi, s) {
  return h <= 23 && mi <= 59 && s <= 59;
}
function validOffset(s) {
  const hh = Number(s.slice(1, 3));
  const mm = Number(s.slice(4, 6));
  const ss = s.length > 6 ? Number(s.slice(7, 9)) : 0;
  return hh <= 23 && mm <= 59 && ss <= 59;
}
function offsetMs(s) {
  if (s === "Z") return 0;
  const sign = s[0] === "-" ? -1 : 1;
  const hh = Number(s.slice(1, 3));
  const mm = Number(s.slice(4, 6));
  const ss = s.length > 6 ? Number(s.slice(7, 9)) : 0;
  return sign * (hh * 3600 + mm * 60 + ss) * 1000;
}
/* A wall-clock tuple as milliseconds on one shared axis. It is only compared
   with tuples of the same frame, so the axis origin does not matter. */
const wallMs = (y, m, d, h, mi, s) => Date.UTC(y, m - 1, d, h, mi, s);

/* classifyTime reads one from:/until: value without resolving it. It returns
   the value's category (day, clock or other), its precision, its comparison
   span, or a correction code. */
export function classifyTime(text) {
  const lower = text.toLowerCase();
  if (lower === "today" || lower === "yesterday") {
    const off = lower === "today" ? 0 : -1;
    return { cat: "day", prec: "day", frame: "rel", start: off, end: off + 1 };
  }
  let g = RE_ISO.exec(text);
  if (g) {
    const [y, m, d] = [Number(g[1]), Number(g[2]), Number(g[3])];
    if (!validCalendar(y, m, d)) return { code: CODES.invalidDate };
    const s = wallMs(y, m, d, 0, 0, 0);
    return { cat: "day", prec: "day", frame: "local", start: s, end: wallMs(y, m, d + 1, 0, 0, 0) };
  }
  g = RE_CLOCK.exec(text);
  if (g) {
    const [h, mi] = [Number(g[1]), Number(g[2])];
    if (!validClock(h, mi, 0)) return { code: CODES.invalidDate };
    const at = h * 60 + mi;
    return { cat: "clock", prec: "minute", frame: "clock", start: at, end: at };
  }
  g = RE_DATETIME.exec(text);
  if (g) {
    const [y, m, d, h, mi] = [Number(g[1]), Number(g[2]), Number(g[3]), Number(g[4]), Number(g[5])];
    const sec = g[6] === undefined ? 0 : Number(g[6]);
    const prec = g[6] === undefined ? "minute" : "second";
    if (!validCalendar(y, m, d) || !validClock(h, mi, sec)) return { code: CODES.invalidDate };
    if (g[7] !== undefined && g[7] !== "Z" && !validOffset(g[7])) return { code: CODES.invalidDate };
    const wall = wallMs(y, m, d, h, mi, sec);
    if (g[7] === undefined) return { cat: "other", prec, frame: "local", start: wall, end: wall };
    const at = wall - offsetMs(g[7]);
    return { cat: "other", prec, frame: "utc", start: at, end: at };
  }
  g = RE_SHORT.exec(text);
  if (g) return relative(Number(g[1]), UNIT_MS[g[2]]);
  g = RE_SPELLED.exec(text);
  if (g) return relative(Number(g[1]), UNIT_MS[SPELLED_UNIT[g[2].toLowerCase()]]);
  return { code: CODES.unsupportedValue };
}

function relative(n, unit) {
  if (!(n >= 1 && n <= MAX_RELATIVE)) return { code: CODES.outOfRange };
  return { cat: "other", prec: "second", frame: "server", start: 0, end: 0, unit, n };
}

/* reversed reports whether from is at or after until. Only two spans of the
   same frame are decided here; anything else is left to the server. */
function reversed(from, until) {
  if (from.frame !== until.frame || from.frame === "server") return false;
  return from.start >= until.end;
}

/* readValue and the rest of the scan mirror internal/findquery/parse.go. */
function scanSpace(r, i) {
  let j = i;
  while (j < r.length && isSpace(r[j])) j++;
  return j;
}
function wordEnd(r, i) {
  let j = i;
  while (j < r.length && !isSpace(r[j])) j++;
  return j;
}
function keyAt(r, i) {
  let j = i;
  while (j < r.length && isASCIILetter(r[j])) j++;
  if (j === i || j >= r.length || r[j] !== ":") return null;
  const key = r.slice(i, j).join("").toLowerCase();
  if (!RECOGNISED.has(key) && !has(KEY_SHORTCUTS, key) && !has(PEOPLE_SCOPE, key)) return null;
  return { key, vs: j + 1 };
}
function findCloser(r, open, closer) {
  for (let j = open + 1; j < r.length; j++) if (r[j] === closer) return j;
  return -1;
}
function spelledEnd(r, at) {
  const rest = r.slice(at).join("");
  const m = RE_SPELLED_PREFIX.exec(rest);
  if (!m) return -1;
  const end = at + Array.from(m[0]).length;
  if (end < r.length && !isSpace(r[end])) return -1;
  return end;
}
function readValue(r, at, key) {
  if (at >= r.length || isSpace(r[at])) return { text: "", raw: "", end: at, open: false };
  const closer = closerFor(r[at], key === "in");
  if (closer) {
    const j = findCloser(r, at, closer);
    if (j >= 0) {
      const raw = r.slice(at, j + 1).join("");
      return { text: r.slice(at + 1, j).join(""), raw, quoted: true, end: j + 1, open: false };
    }
    return { text: "", raw: r.slice(at).join(""), end: r.length, open: true };
  }
  if (key === "from" || key === "until") {
    const end = spelledEnd(r, at);
    if (end >= 0) {
      const s = r.slice(at, end).join("");
      return { text: s, raw: s, end, open: false };
    }
  }
  const j = wordEnd(r, at);
  const s = r.slice(at, j).join("");
  return { text: s, raw: s, end: j, open: false };
}

/* reads the whole input; st accumulates what the grammar applies. */
function applyType(st, v) {
  if (v.text === "") return ["incomplete", ""];
  const lower = v.text.toLowerCase();
  if (!has(TYPE_VALUES, lower)) return ["invalid", CODES.unsupportedValue];
  const tv = TYPE_VALUES[lower];
  st.kinds.add(tv.kind);
  if (tv.format) st.formats.add(tv.format);
  return ["ok", ""];
}

function applyScope(st, v) {
  const title = trim(v.text);
  if (title === "") return ["incomplete", ""];
  if (st.scope.kind !== "none") return ["invalid", CODES.duplicateScope];
  if (!v.quoted && title.toLowerCase() === "here") {
    if (!st.hasOrigin) return ["invalid", CODES.noCurrentChat];
    st.scope = { kind: "here", title: "", quoted: false };
    return ["ok", ""];
  }
  st.scope = { kind: "title", title, quoted: v.quoted === true };
  return ["ok", ""];
}

function applyBound(st, isUntil, v) {
  const text = trim(v.text);
  if (text === "") return ["incomplete", ""];
  const idx = isUntil ? 1 : 0;
  if (st.bounds[idx]) return ["invalid", CODES.duplicateBound];
  const t = classifyTime(text);
  if (t.code) return ["invalid", t.code];
  const other = st.bounds[1 - idx];
  if (other && ((t.cat === "day" && other.cat === "clock") || (t.cat === "clock" && other.cat === "day"))) {
    return ["invalid", CODES.ambiguousPrecision];
  }
  const from = isUntil ? st.bounds[0] : t;
  const until = isUntil ? t : st.bounds[1];
  if (from && until && reversed(from, until)) return ["invalid", CODES.reversedRange];
  st.bounds[idx] = t;
  return ["ok", ""];
}

/* applyPeople sets the People scope: the group scope wins over people:, and a value is free text. */
function applyPeople(st, key, v) {
  const scope = PEOPLE_SCOPE[key];
  if (scope === "group" || st.people === "") st.people = scope;
  if (v.text !== "") st.words.push(v.text);
  return ["ok", ""];
}

function apply(st, key, v) {
  if (has(PEOPLE_SCOPE, key)) return applyPeople(st, key, v);
  if (key === "type" || key === "kind") return applyType(st, v);
  if (key === "in") return applyScope(st, v);
  if (key === "from" || key === "until") return applyBound(st, key === "until", v);
  st.kinds.add(KEY_SHORTCUTS[key]);
  if (v.text !== "") st.words.push(v.text);
  return ["ok", ""];
}

/* lexFind reads an input the way the server does. It returns the tokens (key,
   start, end, status, code), the corrections, the terms, the kinds and formats
   in canonical order, and the scope. from/until are reported as their
   classification (cat, prec) only. */
export function lexFind(input, env = {}) {
  const all = Array.from(String(input ?? ""));
  const corrections = [];
  let r = all;
  if (all.length > MAX_INPUT) {
    r = all.slice(0, MAX_INPUT);
    corrections.push({ code: CODES.inputTooLong, start: MAX_INPUT, end: all.length });
  }
  const st = {
    hasOrigin: !!env.hasOrigin, bounds: [null, null], kinds: new Set(), formats: new Set(),
    scope: { kind: "none", title: "", quoted: false }, words: [], phrase: false, people: "",
  };
  const tokens = [];
  const keyToken = (start, key, vs) => {
    const v = readValue(r, vs, key);
    let [status, code] = ["incomplete", ""];
    if (!v.open) [status, code] = apply(st, key, v);
    tokens.push({ key, value: v.raw, start, end: v.end, status, code });
    if (status === "invalid") corrections.push({ code, start, end: v.end });
    return v.end;
  };
  let i = 0;
  for (;;) {
    i = scanSpace(r, i);
    if (i >= r.length) break;
    const k = keyAt(r, i);
    if (k) {
      if (tokens.length < MAX_TOKENS) {
        i = keyToken(i, k.key, k.vs);
        continue;
      }
      corrections.push({ code: CODES.tooManyTokens, start: i, end: wordEnd(r, i) });
    }
    i = textUnit(r, i, st);
  }
  let raw = st.words.join(" ");
  if (tokens.length === 0 && !st.phrase) raw = r.join("");
  let terms = trim(raw);
  const rs = Array.from(terms);
  if (rs.length > MAX_TERMS) {
    terms = trim(rs.slice(0, MAX_TERMS).join(""));
    corrections.push({ code: CODES.termsTooLong, start: 0, end: r.length });
  }
  return {
    terms,
    kinds: KIND_ORDER.filter((k) => st.kinds.has(k)),
    formats: FORMAT_ORDER.filter((f) => st.formats.has(f)),
    scope: st.scope,
    people: st.people,
    tokens,
    corrections,
  };
}

/* One free-text unit: a double-quoted phrase (quotes removed) or a word. */
function textUnit(r, i, st) {
  const closer = closerFor(r[i], false);
  if (closer) {
    const j = findCloser(r, i, closer);
    if (j >= 0) {
      st.phrase = true;
      if (j > i + 1) st.words.push(r.slice(i + 1, j).join(""));
      return j + 1;
    }
  }
  const j = wordEnd(r, i);
  st.words.push(r.slice(i, j).join(""));
  return j;
}

/* Token edits keep every other token and the free text. Spans are rune
   offsets, as the server reports them. */
/* closeTokens promotes the tokens the field has finished into chips (G7-2): a
   token followed by white space, or every token when closeAll (a paste, a chosen
   suggestion, a recent query). It returns the raw text of each closed token in
   order, and the field's text and caret without them; the one space that followed
   a closed token goes with it. An open token (no space yet) stays in the field. */
export function closeTokens(input, caret, closeAll = false) {
  const r = Array.from(String(input ?? ""));
  const cuts = [];
  const closed = [];
  for (const t of lexFind(input).tokens) {
    const followed = t.end < r.length && isSpace(r[t.end]);
    if (!closeAll && !followed) continue;
    cuts.push([t.start, followed ? t.end + 1 : t.end]);
    closed.push(r.slice(t.start, t.end).join(""));
  }
  if (!cuts.length) return { text: String(input ?? ""), caret, closed };
  let gone = 0;
  const kept = [];
  let at = 0;
  for (const [a, b] of cuts) {
    kept.push(...r.slice(at, a));
    if (a < caret) gone += Math.min(b, caret) - a;
    at = b;
  }
  kept.push(...r.slice(at));
  let text = kept.join("");
  if (cuts[cuts.length - 1][1] >= r.length) text = text.replace(/\p{White_Space}+$/u, "");
  return { text, caret: Math.min(Math.max(0, caret - gone), Array.from(text).length), closed };
}

/* buildToken writes key:value with the quoting the grammar reads back. */
export function buildToken(key, value) {
  const needsQuote = value === "" || /\p{White_Space}/u.test(value) || value.includes('"');
  if (!needsQuote) return `${key}:${value}`;
  if (value.includes('"')) return `${key}:“${value}”`;
  return `${key}:"${value}"`;
}

/* chooserCommit appends the chosen token to the input, once, separated by one
   space: the same text the user would have typed. */
export function chooserCommit(input, key, value) {
  const base = trim(String(input ?? ""));
  const raw = buildToken(key, value);
  return base === "" ? raw : `${base} ${raw}`;
}

/* chooserRequest reports the key whose chooser a colon opens: a recognised key
   followed by ':' at a word start, the caret just after the colon. */
export function chooserRequest(input, caret) {
  const r = Array.from(String(input ?? ""));
  if (caret < 1 || caret > r.length || r[caret - 1] !== ":") return null;
  let s = caret - 1;
  while (s > 0 && isASCIILetter(r[s - 1])) s--;
  if (s === caret - 1 || (s > 0 && !isSpace(r[s - 1]))) return null;
  const key = r.slice(s, caret - 1).join("").toLowerCase();
  if (RECOGNISED.has(key) || has(KEY_SHORTCUTS, key)) return { key: key === "kind" ? "type" : key, at: caret };
  return null;
}

const KIND_LABELS = {
  file: "Files", chat: "Chats", message: "Messages", note: "Notes", bookmark: "Bookmarks", comment: "Comments",
};
const FORMAT_LABELS = { pdf: "PDF", image: "Images", md: "Markdown", csv: "CSV" };
const RELATIVE_CHOICES = ["today", "yesterday", "1h", "1d", "1w"];

/* chooserOptions returns the choices for a key, filtered by what is typed and
   bounded. It never returns a value outside the grammar's set. */
export function chooserOptions(key, ctx = {}) {
  const want = String(ctx.filter ?? "").toLowerCase();
  const max = Math.min(ctx.max ?? MAX_SUGGESTIONS, MAX_SUGGESTIONS);
  let all = [];
  if (key === "type" || key === "kind") {
    all = [
      ...["file", "chat", "message", "note", "bookmark", "comment"].map((v) => ({ value: v, label: KIND_LABELS[v], plural: `${v}s` })),
      ...["pdf", "image", "md", "csv"].map((v) => ({ value: v, label: FORMAT_LABELS[v] })),
    ];
  } else if (key === "in") {
    if (ctx.hasOrigin) all.push({ value: "here", label: "This chat" });
    const titles = ctx.chats ?? [];
    const count = new Map();
    for (const c of titles) count.set(c.title, (count.get(c.title) ?? 0) + 1);
    for (const c of titles) {
      const label = count.get(c.title) > 1 ? `${c.title} (${c.detail ?? ""})` : c.title;
      all.push({ value: c.title, label });
    }
  } else if (key === "from" || key === "until") {
    all = RELATIVE_CHOICES.map((v) => ({ value: v, label: v }));
    all.push({ value: "date", label: "Pick a date" });
  }
  return all.filter((o) => (o.value + " " + o.label + " " + (o.plural ?? "")).toLowerCase().includes(want)).slice(0, max);
}

/* intervalLabel formats one resolved bound from the server: its instant (RFC
   3339, UTC) and precision, in the caller's zone and locale. An until at day
   precision names the last day it includes (its exclusive end less one ms). */
export function intervalLabel(bound, { zone = "UTC", locale = "en-GB", isUntil = false } = {}) {
  if (!bound || !bound.time) return "";
  let at = Date.parse(bound.time);
  if (bound.precision === "day" && isUntil) at -= 1;
  const opts = { timeZone: zone, year: "numeric", month: "short", day: "numeric" };
  if (bound.precision !== "day") {
    Object.assign(opts, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
    if (bound.precision === "second") opts.second = "2-digit";
  }
  return new Intl.DateTimeFormat(locale, opts).format(new Date(at));
}

/* categoryOf: the single kind a field names (bare or with terms), which the field
   shows as its category icon. Two kinds name no category. With no kind, a People
   scope names its own category (P2): people: → "people", groups:/group: → "groups". */
export function categoryOf(input) {
  const { kinds, people } = lexFind(input);
  if (kinds.length === 1) return kinds[0];
  if (kinds.length === 0 && people) return people === "group" ? "groups" : "people";
  return "";
}

/* chooserReplace writes a chosen value over the partial key at the caret: the
   text from the key's first letter to the caret is replaced by the token, and
   the text after the caret is kept. With no partial key the token is appended
   (the same text chooserCommit writes). */
export function chooserReplace(input, caret, key, value) {
  const r = Array.from(String(input ?? ""));
  const c = Math.max(0, Math.min(caret, r.length));
  const colon = r.slice(0, c).lastIndexOf(":");
  if (colon < 0) return chooserCommit(input, key, value);
  let s = colon;
  while (s > 0 && isASCIILetter(r[s - 1])) s--;
  const partial = r.slice(s, colon).join("").toLowerCase();
  if (partial !== key || (s > 0 && !isSpace(r[s - 1]))) return chooserCommit(input, key, value);
  return r.slice(0, s).join("") + buildToken(key, value) + r.slice(c).join("");
}

/* correctionText: the plain sentence for a correction code, the same codes the
   grammar reports. An unknown code is still named, as a generic check. */
const CORRECTION_TEXT = Object.freeze({
  [CODES.inputTooLong]: "The search is longer than the field allows; the end is ignored.",
  [CODES.tooManyTokens]: "There are more filters than one search can hold.",
  [CODES.termsTooLong]: "The text is longer than one search can hold; the end is ignored.",
  [CODES.unsupportedValue]: "That value is not one of the choices.",
  [CODES.noCurrentChat]: "There is no current chat to use here.",
  [CODES.invalidDate]: "That is not a date this search reads.",
  [CODES.outOfRange]: "That date is out of range.",
  [CODES.reversedRange]: "The range ends before it starts.",
  [CODES.duplicateBound]: "That bound is already set; the first one applies.",
  [CODES.duplicateScope]: "Only one chat can be in scope.",
  [CODES.ambiguousPrecision]: "That time is ambiguous; add the time of day.",
});
export function correctionText(code) {
  return has(CORRECTION_TEXT, code) ? CORRECTION_TEXT[code] : "Check the filter.";
}

/* The filter keys in the order their first letters are offered (U-10): where a prefix fits
   more than one key, the earlier one is the completion (f → files:, but fr → from:). */
export const COMPLETION_KEYS = Object.freeze(["files:", "from:", "chats:", "messages:", "notes:",
  "new:", "bookmarks:", "type:", "kind:", "in:", "until:", "people:", "groups:"]);

/* newCommand reads the `new:` command (U-11): the field begins with the key, and the rest is
   the first prompt of a new activity. It is browser-only: the server never sees it as a
   search. Null for any other text. */
export function newCommand(input) {
  const m = /^\s*new:(.*)$/is.exec(String(input ?? ""));
  return m ? { text: m[1].trim() } : null;
}

/* keyCompletion is the ghost text of the word the field ends with (U-10): the first key that
   starts with that word, case-insensitively, for a word at the start of the text or after
   whitespace. Nothing while the word holds a colon or a quote, inside an open double quote,
   or during IME composition. Returns { key, ghost } or null; the ghost is the key's rest. */
export function keyCompletion(text, { composing = false } = {}) {
  if (composing) return null;
  const s = String(text ?? "");
  const word = /\S*$/.exec(s)[0];
  if (!word || /[:"“”]/.test(word)) return null;
  if (insideDoubleQuote(s.slice(0, s.length - word.length))) return null;
  const low = word.toLowerCase();
  const key = COMPLETION_KEYS.find((k) => k.startsWith(low));
  return key ? { key, ghost: key.slice(word.length) } : null;
}

/* insideDoubleQuote: whether the text ends inside a double quote (straight or curly). */
function insideDoubleQuote(t) {
  let open = false;
  for (const ch of t) {
    if (ch === '"') open = !open;
    else if (ch === "“") open = true;
    else if (ch === "”") open = false;
  }
  return open;
}

/* completionKeyAction says what a key does to a suggestion (U-10): Tab takes the chooser's
   highlighted option when the chooser is open, else the ghost; → takes the ghost only at the end
   of the text. Null leaves the key to its normal role (Tab moves focus; → moves the caret). */
export function completionKeyAction(key, { ghost = "", atEnd = false, chooserOpen = false } = {}) {
  if (key === "Tab") {
    if (chooserOpen) return "chooser";
    return ghost ? "ghost" : null;
  }
  if (key === "ArrowRight") return atEnd && ghost ? "ghost" : null;
  return null;
}
