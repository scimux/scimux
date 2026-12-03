import test from 'node:test';
import assert from 'node:assert/strict';
import { createCardsFeature, cardActionsHTML, pinOrderAfterDrag } from '../js/cards.js';
import { hubSections } from '../js/team-hub.js';
import { sharedActivityGroups, sharedActivityId, ACTIVITY_FOLDS_KEY } from '../js/team-guest.js';

// G5: the server section in the cards list, through createCardsFeature with a
// shared-tab facade built from the real page model. Synthetic data only: Ada,
// Ben, Chen, Dana; server "lab".
const SRV = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee';
const ADA = '11111111111111111111111111111111';
const BEN = '22222222222222222222222222222222';
const CHEN = '33333333333333333333333333333333';
const ICONS = { ICON_USERS: '<svg data-icon="users"></svg>', ICON_PERSON: '<svg data-icon="person"></svg>', ICON_PLUS: '<svg data-icon="plus"></svg>', ICON_PIN: '<svg data-icon="pin"></svg>', ICON_UNPIN: '<svg data-icon="unpin"></svg>' };

const base = extra => ({ server: SRV, owner: SRV, server_name: 'lab', owner_name: 'lab', access: 'write', state: 'live', unread: false, unreadUnknown: false, ...extra });
const generalSub = base({ chat: '0000000000000000', generation: 'g0', title: 'general', kind: 'general', mirror_last: 0 });
const seminarSub = base({ chat: 'seminar-chat', generation: 'g1', title: 'seminar', kind: 'group', unread: true, members: [{ seat: ADA, access: 'write' }, { seat: BEN, access: 'write' }] });
const benSub = base({ chat: 'chat-ben', generation: 'g2', title: '', kind: 'direct', peer: { seat: BEN, name: 'Ben' }, members: [{ seat: ADA, access: 'write' }, { seat: BEN, access: 'write' }] });
const ownerSub = base({ owner: 'ffffffffffffffffffffffffffffffff', owner_name: 'Dana', server: 'aaaa', server_name: 'other', chat: 'owner-chat', generation: 'o1', title: 'Other chat' });
const directory = [{
  server: SRV, self: ADA,
  rooms: [
    { chat: '0000000000000000', title: 'general', kind: 'general', member_count: 4, joined: true },
    { chat: 'seminar-chat', title: 'seminar', kind: 'group', member_count: 2, joined: true },
    { chat: 'journal-chat', title: 'journal-club', kind: 'group', member_count: 5, joined: false },
  ],
  seats: [{ id: ADA, name: 'Ada' }, { id: BEN, name: 'Ben' }, { id: CHEN, name: 'Chen' }],
}];
const servers = [{ id: SRV, delivery: 'ok' }, { id: 'aaaa', delivery: 'ok' }];

function cardsFixture({ views = [generalSub, seminarSub, benSub], dirInput = directory, tab = 'shared', storage: suppliedStorage, icons = ICONS, hubJoin, hubDirect, hubNew, pinned = [], hubOverride } = {}) {
  const handlers = {};
  let sig = '';
  let writes = 0;
  let html = '';
  const foldStore = new Map();
  const calls = [];
  const dir = JSON.parse(JSON.stringify(dirInput));
  const doc = { title: '', querySelector: () => null, activeElement: null };
  const storage = suppliedStorage || { getItem: k => foldStore.get(k) || null, setItem: (k, v) => foldStore.set(k, v) };
  // A rewrite of the list drops focus, as the browser does.
  const list = {
    get innerHTML() { return html; },
    set innerHTML(value) { html = value; writes++; doc.activeElement = null; },
    querySelectorAll: selector => (selector.includes('data-hub-open') ? (list.lastControls = hubControls(html)) : []),
    querySelector: () => null,
    contains: el => el === doc.activeElement,
    addEventListener: (n, f) => { handlers[n] = f; },
    removeEventListener() {},
  };
  const tabs = { innerHTML: '', querySelectorAll: () => [], addEventListener() {}, removeEventListener() {} };
  const sharedTab = {
    tabHTML: () => '<button data-tab="shared">Shared with me</button>',
    activities: () => views,
    groups: () => sharedActivityGroups(views, [], {}),
    hub: () => (hubOverride ? hubOverride() : hubSections(dir, views.filter(view => view.kind), servers, {})),
    hubJoin: hubJoin || ((server, chat) => { calls.push(['hubJoin', server, chat]); return new Promise(() => {}); }),
    hubDirect: hubDirect || ((server, seat) => { calls.push(['hubDirect', server, seat]); }),
    hubNew: hubNew || (server => calls.push(['hubNew', server])),
    mineUnread: () => false,
    mineUnknown: () => false,
    ownerUnread: () => false,
    ownerUnreadStatus: () => 'read',
    selected: () => '',
    open: id => calls.push(['open', id]),
  };
  let cardTab = tab;
  const feature = createCardsFeature({
    roots: { tabs, list },
    document: doc,
    CSS: { escape: s => s },
    sharedTab, storage, icons,
    actionCard: () => '', editingTitle: () => '', editingTitleScope: () => 'cards',
    nodes: () => [], cardTab: () => cardTab, setCardTab: v => { cardTab = v; },
    cardsSig: () => sig, setCardsSig: v => { sig = v; },
    pinned: () => pinned, archived: () => [], expanded: () => new Set(),
    uiMutate() {}, api() {}, exitThread() {}, selectNode() {},
    setInterval: () => 0, clearInterval() {},
  });
  feature.bind();
  return { feature, list, handlers, calls, storage, doc, dir, writes: () => writes, html: () => html, tab: () => cardTab, setTab: v => { cardTab = v; } };
}

// target builds a click target whose closest() finds the selector with a dataset.
function target(selector, dataset) {
  return { closest: s => (s === selector ? { dataset } : null) };
}

// hubControls returns the entry buttons of the rendered list, as the DOM would.
function hubControls(html) {
  return [...html.matchAll(/<button[^>]*data-hub-open="([^"]*)"/g)].map(m => {
    const control = { dataset: { hubOpen: m[1] }, disabled: false, getClientRects: () => [1], focus() { control.focused = true; } };
    return control;
  });
}

// buttons splits the list's HTML into buttons: attribute text and inner HTML.
function buttons(html) {
  return [...html.matchAll(/<button([^>]*)>([\s\S]*?)<\/button>/g)].map(m => ({ attrs: m[1], inner: m[2] }));
}

const SECTION_KEY = 'server/' + SRV;

test('placement: the shared tab shows the section first, then the owner groups', () => {
  const owner = base({ owner: BEN, owner_name: 'Ben', chat: 'ben-owned', generation: 'x1', title: 'Ben chat', access: 'write' });
  const f = cardsFixture({ views: [generalSub, seminarSub, owner], tab: 'shared' });
  f.feature.render();
  const hub = f.html().indexOf('data-hub-new="' + SRV + '"');
  const group = f.html().indexOf('data-activity-group="owner/');
  assert.ok(hub >= 0 && group >= 0, f.html());
  assert.ok(hub < group, 'the server section comes before the owner groups');
});

test('placement: the current tab shows the section after Mine and before the owner groups', () => {
  const owner = base({ owner: BEN, owner_name: 'Ben', chat: 'ben-owned', generation: 'x1', title: 'Ben chat', access: 'write' });
  const mine = base({ owner: ADA, owner_name: 'Ada', access: 'owner', local_node: 'n1', chat: 'mine-chat', generation: 'm1', title: 'Mine chat' });
  const f = cardsFixture({ views: [generalSub, seminarSub, owner, mine], tab: 'current' });
  f.feature.render();
  const mineAt = f.html().indexOf('data-activity-group="mine"');
  const hub = f.html().indexOf('data-hub-new="' + SRV + '"');
  const group = f.html().indexOf('data-activity-group="owner/');
  assert.ok(mineAt >= 0 && hub >= 0 && group >= 0, f.html());
  assert.ok(mineAt < hub && hub < group, 'Mine, then the section, then the owner groups');
});

test('fold: the section key is stored in the shared fold set and leaves owner keys alone', async () => {
  const f = cardsFixture();
  f.feature.render();
  await f.handlers.click({ target: target('[data-activity-group]', { activityGroup: SECTION_KEY }) });
  const stored = JSON.parse(f.storage.getItem(ACTIVITY_FOLDS_KEY));
  assert.deepEqual(stored, [SECTION_KEY]);
  assert.match(f.html(), /data-activity-group="server\/eeee[^"]*"[^>]*aria-expanded="false"/);
  assert.doesNotMatch(f.html().split('data-hub-new')[0].split('data-activity-group="' + SECTION_KEY)[0], /aria-expanded="false"/, 'the owner key is untouched');
});

test('fold: folding an owner group does not fold the section', async () => {
  const owner = base({ owner: BEN, owner_name: 'Ben', chat: 'ben-owned', generation: 'x1', title: 'Ben chat', access: 'write' });
  const f = cardsFixture({ views: [generalSub, owner] });
  f.feature.render();
  await f.handlers.click({ target: target('[data-activity-group]', { activityGroup: 'owner/' + SRV + '/' + BEN }) });
  assert.match(f.html(), new RegExp('data-activity-group="' + SECTION_KEY + '"[^>]*aria-expanded="true"'));
});

test('a folded section header keeps the unread dot and hides its entries', async () => {
  const f = cardsFixture();
  f.feature.render();
  await f.handlers.click({ target: target('[data-activity-group]', { activityGroup: SECTION_KEY }) });
  const [fold] = buttons(f.html());
  assert.match(fold.inner, /class="activity-unread" aria-label="unread"/);
  assert.doesNotMatch(f.html(), /card-team\/[^"]*seminar/, 'a folded section renders no entries');
});

test('the (+) button is a sibling of the fold button and present once per section', () => {
  const f = cardsFixture();
  f.feature.render();
  const all = buttons(f.html());
  const fold = all.find(b => /data-activity-group/.test(b.attrs));
  const plus = all.find(b => /data-hub-new/.test(b.attrs));
  assert.ok(fold && plus);
  assert.doesNotMatch(fold.inner, /data-hub-new/);
  assert.equal(all.filter(b => /data-hub-new/.test(b.attrs)).length, 1);
});

test('entries with a subscription render the received card with the group or person glyph', () => {
  const f = cardsFixture({ views: [generalSub, seminarSub, benSub] });
  f.feature.render();
  const seminarCard = f.html().split('id="card-' + sharedActivityId(seminarSub) + '"')[1].split('</div>')[0];
  assert.match(seminarCard, /data-icon="users"/);
  assert.match(seminarCard, /data-open=/);
  const benCard = f.html().split('id="card-' + sharedActivityId(benSub) + '"')[1].split('</div>')[0];
  assert.match(benCard, /data-icon="person"/);
});

test('entries without a subscription render an open button with its kind and server', () => {
  const f = cardsFixture({ views: [generalSub] });
  f.feature.render();
  const open = buttons(f.html()).filter(b => /data-hub-open/.test(b.attrs));
  const join = open.find(b => /data-hub-kind="group"/.test(b.attrs) && /data-hub-id="journal-chat"/.test(b.attrs));
  assert.ok(join, f.html());
  assert.match(join.attrs, /data-hub-server="eeee/);
  assert.match(join.inner, /hub-join/);
  assert.match(join.attrs, /data-hub-open="group:journal-chat"/);
});

test('clicking an unjoined group joins it once; a second click while pending is ignored', async () => {
  const pending = [];
  const f = cardsFixture({ views: [generalSub], hubJoin: (server, chat) => { pending.push([server, chat]); return new Promise(() => {}); } });
  f.feature.render();
  const click = { closest: s => (s === '[data-hub-open]' ? { dataset: { hubOpen: 'group:journal-chat', hubKind: 'group', hubId: 'journal-chat', hubServer: SRV } } : null) };
  await f.handlers.click({ target: click });
  await f.handlers.click({ target: click });
  assert.deepEqual(pending, [[SRV, 'journal-chat']]);
});

test('clicking a person without a direct chat opens it through hubDirect', async () => {
  const f = cardsFixture({ views: [generalSub] });
  f.feature.render();
  const click = { closest: s => (s === '[data-hub-open]' ? { dataset: { hubOpen: 'direct:' + CHEN, hubKind: 'direct', hubId: CHEN, hubServer: SRV } } : null) };
  await f.handlers.click({ target: click });
  assert.deepEqual(f.calls, [['hubDirect', SRV, CHEN]]);
});

test('the (+) button calls hubNew for its server', async () => {
  const f = cardsFixture();
  f.feature.render();
  await f.handlers.click({ target: { closest: s => (s === '[data-hub-new]' ? { dataset: { hubNew: SRV } } : null) } });
  assert.deepEqual(f.calls, [['hubNew', SRV]]);
});

test('a poll with an unchanged directory does not re-render; a changed one does', () => {
  const f = cardsFixture();
  f.feature.render();
  const first = f.writes();
  f.feature.render();
  assert.equal(f.writes(), first, 'an unchanged directory is not rendered again');
  f.dir[0].rooms.push({ chat: 'zeta-chat', title: 'Zeta', kind: 'group', member_count: 1, joined: false });
  f.feature.render();
  assert.ok(f.writes() > first, 'a changed directory is rendered');
  assert.match(f.html(), /zeta-chat/);
});

test('focus on an entry survives a re-render', () => {
  const f = cardsFixture({ views: [generalSub] });
  f.feature.render();
  const entry = { dataset: { hubOpen: 'group:journal-chat' }, disabled: false, getClientRects: () => [1], focus() { this.focused = true; } };
  f.doc.activeElement = entry;
  f.feature.invalidate();
  f.feature.render();
  const restored = (f.list.lastControls || []).find(control => control.dataset.hubOpen === 'group:journal-chat');
  assert.ok(restored && restored.focused, 'the entry with focus is focused again after the rewrite');
});

test('the shared tab stays open when the only subscription is the general room', () => {
  const f = cardsFixture({ views: [generalSub], tab: 'shared' });
  f.feature.render();
  assert.equal(f.tab(), 'shared');
  assert.match(f.html(), /data-hub-new="eeee/);
});

test('a server without the rooms capability shows no section', () => {
  const f = cardsFixture({ views: [ownerSub], dirInput: [] });
  f.feature.render();
  assert.doesNotMatch(f.html(), /data-hub-new/);
});

test('rooms are not owner groups: sharedActivityGroups leaves them out', () => {
  const groups = sharedActivityGroups([generalSub, seminarSub, benSub], servers, {});
  const chats = groups.flatMap(group => group.items.map(item => item.chat));
  assert.equal(chats.includes('seminar-chat'), false);
  assert.equal(chats.includes('0000000000000000'), false);
  assert.equal(chats.includes('chat-ben'), false);
});

// Hub cards are single-line unless a flag needs attention. The descriptor is the
// icon title and the open button's aria-label, not a status line.
function cardOf(html, id) {
  const start = html.indexOf('id="card-' + id + '"');
  const end = html.indexOf('</div></div>', html.indexOf('roundactions', start));
  return html.slice(start, end + 12);
}

test('C1: a person card shows the person, "Direct chat" and the person icon title, not "Untitled chat"', () => {
  const f = cardsFixture({ views: [generalSub, benSub] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(benSub));
  assert.doesNotMatch(card, /Untitled chat/);
  assert.match(card, /<span class="title">Ben<\/span>/);
  assert.doesNotMatch(card, /<div class="status">/, 'a normal direct card has no status line');
  assert.match(card, /<span class="agent-logo" title="Direct chat">/);
  assert.match(card, /aria-label="open Ben, Direct chat">/);
});

// D3: a direct chat whose peer needs to update keeps one flag line, and the
// descriptor stays on the icon and the open button.
test('D3: a person card whose peer is not capable says "needs to update" in its status and aria', () => {
  const chenLive = base({ chat: 'chat-chen-live', generation: 'g6', title: '', kind: 'direct', peer: { seat: CHEN, name: 'Chen' }, members: [{ seat: ADA, access: 'write' }, { seat: CHEN, access: 'write' }] });
  const notCapable = [{ ...directory[0], capable_seats: [ADA, BEN] }];
  const f = cardsFixture({ views: [generalSub, chenLive], dirInput: notCapable });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(chenLive));
  assert.equal((card.match(/<div class="status">/g) || []).length, 1);
  assert.match(card, /<div class="status">Needs to update<\/div>/);
  assert.match(card, /<span class="agent-logo" title="Direct chat">/);
  assert.match(card, /aria-label="open Chen, Direct chat, needs to update">/);
});

test('D3: a person card whose peer is capable keeps "Direct chat" and no hint', () => {
  const chenLive = base({ chat: 'chat-chen-live', generation: 'g6', title: '', kind: 'direct', peer: { seat: CHEN, name: 'Chen' }, members: [{ seat: ADA, access: 'write' }, { seat: CHEN, access: 'write' }] });
  const capable = [{ ...directory[0], capable_seats: [ADA, BEN, CHEN] }];
  const f = cardsFixture({ views: [generalSub, chenLive], dirInput: capable });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(chenLive));
  assert.doesNotMatch(card, /<div class="status">/, 'a capable direct card has no status line');
  assert.match(card, /<span class="agent-logo" title="Direct chat">/);
  assert.match(card, /aria-label="open Chen, Direct chat">/);
  assert.doesNotMatch(card, /needs to update/);
});

test('C1: a group card shows its title, "Group · N members" and the group icon title', () => {
  const f = cardsFixture({ views: [generalSub, seminarSub] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(seminarSub));
  assert.match(card, /<span class="title">seminar<\/span>/);
  assert.doesNotMatch(card, /<div class="status">/, 'a normal group card has no status line');
  assert.match(card, /<span class="agent-logo" title="Group · 2 members">/);
  assert.match(card, /aria-label="open seminar, Group · 2 members">/);
});

test('C1: the general room reads "Everyone on <server>"', () => {
  const f = cardsFixture({ views: [generalSub] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(generalSub));
  assert.match(card, /<span class="title">general<\/span>/);
  assert.doesNotMatch(card, /<div class="status">/, 'a normal general card has no status line');
  assert.match(card, /<span class="agent-logo" title="Everyone on lab">/);
  assert.match(card, /aria-label="open general, Everyone on lab">/);
});

test('C1: the chat with yourself is named "<name> (you)"', () => {
  const selfSub = base({ chat: 'chat-self', generation: 'g3', title: '', kind: 'direct', peer: { seat: ADA, name: 'Ada' } });
  const f = cardsFixture({ views: [generalSub, selfSub] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(selfSub));
  assert.match(card, /<span class="title">Ada \(you\)<\/span>/);
  assert.doesNotMatch(card, /<div class="status">/, 'a normal self chat has no status line');
  assert.match(card, /<span class="agent-logo" title="Direct chat">/);
  assert.match(card, /aria-label="open Ada \(you\), Direct chat">/);
});

test('C1: an ended chat reads "Ended"', () => {
  const ended = base({ chat: 'chat-chen', generation: 'g5', title: '', kind: 'direct', state: 'ended', peer: { seat: CHEN, name: 'Chen' } });
  const f = cardsFixture({ views: [generalSub, ended] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(ended));
  assert.equal((card.match(/<div class="status">/g) || []).length, 1);
  assert.match(card, /<div class="status">Ended<\/div>/);
});

test('C1: a high or full room says so in its status line', () => {
  const withUsage = (used) => JSON.parse(JSON.stringify(directory).replace('"chat":"seminar-chat","title":"seminar","kind":"group","member_count":2,"joined":true', '"chat":"seminar-chat","title":"seminar","kind":"group","member_count":2,"joined":true,"usage":{"log_bytes":' + used + ',"log_max":100,"blob_bytes":0,"blob_max":100,"blobs":0,"blobs_max":10}'));
  const high = cardsFixture({ views: [generalSub, seminarSub], dirInput: withUsage(96) });
  high.feature.render();
  const highCard = cardOf(high.html(), sharedActivityId(seminarSub));
  assert.equal((highCard.match(/<div class="status">/g) || []).length, 1);
  assert.match(highCard, /<div class="status">96 % full<\/div>/);
  const full = cardsFixture({ views: [generalSub, seminarSub], dirInput: withUsage(100) });
  full.feature.render();
  const fullCard = cardOf(full.html(), sharedActivityId(seminarSub));
  assert.equal((fullCard.match(/<div class="status">/g) || []).length, 1);
  assert.match(fullCard, /<div class="status">Full<\/div>/);
});

test('C1: an ordinary shared card keeps its own title and status', () => {
  const ordinary = base({ owner: BEN, owner_name: 'Ben', chat: 'ben-chat', generation: 'x1', title: 'Ben chat', access: 'write' });
  const f = cardsFixture({ views: [generalSub, ordinary] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(ordinary));
  assert.match(card, /<span class="title">Ben chat<\/span>/);
  assert.doesNotMatch(card, /<div class="status">/, 'a chat the reader can comment on has no status line (#68)');
  assert.match(card, /data-card-leave=/, 'an ordinary card keeps its Leave');
  assert.match(card, /<span class="agent-logo" title="Shared activity">/);
  assert.match(card, /aria-label="open Ben chat">/);
});

test('C1: a read-access received card still says "Can view"', () => {
  const read = base({ owner: BEN, owner_name: 'Ben', chat: 'ben-read', generation: 'x2', title: 'Ben chat', access: 'read' });
  const f = cardsFixture({ views: [generalSub, read] });
  f.feature.render();
  const card = cardOf(f.html(), sharedActivityId(read));
  assert.match(card, /<span class="agent-logo" title="Shared activity">/);
  assert.match(card, /aria-label="open Ben chat">/);
  assert.equal((card.match(/<div class="status">/g) || []).length, 1);
  assert.match(card, /<div class="status">Can view<\/div>/);
});

// G7 pin (the false arm of hubSectionHTML's `if (view)`): an entry whose
// subscription the shared tab does not list renders no card, and the other
// entries still render.
test('G7 pin: an entry whose activity the shared tab does not list renders no card and no error', () => {
  const sections = hubSections(directory, [seminarSub, generalSub], servers, {});
  const seminar = sections[0].rooms.find(r => r.id === 'seminar-chat');
  assert.ok(seminar && seminar.activityId, 'the seminar entry has a subscription');
  seminar.activityId = 'team/not-listed';
  const f = cardsFixture({ views: [generalSub], hubOverride: () => sections });
  f.feature.render();
  assert.equal(f.html().includes('not-listed'), false);
  assert.equal(f.html().includes('seminar'), false, 'no card for the unlisted entry');
  assert.match(f.html(), /general/);
});

// Merge with #68: Leave is on the card. A room that cannot be left (general, a live
// direct chat) gets an empty label from team-guest's leaveLabel, and its card shows
// only the pin; a group shows its own label.
test('merge #68: a room card shows Leave only with a label', () => {
  const n = { id: 'team/x', shared: {} };
  const none = cardActionsHTML(n, { icons: ICONS, leaveLabel: '' });
  assert.match(none, /data-pin-action="team\/x"/);
  assert.doesNotMatch(none, /data-card-leave/);
  const group = cardActionsHTML(n, { icons: ICONS, leaveLabel: 'Leave group' });
  assert.match(group, /data-card-leave="team\/x" aria-label="Leave group" title="Leave group"/);
  assert.match(cardActionsHTML(n, { icons: ICONS }), /aria-label="Leave shared chat and remove local copy"/, 'no label: the default');
});

test('pin drag: a drop with no DOM order and no stored order gives an empty order, and an unknown stored order is kept after the DOM order', () => {
  const hubCardId = sharedActivityId(generalSub);
  assert.deepEqual(pinOrderAfterDrag(undefined, undefined), []);
  assert.deepEqual(pinOrderAfterDrag([hubCardId, ''], undefined), [hubCardId]);
  assert.deepEqual(pinOrderAfterDrag(undefined, [hubCardId]), [hubCardId]);
});
