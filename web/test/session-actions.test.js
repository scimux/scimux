/* Session actions live on the Activities card only (plan rule A, D0-D6).
 * The chat header has no share, leave or fold-all control; no module except
 * cards.js emits the card's whole-chat action attributes; the wall map keeps
 * its own End button (D4). These are static guards over the shipped files.
 */
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { cardActionsHTML } from "../js/cards.js";

const read = rel => readFileSync(new URL(rel, import.meta.url), "utf8");
const jsFiles = readdirSync(new URL("../js/", import.meta.url)).filter(file => file.endsWith(".js"));
const indexHtml = read("../index.html");
const appJs = read("../js/app.js");

const svg = '<svg width="15" height="15" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 6h18"/></svg>';

/* Text that a user could read: everything left once SVG glyphs and tags go. */
function visibleText(html) {
  return html.replace(/<svg[\s\S]*?<\/svg>/g, "").replace(/<[^>]*>/g, "").trim();
}

test("the chat header has no share, leave or fold-all button", () => {
  for (const id of ["sharebtn", "guestremove", "chatfoldall"]) {
    assert.doesNotMatch(indexHtml, new RegExp(`id="${id}"`), `index.html still has id="${id}"`);
  }
});

test("the share status is plain text, not a button", () => {
  assert.match(indexHtml, /<div id="sharestatus" hidden><\/div>/);
  assert.doesNotMatch(indexHtml, /<button[^>]*id="sharestatus"/);
});

test("#sharepeople is a hidden list in the chat details, directly after the meta line", () => {
  assert.match(indexHtml, /<div id="chatdetails"[\s\S]*<div class="detailmeta">[\s\S]*?<\/div>\s*<div id="sharepeople" hidden><\/div>\s*<div class="chatdesc" id="chatdesc">/);
});

test("only cards.js emits the whole-chat action attributes", () => {
  const attrs = ["data-exit=", "data-arch-action=", "data-trash=", "data-pin-action="];
  for (const file of jsFiles.filter(name => name !== "cards.js")) {
    const src = read("../js/" + file);
    for (const attr of attrs) assert.ok(!src.includes(attr), `${file} emits ${attr}`);
  }
});

test("the wall map keeps its own End button (plan D4)", () => {
  assert.match(read("../js/map.js"), /data-mapexit=/);
});

test("no module refers to the removed header controls", () => {
  for (const file of jsFiles) {
    const src = read("../js/" + file);
    for (const ref of ["#sharebtn", "guestremove", "chatfoldall"]) {
      assert.ok(!src.includes(ref), `${file} still refers to ${ref}`);
    }
  }
});

test("app.js wires the card's session actions into createCardsFeature", () => {
  const start = appJs.indexOf("createCardsFeature({");
  const wiring = appJs.slice(start, appJs.indexOf("}));", start));
  assert.ok(start >= 0, "createCardsFeature call found");
  for (const line of [
    'roots: { tabs: $("#cardtabs"), list: $("#cardlist"), panel: $("#cards") }',
    "shareChat: id => shareFeature.openFor(id)",
    "foldAllFor: id => chatFeature.foldAllFor(id)",
    "leaveShared: id => guestFeature.tab.leave(id)",
    "canShare: () => shareFeature.hasServers()",
    "leaveLabel: id => guestFeature.tab.leaveLabel(id)",
  ]) {
    assert.ok(wiring.includes(line), `wiring is missing: ${line}`);
  }
  for (const icon of ["ICON_MENU_DOTS", "ICON_FOLD", "SHARE_ICON"]) {
    assert.match(wiring, new RegExp(`\\b${icon}\\b`), `icons lack ${icon}`);
  }
});

test("ICON_FOLD is the arrows-to-line glyph (plan D1)", () => {
  const icon = appJs.slice(appJs.indexOf("const ICON_FOLD"), appJs.indexOf("const ICON_TRASH"));
  for (const d of ["M4 12h16", "M12 3v5", "M9 5.5 12 8.5 15 5.5", "M12 21v-5", "M9 18.5 12 15.5 15 18.5"]) {
    assert.ok(icon.includes(`<path d="${d}"/>`), `ICON_FOLD lacks ${d}`);
  }
  assert.doesNotMatch(icon, /M7 7l5 4 5-4/, "the old chevrons remain");
});

test("the exitThread confirm keeps the base Close wording, adopted and owned (plan §6)", () => {
  /* exitThread is shared with the wall map's End button (D4), so its confirm text is frozen. */
  assert.match(appJs, /`Close "\$\{n\.title\}"\? Its saved history stays readable/);
  assert.match(appJs, /`Close "\$\{n\.title\}"\? It stays on the map with a dead-end cap/);
  assert.doesNotMatch(appJs, /`End "\$\{n\.title\}"/);
});

test("card action buttons are icon-only for an owner card and a received card", () => {
  const icons = { ICON_PIN: svg, ICON_UNPIN: svg, ICON_MENU_DOTS: svg, ICON_TRASH: svg };
  const owner = cardActionsHTML({ id: "aaaa1111", title: "Ada chat" }, { icons });
  const received = cardActionsHTML({ id: "team/aaaa1111", title: "Ben chat", shared: true }, { icons, leaveLabel: "Leave shared chat and remove local copy" });
  assert.equal(visibleText(owner), "", owner);
  assert.equal(visibleText(received), "", received);
  assert.match(owner, /aria-label="More actions for Ada chat"/);
  assert.match(received, /aria-label="Leave shared chat and remove local copy"/);
});
