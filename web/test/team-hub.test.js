import test from 'node:test';
import assert from 'node:assert/strict';
import { sharedActivityId, SHARED_CHAT_REMOVE_MESSAGE } from '../js/team-guest.js';
import { hubSections, hubHeaderHTML, hubEntryHTML, validRoomTitle, roomUsage, roomUsageText, roomActions, hubStatusText, hubKindText } from '../js/team-hub.js';

// G4: the team hub page model. Synthetic data only: Ada, Ben, Chen, Dana; server "lab".
const SRV = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee';
const SRV2 = 'dddddddddddddddddddddddddddddddd';
const SRV3 = 'cccccccccccccccccccccccccccccccc';
const ADA = '11111111111111111111111111111111';
const BEN = '22222222222222222222222222222222';
const CHEN = '33333333333333333333333333333333';
const DANA = '44444444444444444444444444444444';
const ICONS = { ICON_USERS: '<svg data-icon="users"></svg>', ICON_PERSON: '<svg data-icon="person"></svg>', ICON_PLUS: '<svg data-icon="plus"></svg>' };

const usage = (log, logMax) => ({ log_bytes: log, log_max: logMax, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 });
const dirLab = {
  server: SRV, self: ADA,
  rooms: [
    { chat: '0000000000000000', title: 'general', kind: 'general', member_count: 4, joined: true, usage: usage(10, 100) },
    { chat: 'seminar-chat', title: 'seminar', kind: 'group', member_count: 2, joined: true },
    { chat: 'alpha-chat', title: 'Alpha', kind: 'group', member_count: 1, joined: true },
    { chat: 'zeta-chat', title: 'Zeta', kind: 'group', member_count: 3, joined: false },
    { chat: 'journal-chat', title: 'journal-club', kind: 'group', member_count: 5, joined: false },
  ],
  seats: [{ id: ADA, name: 'Ada' }, { id: BEN, name: 'Ben' }, { id: CHEN, name: 'Chen' }],
  capable_seats: [ADA, BEN],
};
const dirLab2 = { server: SRV2, self: ADA, rooms: [{ chat: '0000000000000000', title: 'general', kind: 'general', member_count: 1, joined: true }], seats: [{ id: ADA, name: 'Ada' }] };
const dirHidden = { server: SRV3, self: ADA, rooms: [{ chat: '0000000000000000', title: 'general', kind: 'general', member_count: 1, joined: true }], seats: [] };

const base = (extra) => ({ server: SRV, owner: SRV, server_name: 'lab', owner_name: 'lab', access: 'write', state: 'live', unreadUnknown: false, unread: false, ...extra });
const generalSub = base({ chat: '0000000000000000', generation: 'g0', title: 'general', kind: 'general' });
const seminarSub = base({ chat: 'seminar-chat', generation: 'g1', title: 'seminar', kind: 'group', unread: true, members: [{ seat: ADA, name: 'Ada', access: 'write' }, { seat: BEN, name: 'Ben', access: 'write' }] });
const benSub = base({ chat: 'chat-ben', generation: 'g2', title: '', kind: 'direct', unread: true, unreadUnknown: false, peer: { seat: BEN, name: 'Ben' }, members: [{ seat: ADA, name: 'Ada', access: 'write' }, { seat: BEN, name: 'Ben', access: 'write' }] });
const selfSub = base({ chat: 'chat-self', generation: 'g3', title: '', kind: 'direct', peer: { seat: ADA, name: 'Ada' }, members: [{ seat: ADA, name: 'Ada', access: 'write' }] });
const danaSub = base({ chat: 'chat-dana', generation: 'g4', title: '', kind: 'direct', state: 'ended', peer: { seat: DANA, name: 'Dana' }, members: [{ seat: ADA, name: 'Ada', access: 'write' }, { seat: DANA, name: 'Dana', access: 'write' }] });
const chenSub = base({ chat: 'chat-chen', generation: 'g5', title: '', kind: 'direct', state: 'ended', peer: { seat: CHEN, name: 'Chen' }, members: [{ seat: ADA, name: 'Ada', access: 'write' }, { seat: CHEN, name: 'Chen', access: 'write' }] });
const generalSub2 = base({ server: SRV2, owner: SRV2, server_name: 'lab two', owner_name: 'lab two', chat: '0000000000000000', generation: 'h0', title: 'general', kind: 'general' });
const subs = [generalSub, seminarSub, benSub, selfSub, danaSub, chenSub, generalSub2];
const servers = [{ id: SRV, delivery: 'ok' }, { id: SRV2, delivery: 'offline' }];
const people = { [SRV + '/' + BEN]: 'Ben local' };

// buttons splits an HTML string into its buttons' attribute text and inner HTML.
function buttons(html) {
  return [...html.matchAll(/<button([^>]*)>([\s\S]*?)<\/button>/g)].map(m => ({ attrs: m[1], inner: m[2] }));
}
function attr(text, name) {
  const m = text.match(new RegExp(name + '="([^"]*)"'));
  return m ? m[1] : null;
}

test('sections: one per capable joined server, labelled and ordered by server name', () => {
  const sections = hubSections([dirLab2, dirLab, dirHidden], subs, servers, people);
  assert.deepEqual(sections.map(s => s.key), ['server/' + SRV, 'server/' + SRV2]);
  assert.equal(sections[0].label, 'Server · lab');
  assert.equal(sections[0].serverName, 'lab');
  assert.equal(sections[0].offline, false);
  assert.equal(sections[1].label, 'Server · lab two · offline');
  assert.equal(sections[1].offline, true);
  assert.equal(sections.some(s => s.key === 'server/' + SRV3), false, 'a server not in servers is omitted');
});

test('sections: delivery words come from the shared label rule', () => {
  const refused = hubSections([dirLab], subs, [{ id: SRV, delivery: 'refused' }], people);
  assert.equal(refused[0].label, 'Server · lab · access ended');
  const changed = hubSections([dirLab], subs, [{ id: SRV, delivery: 'changed' }], people);
  assert.equal(changed[0].label, 'Server · lab · not the same server');
  const ok = hubSections([dirLab], subs, [{ id: SRV, delivery: 'ok' }], people);
  assert.equal(ok[0].label, 'Server · lab');
});

test('rooms: general first, joined groups A–Z, then unjoined groups A–Z', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  assert.deepEqual(lab.rooms.map(r => r.label), ['general', 'Alpha', 'seminar', 'journal-club', 'Zeta']);
  assert.deepEqual(lab.rooms.map(r => r.kind), ['general', 'group', 'group', 'group', 'group']);
});

test('rooms: ties on the title order by chat id', () => {
  const tie = { server: SRV, self: ADA, rooms: [
    { chat: 'bbbb', title: 'Same', kind: 'group', member_count: 1, joined: false },
    { chat: 'aaaa', title: 'same', kind: 'group', member_count: 1, joined: false },
  ], seats: [] };
  const [s] = hubSections([tie], [], servers, {});
  assert.deepEqual(s.rooms.map(r => r.id), ['aaaa', 'bbbb']);
});

test('rooms: each entry carries joined, members, activity, unread and usage', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  const general = lab.rooms[0];
  assert.deepEqual(
    { kind: general.kind, id: general.id, joined: general.joined, memberCount: general.memberCount, activityId: general.activityId, unread: general.unread, unreadUnknown: general.unreadUnknown, ended: general.ended },
    { kind: 'general', id: '0000000000000000', joined: true, memberCount: 4, activityId: sharedActivityId(generalSub), unread: false, unreadUnknown: false, ended: false },
  );
  assert.deepEqual(general.usage, { level: 'ok', percent: 10, what: 'messages' });
  const seminar = lab.rooms[2];
  assert.equal(seminar.activityId, sharedActivityId(seminarSub));
  assert.equal(seminar.unread, true);
  assert.equal(lab.rooms[1].activityId, null, 'a joined room without a subscription has no activity');
  assert.equal(lab.rooms[3].joined, false);
  assert.equal(lab.rooms[4].memberCount, 3);
  assert.equal(lab.rooms[3].usage.level, 'ok');
});

test('people: A–Z by display name with local names first, self as "(you)", then ended chats as "· left"', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  assert.deepEqual(lab.people.map(p => p.label), ['Ada (you)', 'Ben local', 'Chen', 'Dana · left']);
  const [ada, ben, chen, dana] = lab.people;
  assert.equal(ada.id, ADA);
  assert.equal(ada.memberCount, 1);
  assert.equal(ada.activityId, sharedActivityId(selfSub), 'the self chat is the direct subscription with only self');
  assert.equal(ben.joined, true);
  assert.equal(ben.activityId, sharedActivityId(benSub));
  assert.equal(ben.unread, true);
  assert.equal(chen.ended, true, 'an ended chat with a seat still on the roster stays in place');
  assert.equal(chen.joined, false);
  assert.equal(dana.ended, true);
  assert.equal(dana.joined, false);
  assert.equal(dana.id, DANA);
  assert.equal(dana.activityId, sharedActivityId(danaSub));
});

test('people: without a local name the roster name is used; a left chat with no name is "Someone"', () => {
  const noLocal = hubSections([dirLab], subs, servers, {});
  assert.equal(noLocal[0].people[1].label, 'Ben');
  const anon = base({ chat: 'chat-anon', generation: 'g6', title: '', kind: 'direct', state: 'ended' });
  const [s] = hubSections([dirLab], [anon], servers, {});
  assert.equal(s.people.find(p => p.id === 'chat-anon').label, 'Someone · left', 'an ended chat with no known peer is listed by its chat id');
});

test('section summary: unread and unknown are true when any entry is', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  assert.equal(lab.unread, true);
  assert.equal(lab.unreadUnknown, false);
  const unknown = base({ chat: 'seminar-chat', generation: 'g1', title: 'seminar', kind: 'group', unreadUnknown: true });
  const [u] = hubSections([dirLab], [unknown], servers, people);
  assert.equal(u.unreadUnknown, true);
  assert.equal(u.unread, false);
});

test('header: two sibling buttons, fold with aria-expanded and data-activity-group, plus with the server name', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  const open = buttons(hubHeaderHTML(lab, false, { icons: ICONS }));
  assert.equal(open.length, 2);
  assert.match(open[0].attrs, /class="attnfold activity-group open"/);
  assert.equal(attr(open[0].attrs, 'data-activity-group'), 'server/' + SRV);
  assert.equal(attr(open[0].attrs, 'aria-expanded'), 'true');
  assert.match(open[0].inner, /Server · lab/);
  assert.match(open[0].inner, /class="activity-unread" aria-label="unread"/);
  assert.equal(attr(open[1].attrs, 'data-hub-new'), SRV);
  assert.equal(attr(open[1].attrs, 'aria-label'), 'New group on lab');
  assert.equal(attr(open[1].attrs, 'title'), 'New group on lab');
  assert.match(open[1].attrs, /class="plus hub-new"/);
  assert.equal(open[1].attrs.includes('disabled'), false);
  assert.match(open[1].inner, /data-icon="plus"/);
});

test('header: folded sets aria-expanded to false and drops the open class', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  const [fold] = buttons(hubHeaderHTML(lab, true, { icons: ICONS }));
  assert.equal(attr(fold.attrs, 'aria-expanded'), 'false');
  assert.doesNotMatch(fold.attrs, /\bopen\b/);
});

test('header: unknown unread shows the marker with its label', () => {
  const unknown = base({ chat: 'seminar-chat', generation: 'g1', title: 'seminar', kind: 'group', unreadUnknown: true });
  const [s] = hubSections([dirLab], [unknown], servers, {});
  const [fold] = buttons(hubHeaderHTML(s, false, { icons: ICONS }));
  assert.match(fold.inner, /title="Unread status unavailable" aria-label="Unread status unavailable">\?</);
});

test('header: an offline section disables the plus with a reason', () => {
  const [, offline] = hubSections([dirLab, dirLab2], subs, servers, people);
  const [, plus] = buttons(hubHeaderHTML(offline, false, { icons: ICONS }));
  assert.match(plus.attrs, /\bdisabled\b/);
  assert.match(attr(plus.attrs, 'title'), /offline/);
  assert.equal(attr(plus.attrs, 'aria-label'), 'New group on lab two');
});

test('header: hostile names are escaped and no button sits inside a button', () => {
  const hostile = { key: 'server/' + SRV, server: SRV, serverName: '"><img src=x onerror=alert(1)>', label: 'Server · "><img src=x onerror=alert(1)>', offline: false, unread: false, unreadUnknown: false, rooms: [], people: [] };
  const html = hubHeaderHTML(hostile, false, { icons: ICONS });
  assert.equal(html.includes('<img'), false);
  assert.match(html, /&lt;img/);
  const [fold, plus] = buttons(html);
  assert.equal(fold.inner.includes('<button'), false);
  assert.equal(plus.inner.includes('<button'), false);
  assert.equal(html.indexOf('<button') < html.indexOf('</button>'), true);
  assert.equal(html.lastIndexOf('<button') > html.indexOf('</button>'), true, 'the two buttons are siblings');
});

test('entry: an entry with a subscription is not rendered here', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  assert.equal(hubEntryHTML(lab.rooms[0], { icons: ICONS }), '');
  assert.equal(hubEntryHTML(lab.people[1], { icons: ICONS }), '');
});

test('entry: an unjoined group is a button with a Join chip and an aria label', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  const unjoined = lab.rooms.find(r => r.label === 'journal-club');
  const [btn, ...rest] = buttons(hubEntryHTML(unjoined, { icons: ICONS }));
  assert.equal(rest.length, 0);
  assert.equal(attr(btn.attrs, 'data-hub-open'), 'group:journal-chat');
  assert.equal(attr(btn.attrs, 'data-hub-server'), SRV);
  assert.equal(attr(btn.attrs, 'data-hub-kind'), 'group');
  assert.equal(attr(btn.attrs, 'data-hub-id'), 'journal-chat');
  assert.equal(attr(btn.attrs, 'aria-label'), 'Join journal-club, 5 members');
  assert.match(btn.inner, /class="hub-join">Join</);
  assert.match(btn.inner, /data-icon="users"/);
  assert.match(btn.inner, /journal-club/);
});

test('entry: a person without a direct chat is a button with a person icon and no Join chip', () => {
  const person = { kind: 'direct', id: CHEN, label: 'Chen', joined: false, memberCount: 2, activityId: null, unread: false, unreadUnknown: false, ended: false };
  const [btn] = buttons(hubEntryHTML(person, { icons: ICONS }));
  assert.equal(attr(btn.attrs, 'data-hub-kind'), 'direct');
  assert.equal(attr(btn.attrs, 'data-hub-open'), 'direct:' + CHEN);
  assert.equal(attr(btn.attrs, 'data-hub-id'), CHEN);
  assert.equal(attr(btn.attrs, 'aria-label'), 'Chen, direct chat');
  assert.match(btn.inner, /data-icon="person"/);
  assert.equal(btn.inner.includes('hub-join'), false);
});

test('entry: hostile labels are escaped in text and in the aria label', () => {
  const hostile = { kind: 'group', id: 'x', label: '<b onclick="x">"q"', joined: false, memberCount: 1, activityId: null, unread: false, unreadUnknown: false, ended: false };
  const html = hubEntryHTML(hostile, { icons: ICONS });
  assert.equal(html.includes('<b '), false);
  assert.match(html, /&lt;b onclick=&quot;x&quot;&gt;&quot;q&quot;/);
  assert.match(html, /aria-label="Join &lt;b onclick=&quot;x&quot;&gt;&quot;q&quot;, 1 member"/);
});

test('validRoomTitle: each error word in the server order, and a valid title', () => {
  assert.equal(validRoomTitle('', []), 'empty');
  assert.equal(validRoomTitle('seminar', []), '');
  assert.equal(validRoomTitle('x'.repeat(80), []), '');
  assert.equal(validRoomTitle('x'.repeat(81), []), 'too_long');
  assert.equal(validRoomTitle('語'.repeat(80), []), 'too_long', '80 characters are 240 bytes');
  assert.equal(validRoomTitle('語'.repeat(26), []), '', '26 characters are 78 bytes');
  assert.equal(validRoomTitle('semi\tnar', []), 'control');
  assert.equal(validRoomTitle('semi\u0007nar', []), 'control');
  assert.equal(validRoomTitle('semi\u007fnar', []), 'control');
  assert.equal(validRoomTitle('semi\u0085nar', []), 'control');
  assert.equal(validRoomTitle(' seminar', []), 'spaces');
  assert.equal(validRoomTitle('seminar ', []), 'spaces');
  assert.equal(validRoomTitle(' ', []), 'spaces', 'a single space is spaces, not empty');
  assert.equal(validRoomTitle('Seminar', ['seminar']), 'taken');
  assert.equal(validRoomTitle('seminar', ['Journal']), '');
  assert.equal(validRoomTitle('', ['']), 'empty', 'empty is checked first');
  assert.equal(validRoomTitle('x'.repeat(81), ['x'.repeat(81)]), 'too_long', 'length is checked before taken');
});

const measure = {
  messages: (v, max = 100) => ({ log_bytes: v, log_max: max }),
  files: (v, max = 100) => ({ blob_bytes: v, blob_max: max }),
  'file count': (v, max = 100) => ({ blobs: v, blobs_max: max }),
};
const LEVEL_AT = { 0: 'ok', 79: 'ok', 80: 'near', 94: 'near', 95: 'high', 99: 'high', 100: 'full' };
for (const [what, make] of Object.entries(measure)) {
  test(`roomUsage: ${what} at each threshold`, () => {
    for (const [value, level] of Object.entries(LEVEL_AT)) {
      assert.deepEqual(roomUsage(make(Number(value))), { level, percent: Number(value), what }, `${what} at ${value}`);
    }
  });
}

test('roomUsage: the highest of the three ratios wins, and ties keep the first', () => {
  assert.deepEqual(roomUsage({ log_bytes: 10, log_max: 100, blob_bytes: 96, blob_max: 100, blobs: 1, blobs_max: 10 }), { level: 'high', percent: 96, what: 'files' });
  assert.deepEqual(roomUsage({ log_bytes: 80, log_max: 100, blob_bytes: 80, blob_max: 100 }), { level: 'near', percent: 80, what: 'messages' });
});

test('roomUsage: percentages are floored integers', () => {
  assert.deepEqual(roomUsage({ log_bytes: 79, log_max: 99 }), { level: 'ok', percent: 79, what: 'messages' });
  assert.deepEqual(roomUsage({ log_bytes: 4, log_max: 5 }), { level: 'near', percent: 80, what: 'messages' });
});

test('roomUsage: a zero max is ignored, a missing usage is ok at zero', () => {
  assert.deepEqual(roomUsage({ log_bytes: 5, log_max: 0, blob_bytes: 50, blob_max: 0 }), { level: 'ok', percent: 0, what: '' });
  assert.deepEqual(roomUsage({ log_bytes: 10, log_max: 100, blob_bytes: 50, blob_max: 0 }), { level: 'ok', percent: 10, what: 'messages' });
  assert.deepEqual(roomUsage(undefined), { level: 'ok', percent: 0, what: '' });
  assert.deepEqual(roomUsage(null), { level: 'ok', percent: 0, what: '' });
});

test('roomUsageText: the near, high and full lines, and nothing when ok', () => {
  assert.equal(roomUsageText('seminar', { level: 'near', percent: 82, what: 'files' }), 'seminar is 82 % full (files)');
  assert.equal(roomUsageText('seminar', { level: 'high', percent: 95, what: 'messages' }), 'seminar is 95 % full (messages) — ask the server operator');
  assert.equal(roomUsageText('seminar', { level: 'full', percent: 100, what: 'file count' }), 'This group is full — ask the server operator');
  assert.equal(roomUsageText('seminar', { level: 'ok', percent: 10, what: 'messages' }), '');
});

test('roomActions: an ordinary view has none', () => {
  assert.equal(roomActions({ server: SRV, owner: BEN, chat: 'x', state: 'live', access: 'read', title: 'x' }), null);
});

test('roomActions: general and a live direct chat have no leave and no rename', () => {
  assert.deepEqual(roomActions({ kind: 'general', state: 'live', title: 'general' }), { rename: false, leave: null });
  assert.deepEqual(roomActions({ kind: 'direct', state: 'live', title: '' }), { rename: false, leave: null });
});

test('roomActions: a live group can be renamed and left, with its confirm texts', () => {
  const actions = roomActions({ kind: 'group', state: 'live', title: 'seminar' });
  assert.equal(actions.rename, true);
  assert.equal(actions.leave.label, 'Leave group');
  assert.equal(actions.leave.confirm(false), 'Leave seminar?');
  assert.equal(actions.leave.confirm(true), 'You are the last member. Leaving deletes seminar and its messages for everyone.');
});

test('roomActions: an ended direct chat is a local copy removal with the received-chat text', () => {
  const actions = roomActions({ kind: 'direct', state: 'ended', title: '' });
  assert.equal(actions.rename, false);
  assert.equal(actions.leave.label, 'Remove local copy');
  assert.equal(actions.leave.confirm(false), SHARED_CHAT_REMOVE_MESSAGE);
  assert.equal(actions.leave.confirm(true), SHARED_CHAT_REMOVE_MESSAGE);
});

test('roomActions: an ended group is also only a local copy removal', () => {
  const actions = roomActions({ kind: 'group', state: 'ended', title: 'seminar' });
  assert.equal(actions.rename, false);
  assert.equal(actions.leave.label, 'Remove local copy');
});

// Coverage of the empty-input defaults and tie-breaks (G4 new-code rule).
test('sections: absent lists and fields read as empty', () => {
  assert.deepEqual(hubSections(undefined, undefined, undefined, undefined), []);
  const bare = hubSections([{ server: SRV, self: ADA }], [], servers, {});
  assert.equal(bare[0].label, 'Server · ' + SRV, 'without a subscription the server id stands in for the name');
  assert.deepEqual(bare[0].rooms, []);
  assert.deepEqual(bare[0].people, []);
  const rooms = hubSections([{ server: SRV, self: ADA, rooms: [{ chat: 'c1', title: 'Lone', kind: 'group', joined: true }], seats: [] }], [], servers, {});
  assert.equal(rooms[0].rooms[0].memberCount, 0);
});

test('sections: servers with the same name are ordered by id', () => {
  const same = [
    { server: SRV, self: ADA, rooms: [], seats: [] },
    { server: SRV2, self: ADA, rooms: [], seats: [] },
  ];
  const named = [base({ server: SRV, chat: 'x', generation: 'z', title: 't', kind: 'general', server_name: 'lab' }), base({ server: SRV2, owner: SRV2, chat: 'y', generation: 'z', title: 't', kind: 'general', server_name: 'lab' })];
  const sections = hubSections(same, named, [{ id: SRV, delivery: 'ok' }, { id: SRV2, delivery: 'ok' }], {});
  assert.deepEqual(sections.map(s => s.key), ['server/' + SRV2, 'server/' + SRV]);
});

test('people: seats with the same name are ordered by seat id', () => {
  const twins = { server: SRV, self: ADA, rooms: [], seats: [{ id: DANA, name: 'Same' }, { id: CHEN, name: 'Same' }] };
  const [s] = hubSections([twins], [], servers, {});
  assert.deepEqual(s.people.map(p => p.id), [CHEN, DANA]);
});

test('people: an ended chat with yourself, or with no members, is not a left entry', () => {
  const selfEnded = base({ chat: 'chat-self-ended', generation: 'g9', title: '', kind: 'direct', state: 'ended', peer: { seat: ADA, name: 'Ada' } });
  const noPeer = base({ chat: 'chat-none', generation: 'g8', title: '', kind: 'direct', state: 'ended' });
  const [s] = hubSections([{ server: SRV, self: ADA, rooms: [], seats: [{ id: ADA, name: 'Ada' }] }], [selfEnded, noPeer], servers, {});
  assert.deepEqual(s.people.map(p => p.label), ['Ada (you)', 'Someone · left'], 'the ended chat with yourself is not a left entry; one with no known peer is');
});

test('people: a left chat falls back to its owner name, and a live chat with no members matches nobody', () => {
  const ownerNamed = base({ owner: BEN, chat: 'chat-benleft', generation: 'g7', title: '', kind: 'direct', state: 'ended', owner_name: 'Ben x', peer: { seat: DANA }});
  const noMembers = base({ chat: 'chat-nomembers', generation: 'g6', title: '', kind: 'direct', state: 'live' });
  const [s] = hubSections([{ server: SRV, self: ADA, rooms: [], seats: [{ id: ADA, name: 'Ada' }, { id: BEN, name: 'Ben' }] }], [ownerNamed, noMembers], servers, {});
  assert.deepEqual(s.people.map(p => p.label), ['Ada (you)', 'Ben', 'Ben x · left']);
  assert.equal(s.people[1].activityId, null, 'a live chat without members matches no person');
});

test('header and entries without options draw no icon', () => {
  const [lab] = hubSections([dirLab], subs, servers, people);
  const [fold, plus] = buttons(hubHeaderHTML(lab, false));
  assert.equal(plus.inner, '');
  assert.match(fold.inner, /foldlabel/);
  const unjoined = lab.rooms.find(r => r.label === 'journal-club');
  const [group] = buttons(hubEntryHTML(unjoined));
  assert.equal(group.inner.includes('data-icon'), false);
  assert.match(group.inner, /hub-join/);
  const [person] = buttons(hubEntryHTML({ kind: 'direct', id: CHEN, label: 'Chen', joined: false, memberCount: 2, activityId: null }));
  assert.equal(person.inner.includes('data-icon'), false);
  assert.equal(attr(person.attrs, 'aria-label'), 'Chen, direct chat');
});

test('validRoomTitle: others default to none', () => {
  assert.equal(validRoomTitle('seminar'), '');
  assert.equal(validRoomTitle('seminar', undefined), '');
});

test('people: left chats are ordered by their labels', () => {
  const ERIN = '55555555555555555555555555555555';
  const erin = base({ chat: 'chat-erin', generation: 'g10', title: '', kind: 'direct', state: 'ended', peer: { seat: ERIN, name: 'Erin' } });
  const [s] = hubSections([{ server: SRV, self: ADA, rooms: [], seats: [{ id: ADA, name: 'Ada' }] }], [erin, danaSub], servers, {});
  assert.deepEqual(s.people.map(p => p.label), ['Ada (you)', 'Dana · left', 'Erin · left']);
});

// G4 fix-up V1–V3 (red): a direct chat is named by its peer, not its members;
// an ended chat whose peer is unknown or gone stays listed as "· left"; several
// subscriptions for one room or person prefer the live one, then the newest.
test('V2: a person is matched by the peer of a direct view, not its members', () => {
  const peerOnly = base({ chat: 'chat-peer-only', generation: 'g20', title: '', kind: 'direct', state: 'live', peer: { seat: BEN, name: 'Ben' }, members: [{ seat: ADA, access: 'write' }] });
  const [s] = hubSections([dirLab], [peerOnly], servers, {});
  const ben = s.people.find(p => p.id === BEN);
  assert.equal(ben.joined, true);
  assert.equal(ben.activityId, sharedActivityId(peerOnly));
});

test('V2: an ended chat whose peer is gone is listed at the end as "· left" by the peer seat', () => {
  const gone = base({ chat: 'chat-gone', generation: 'g21', title: '', kind: 'direct', state: 'ended', peer: { seat: DANA, name: 'Dana' } });
  const [s] = hubSections([dirLab], [gone], servers, {});
  const last = s.people[s.people.length - 1];
  assert.equal(last.label, 'Dana · left');
  assert.equal(last.id, DANA);
  assert.equal(last.activityId, sharedActivityId(gone));
});

test('V2: an ended chat with a peer that is unknown is listed as "Someone · left" by its chat id', () => {
  const unknown = base({ chat: 'chat-unknown', generation: 'g22', title: '', kind: 'direct', state: 'ended' });
  const [s] = hubSections([dirLab], [unknown], servers, {});
  const last = s.people[s.people.length - 1];
  assert.equal(last.label, 'Someone · left');
  assert.equal(last.id, 'chat-unknown');
});

test('V3: a room with an old ended and a new live subscription shows the live one', () => {
  const oldEnded = base({ chat: 'seminar-chat', generation: 'old', title: 'seminar', kind: 'group', state: 'ended', first_seen: '2026-11-01T00:00:00Z' });
  const newLive = base({ chat: 'seminar-chat', generation: 'new', title: 'seminar', kind: 'group', state: 'live', first_seen: '2026-11-20T00:00:00Z' });
  const [s] = hubSections([dirLab], [oldEnded, newLive], servers, {});
  const seminar = s.rooms.find(r => r.id === 'seminar-chat');
  assert.equal(seminar.activityId, sharedActivityId(newLive));
  assert.equal(seminar.ended, false);
});

test('V3: two ended subscriptions for one person prefer the newest first_seen', () => {
  const older = base({ chat: 'chat-old', generation: 'o1', title: '', kind: 'direct', state: 'ended', peer: { seat: CHEN, name: 'Chen' }, first_seen: '2026-11-02T00:00:00Z' });
  const newer = base({ chat: 'chat-new', generation: 'o2', title: '', kind: 'direct', state: 'ended', peer: { seat: CHEN, name: 'Chen' }, first_seen: '2026-11-09T00:00:00Z' });
  const [s] = hubSections([dirLab], [older, newer], servers, {});
  const chen = s.people.find(p => p.id === CHEN);
  assert.equal(chen.activityId, sharedActivityId(newer));
});

test('V3: a live person subscription beats an ended one, whatever the dates', () => {
  const ended = base({ chat: 'chat-e', generation: 'e1', title: '', kind: 'direct', state: 'ended', peer: { seat: BEN, name: 'Ben' }, first_seen: '2026-11-30T00:00:00Z' });
  const live = base({ chat: 'chat-l', generation: 'l1', title: '', kind: 'direct', state: 'live', peer: { seat: BEN, name: 'Ben' }, first_seen: '2026-11-01T00:00:00Z' });
  const [s] = hubSections([dirLab], [ended, live], servers, {});
  assert.equal(s.people.find(p => p.id === BEN).activityId, sharedActivityId(live));
});

test('V3: a subscription without first_seen is older than a dated one, in either order', () => {
  const undated = base({ chat: 'seminar-chat', generation: 'u1', title: 'seminar', kind: 'group', state: 'ended' });
  const dated = base({ chat: 'seminar-chat', generation: 'd1', title: 'seminar', kind: 'group', state: 'ended', first_seen: '2026-11-05T00:00:00Z' });
  for (const order of [[undated, dated], [dated, undated]]) {
    const [s] = hubSections([dirLab], order, servers, people);
    assert.equal(s.rooms.find(r => r.id === 'seminar-chat').activityId, sharedActivityId(dated));
  }
});

// C1: hubStatusText is flags only. The descriptor lives in hubKindText.
// D3: a direct chat whose peer needs to update says so; an ended chat stays "Ended".
test('D3: hubStatusText says "needs to update" for a direct chat whose peer is not capable', () => {
  const section = { serverName: 'lab' };
  assert.equal(hubStatusText(section, { kind: 'direct', ended: false, memberCount: 2, usage: roomUsage(), needsUpdate: true }), 'Needs to update');
  assert.equal(hubStatusText(section, { kind: 'direct', ended: true, memberCount: 2, usage: roomUsage(), needsUpdate: true }), 'Ended');
  assert.equal(hubStatusText(section, { kind: 'direct', ended: false, memberCount: 2, usage: roomUsage({ log_bytes: 95, log_max: 100 }), needsUpdate: true }), 'Needs to update · 95 % full');
});

test('C1: hubStatusText says only what needs attention, with the limit words when high or full', () => {
  const section = { serverName: 'lab' };
  assert.equal(hubStatusText(section, { kind: 'direct', ended: false, memberCount: 2, usage: roomUsage() }), '');
  assert.equal(hubStatusText(section, { kind: 'general', ended: false, memberCount: 4, usage: roomUsage() }), '');
  assert.equal(hubStatusText(section, { kind: 'group', ended: false, memberCount: 5, usage: roomUsage() }), '');
  assert.equal(hubStatusText(section, { kind: 'direct', ended: true, memberCount: 2, usage: roomUsage() }), 'Ended');
  assert.equal(hubStatusText(section, { kind: 'group', ended: true, memberCount: 5, usage: roomUsage() }), 'Ended');
  assert.equal(hubStatusText(section, { kind: 'group', ended: false, memberCount: 2, usage: roomUsage({ log_bytes: 95, log_max: 100 }) }), '95 % full');
  assert.equal(hubStatusText(section, { kind: 'group', ended: false, memberCount: 2, usage: roomUsage({ log_bytes: 100, log_max: 100 }) }), 'Full');
  assert.equal(hubStatusText(section, { kind: 'group', ended: false, memberCount: 2, usage: roomUsage({ log_bytes: 80, log_max: 100 }) }), '', 'near is not shown in the status line');
  assert.equal(hubStatusText(section, { kind: 'group', ended: true, memberCount: 2, usage: roomUsage({ log_bytes: 95, log_max: 100 }) }), 'Ended · 95 % full');
  assert.equal(hubStatusText(section, { kind: 'group', ended: true, memberCount: 2, usage: roomUsage({ log_bytes: 100, log_max: 100 }) }), 'Ended · Full');
});

test('C1: hubKindText is the descriptor for each kind and ignores ended, usage and needsUpdate', () => {
  const section = { serverName: 'lab' };
  const noisy = { ended: true, needsUpdate: true, usage: roomUsage({ log_bytes: 100, log_max: 100 }) };
  assert.equal(hubKindText(section, { kind: 'direct', memberCount: 2, ...noisy }), 'Direct chat');
  assert.equal(hubKindText(section, { kind: 'general', memberCount: 4, ...noisy }), 'Everyone on lab');
  assert.equal(hubKindText(section, { kind: 'group', memberCount: 1, ...noisy }), 'Group · 1 member');
  assert.equal(hubKindText(section, { kind: 'group', memberCount: 2, ended: false, needsUpdate: false, usage: roomUsage() }), 'Group · 2 members');
});

// G6b (review-G6 B1, B2, B5): the compact entry's icon is sized like a card's
// (the agent-logo class), counts are singular at one, and the server (+) is the
// Activities plus button's round style.
test('G6b B1: a compact entry carries the agent-logo class for its icon', () => {
  const [btn] = buttons(hubEntryHTML({ kind: 'group', id: 'journal-chat', label: 'journal-club', joined: false, memberCount: 5, activityId: null }, { icons: ICONS }));
  assert.match(btn.inner, /<span class="agent-logo">/);
});

test('G6b B2: one member is singular, several are plural, in the descriptor and the join label', () => {
  assert.equal(hubKindText({ serverName: 'lab' }, { kind: 'group', ended: false, memberCount: 1, usage: roomUsage() }), 'Group · 1 member');
  assert.equal(hubKindText({ serverName: 'lab' }, { kind: 'group', ended: false, memberCount: 2, usage: roomUsage() }), 'Group · 2 members');
  const [btn] = buttons(hubEntryHTML({ kind: 'group', id: 'journal-chat', label: 'journal-club', joined: false, memberCount: 1, activityId: null }, { icons: ICONS }));
  assert.equal(attr(btn.attrs, 'aria-label'), 'Join journal-club, 1 member');
});

test('G6b B5: the server (+) carries the Activities plus class', () => {
  const [, plus] = buttons(hubHeaderHTML({ key: 'server/' + SRV, server: SRV, serverName: 'lab', label: 'Server · lab', offline: false, unread: false, unreadUnknown: false, rooms: [], people: [] }, false, { icons: ICONS }));
  assert.match(plus.attrs, /class="plus hub-new"/);
});

// G7 pins (else-less if arms the branch gate cannot see): the false arm of
// pickSubscription's live test. A live subscription listed first keeps its place
// against a later ended one for the same room.
test('G7 pin: a live subscription listed first stays chosen over a later ended one', () => {
  const newLive = base({ chat: 'seminar-chat', generation: 'new', title: 'seminar', kind: 'group', state: 'live', first_seen: '2026-11-20T00:00:00Z' });
  const oldEnded = base({ chat: 'seminar-chat', generation: 'old', title: 'seminar', kind: 'group', state: 'ended', first_seen: '2026-11-01T00:00:00Z' });
  const [s] = hubSections([dirLab], [newLive, oldEnded], servers, {});
  const seminar = s.rooms.find(r => r.id === 'seminar-chat');
  assert.equal(seminar.activityId, sharedActivityId(newLive));
  assert.equal(seminar.ended, false);
});

// G9 P1 (plan §2.5): a roster seat missing from directory.capable_seats is marked
// "needs to update" when the list says which seats are capable. Never for self;
// never when the list is absent.
test('P1: a roster seat missing from capable_seats needs to update; capable seats and self do not', () => {
  const [s] = hubSections([dirLab], subs, servers, {});
  const person = id => s.people.find(p => p.id === id);
  assert.equal(person(CHEN).needsUpdate, true);
  assert.equal(person(BEN).needsUpdate, false);
  assert.equal(person(ADA).needsUpdate, false);
});

test('P1: without a capable_seats list nobody is marked', () => {
  const { capable_seats, ...noList } = dirLab;
  const [s] = hubSections([noList], subs, servers, {});
  assert.ok(s.people.length > 0);
  assert.equal(s.people.some(p => p.needsUpdate), false);
});

test('P1: the hint is a muted suffix on the open button, and its aria text says the same', () => {
  const html = hubEntryHTML({ kind: 'direct', id: CHEN, label: 'Chen', server: SRV, joined: false, memberCount: 2, activityId: null, needsUpdate: true }, { icons: ICONS });
  assert.match(html, /<span class="hub-name">Chen<\/span><span class="hub-update">· needs to update<\/span>/);
  assert.match(html, /aria-label="Chen, direct chat, needs to update"/);
  const plain = hubEntryHTML({ kind: 'direct', id: BEN, label: 'Ben', server: SRV, joined: false, memberCount: 2, activityId: null, needsUpdate: false }, { icons: ICONS });
  assert.equal(plain.includes('hub-update'), false);
});
