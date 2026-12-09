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
