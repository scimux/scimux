/* Red tests for the chat theme module. The module is not written yet, so each
   behavioural test fails on the missing import. Fixtures are synthetic: Ada,
   Ben, Chen, Dana; seats are repeated hex; the server is lab; times are UTC.
   Class hooks the renderer must use: tname, ttag, you, tinitial, c0–c3,
   agent-logo, prompt-row (only when sender starts with "user:"), data-head-seat,
   data-head-initial. A history segment is a sibling seam, not a nested list. */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const ISO = "2026-06-15T09:23:00.000Z";
const UTC = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", timeZone: "UTC" });

async function theme() {
  return import("../js/chat-theme.js");
}

function memoryStorage(initial) {
  const values = new Map(initial || []);
  return {
    getItem: key => values.has(key) ? values.get(key) : null,
    setItem: (key, value) => values.set(key, String(value)),
    removeItem: key => values.delete(key),
  };
}

function themeRoot() {
  const classes = new Set();
  return {
    classList: {
      contains: name => classes.has(name),
      add: name => classes.add(name),
      remove: name => classes.delete(name),
      toggle(name, on) {
        const value = on === undefined ? !classes.has(name) : Boolean(on);
        if (value) classes.add(name); else classes.delete(name);
        return value;
      },
    },
  };
}

function themeSection() {
  const radios = ["bubbles", "compact"].map(value => ({
    type: "radio", value, name: "chat-theme", checked: false, listeners: [],
  }));
  const listeners = [];
  function dispatch(radio) {
    for (const fn of radio.listeners) fn({ target: radio });
    for (const fn of listeners) fn({ target: radio });
  }
  for (const radio of radios) {
    radio.addEventListener = (type, fn) => { if (type === "change") radio.listeners.push(fn); };
    radio.dispatchEvent = () => dispatch(radio);
  }
  return {
    addEventListener(type, fn) { if (type === "change") listeners.push(fn); },
    querySelector(sel) {
      const wantChecked = sel.includes(":checked");
      const value = /value="([^"]+)"/.exec(sel)?.[1];
      return radios.find(radio => (value ? radio.value === value : true) && (!wantChecked || radio.checked)) || null;
    },
    querySelectorAll() { return radios; },
    fire(value) {
      for (const radio of radios) radio.checked = radio.value === value;
      dispatch(radios.find(radio => radio.value === value));
    },
  };
}

function themeEl(className, dataset = {}) {
  const classes = new Set(String(className || "").split(/\s+/).filter(Boolean));
  const node = { dataset: { ...dataset }, children: [], className: [...classes].join(" ") };
  const sync = () => { node.className = [...classes].join(" "); };
  node.classList = {
    contains: name => classes.has(name),
    add(...names) { names.forEach(name => classes.add(name)); sync(); },
    remove(...names) { names.forEach(name => classes.delete(name)); sync(); },
    toggle(name, on) {
      const value = on === undefined ? !classes.has(name) : Boolean(on);
      if (value) classes.add(name); else classes.delete(name);
      sync();
      return value;
    },
  };
  node.matches = sel => sel === ".turn" ? classes.has("turn") : sel === ".bubactions" ? classes.has("bubactions") : false;
  return node;
}

test("normalizeChatTheme accepts only the compact token", async () => {
  const { normalizeChatTheme } = await theme();
  assert.equal(normalizeChatTheme("compact"), "compact");
  assert.equal(normalizeChatTheme("bubbles"), "bubbles");
  for (const value of ["Compact", "dark", "", "compact ", null, undefined, 0]) {
    assert.equal(normalizeChatTheme(value), "bubbles");
  }
});

test("readChatTheme normalizes a working adapter and falls back when storage is unusable", async () => {
  const { readChatTheme, CHAT_THEME_KEY } = await theme();
  const storage = memoryStorage([[CHAT_THEME_KEY, "compact"]]);
  assert.equal(readChatTheme(storage), "compact");
  for (const junk of ["Compact", "dark", "", null]) {
    storage.setItem(CHAT_THEME_KEY, junk);
    assert.equal(readChatTheme(storage), "bubbles", String(junk));
  }
  const throwing = { getItem() { throw new Error("storage"); } };
  assert.equal(readChatTheme(throwing), "bubbles");
  assert.equal(readChatTheme(null), "bubbles");
  assert.equal(readChatTheme(undefined), "bubbles");
  assert.equal(readChatTheme({}), "bubbles");
});

test("writeChatTheme stores the normalized theme and never throws", async () => {
  const { writeChatTheme, readChatTheme, CHAT_THEME_KEY } = await theme();
  const storage = memoryStorage();
  writeChatTheme(storage, "compact");
  assert.equal(storage.getItem(CHAT_THEME_KEY), "compact");
  assert.equal(readChatTheme(storage), "compact");
  writeChatTheme(storage, "dark");
  assert.equal(storage.getItem(CHAT_THEME_KEY), "bubbles");
  writeChatTheme(storage, "Compact");
  assert.equal(storage.getItem(CHAT_THEME_KEY), "bubbles");
  const throwing = { setItem() { throw new Error("storage"); }, getItem() { throw new Error("storage"); } };
  assert.doesNotThrow(() => writeChatTheme(throwing, "compact"));
  assert.doesNotThrow(() => writeChatTheme(null, "compact"));
  assert.doesNotThrow(() => writeChatTheme(undefined, "compact"));
  assert.doesNotThrow(() => writeChatTheme({}, "compact"));
});

test("applyChatTheme toggles theme-compact and returns the normalized theme", async () => {
  const { applyChatTheme } = await theme();
  const root = themeRoot();
  assert.equal(applyChatTheme(root, "compact"), "compact");
  assert.equal(root.classList.contains("theme-compact"), true);
  assert.equal(applyChatTheme(root, "Compact"), "bubbles");
  assert.equal(root.classList.contains("theme-compact"), false);
  assert.equal(applyChatTheme(null, "compact"), "compact");
  assert.equal(applyChatTheme(undefined, "nope"), "bubbles");
});

test("clockText formats a UTC minute and rejects bad input", async () => {
  const { clockText } = await theme();
  assert.equal(clockText(ISO, UTC), "09:23");
  for (const bad of ["", undefined, null, "not a date", "99"]) {
    assert.equal(clockText(bad, UTC), "", String(bad));
  }
});

test("clockText without a formatter still returns a non-empty time", async () => {
  const { clockText } = await theme();
  const text = clockText(ISO);
  assert.equal(typeof text, "string");
  assert.ok(text.length > 0);
  assert.match(text, /\d/);
  assert.equal(clockText(""), "");
});

test("turnHead marks an agent with the harness logo and never as you", async () => {
  const { turnHead } = await theme();
  const logo = '<img class="badge-mono" alt=""><img class="badge-accent" alt="">';
  const head = turnHead({ kind: "agent", mine: true, name: "codex", seat: "a".repeat(64), time: ISO, logoHTML: logo, fmt: UTC });
  assert.equal(head.sender, "agent:codex");
  assert.equal(head.t, Date.parse(ISO));
  assert.equal(head.avatarHTML, `<span class="agent-logo">${logo}</span>`);
  assert.equal(head.headHTML, '<span class="tname">codex</span><span class="ttag">AGENT</span><time>09:23</time>');
  assert.equal((head.headHTML.match(/AGENT/g) || []).length, 1);
  assert.doesNotMatch(head.headHTML, /You|PROMPT/);
  assert.doesNotMatch(head.avatarHTML, /class="you"|class="c[0-3]"/);
  const bare = turnHead({ kind: "agent", name: "codex", time: ISO, fmt: UTC });
  assert.equal(bare.avatarHTML, '<span class="tinitial">C</span>');
  const missing = turnHead({ kind: "agent", time: ISO, fmt: UTC });
  assert.equal(missing.sender, "agent:");
  assert.equal(missing.avatarHTML, '<span class="tinitial">A</span>');
  assert.match(missing.headHTML, /AGENT/);
  assert.doesNotMatch(missing.headHTML, /You/);
});

test("turnHead marks your prompt and a guest's view of that prompt", async () => {
  const { turnHead } = await theme();
  const seat = "a".repeat(64);
  const mine = turnHead({ kind: "user", mine: true, name: "ada", seat, time: ISO, fmt: UTC });
  assert.equal(mine.sender, "user:me");
  assert.equal(mine.t, Date.parse(ISO));
  assert.equal(mine.headHTML, '<span class="tname">You</span><span class="ttag">PROMPT</span><time>09:23</time>');
  assert.equal((mine.headHTML.match(/PROMPT/g) || []).length, 1);
  assert.equal(mine.avatarHTML, `<span class="you" data-head-initial="${seat}">A</span>`);
  assert.doesNotMatch(mine.headHTML, /data-head-seat|AGENT/);
  const unnamed = turnHead({ kind: "user", mine: true, name: "", time: ISO, fmt: UTC });
  assert.equal(unnamed.avatarHTML, '<span class="you">Y</span>');
  assert.equal(unnamed.sender, "user:me");
  const guest = turnHead({ kind: "user", mine: false, name: "Ada", seat, time: ISO, fmt: UTC });
  assert.equal(guest.sender, `user:${seat}`);
  assert.match(guest.headHTML, new RegExp(`<span class="tname" data-head-seat="${seat}">Ada</span>`));
  assert.match(guest.headHTML, /PROMPT/);
  assert.match(guest.avatarHTML, new RegExp(`class="c[0-3]" data-head-initial="${seat}">A</span>`));
  assert.doesNotMatch(guest.headHTML, />You</);
});

test("turnHead leaves a person untagged and keeps your comment distinct from your prompt", async () => {
  const { turnHead } = await theme();
  const seat = "b".repeat(64);
  const mine = turnHead({ kind: "person", mine: true, name: "Ada", seat, time: ISO, fmt: UTC });
  assert.equal(mine.sender, "person:me");
  assert.notEqual(mine.sender, "user:me");
  assert.equal(mine.headHTML, '<span class="tname">You</span><time>09:23</time>');
  assert.doesNotMatch(mine.headHTML, /AGENT|PROMPT/);
  assert.equal(mine.avatarHTML, `<span class="you" data-head-initial="${seat}">A</span>`);
  const other = turnHead({ kind: "person", mine: false, name: "Ben", seat, time: ISO, fmt: UTC });
  assert.equal(other.sender, `person:${seat}`);
  assert.equal(other.headHTML, `<span class="tname" data-head-seat="${seat}">Ben</span><time>09:23</time>`);
  assert.match(other.avatarHTML, new RegExp(`class="c[0-3]" data-head-initial="${seat}">B</span>`));
  assert.doesNotMatch(other.headHTML, /AGENT|PROMPT/);
  const quiet = turnHead({ kind: "person", mine: false });
  assert.equal(quiet.sender, "person:");
  assert.ok(quiet.t == null || Number.isNaN(quiet.t));
  assert.equal(quiet.headHTML, '<span class="tname">Someone</span>');
  assert.equal(quiet.avatarHTML, '<span class="c0">S</span>');
  assert.doesNotMatch(quiet.headHTML, /<time>/);
});

test("turnHead escapes names and seats and keeps a seat colour across a rename", async () => {
  const { turnHead } = await theme();
  const seat = 's"<&';
  const head = turnHead({ kind: "person", mine: false, name: 'A <&"', seat, time: ISO, fmt: UTC });
  assert.equal(head.sender, 'person:s"<&');
  assert.match(head.headHTML, /<span class="tname" data-head-seat="s&quot;&lt;&amp;">A &lt;&amp;&quot;<\/span>/);
  assert.match(head.avatarHTML, /data-head-initial="s&quot;&lt;&amp;">A<\/span>/);
  const marked = turnHead({ kind: "person", mine: false, name: "<Ada", seat: "b".repeat(64), fmt: UTC });
  assert.match(marked.avatarHTML, />&lt;<\/span>/);
  assert.doesNotMatch(marked.avatarHTML, /&amp;lt;|>Ada</);
  const stable = "a".repeat(64);
  const colour = html => html.match(/class="(c[0-3])"/)[1];
  const ada = turnHead({ kind: "person", mine: false, name: "Ada", seat: stable, fmt: UTC });
  const dana = turnHead({ kind: "person", mine: false, name: "Dana", seat: stable, fmt: UTC });
  assert.equal(colour(ada.avatarHTML), colour(dana.avatarHTML));
  const seen = new Set(["a", "b", "c", "d", "e", "f", "0", "1"].map(ch => colour(turnHead({ kind: "person", mine: false, name: "Chen", seat: ch.repeat(64), fmt: UTC }).avatarHTML)));
  assert.ok(seen.size >= 2);
  const missing = turnHead({ kind: "person", mine: false, name: "Ben", fmt: UTC });
  assert.match(missing.avatarHTML, /class="c0"/);
});

test("turnHead places an escaped note after the tag and omits an empty note", async () => {
  const { turnHead } = await theme();
  const seat = "a".repeat(64);
  const noted = turnHead({ kind: "user", mine: false, name: "Ada", seat, time: ISO, fmt: UTC, note: 'a <&">' });
  assert.equal(noted.headHTML, `<span class="tname" data-head-seat="${seat}">Ada</span><span class="ttag">PROMPT</span><span class="tnote">a &lt;&amp;&quot;&gt;</span><time>09:23</time>`);
  const agent = turnHead({ kind: "agent", name: "codex", time: ISO, fmt: UTC, note: "kept" });
  assert.equal(agent.headHTML, '<span class="tname">codex</span><span class="ttag">AGENT</span><span class="tnote">kept</span><time>09:23</time>');
  const blank = turnHead({ kind: "user", mine: true, name: "Ada", time: ISO, fmt: UTC, note: "" });
  assert.equal(blank.headHTML, '<span class="tname">You</span><span class="ttag">PROMPT</span><time>09:23</time>');
  assert.doesNotMatch(blank.headHTML, /tnote/);
});

test("turnHead with no argument is an unnamed person", async () => {
  const { turnHead } = await theme();
  const head = turnHead();
  assert.equal(head.sender, "person:");
  assert.equal(head.headHTML, '<span class="tname">Someone</span>');
  assert.equal(head.avatarHTML, '<span class="c0">S</span>');
  assert.ok(head.t == null || Number.isNaN(head.t));
  assert.doesNotMatch(head.headHTML, /tnote|<time>/);
});

test("runFlags groups the same sender across at most five minutes", async () => {
  const { runFlags, RUN_GAP_MS } = await theme();
  assert.equal(RUN_GAP_MS, 5 * 60 * 1000);
  const t0 = Date.parse(ISO);
  assert.deepEqual(runFlags([
    { sender: "person:me", t: t0 },
    { sender: "person:me", t: t0 + 60 * 1000 },
  ]), [false, true]);
  assert.equal(runFlags([{ sender: "agent:codex", t: t0 }, { sender: "agent:codex", t: t0 + RUN_GAP_MS }])[1], true);
  assert.equal(runFlags([{ sender: "agent:codex", t: t0 }, { sender: "agent:codex", t: t0 + RUN_GAP_MS + 1 }])[1], false);
  assert.equal(runFlags([{ sender: "user:me", t: t0 }, { sender: "person:me", t: t0 + 1 }])[1], false);
  assert.equal(runFlags([{ sender: "person:me", t: t0 }, { sender: "person:me", t: t0 + 1, breakBefore: true }])[1], false);
  assert.equal(runFlags([{ sender: "person:me", t: t0 }, { sender: "person:me", t: null }])[1], false);
  assert.equal(runFlags([{ sender: "person:me", t: Number.NaN }, { sender: "person:me", t: t0 + 1 }])[1], false);
  assert.deepEqual(runFlags([
    { sender: "person:me", t: t0 },
    { sender: "person:me" },
    { sender: "person:me", t: t0 + 1000 },
  ]), [false, false, false]);
  assert.deepEqual(runFlags([{ sender: "person:me", t: t0 }]), [false]);
  assert.equal(runFlags([{ sender: "person:me", t: t0 + 1000 }, { sender: "person:me", t: t0 }])[1], false);
});

test("markRuns is idempotent and regroups after an append or an earlier prepend", async () => {
  const { markRuns, RUN_GAP_MS } = await theme();
  const t0 = Date.parse(ISO);
  const first = themeEl("turn", { sender: "person:ben", t: String(t0) });
  const second = themeEl("turn", { sender: "person:ben", t: String(t0 + RUN_GAP_MS) });
  const box = { children: [first, second] };
  first.classList.add("cont");
  assert.equal(markRuns(box), undefined);
  assert.equal(first.classList.contains("cont"), false);
  assert.equal(second.classList.contains("cont"), true);
  const over = themeEl("turn", { sender: "person:ben", t: String(t0 + RUN_GAP_MS + 1) });
  markRuns({ children: [themeEl("turn", { sender: "person:ben", t: String(t0) }), over] });
  assert.equal(over.classList.contains("cont"), false);
  const before = [first.className, second.className];
  markRuns(box);
  assert.deepEqual([first.className, second.className], before);
  const third = themeEl("turn", { sender: "person:ben", t: String(t0 + RUN_GAP_MS + 60 * 1000) });
  box.children.push(third);
  markRuns(box);
  assert.equal(third.classList.contains("cont"), true);
  const earlier = themeEl("turn", { sender: "person:ben", t: String(t0 - 60 * 1000) });
  box.children.unshift(earlier);
  markRuns(box);
  assert.equal(earlier.classList.contains("cont"), false);
  assert.equal(first.classList.contains("cont"), true);
  assert.equal(second.classList.contains("cont"), true);
  assert.equal(third.classList.contains("cont"), true);
});

test("markRuns breaks on a seam, a sender-less turn, or a nested wrapper, and not on an action row", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  function turn(sender, t) { return themeEl("turn", sender ? { sender, t: String(t) } : { t: String(t) }); }
  function run(middle) {
    const a = turn("person:ben", t0);
    const b = turn("person:ben", t0 + 1000);
    const box = { children: [a, middle, b] };
    markRuns(box);
    return b.classList.contains("cont");
  }
  assert.equal(run(themeEl("chatseam")), false);
  assert.equal(run(themeEl("previewtrunc")), false);
  assert.equal(run(themeEl("turn")), false);
  assert.equal(run(themeEl("bubactions")), true);
  const inner = turn("person:ada", t0 + 1000);
  inner.classList.add("cont");
  const wrap = themeEl("history");
  wrap.children.push(inner);
  const next = turn("person:ben", t0 + 2000);
  const box = { children: [turn("person:ben", t0), wrap, next] };
  markRuns(box);
  assert.equal(inner.classList.contains("cont"), true, "a nested turn is not an item");
  assert.equal(next.classList.contains("cont"), false);
});

test("themeMenuState checks the saved theme and describes both choices", async () => {
  const { themeMenuState, CHAT_THEMES } = await theme();
  assert.deepEqual(CHAT_THEMES, ["bubbles", "compact"]);
  const bubbles = "Your prompts on the right, replies on the left.";
  const compact = "Every message left-aligned in rows, with name and time. More messages fit on screen.";
  assert.deepEqual(themeMenuState("bubbles"), [
    { value: "bubbles", label: "Bubbles", note: bubbles, checked: true },
    { value: "compact", label: "Compact", note: compact, checked: false },
  ]);
  assert.equal(themeMenuState("compact")[1].checked, true);
  assert.equal(themeMenuState("compact")[0].checked, false);
  for (const junk of ["Compact", "dark", "", null]) {
    const state = themeMenuState(junk);
    assert.equal(state[0].checked, true, String(junk));
    assert.equal(state[1].checked, false, String(junk));
  }
});

test("bindThemeMenu reads storage, writes a change, and still applies a class when storage throws", async () => {
  const { bindThemeMenu, CHAT_THEME_KEY } = await theme();
  const stored = { value: "compact" };
  const writes = [];
  const storage = {
    getItem(key) { if (key !== CHAT_THEME_KEY) return null; return stored.value; },
    setItem(key, value) { writes.push([key, value]); stored.value = value; },
  };
  const root = themeRoot();
  const seen = [];
  const section = themeSection();
  bindThemeMenu(section, { storage, root, onChange: themeName => seen.push(themeName) });
  assert.equal(section.querySelector('input[value="compact"]').checked, true);
  assert.equal(section.querySelector("input:checked").value, "compact");
  assert.equal(root.classList.contains("theme-compact"), true);
  section.fire("bubbles");
  assert.deepEqual(writes, [[CHAT_THEME_KEY, "bubbles"]]);
  assert.equal(root.classList.contains("theme-compact"), false);
  assert.deepEqual(seen, ["bubbles"]);
  const junk = themeSection();
  const junkRoot = themeRoot();
  bindThemeMenu(junk, { storage: memoryStorage([[CHAT_THEME_KEY, "dark"]]), root: junkRoot, onChange() {} });
  assert.equal(junk.querySelector('input[value="bubbles"]').checked, true);
  assert.equal(junkRoot.classList.contains("theme-compact"), false);
  const throwing = {
    getItem() { throw new Error("storage"); },
    setItem() { throw new Error("storage"); },
  };
  const thrown = [];
  const throwRoot = themeRoot();
  const throwSection = themeSection();
  assert.doesNotThrow(() => bindThemeMenu(throwSection, { storage: throwing, root: throwRoot, onChange: themeName => thrown.push(themeName) }));
  assert.equal(throwRoot.classList.contains("theme-compact"), false);
  assert.doesNotThrow(() => throwSection.fire("compact"));
  assert.deepEqual(thrown, ["compact"]);
  assert.equal(throwRoot.classList.contains("theme-compact"), true);
  assert.doesNotThrow(() => bindThemeMenu(themeSection(), { storage: memoryStorage(), root: themeRoot() }));
});

test("bindThemeMenu with no options applies Bubbles", async () => {
  const { bindThemeMenu } = await theme();
  const section = themeSection();
  assert.doesNotThrow(() => bindThemeMenu(section));
  assert.equal(section.querySelector('input[value="bubbles"]').checked, true);
  assert.equal(section.querySelector("input:checked").value, "bubbles");
  assert.equal(section.querySelector('input[value="compact"]').checked, false);
});

test("selfNameFrom keeps the first non-blank sharing name", async () => {
  const { selfNameFrom } = await theme();
  assert.equal(selfNameFrom({ servers: [] }), "");
  assert.equal(selfNameFrom({ servers: [{ seat_name: "" }, { seat_name: "   " }] }), "");
  assert.equal(selfNameFrom({ servers: [{ seat_name: "  " }, { seat_name: " Dana " }, { seat_name: "Ada" }] }), "Dana");
  for (const junk of [null, undefined, 0, "nope", {}, { servers: null }, { servers: "nope" }]) {
    assert.equal(selfNameFrom(junk), "", String(junk));
  }
  assert.equal(selfNameFrom({ servers: [{ seat_name: 1 }, { seat_name: " Ben " }] }), "Ben");
});

test("the menu places THEMES before preferences", () => {
  const html = readFileSync(new URL("../index.html", import.meta.url), "utf8");
  const genies = html.indexOf('id="m_genies"');
  const themes = html.indexOf('id="m_themes"');
  const prefs = html.indexOf('id="m_attachment_settings"');
  assert.notEqual(themes, -1, "menu is missing #m_themes");
  assert.ok(themes > genies && themes < prefs, "#m_themes belongs after GENIES and before PREFERENCES");
  const slice = html.slice(html.lastIndexOf("<details", themes), prefs);
  assert.match(slice, /<details class="sect menu-section" id="m_themes">/);
  assert.match(slice, /<summary>THEMES<\/summary>/);
  assert.match(slice, /How chats look on this device\. The Activities list stays the same\./);
  assert.match(slice, /role="radiogroup"/);
  assert.match(slice, /name="chat-theme"/);
  assert.match(slice, /value="bubbles"/);
  assert.match(slice, /value="compact"/);
  assert.match(slice, />Bubbles</);
  assert.match(slice, /Your prompts on the right, replies on the left\./);
  assert.match(slice, />Compact</);
  assert.match(slice, /Every message left-aligned in rows, with name and time\. More messages fit on screen\./);
  assert.match(slice, /<input type="radio" name="chat-theme" value="bubbles" aria-describedby="chat-theme-bubbles">/);
  assert.match(slice, /<p class="hnote" id="chat-theme-bubbles">Your prompts on the right, replies on the left\.<\/p>/);
  assert.match(slice, /<input type="radio" name="chat-theme" value="compact" aria-describedby="chat-theme-compact">/);
  assert.match(slice, /<p class="hnote" id="chat-theme-compact">Every message left-aligned in rows, with name and time\. More messages fit on screen\.<\/p>/);
});

test("compact chrome is not selectable, the note is quiet, and the theme label owns the pointer", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  const section = css.slice(css.indexOf("/* ---------- chat theme: compact ---------- */"));
  assert.ok(section.length > 0, "compact section");
  assert.match(section, /\.tav\s*,\s*\.thead\s*\{[^}]*-webkit-user-select:\s*none/);
  assert.match(section, /\.tav\s*,\s*\.thead\s*\{[^}]*[^-]user-select:\s*none/);
  assert.match(section, /\.theme-compact \.tnote\s*\{[^}]*color:\s*var\(--dim\)/);
  assert.match(section, /\.theme-compact \.turn\.cont:hover \.tnote[^{]*\{[^}]*display:\s*none/);
  const sheets = readFileSync(new URL("../css/sheets.css", import.meta.url), "utf8");
  const share = sheets.match(/#sharesheet label\s*\{[^}]*\}/);
  assert.ok(share, "#sharesheet label keeps its own rule");
  assert.equal(share[0], "#sharesheet label { min-height: 44px; display: flex; align-items: center; gap: 8px; }");
  assert.doesNotMatch(share[0], /cursor/);
  assert.match(sheets, /#m_themes label\s*\{[^}]*cursor:\s*pointer/);
});

/* Speaker shading (D9). markRuns adds the classes; Compact CSS paints them.
   spk      — this child is a speaker turn (a turn with data-sender)
   spk-on   — the shaded parity. A fresh container shades the first block.
   spk-first, spk-last — edges of one same-speaker block. A one-turn block has both.
   A block is a maximal run of one data-sender. Only .bubactions may sit inside it.
   A seam, card, notice, fold row, preview line, or sender-less turn ends the block
   and does not flip or reset the shade. A speaker change flips the shade and starts
   a block. A gap over five minutes does not: the later row is still not .cont.
   The shade alternates along the transcript. It is not a colour stored per name.
   Stable key, first match that is present (the string "0" counts as present):
     data-uid + data-segment + data-record   own chat; an empty uid is one value
     data-gkey + data-cseq                    room, direct chat, people comment
     data-seq                                 shared mirror entry
     data-sender + data-t                     the echo, and every other speaker turn
   data-anchor, data-i, and data-bk are not the key. Memory is per container and
   covers only turns still in it. The first remembered turn in DOM order is the
   only anchor. Every other turn is shaded from that anchor by the speaker rule,
   forward and backward. A later remembered shade is not kept. An empty pass
   keeps no turns, so the next pass starts with the first block shaded. A chat
   switch clears #msgs and runs that empty pass. Two passes on the same children
   leave the same classes. */

function ownTurn(sender, t, segment, record, className = "turn") {
  return themeEl(className, { sender, t: String(t), segment: String(segment), record: String(record) });
}

function mirrorTurn(sender, t, seq) {
  return themeEl("turn", { sender, t: String(t), seq: String(seq) });
}

function roomTurn(sender, t, cseq, gkey, anchor = 0) {
  return themeEl("turn", { sender, t: String(t), cseq: String(cseq), gkey, anchor: String(anchor) });
}

function looseTurn(sender, t, extra = {}) {
  return themeEl("turn", { sender, t: String(t), ...extra });
}

function reborn(node) {
  const structural = node.className.split(/\s+/).filter(name => name && name !== "cont" && !name.startsWith("spk"));
  const dataset = {};
  for (const [key, value] of Object.entries(node.dataset)) {
    if (value !== undefined) dataset[key] = value;
  }
  return themeEl(structural.join(" "), dataset);
}

function paint(node) {
  return {
    spk: node.classList.contains("spk"),
    on: node.classList.contains("spk-on"),
    first: node.classList.contains("spk-first"),
    last: node.classList.contains("spk-last"),
    cont: node.classList.contains("cont"),
  };
}

function assertOn(node, msg) {
  assert.equal(node.classList.contains("spk"), true, msg);
  assert.equal(node.classList.contains("spk-on"), true, msg);
}

function assertOff(node, msg) {
  assert.equal(node.classList.contains("spk"), true, msg);
  assert.equal(node.classList.contains("spk-on"), false, msg);
}

function assertEdges(node, first, last, msg) {
  assert.equal(node.classList.contains("spk-first"), first, msg);
  assert.equal(node.classList.contains("spk-last"), last, msg);
}

function assertNone(node, msg) {
  for (const name of ["spk", "spk-on", "spk-first", "spk-last"]) {
    assert.equal(node.classList.contains(name), false, msg);
  }
}

/* Consecutive speaker turns flip shade if and only if data-sender changes. */
function assertSpeakerRule(container, msg) {
  const turns = [];
  for (const node of container.children) {
    if (node.classList && node.classList.contains("spk")) turns.push(node);
  }
  for (let i = 1; i < turns.length; i++) {
    const changed = turns[i].dataset.sender !== turns[i - 1].dataset.sender;
    const flip = turns[i].classList.contains("spk-on") !== turns[i - 1].classList.contains("spk-on");
    assert.equal(flip, changed, msg);
  }
}

test("speaker shade flips when the speaker changes and holds across five minutes", async () => {
  const { markRuns, RUN_GAP_MS } = await theme();
  const t0 = Date.parse(ISO);
  const ada = ownTurn("person:ada", t0, 1, 0);
  const adaExact = ownTurn("person:ada", t0 + RUN_GAP_MS, 1, 1);
  const exact = { children: [ada, adaExact] };
  markRuns(exact);
  assertOn(ada, "the first block is shaded");
  assertOn(adaExact, "five minutes still the same speaker, so the shade holds");
  assert.equal(adaExact.classList.contains("cont"), true, "exactly five minutes still continues the header");
  assertEdges(ada, true, false, "the earlier row opens the block");
  assertEdges(adaExact, false, true, "the later row closes the same block");

  const adaOver = ownTurn("person:ada", t0, 2, 0);
  const adaLate = ownTurn("person:ada", t0 + RUN_GAP_MS + 1, 2, 1);
  const over = { children: [adaOver, adaLate] };
  markRuns(over);
  assertOn(adaOver, "the block stays shaded");
  assertOn(adaLate, "a gap over five minutes does not flip the shade");
  assert.equal(adaLate.classList.contains("cont"), false, "a gap over five minutes still repeats the header");
  assertEdges(adaOver, true, false, "the long gap stays inside the block");
  assertEdges(adaLate, false, true, "the long gap stays inside the block");

  const ben = ownTurn("person:ben", t0 + 1000, 3, 1);
  const chen = ownTurn("person:chen", t0 + 2000, 3, 2);
  const adaAgain = ownTurn("person:ada", t0 + 3000, 3, 3);
  const run = { children: [ownTurn("person:ada", t0, 3, 0), ben, chen, adaAgain] };
  markRuns(run);
  assertOn(run.children[0], "ada opens shaded");
  assertOff(ben, "ben flips");
  assertOn(chen, "chen flips again");
  assertOff(adaAgain, "ada's second block follows the alternation, not ada's first shade");
});

test("speaker shade holds across seams, cards, action rows, and sender-less turns", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  function pair(middle, sender = "person:ada") {
    const first = ownTurn(sender, t0, 1, 0);
    const second = ownTurn(sender, t0 + 1000, 1, 1);
    markRuns({ children: [first, middle, second] });
    return { first, second };
  }
  for (const name of ["chatseam", "chatnotice", "foldrow", "decision-row", "previewtrunc", "pending", "peekblock", "sharing-notice"]) {
    const middle = themeEl(name, { seq: "1" });
    const { first, second } = pair(middle);
    assertOn(first, name + " leaves the shade in place");
    assertOn(second, "the same speaker after a " + name + " keeps the shade");
    assertEdges(first, true, true, name + " ends the block");
    assertEdges(second, true, true, name + " starts a new block");
    assertNone(middle, name + " is not a speaker row");
  }
  const actions = themeEl("bubactions");
  const grouped = pair(actions);
  assertOn(grouped.first, "an action row is inside the block");
  assertOn(grouped.second, "the same speaker keeps the shade across an action row");
  assert.equal(grouped.second.classList.contains("cont"), true, "an action row still continues the header");
  assertEdges(grouped.first, true, false, "the action row does not end the block");
  assertEdges(grouped.second, false, true, "the action row does not start a block");
  assertNone(actions, "an action row is not shaded");

  const quiet = themeEl("turn", { t: String(t0 + 500) });
  const held = pair(quiet);
  assertOn(held.first, "a sender-less turn does not reset the shade");
  assertOn(held.second, "the same speaker after a sender-less turn keeps the shade");
  assertEdges(held.first, true, true, "a sender-less turn ends the block");
  assertEdges(held.second, true, true, "a sender-less turn starts a new block");
  assertNone(quiet, "a sender-less turn is not shaded");

  const ada = ownTurn("person:ada", t0, 4, 0);
  const ben = ownTurn("person:ben", t0 + 1000, 4, 1);
  const seam = themeEl("chatseam");
  markRuns({ children: [ada, seam, ben] });
  assertOn(ada, "ada is shaded");
  assertOff(ben, "the seam does not reset ben to the first-block shade");
  assertNone(seam, "the seam is not shaded");

  const inner = ownTurn("person:ada", t0 + 1000, 5, 1);
  inner.classList.add("spk", "spk-on");
  const wrap = themeEl("history");
  wrap.children.push(inner);
  const outer = ownTurn("person:ben", t0 + 2000, 5, 2);
  markRuns({ children: [ownTurn("person:ada", t0, 5, 0), wrap, outer] });
  assert.equal(inner.classList.contains("spk-on"), true, "a nested turn is not repainted");
  assert.equal(inner.classList.contains("spk-first"), false, "a nested turn is not a block edge");
  assertOff(outer, "the wrapper does not become the previous speaker");
});

test("a speaker block marks its first and last turn, and one turn has both", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const only = ownTurn("person:ada", t0, 1, 0);
  markRuns({ children: [only] });
  assertOn(only, "a single turn is the shaded block");
  assertEdges(only, true, true, "a single turn is both edges");

  const rows = [0, 1, 2].map(record => ownTurn("person:ada", t0 + record * 1000, 2, record));
  markRuns({ children: rows });
  assertOn(rows[0], "the run is shaded");
  assertOn(rows[1], "the middle row is shaded");
  assertOn(rows[2], "the last row is shaded");
  assertEdges(rows[0], true, false, "the first row");
  assertEdges(rows[1], false, false, "the middle row");
  assertEdges(rows[2], false, true, "the last row");

  const ben = ownTurn("person:ben", t0 + 5000, 3, 0);
  markRuns({ children: [ownTurn("person:ada", t0, 3, 1), ben] });
  assertEdges(ben, true, true, "a speaker change is its own block");
  assertOff(ben, "the new block is the other parity");
});

test("prepending older turns keeps shades and colours the new turns outward", async () => {
  const { markRuns: paint } = await theme();
  const markRuns = container => { paint(container); assertSpeakerRule(container, "the speaker rule holds"); };
  const t0 = Date.parse(ISO);
  const ada = ownTurn("person:ada", t0, 1, 0);
  const ben = ownTurn("person:ben", t0 + 1000, 2, 0);
  const box = { children: [ada, ben] };
  markRuns(box);
  assertOn(ada, "ada starts shaded");
  assertOff(ben, "ben starts unshaded");

  const older = ownTurn("person:ada", t0 - 1000, 1, 1);
  box.children.unshift(older);
  markRuns(box);
  assertOn(older, "an older row of the shaded speaker is shaded");
  assertOn(ada, "ada's shade does not move");
  assertOff(ben, "ben's shade does not move");
  assertEdges(older, true, false, "the older row opens the block");
  assertEdges(ada, false, true, "ada is no longer the first row");
  assertEdges(ben, true, true, "ben's block is untouched");

  const chen = ownTurn("person:chen", t0 - 2000, 0, 0);
  box.children.unshift(chen);
  markRuns(box);
  assertOff(chen, "an older row of a new speaker is the other parity");
  assertOn(older, "the shaded anchor stays shaded");
  assertOn(ada, "ada stays shaded");
  assertOff(ben, "ben stays unshaded");
  assertEdges(chen, true, true, "chen is his own block");

  const dana = ownTurn("person:dana", t0 - 3000, 3, 0);
  box.children.unshift(dana);
  markRuns(box);
  assertOn(dana, "an older row above an unshaded anchor is shaded");
  assertOff(chen, "the unshaded anchor stays unshaded");
  assertOn(older, "older ada stays shaded");
  assertOn(ada, "ada stays shaded");
  assertOff(ben, "ben stays unshaded");

  const other = { children: [ownTurn("person:chen", t0, 0, 0)] };
  markRuns(other);
  assertOn(other.children[0], "a new container starts its own alternation");
});

test("appending a turn keeps shades and colours the new turn outward", async () => {
  const { markRuns: paint } = await theme();
  const markRuns = container => { paint(container); assertSpeakerRule(container, "the speaker rule holds"); };
  const t0 = Date.parse(ISO);
  const chen = ownTurn("person:chen", t0 - 2000, 0, 0);
  const ada = ownTurn("person:ada", t0, 1, 0);
  const ben = ownTurn("person:ben", t0 + 1000, 2, 0);
  const box = { children: [ada, ben] };
  markRuns(box);
  box.children.unshift(chen);
  markRuns(box);
  assertOff(chen, "the disturbed top stays unshaded");
  assertOn(ada, "ada stays shaded");
  assertOff(ben, "ben stays unshaded");

  const benAgain = ownTurn("person:ben", t0 + 2000, 2, 1);
  box.children.push(benAgain);
  markRuns(box);
  assertOff(chen, "append leaves the top shade");
  assertOn(ada, "append leaves ada's shade");
  assertOff(ben, "ben stays unshaded");
  assertOff(benAgain, "the same speaker continues unshaded");
  assertEdges(ben, true, false, "ben opens the block once the run grows");
  assertEdges(benAgain, false, true, "the appended row closes it");
  assertEdges(chen, true, true, "chen's block stays put");
  assertEdges(ada, true, true, "ada's block stays put");

  const dana = ownTurn("person:dana", t0 + 3000, 3, 0);
  box.children.push(dana);
  markRuns(box);
  assertOn(dana, "a new speaker after an unshaded row is shaded");
  assertOff(ben, "ben stays unshaded");
  assertOff(benAgain, "the continued row stays unshaded");
  assertOff(chen, "chen stays unshaded");
  assertOn(ada, "ada stays shaded");
  assertEdges(dana, true, true, "dana is her own block");
});

test("a re-render with the same turn keys keeps shades", async () => {
  const { markRuns: paint } = await theme();
  const markRuns = container => { paint(container); assertSpeakerRule(container, "the speaker rule holds"); };
  const t0 = Date.parse(ISO);
  const chen = ownTurn("person:chen", t0 - 2000, 0, 0);
  const ada = ownTurn("person:ada", t0, 0, 1);
  const ben = ownTurn("person:ben", t0 + 1000, 1, 0);
  chen.dataset.i = "0";
  ada.dataset.i = "1";
  ben.dataset.i = "2";
  chen.dataset.bk = "i:0";
  ada.dataset.bk = "i:1";
  ben.dataset.bk = "i:2";
  const box = { children: [ada, ben] };
  markRuns(box);
  box.children.unshift(chen);
  markRuns(box);
  assertOff(chen, "chen is the unshaded top");
  assertOn(ada, "ada is shaded");
  assertOff(ben, "ben is unshaded");

  const copy = box.children.map(reborn);
  copy.forEach((node, index) => {
    node.dataset.t = String(t0 + 10000 + index);
    node.dataset.i = String(20 + index);
    node.dataset.bk = "i:" + (20 + index);
  });
  box.children = copy;
  markRuns(box);
  assertOff(copy[0], "segment 0 record 0 keeps chen's shade on new nodes");
  assertOn(copy[1], "ada's shade survives a new timestamp");
  assertOff(copy[2], "ben's shade survives a new data-i");
  const once = copy.map(paint);
  markRuns(box);
  assert.deepEqual(copy.map(paint), once, "the remembered pass is idempotent");

  const alone = reborn(copy[0]);
  alone.dataset.t = String(t0 + 40000);
  box.children = [alone];
  markRuns(box);
  assertOff(alone, "the only remaining turn keeps the shade it already had");
});

test("replacing the echo with the final row keeps the shade", async () => {
  const { markRuns: paint } = await theme();
  const markRuns = container => { paint(container); assertSpeakerRule(container, "the speaker rule holds"); };
  const t0 = Date.parse(ISO);
  const agent = ownTurn("agent:codex", t0, 0, 1);
  const echo = themeEl("turn user echo prompt-row", { sender: "user:me", t: String(t0 + 1000) });
  const box = { children: [agent, echo] };
  markRuns(box);
  assertOn(agent, "the agent block is shaded");
  assertOff(echo, "your echo is the other parity");

  const older = ownTurn("user:me", t0 - 5000, 0, 2);
  box.children.unshift(older);
  markRuns(box);
  assertOff(older, "the older prompt is coloured outward");
  assertOn(agent, "the agent shade stays");
  assertOff(echo, "the echo shade stays");

  const copy = box.children.map(reborn);
  box.children = copy;
  markRuns(box);
  assertOff(copy[0], "the older prompt survives the rebuild");
  assertOn(copy[1], "the agent survives the rebuild");
  assertOff(copy[2], "the echo's sender and time keep its shade");
  assert.equal(copy[2].className.includes("echo"), true, "the rebuilt row is still the echo");

  const finalRow = ownTurn("user:me", t0 + 8000, 0, 9, "turn user prompt-row");
  box.children.splice(2, 1, finalRow);
  markRuns(box);
  assertOff(copy[0], "the older prompt is unchanged");
  assertOn(copy[1], "the agent is unchanged");
  assertOff(finalRow, "the final row keeps the echo's shade");
  assert.equal(finalRow.className.includes("echo"), false, "the final row is not an echo");
  assertEdges(finalRow, true, true, "the final row is its own block");
  const once = box.children.map(paint);
  markRuns(box);
  assert.deepEqual(box.children.map(paint), once, "a second pass keeps the final shade");
});

test("guest and room turns keep shades under their own keys", async () => {
  const { markRuns: paint } = await theme();
  const markRuns = container => { paint(container); assertSpeakerRule(container, "the speaker rule holds"); };
  const t0 = Date.parse(ISO);
  const ada = mirrorTurn("user:" + "a".repeat(64), t0, 1);
  const ben = roomTurn("person:" + "b".repeat(64), t0, 1, "lab/ada/seminar/g1", 1);
  const box = { children: [ada, ben] };
  markRuns(box);
  assertOn(ada, "the shared mirror row starts shaded");
  assertOff(ben, "the room comment is the other parity");

  const agent = mirrorTurn("agent:codex", t0 - 1000, 2);
  box.children.unshift(agent);
  markRuns(box);
  assertOff(agent, "the older mirror row is coloured outward");
  assertOn(ada, "the mirror shade stays");
  assertOff(ben, "the room shade stays");

  const dana = roomTurn("person:" + "d".repeat(64), t0 + 1000, 1, "lab/ada/direct/g1", 1);
  box.children.push(dana);
  markRuns(box);
  assertOn(dana, "a second room with the same comment number takes its own shade");
  assertOff(ben, "the first room comment does not share the other room's key");

  const copy = box.children.map(reborn);
  copy.forEach((node, index) => {
    node.dataset.t = String(t0 + 20000 + index);
    if (node.dataset.anchor !== undefined) node.dataset.anchor = "9";
  });
  box.children = copy;
  markRuns(box);
  assertOff(copy[0], "data-seq keeps the mirror shade");
  assertOn(copy[1], "data-seq keeps the owner's prompt shade");
  assertOff(copy[2], "data-gkey and data-cseq keep the room shade");
  assertOn(copy[3], "the direct chat does not collide with the room comment");
  const once = copy.map(paint);
  markRuns(box);
  assert.deepEqual(copy.map(paint), once, "the guest pass is idempotent");
});

test("a fresh container shades the first block and a second pass changes nothing", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const ada = ownTurn("person:ada", t0, 1, 0);
  const adaNext = ownTurn("person:ada", t0 + 1000, 1, 1);
  const ben = ownTurn("person:ben", t0 + 2000, 1, 2);
  const box = { children: [ada, adaNext, ben] };
  assert.equal(markRuns(box), undefined);
  assertOn(ada, "the first speaker block is shaded");
  assertOn(adaNext, "the rest of the first block is shaded");
  assertOff(ben, "the next speaker is unshaded");
  assertEdges(ada, true, false, "ada opens the block");
  assertEdges(adaNext, false, true, "the second ada closes it");
  assertEdges(ben, true, true, "ben is a one-turn block");
  const once = box.children.map(paint);
  markRuns(box);
  assert.deepEqual(box.children.map(paint), once, "two passes equal one pass");
  assert.doesNotThrow(() => markRuns({ children: [] }));
  assert.doesNotThrow(() => markRuns({ children: [themeEl("chatseam"), themeEl("bubactions")] }));

  const cleared = { children: [ownTurn("person:ada", t0, 0, 0)] };
  markRuns(cleared);
  cleared.children = [ownTurn("agent:codex", t0 + 5000, 4, 4)];
  markRuns(cleared);
  assertOn(cleared.children[0], "with no remembered turn left, the first block is shaded again");
});

test("an agent with the same time does not take your shade", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const mine = looseTurn("user:me", t0, { i: "1", bk: "i:1" });
  const agent = looseTurn("agent:codex", t0, { i: "2", bk: "i:2" });
  const box = { children: [mine, agent] };
  markRuns(box);
  assertOn(mine, "your row is shaded");
  assertOff(agent, "the agent at that same time starts unshaded");

  const ben = looseTurn("person:ben", t0 - 1000, { i: "0", bk: "i:0" });
  box.children.unshift(ben);
  markRuns(box);
  assertOff(ben, "the older person is coloured outward");
  assertOn(mine, "your shade stays");
  assertOff(agent, "the agent does not gain your shade");

  const copy = box.children.map(reborn);
  copy.forEach((node, index) => {
    node.dataset.i = String(30 + index);
    node.dataset.bk = "i:" + (30 + index);
  });
  box.children = copy;
  markRuns(box);
  assertOff(copy[0], "ben's shade is remembered");
  assertOn(copy[1], "your shade is not stored under the time alone");
  assertOff(copy[2], "the agent keeps the unshaded parity");
  assert.notEqual(copy[1].classList.contains("spk-on"), copy[2].classList.contains("spk-on"), "the two rows do not share a shade");
});

test("a turn inserted between remembered turns takes its shade from the speaker rule", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const me = ownTurn("user:me", t0, 0, 1);
  const codex = ownTurn("agent:codex", t0 + 2000, 0, 2);
  const box = { children: [me, codex] };
  markRuns(box);
  assertOn(me, "you start shaded");
  assertOff(codex, "codex starts unshaded");
  assertSpeakerRule(box, "the first pass follows the speaker");

  const ben = roomTurn("person:ben", t0 + 1000, 5, "lab/ada/seminar/g1", 1);
  box.children.splice(1, 0, ben);
  markRuns(box);
  assertOn(me, "the first remembered turn stays the anchor");
  assertOff(ben, "ben flips from you");
  assertOn(codex, "codex flips from ben instead of keeping the shade it had");
  assertSpeakerRule(box, "the inserted pass follows the speaker");
  assertEdges(ben, true, true, "ben is his own block");
  assertEdges(me, true, true, "you stay a one-turn block");
  assertEdges(codex, true, true, "codex stays a one-turn block");
});

test("remembered keys from another transcript in the same box follow the speaker rule", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const box = { children: [
    ownTurn("user:me", t0, 0, 1),
    ownTurn("agent:codex", t0 + 1000, 0, 2),
    ownTurn("user:me", t0 + 2000, 0, 3),
  ] };
  markRuns(box);
  assertSpeakerRule(box, "the first transcript follows the speaker");

  box.children = [
    ownTurn("user:me", t0, 0, 1),
    ownTurn("user:me", t0 + 1000, 0, 2),
    ownTurn("agent:codex", t0 + 2000, 0, 3),
  ];
  markRuns(box);
  assertOn(box.children[0], "the first block is shaded");
  assertOn(box.children[1], "the same speaker stays shaded");
  assertOff(box.children[2], "codex flips");
  assertSpeakerRule(box, "the second transcript follows the speaker");
});

test("a different log in the same box starts with the first block shaded", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const ada = ownTurn("person:ada", t0, 0, 0);
  const mine = ownTurn("user:me", t0 + 1000, 0, 1);
  ada.dataset.uid = "log-a";
  mine.dataset.uid = "log-a";
  const box = { children: [ada, mine] };
  markRuns(box);
  assertOn(ada, "ada is shaded");
  assertOff(mine, "you are unshaded");

  const kept = box.children.map(reborn);
  box.children = kept;
  markRuns(box);
  assertOff(kept[1], "the same log keeps your shade on new nodes");
  assertSpeakerRule(box, "the same log follows the speaker");

  const me = ownTurn("user:me", t0, 0, 1);
  const codex = ownTurn("agent:codex", t0 + 1000, 0, 2);
  me.dataset.uid = "log-b";
  codex.dataset.uid = "log-b";
  box.children = [me, codex];
  markRuns(box);
  assertOn(me, "the other log shades its first block");
  assertOff(codex, "codex is the other parity");
  assertSpeakerRule(box, "the other log follows the speaker");
});

test("clearing the box drops shade memory and the next chat starts shaded", async () => {
  const { markRuns } = await theme();
  const t0 = Date.parse(ISO);
  const first = mirrorTurn("user:me", t0, 1);
  const agent = mirrorTurn("agent:codex", t0 + 1000, 2);
  const box = { children: [first, agent] };
  markRuns(box);
  assertOff(agent, "seq 2 is unshaded");

  box.children = [];
  markRuns(box);
  const codex = mirrorTurn("agent:codex", t0, 2);
  const me = mirrorTurn("user:me", t0 + 1000, 3);
  box.children = [codex, me];
  markRuns(box);
  assertOn(codex, "the next chat shades its first block");
  assertOff(me, "you flip");
  assertSpeakerRule(box, "the next chat follows the speaker");
});

test("switching chats runs the empty shade pass when the message box is cleared", () => {
  const src = readFileSync(new URL("../js/chat.js", import.meta.url), "utf8");
  const start = src.indexOf("function onSelectChange()");
  const end = src.indexOf("function onReselect()");
  assert.ok(start >= 0 && end > start, "onSelectChange");
  assert.match(src.slice(start, end), /if \(msgs\) \{ msgs\.innerHTML = ""; markRuns\(msgs\); \}/);
});

test("markRuns paints speaker classes before the scroll pin (A2 R2)", () => {
  const src = readFileSync(new URL("../js/chat.js", import.meta.url), "utf8");
  const start = src.indexOf("el.innerHTML =");
  const end = src.indexOf("previousHighlight && activeHighlight");
  const body = src.slice(start, end);
  const paint = body.indexOf("markRuns(el)");
  const pin = body.indexOf("pinChatBottom(el)");
  assert.ok(start >= 0 && end > start && paint >= 0 && pin > paint, "shade classes are on the rows before the pin measures them");
});

function cssRules(css) {
  return [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(match => ({
    selectors: match[1].split(",").map(selector => selector.replace(/\s+/g, " ").trim()),
    body: match[2],
  }));
}

test("compact shade bands use the shade variable inside the compact section", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  const at = css.indexOf("/* ---------- chat theme: compact ---------- */");
  assert.ok(at >= 0, "compact section");
  const section = css.slice(at);
  assert.doesNotMatch(css.slice(0, at), /spk-on|--shade|spk-first/, "shade rules stay in the compact section");
  const dark = [...section.matchAll(/@media\s*\(\s*prefers-color-scheme:\s*dark\s*\)\s*\{((?:[^{}]|\{[^{}]*\})*)\}/g)].map(match => match[1]);
  const light = section.replace(/@media\s*\(\s*prefers-color-scheme:\s*dark\s*\)\s*\{(?:[^{}]|\{[^{}]*\})*\}/g, "");
  assert.ok(/--shade:\s*rgba\(0,0,0,\.045\)/.test(light), "light shade is rgba(0,0,0,.045)");
  assert.equal(/rgba\(255,255,255,\.06\)/.test(light), false, "the dark shade stays in the dark block");
  assert.ok(dark.some(block => /--shade:\s*rgba\(255,255,255,\.06\)/.test(block)), "dark shade");
  assert.ok(dark.every(block => !/rgba\(0,0,0,\.045\)/.test(block)), "the light shade stays out of the dark block");

  const rules = cssRules(section);
  const shaded = rules.filter(rule => rule.selectors.some(selector => selector.includes(".spk-on")));
  assert.ok(shaded.some(rule => /background:\s*var\(--shade\)/.test(rule.body)), "the shaded row carries the band");
  for (const rule of rules) {
    if (!/padding|margin/.test(rule.body)) continue;
    for (const selector of rule.selectors) {
      assert.equal(selector.includes(".spk-on"), false, "a shade rule is paint only: " + selector + rule.body);
    }
  }
  const inset = rules.find(rule => rule.selectors.some(selector => selector.replace(/\s+/g, " ") === ".theme-compact .turn.spk")
    && /padding-left:\s*10px/.test(rule.body)
    && /padding-right:\s*10px/.test(rule.body)
    && /margin-left:\s*-10px/.test(rule.body)
    && /margin-right:\s*-10px/.test(rule.body));
  assert.ok(inset, "every speaker row has the same 10px inset");
  assert.doesNotMatch(inset.body, /!important/);
  const padTop = rules.find(rule => rule.selectors.some(selector => selector.includes(".spk-first") && !selector.includes(".spk-on"))
    && /padding-top:\s*8px/.test(rule.body));
  const padBottom = rules.find(rule => rule.selectors.some(selector => selector.includes(".spk-last") && !selector.includes(".spk-on"))
    && /padding-bottom:\s*8px/.test(rule.body));
  assert.ok(padTop, "block padding sits on the first row of either parity");
  assert.ok(padBottom, "block padding sits on the last row of either parity");
  assert.doesNotMatch(padTop.body, /!important/);
  assert.doesNotMatch(padBottom.body, /!important/);
  const top = rules.find(rule => rule.selectors.some(selector => selector.includes(".theme-compact") && selector.includes(".spk-on") && selector.includes(".spk-first"))
    && /border-top-left-radius:\s*10px/.test(rule.body)
    && /border-top-right-radius:\s*10px/.test(rule.body));
  const bottom = rules.find(rule => rule.selectors.some(selector => selector.includes(".theme-compact") && selector.includes(".spk-on") && selector.includes(".spk-last"))
    && /border-bottom-left-radius:\s*10px/.test(rule.body)
    && /border-bottom-right-radius:\s*10px/.test(rule.body));
  assert.ok(top, "a shaded block rounds its top corners");
  assert.ok(bottom, "a shaded block rounds its bottom corners");
  assert.doesNotMatch(top.body, /!important/);
  assert.doesNotMatch(bottom.body, /!important/);
  const gap = rules.find(rule => rule.selectors.some(selector => selector.replace(/\s+/g, " ") === ".theme-compact .turn.spk:not(.spk-first)")
    && /margin-top:\s*0/.test(rule.body));
  assert.ok(gap, "turns inside a block have no gap");
  assert.doesNotMatch(gap.body, /!important/);
  assert.match(section, /\.theme-compact \.turn\s*\{[^}]*margin:\s*10px 0 0/, "a new block keeps the row gap");
  assert.match(section, /\.theme-compact #msgs\s*\{[^}]*overflow-x:\s*hidden/, "the overhang does not scroll sideways");
  assert.match(section, /\.theme-compact \.turn\.cont:hover \.thead\s*\{[^}]*left:\s*-40px[^}]*width:\s*32px[^}]*text-align:\s*center/, "the hover time stays centred on the avatar");
  assert.doesNotMatch(section, /\.chatseam[^{]*\{[^}]*var\(--shade\)/);
  assert.doesNotMatch(section, /\.decision-row[^{]*\{[^}]*var\(--shade\)/);
  assert.doesNotMatch(section, /\.foldrow[^{]*\{[^}]*var\(--shade\)/);
  for (const rule of rules) {
    const text = rule.selectors.join(",") + rule.body;
    if (/spk-|var\(--shade\)|--shade/.test(text)) {
      assert.ok(rule.selectors.every(selector => selector.includes(".theme-compact")), text);
      assert.doesNotMatch(rule.body, /!important/);
    }
  }
});

test("the prompt bar keeps an 8px gap on every prompt row", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  const section = css.slice(css.indexOf("/* ---------- chat theme: compact ---------- */"));
  const reset = section.indexOf(".theme-compact #msgs .turn.user .bubble:has(> .gwho)");
  const mediaReset = section.indexOf(".theme-compact #msgs .turn.user.media .bubble:has(> .gwho)");
  assert.ok(reset > 0 && mediaReset > reset, "the padding reset is present");
  const wanted = [
    ".theme-compact #msgs .turn.prompt-row .bubble",
    ".theme-compact #msgs .turn.user.prompt-row .bubble:has(> .gwho)",
    ".theme-compact #msgs .turn.user.prompt-row.media .bubble:has(> .gwho)",
  ];
  for (const selector of wanted) {
    assert.ok(section.indexOf(selector) > mediaReset, selector + " follows the reset");
  }
  const rules = cssRules(section);
  for (const selector of wanted) {
    const rule = rules.find(item => item.selectors.some(itemSelector => itemSelector.replace(/\s+/g, " ") === selector));
    assert.ok(rule, selector);
    assert.match(rule.body, /padding-left:\s*8px/, selector);
    assert.doesNotMatch(rule.body, /!important/, selector);
  }
});
