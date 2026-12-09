/* Share sheet and status line. There is no share button: the card menu calls
 * openFor(id). The status line names the people, and #sharepeople lists them all.
 *
 * api, doc, openSheet, closeSheets, and now are injected. This file does not
 * touch document, window, or fetch. Server and share reads run on one queue.
 * A newer select drops an older answer. Seats reads are tracked beside the
 * queue so a later choice can drop an earlier roster. settled() waits for both.
 * A click that sends a request starts it before the handler returns.
 */
import { esc } from "./format.js";

const SERVERS = "/api/team/servers";
const INTERVAL = 10000;
const LEFT = "a server you left";

export const SHARE_ICON = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="6" cy="12" r="2"></circle><circle cx="18" cy="6" r="2"></circle><circle cx="18" cy="18" r="2"></circle><path d="M8 11.2 15.2 7.2"></path><path d="M8 12.8 15.2 16.8"></path></svg>';

const ERROR_TEXT = {
  unreachable: "The server could not be reached.",
  bad_server: "That address no longer answers as this server.",
  refused: "The server ended this computer's access.",
  unknown_member: "Someone in the list has left the server. Open the sheet again.",
  server_full: "The server has no room for another shared chat.",
  too_many: "This computer shares too many chats. Stop one first.",
  no_history: "This chat has nothing to share yet.",
  not_active: "Sharing of this chat has ended. Stop it, then share again.",
  share_fixed: "Stop sharing first to change the server or the scope.",
  share_changed: "Sharing changed. Close this sheet and review it again.",
  store_unavailable: "This computer could not save the change. Try again.",
  lane_share: "This chat is shared through its lane.",
};

export function laneCountLine(open, archived, shared){
  const n = open || 0;
  const head = shared
    ? (n === 1 ? "1 chat shared" : n + " chats shared")
    : (n === 1 ? "Shares 1 chat now" : "Shares " + n + " chats now");
  const tail = "new chats in this lane are shared automatically";
  if (!archived) return head + " · " + tail;
  const mid = archived === 1 ? "1 archived chat stays private" : archived + " archived chats stay private";
  return head + " · " + mid + " · " + tail;
}

const SHOWN_NAMES = 3;

function sortedNames(names) {
  return [...names].sort((a, b) => a.localeCompare(b, undefined, { sensitivity: "base" }));
}

export function sharedWithText(names, count) {
  if (!Array.isArray(names) || names.length === 0 || names.length !== count) return String(count);
  const sorted = sortedNames(names);
  if (sorted.length > SHOWN_NAMES) {
    return sorted.slice(0, SHOWN_NAMES).join(", ") + " and " + (sorted.length - SHOWN_NAMES) + " more";
  }
  if (sorted.length === 1) return sorted[0];
  return sorted.slice(0, -1).join(", ") + " and " + sorted[sorted.length - 1];
}

function sharesForNode(shares, node) {
  const have = [];
  for (const share of shares) {
    if (share.node === node) have.push(share);
  }
  return have;
}

/* A lane adopts an individual share only when it is the chat's one active share on this server.
   sharedWithText joins the chat titles and the people who then lose access. */
export function laneAdoptionLine(chats, shares, lane) {
  const taken = [];
  for (const chat of chats) {
    const have = sharesForNode(shares, chat.id);
    if (have.length !== 1) continue;
    const share = have[0];
    if (!share.lane && share.state === "active" && share.server === lane.server) taken.push(chat);
  }
  if (taken.length === 0) return "";
  const titles = [];
  for (const chat of taken) titles.push(chat.title);
  let line = "Takes over " + sharedWithText(titles, titles.length) + ".";
  const keep = new Set();
  for (const member of lane.members) keep.add(member.seat);
  const seen = new Set();
  const losers = [];
  for (const chat of taken) {
    for (const member of sharesForNode(shares, chat.id)[0].members) {
      const seat = member.seat;
      if (keep.has(seat) || seen.has(seat)) continue;
      seen.add(seat);
      losers.push(seat);
    }
  }
  if (losers.length === 0) return line;
  const named = [];
  for (const seat of losers) {
    const name = lane.names[seat];
    if (typeof name !== "string") {
      const verb = losers.length === 1 ? " loses access." : " lose access.";
      const who = losers.length === 1 ? "1 person" : losers.length + " people";
      return line + " " + who + verb;
    }
    named.push(name);
  }
  const verb = losers.length === 1 ? " loses access." : " lose access.";
  return line + " " + sharedWithText(named, named.length) + verb;
}

export function shareStatusText(view, serverName, names) {
  const count = (view.members || []).length;
  const name = serverName;
  const shared = "Shared with " + sharedWithText(names, count);
  if (view.state === "stopping") return "Stopping sharing…";
  if (view.state === "lost") return "Sharing ended on " + name;
  if (view.state === "full") return "Sharing paused · " + name + " is full";
  if (view.delivery === "offline") {
    return shared + " · " + name + " · offline, will retry";
  }
  if (view.delivery === "refused") {
    return "Sharing stopped · " + name + " ended this computer's access";
  }
  if (view.delivery === "changed") {
    return "Sharing paused · " + name + " is not the same server";
  }
  return shared + " · " + name;
}

function peopleText(serverName, names, count) {
  const head = "Shared with (" + serverName + "): ";
  if (names && names.length > 0) return head + sortedNames(names).join(", ");
  return head + count + (count === 1 ? " person" : " people");
}

/* Seats from GET /api/team/servers/{id}/seats. Null when the body is invalid. */
export function parseSeats(body) {
  if (!body || !Array.isArray(body.seats) || typeof body.self !== "string" || !body.self ||
      body.seats.some(seat => !seat || typeof seat.id !== "string" || !seat.id || typeof seat.name !== "string")) {
    return null;
  }
  return { self: body.self, seats: body.seats.map(seat => ({ id: seat.id, name: seat.name })) };
}

export function shareErrorText(code) {
  return ERROR_TEXT[code] || "That did not work. Try again.";
}

export function createShareFeature({ api, doc, openSheet, closeSheets, now, onChange = () => {}, laneFacts, onLanes = () => {} }) {
  const $ = (sel) => doc.querySelector(sel);

  let destroyed = false;
  let joined = [];
  let selected = "";
  let view = null;
  let sheetNode = "";
  let armed = false;
  let sheetBusy = false;
  let generation = 0;
  let pendingLoads = 0;
  let lastLoadAt = 0;
  let seatsGen = 0;
  let drawnNode = "";
  let drawnShare = "";
  let drawnMembers = [];
  let seatsReady = false;
  let chain = Promise.resolve();
  let sheetKind = "chat";
  let laneTarget = "";
  let laneView = null;
  let laneShares = [];
  let laneFlight = false;
  let laneTicket = 0;
  let chatShares = [];
  const side = new Set();
  const cleanups = [];
  const names = new Map();
  const asked = new Map();
  let pendingOpen = "";
  let loadedGen = -1;

  function enqueue(fn) {
    chain = chain.then(fn);
    return chain;
  }

  function track(pending) {
    side.add(pending);
    pending.finally(() => {
      side.delete(pending);
    });
  }

  function stale(gen) {
    return gen !== generation;
  }

  function serverList(body) {
    if (body && Array.isArray(body.servers)) return body.servers;
    return [];
  }

  function nameOf(id) {
    for (const server of joined) {
      if (server.id === id) return server.name;
    }
    return LEFT;
  }

  function hideControls() {
    $("#sharestatus").hidden = true;
    setPeople("");
  }

  function setPeople(text) {
    const people = $("#sharepeople");
    if (!people) return;
    people.hidden = text === "";
    people.textContent = text;
  }

  function rememberNames(server, seats) {
    const known = new Map();
    for (const seat of seats) known.set(seat.id, seat.name);
    names.set(server, known);
  }

  /* Names of the view's members in roster order, or null while any is unknown. */
  function memberNames(current) {
    const known = names.get(current.server);
    const out = [];
    for (const member of current.members || []) {
      if (!member || !known || !known.has(member.seat)) return null;
      out.push(known.get(member.seat));
    }
    return out;
  }

  /* One seats read per server for each distinct set of unknown members. */
  function askNames(current) {
    const known = names.get(current.server);
    const unknown = (current.members || []).filter(member => member && (!known || !known.has(member.seat))).map(member => member.seat);
    if (unknown.length === 0) return;
    const key = unknown.sort().join("\n");
    const server = current.server;
    if (asked.get(server) === key) return;
    asked.set(server, key);
    const node = selected;
    track(api(SERVERS + "/" + server + "/seats").then(
      (body) => {
        const roster = parseSeats(body);
        if (destroyed || !roster) return;
        rememberNames(server, roster.seats);
        if (node === selected) paintHeader();
      },
      () => {},
    ));
  }

  function paintHeader() {
    const status = $("#sharestatus");
    if (joined.length === 0 || !view) {
      status.hidden = true;
      setPeople("");
      return;
    }
    askNames(view);
    const serverName = nameOf(view.server);
    const list = memberNames(view);
    const line = shareStatusText(view, serverName, list);
    status.hidden = false;
    status.textContent = line;
    setPeople(line.startsWith("Shared with") ? peopleText(serverName, list, (view.members || []).length) : "");
  }

  /* A card asks for the sheet after select(id). It opens once that load lands. */
  function settleOpen(gen, node, err) {
    loadedGen = gen;
    if (pendingOpen !== node) return;
    pendingOpen = "";
    onOpen();
    if (err && err.status !== 404) showNote(codeOf(err));
  }

  function openFor(id) {
    if (destroyed) return;
    if (id === selected && loadedGen === generation) {
      onOpen();
      return;
    }
    pendingOpen = id;
  }

  function hasServers() {
    return joined.length > 0;
  }

  function beginLoad(node) {
    const gen = ++generation;
    pendingLoads += 1;
    lastLoadAt = now();
    const listed = api(SERVERS);
    return enqueue(async () => {
      try {
        await runLoad(gen, node, listed);
      } finally {
        pendingLoads -= 1;
      }
    });
  }

  async function runLoad(gen, node, listedPromise) {
    let listed = null;
    let serverErr = null;
    try {
      listed = await listedPromise;
    } catch (err) {
      serverErr = err;
    }
    if (stale(gen)) return;
    if (serverErr) {
      if (serverErr.status === 404) onChange(node, null);
      settleOpen(gen, node, serverErr);
      return;
    }
    let shareBody = null;
    let shareErr = null;
    try {
      shareBody = await api("/api/team/shares/" + node);
    } catch (err) {
      shareErr = err;
    }
    if (stale(gen)) return;
    joined = serverList(listed);
    if (shareErr) {
      if (shareErr.status === 404) {
        view = null;
        onChange(node, null);
        paintHeader();
      }
      refreshLanes(gen);
      settleOpen(gen, node, shareErr);
      return;
    }
    view = shareBody && typeof shareBody === "object" ? shareBody : null;
    onChange(node, view);
    paintHeader();
    refreshLanes(gen);
    settleOpen(gen, node, null);
  }

  function refreshLanes(gen) {
    if (typeof laneFacts !== "function") return;
    const pending = api("/api/team/lane-shares").then(
      (body) => {
        if (stale(gen)) return;
        laneShares = body && Array.isArray(body.lane_shares) ? body.lane_shares : [];
        onLanes();
        reconcileLane();
      },
      () => {},
    );
    track(pending);
  }

  function reconcileLane() {
    if (laneFlight) return;
    for (const share of laneShares) {
      if (!share || share.state !== "active") continue;
      const facts = laneFacts(share.lane);
      if (!facts) continue;
      const color = String(facts.color).toLowerCase();
      if (facts.name === share.name && color === share.color) continue;
      laneFlight = true;
      const pending = api("/api/team/lane-shares/" + share.lane, {
        method: "PUT",
        body: JSON.stringify({
          server: share.server,
          scope: share.scope,
          members: share.members,
          name: facts.name,
          color,
          excluded: facts.archived,
        }),
      });
      const done = () => { laneFlight = false; };
      track(pending.then(done, done));
      return;
    }
  }

  function select(node) {
    if (destroyed) return;
    const shown = sheetNode;
    if (node !== selected) { view = null; hideControls(); pendingOpen = ""; }
    selected = node;
    if (shown && shown !== node) {
      sheetNode = "";
      closeSheets();
    }
    if (!node) { generation++; return; }
    return beginLoad(node);
  }

  function ensureSelected(node) {
    if (node !== selected) return select(node);
  }

  function tick() {
    if (destroyed) return;
    if (!selected) return;
    if (pendingLoads > 0) return;
    if (now() - lastLoadAt < INTERVAL) return;
    return beginLoad(selected);
  }

  function clearNote() {
    const note = $("#sh_note");
    note.textContent = "";
    note.hidden = true;
  }

  function showNote(code) {
    const note = $("#sh_note");
    note.textContent = shareErrorText(code);
    note.hidden = false;
  }

  function codeOf(err) {
    let body;
    try {
      body = JSON.parse(err.message);
    } catch {
      return "";
    }
    if (!body || typeof body.error !== "string") return "";
    return body.error;
  }

  function setApply(text, hidden, disabled) {
    const apply = $("#sh_apply");
    apply.hidden = hidden;
    apply.disabled = disabled;
    apply.textContent = text;
  }

  function setStop(hidden) {
    const stop = $("#sh_stop");
    stop.hidden = hidden;
    stop.disabled = false;
    stop.textContent = "Stop sharing";
  }

  function serverFields() {
    let html = "<fieldset><legend>Server</legend>";
    for (let i = 0; i < joined.length; i++) {
      const server = joined[i];
      const checked = i === 0 ? " checked" : "";
      html += '<label><input type="radio" name="sh_server" value="' + esc(server.id) + '"' +
        checked + ">" + esc(server.name) + "</label>";
    }
    html += "</fieldset>";
    return html;
  }

  function scopeFields() {
    return '<fieldset><legend>What to share</legend>' +
      '<label><input type="radio" name="sh_scope" value="from_now" checked>From now on</label>' +
      '<label><input type="radio" name="sh_scope" value="all">Entire history</label>' +
      "</fieldset>" +
      "<p>Prompts and answers only.</p>" +
      "<p>Tool details stay on this computer.</p>";
  }

  function accessOf(seatId) {
    for (const member of drawnMembers) {
      if (!member || member.seat !== seatId) continue;
      if (member.access === "write") return "write";
      if (member.access === "read") return "read";
      return "";
    }
    return "";
  }

  function personRow(seat) {
    const checked = accessOf(seat.id) ? " checked" : "";
    return '<label><input type="checkbox" data-seat="' + esc(seat.id) + '"' + checked + '>' + esc(seat.name) + '</label>';
  }

  function activeView() {
    return sheetKind === "lane" ? laneView : view;
  }

  function paintTitle() {
    const title = $("#sh_title");
    if (!title) return;
    title.textContent = sheetKind === "lane" ? "Share lane" : "Share chat";
  }

  function nameObject(server) {
    const known = names.get(server);
    const out = {};
    if (!known) return out;
    for (const [seat, name] of known) out[seat] = name;
    return out;
  }

  function adoptionLane() {
    const current = activeView();
    const server = current ? current.server : checkedValue("sh_server", firstServerId());
    const members = current ? current.members : chosenMembers();
    return { server, members, names: nameObject(server) };
  }

  function adoptionText() {
    const facts = laneFacts(laneTarget);
    const chats = Array.isArray(facts.chats) ? facts.chats : [];
    return laneAdoptionLine(chats, chatShares, adoptionLane());
  }

  function adoptHTML() {
    const text = adoptionText();
    if (!text) return "";
    return '<p data-lane-adopt>' + esc(text) + '</p>';
  }

  function findAdopt(root) {
    const stack = [...root.children];
    while (stack.length) {
      const node = stack.shift();
      if (Object.prototype.hasOwnProperty.call(node.dataset, "lane-adopt")) return node;
      for (const child of node.children) stack.push(child);
    }
    return null;
  }

  function paintAdoption() {
    if (sheetKind !== "lane") return;
    const node = findAdopt($("#sh_body"));
    if (!node) return;
    node.textContent = adoptionText();
  }

  function countHTML(sharedView) {
    if (sheetKind !== "lane") return "";
    const adopt = adoptHTML();
    if (sharedView) return "<p>" + esc(laneCountLine(sharedView.chats, sharedView.excluded, true)) + "</p>" + adopt;
    const facts = laneFacts(laneTarget);
    return "<p>" + esc(laneCountLine(facts.open || 0, facts.archived.length)) + "</p>" + adopt;
  }

  function renderNew(body) {
    body.innerHTML = serverFields() + scopeFields() + countHTML() + '<div id="sh_people">Loading people…</div>';
    setApply(sheetKind === "lane" ? "Share lane" : "Share chat", false, true);
    setStop(true);
    paintTitle();
  }

  function renderActive(body) {
    const current = activeView();
    const scope = current.scope === "all" ? "Entire history" : "From now on";
    body.innerHTML =
      "<p>" + esc(nameOf(current.server)) + "</p>" +
      "<p>" + scope + "</p>" +
      "<p>To change the server or the scope, stop sharing and share again.</p>" +
      countHTML(current) +
      '<div id="sh_people">Loading people…</div>' +
      "<p>Members keep what they already received.</p>";
    setApply("Save people", false, true);
    setStop(false);
    paintTitle();
  }

  function renderEnded(body) {
    const current = activeView();
    body.innerHTML =
      "<p>" + esc(shareStatusText(current, nameOf(current.server))) + "</p>" +
      "<p>Members keep what they already received.</p>";
    setApply("", true, true);
    setStop(false);
    paintTitle();
  }

  function renderStopping(body) {
    const current = activeView();
    body.innerHTML = "<p>" + esc(shareStatusText(current, nameOf(current.server))) + "</p>";
    setApply("", true, true);
    setStop(true);
    paintTitle();
  }

  function ownedLane() {
    for (const item of laneShares) {
      if (item && item.id === view.lane) return item;
    }
    return null;
  }

  function renderThrough(body) {
    const owned = ownedLane() || {};
    const facts = typeof laneFacts === "function" ? laneFacts(owned.lane) : null;
    const name = (facts && facts.name) || owned.name || "";
    body.innerHTML = "<p>Shared through lane " + esc(name) + "</p>" +
      '<button type="button" id="sh_lane">Open lane</button>';
    setApply("", true, true);
    setStop(true);
    paintTitle();
  }

  function renderSheet() {
    seatsGen += 1;
    seatsReady = false;
    const current = activeView();
    drawnMembers = current && Array.isArray(current.members) ? current.members.map(member => member && { ...member }) : [];
    armed = false;
    const body = $("#sh_body");
    if (sheetKind === "chat" && view && view.lane) renderThrough(body);
    else if (!current) renderNew(body);
    else if (current.state === "active") renderActive(body);
    else if (current.state === "lost" || current.state === "full") renderEnded(body);
    else renderStopping(body);
    rememberDrawn();
  }

  function shareToken(v) {
    if (!v) return "";
    return String(v.uid) + "\n" + String(v.generation) + "\n" + String(v.state) + "\n" + String(v.server) + "\n" + String(v.scope) + "\n" + String(v.shared_at);
  }

  function sheetNodeKey() {
    return sheetKind === "lane" ? laneTarget : selected;
  }

  function rememberDrawn() {
    drawnNode = sheetNodeKey();
    drawnShare = shareToken(activeView());
  }

  function wantsPeople() {
    if (sheetKind === "chat" && view && view.lane) return false;
    const current = activeView();
    if (!current) return true;
    return current.state === "active";
  }

  function checkedValue(name, fallback) {
    for (const input of $("#sh_body").querySelectorAll("input")) {
      if (input.name === name && input.checked) return input.value;
    }
    return fallback;
  }

  function firstServerId() {
    for (const server of joined) return server.id;
    return "";
  }

  function seatServer() {
    const current = activeView();
    if (current) return current.server;
    return checkedValue("sh_server", firstServerId());
  }

  function chosenMembers() {
    const members = [];
    for (const input of $("#sh_body").querySelectorAll("input")) {
      if (input.type === "checkbox" && input.dataset.seat && input.checked) {
        members.push({ seat: input.dataset.seat, access: accessOf(input.dataset.seat) || "write" });
      }
    }
    return members;
  }

  function laneExtra() {
    if (sheetKind !== "lane") return null;
    const facts = laneFacts(laneTarget);
    return {
      name: facts.name,
      color: String(facts.color).toLowerCase(),
      excluded: facts.archived,
    };
  }

  function putBody() {
    const current = activeView();
    const extra = laneExtra() || {};
    if (!current) {
      return {
        server: checkedValue("sh_server", firstServerId()),
        scope: checkedValue("sh_scope", "from_now"),
        members: chosenMembers(),
        ...extra,
      };
    }
    const baseline = Array.from($("#sh_body").querySelectorAll("input"))
      .filter(input => input.type === "checkbox" && input.dataset.seat && accessOf(input.dataset.seat))
      .map(input => input.dataset.seat);
    return {
      server: current.server,
      scope: current.scope,
      members: chosenMembers(),
      membership_only: { uid: current.uid, generation: current.generation, baseline },
      ...extra,
    };
  }

  function chosenServerJoined() {
    const id = checkedValue("sh_server", firstServerId());
    for (const server of joined) {
      if (server.id === id) return true;
    }
    return false;
  }

  function sheetDrifted() {
    const current = activeView();
    if (drawnNode !== sheetNodeKey()) return true;
    if (shareToken(current) !== drawnShare) return true;
    if (current && JSON.stringify(current.members || []) !== JSON.stringify(drawnMembers)) return true;
    if (drawnShare === "" && !chosenServerJoined()) return true;
    return false;
  }

  function abandonSheet() {
    if (joined.length === 0) {
      sheetNode = "";
      closeSheets();
      return;
    }
    showSheet();
    const note = $("#sh_note");
    note.textContent = "Sharing of this chat changed. Check and try again.";
    note.hidden = false;
  }

  function sameAsView() {
    for (const input of $("#sh_body").querySelectorAll("input")) {
      if (input.type === "checkbox" && input.dataset.seat && input.checked !== Boolean(accessOf(input.dataset.seat))) return false;
    }
    return true;
  }

  function syncApply() {
    $("#sh_apply").disabled = !seatsReady || (Boolean(activeView()) && sameAsView());
  }

  function applyShouldDisable() {
    return $("#sh_apply").hidden || !seatsReady || (Boolean(activeView()) && sameAsView());
  }

  function loadSeats(serverId) {
    const gen = ++seatsGen;
    seatsReady = false;
    syncApply();
    const node = selected;
    $("#sh_people").textContent = "Loading people…";
    const pending = api(SERVERS + "/" + serverId + "/seats").then(
      (body) => applySeats(gen, node, body, null, serverId),
      (err) => applySeats(gen, node, null, err, serverId),
    );
    track(pending);
  }

  function applySeats(gen, node, body, err, serverId) {
    if (gen !== seatsGen) return;
    if (node !== selected) return;
    const host = $("#sh_people");
    if (err) {
      host.textContent = shareErrorText(codeOf(err));
      syncApply();
      return;
    }
    const roster = parseSeats(body);
    if (!roster) {
      host.textContent = shareErrorText("");
      syncApply();
      return;
    }
    rememberNames(serverId, roster.seats);
    paintHeader();
    paintAdoption();
    const others = roster.seats.filter(seat => seat.id !== roster.self);
    if (drawnMembers.some(member => (member && (member.access === "read" || member.access === "write")) && !others.some(seat => seat.id === member.seat))) {
      host.textContent = shareErrorText("unknown_member");
      syncApply();
      return;
    }
    seatsReady = true;
    if (others.length === 0) {
      host.textContent = "Nobody else has joined this server yet.";
      syncApply();
      return;
    }
    host.innerHTML = others.map(personRow).join("");
    syncApply();
  }

  function showSheet() {
    clearNote();
    renderSheet();
    if (wantsPeople()) loadSeats(seatServer());
  }

  function onOpen() {
    sheetKind = "chat";
    sheetNode = selected;
    showSheet();
    openSheet("#sharesheet");
  }

  function onSheetChange(ev) {
    const target = ev.target;
    if (target.name === "sh_server") {
      disarmStop();
      loadSeats(target.value);
      return;
    }
    if (target.type === "checkbox" && target.dataset.seat) {
      syncApply();
      if (sheetKind === "lane" && !activeView()) paintAdoption();
    }
  }

  function onSheetClick(ev) {
    if (ev.target.id === "sh_lane") {
      openLane(ownedLane().lane);
      return;
    }
    if (ev.target === $("#sh_stop")) {
      onStop();
      return;
    }
    disarmStop();
    if (ev.target === $("#sh_apply")) onApply();
  }

  function disarmStop() {
    if (!armed) return;
    armed = false;
    $("#sh_stop").textContent = "Stop sharing";
  }

  function onStop() {
    if (sheetBusy) return;
    const stop = $("#sh_stop");
    if (!armed) {
      armed = true;
      stop.textContent = "Confirm stop";
      if (doc.activeElement === stop) stop.focus();
      return;
    }
    if (sheetDrifted()) {
      abandonSheet();
      return;
    }
    sheetBusy = true;
    $("#sh_apply").disabled = true;
    stop.disabled = true;
    const node = selected;
    const kind = sheetKind;
    const pending = api(targetPath(), { method: "DELETE" });
    enqueue(() => finishDelete(pending, node, kind));
  }

  function onApply() {
    if (sheetBusy) return;
    const apply = $("#sh_apply");
    if (apply.hidden) return;
    if (apply.disabled) return;
    if (sheetDrifted()) {
      abandonSheet();
      return;
    }
    const restore = doc.activeElement === apply;
    const hadView = Boolean(activeView());
    const body = JSON.stringify(putBody());
    sheetBusy = true;
    apply.disabled = true;
    $("#sh_stop").disabled = true;
    const node = selected;
    const kind = sheetKind;
    const lane = laneTarget;
    const pending = api(targetPath(), {
      method: "PUT",
      body,
    });
    enqueue(() => finishPut(pending, hadView, restore, node, kind, lane));
  }

  function targetPath() {
    if (sheetKind === "lane") return "/api/team/lane-shares/" + laneTarget;
    return "/api/team/shares/" + selected;
  }

  async function finishPut(pending, hadView, restore, node, kind, lane) {
    let body = null;
    let err = null;
    try {
      body = await pending;
    } catch (e) {
      err = e;
    }
    sheetBusy = false;
    if (destroyed || node !== selected || (kind === "lane" && lane !== laneTarget)) return;
    if (err) {
      showNote(codeOf(err));
      $("#sh_stop").disabled = false;
      $("#sh_apply").disabled = applyShouldDisable();
      return;
    }
    if (kind === "lane") laneView = { ...body, uid: body.id };
    else {
      view = body;
      onChange(selected, view);
      paintHeader();
    }
    showSheet();
    $("#sh_live").textContent = hadView ? "People updated." : "Sharing started.";
    if (restore) $("#sh_apply").focus();
  }

  function markStopped() {
    view = null;
    onChange(selected, null);
    paintHeader();
    sheetNode = "";
    closeSheets();
    $("#sh_live").textContent = "Sharing stopped.";
  }

  async function finishDelete(pending, node, kind) {
    let body = null;
    let err = null;
    try {
      body = await pending;
    } catch (e) {
      err = e;
    }
    sheetBusy = false;
    if (destroyed || node !== selected) return;
    if (err) {
      if (kind === "lane" || err.status !== 404) showNote(codeOf(err));
      else markStopped();
    } else if (kind === "lane") {
      laneView = { ...body, uid: body.id };
      showSheet();
    } else if (typeof body === "object") {
      view = body;
      onChange(selected, view);
      paintHeader();
      showSheet();
    } else {
      markStopped();
    }
    $("#sh_stop").disabled = false;
    $("#sh_apply").disabled = applyShouldDisable();
  }

  function listen(el, type, fn) {
    el.addEventListener(type, fn);
    cleanups.push(() => el.removeEventListener(type, fn));
  }

  function bind() {
    if (destroyed) return;
    listen($("#sharesheet"), "click", onSheetClick);
    listen($("#sharesheet"), "change", onSheetChange);
    track(api(SERVERS).then(
      (body) => {
        if (destroyed) return;
        joined = serverList(body);
        paintHeader();
      },
      () => {},
    ));
  }

  function destroy() {
    destroyed = true;
    generation++;
    seatsGen++;
    while (cleanups.length) cleanups.pop()();
  }

  async function settled() {
    let prev;
    do {
      prev = chain;
      const pending = [...side];
      await prev;
      await Promise.all(pending);
    } while (chain !== prev || side.size > 0);
  }

  function showLane() {
    clearNote();
    const id = laneTarget;
    const ticket = ++laneTicket;
    const pending = api("/api/team/lane-shares/" + id);
    const listed = api("/api/team/shares");
    enqueue(async () => {
      let body = null;
      let err = null;
      try {
        body = await pending;
      } catch (e) {
        err = e;
      }
      let sharesBody = null;
      try {
        sharesBody = await listed;
      } catch {
        sharesBody = null;
      }
      if (ticket !== laneTicket || destroyed) return;
      chatShares = sharesBody && Array.isArray(sharesBody.shares) ? sharesBody.shares : [];
      if (err) {
        if (err.status === 404) laneView = null;
        else {
          showNote(codeOf(err));
          return;
        }
      } else laneView = { ...body, uid: body.id };
      showSheet();
    });
  }

  function openLane(id) {
    sheetKind = "lane";
    laneTarget = id;
    if (!sheetNode) sheetNode = selected;
    showLane();
    openSheet("#sharesheet");
  }

  function laneShare(id) {
    for (const share of laneShares) {
      if (share.lane === id) return share;
    }
    return null;
  }

  function serverName(id) {
    return nameOf(id);
  }

  return { select, ensureSelected, tick, bind, destroy, settled, openLane, laneShare, serverName, openFor, hasServers };
}
