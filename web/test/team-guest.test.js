import test from "node:test";
import assert from "node:assert/strict";
import * as guestModule from "../js/team-guest.js";
import { readFileSync } from "node:fs";
import { jsonResponse } from "./s2-helpers.js";
import { decodeResponse } from "../js/api.js";
import { bubbleActionsHTML } from '../js/chat.js';
import { createBubbleActionController } from '../js/menu.js';
import { createPeopleFileStore, createIndexedDBPeopleDriver } from "../js/people-file-store.js";
import { createGuestFeature, guestGroups, guestKey, guestStateText, guestErrorText, guestEntryHTML, guestMessageHTML, guestHexKey } from "../js/team-guest.js";
import { createCardsFeature } from "../js/cards.js";
import { createComposerFeature } from "../js/composer.js";
import { refusalWatchingFetch } from "../js/team-guest.js";
import { harnessTermsHTML } from "../js/harness.js";
import { editorHTML, editedLabelHTML } from "../js/message-edits.js";

const base = { server: "s", server_name: "Server", owner: "o", owner_name: "Owner", chat: "c", generation: "g", title: "Chat", access: "read", state: "live", mirror_last: 1, seen_mirror: 0, comments_last: 0, seen_comments: 0, unread: false, first_seen: "1" };
const list = (subscriptions = [], servers = [], truncated = false) => ({ subscriptions: subscriptions.map(view => ({ ...view })), servers, truncated });

test("shared actions are wired and have touch-sized buttons", () => {
  const app = readFileSync(new URL("../js/app.js", import.meta.url), "utf8");
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  assert.match(app, /uiMutate:\s*op\s*=>\s*uiMutate\(op\)/);
  assert.match(app, /bookmarks:\s*\(\)\s*=>\s*getUI\(\)\.bookmarks/);
  assert.match(app, /openSendTo:\s*opts\s*=>\s*bookmarksFeature\.openSendTo\(opts\)/);
  assert.match(css, /#msgs[^{}]*\.bubactions\s+button[^{}]*\{[^}]*min-height:\s*44px/);
});
function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

test("guest keys identify the subscription", () => {
  assert.equal(guestKey(base), "s/o/c/g");
});

test("People comments show received reactions, with entry controls only for another author in a live writable share", () => {
  const share = {server:"11111111111111111111111111111111", owner:"22222222222222222222222222222222", chat:"aaaaaaaaaaaaaaaa", generation:"bbbbbbbbbbbbbbbb"};
  const key = guestKey(share), copy = "c".repeat(32);
  const chip = [{target:7, emoji:"thumbs_up", glyph:"👍", count:1, mine:true}];
  const other = guestMessageHTML({seq:7,anchor:0,author:"writer",mine:false,text:"hello",at:"now"}, {}, "", {}, key, "", "", undefined, copy, chip);
  assert.match(other, /data-reaction-open/);
  assert.match(other, /👍/);
  const own = guestMessageHTML({seq:7,anchor:0,author:"me",mine:true,text:"hello",at:"now"}, {}, "", {}, key, "", "", undefined, copy, chip);
  assert.doesNotMatch(own, /data-reaction-open/);
  assert.match(own, /aria-label="👍 1, you reacted"/);
  const readOnly = guestMessageHTML({seq:7,anchor:0,author:"writer",mine:false,text:"hello",at:"now",access:"read"}, {}, "", {}, key, "", "", undefined, copy, chip);
  assert.doesNotMatch(readOnly, /data-reaction-open/);
  const ended = guestMessageHTML({seq:7,anchor:0,author:"writer",mine:false,text:"hello",at:"now",state:"ended"}, {}, "", {}, key, "", "", undefined, copy, chip);
  assert.doesNotMatch(ended, /data-reaction-open/);
  const offline = guestMessageHTML({seq:7,anchor:0,author:"writer",mine:false,text:"hello",at:"now"}, {}, "", {}, key, "", "", undefined, copy, chip, false);
  assert.doesNotMatch(offline, /data-reaction-open/);
  const unshared = guestMessageHTML({seq:7,anchor:0,author:"writer",mine:false,text:"hello",at:"now"}, {});
  assert.doesNotMatch(unshared, /data-reaction-open/);
});

test("conversation polling reads reaction-only pages and decorates the exact retained comment", async () => {
  const view={...base,access:"write",comments_last:2,people_copy_instance:undefined};
  const event={v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:true};
  const reactionPaths=[];
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],0,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source comment"}],1),
    undefined,
    {reactionTurns:[{dataset:{cseq:"99",gkey:guestKey(view)},querySelector(){return null;}},{dataset:{cseq:"100",gkey:"old/copy"},querySelector(){return null;}}],reactionsApi:async path=>{reactionPaths.push(path);return {copy_instance:"d".repeat(32),events:[event],last:2,next:2,more:false};}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const html=f.get("msgs").innerHTML;
  assert.match(html,/data-cseq="1"/);assert.match(html,/👍/);assert.match(html,/aria-label="👍 1, you reacted"/);
  assert.doesNotMatch(html,/data-cseq="2"/);assert.ok(reactionPaths.some(path=>path.endsWith("/reactions?after=0")),"missing legacy copy identity starts an unfenced reaction read");
  assert.match(html,/data-copy-instance="d{32}"/);f.feature.destroy();
});

test("a valid file-only People comment remains reaction-eligible",async()=>{
  const copy="d".repeat(32),view={...base,access:"write",comments_last:2,people_copy_instance:copy};
  const file={id:"0123456789abcdef",sha256:"a".repeat(64),size:1,name:"note.txt",mime:"text/plain"};
  const event={v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thinking",active:true,author:"bob",mine:false};
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],0,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"",attachments:[file]}],1),undefined,
    {reactionsApi:async()=>({copy_instance:copy,events:[event],last:2,next:2,more:false})});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  assert.match(f.get("msgs").innerHTML,/data-reaction-open/);assert.match(f.get("msgs").innerHTML,/aria-label="🤔 1"/);f.feature.destroy();
});


test("emoji selection writes one explicit operation and only retained polling confirms it", async () => {
  const copy="d".repeat(32),view={...base,access:"write",comments_last:1};let submitted=null,retained=false,agentPosts=0;const event={v:1,t:"reaction",seq:2,key:"r/0101010101010101",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:true};
  const f=nativeViewFixture(async(path,opts)=>{
    if(path==="/api/team/subscriptions")return list([view],[{id:"s",delivery:"ok"}]);
    if(opts?.method==="POST"){agentPosts++;return {seq:1};}
    return readAnswer([],1,false,view);
  },async path=>new URL(path,"http://scimux").searchParams.get("after")==="0"?commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1):commentsAnswer([],1),n=>new Uint8Array(n).fill(1),{
    reactionsApi:async(path,opts)=>{
      if(opts?.method==="POST"){submitted=JSON.parse(opts.body);return {seq:2};}
      return {copy_instance:copy,events:retained?[event]:[],last:retained?2:1,next:retained?2:1,more:false};
    },
  });
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const key=guestKey(view),entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
  const trigger={entry,setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false};
  const chooser={hidden:true,getBoundingClientRect:()=>({height:90})};
  const emoji={entry,dataset:{reactionChoice:"thumbs_up"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?emoji:entry};
  let stopped=false;f.dispatchDocument("click",{target:trigger,preventDefault(){},stopPropagation(){stopped=true;}});
  assert.equal(chooser.hidden,false);f.dispatchDocument("click",{target:emoji,preventDefault(){},stopPropagation(){stopped=true;}});
  assert.equal(stopped,true);assert.deepEqual(submitted,{target:1,emoji:"thumbs_up",active:true,key:"0101010101010101"});assert.equal(agentPosts,0);
  assert.match(f.get("msgs").innerHTML,/class="reaction-chip mine reaction-pending" data-reaction="thumbs_up" aria-label="👍 1, you reacted, pending confirmation"/);
  await new Promise(resolve=>setImmediate(resolve));
  assert.match(f.get("msgs").innerHTML,/aria-label="👍 1, you reacted, pending confirmation"/,"a POST acknowledgment alone does not confirm the reaction");
  retained=true;f.setTime(6000);f.feature.tick();await f.feature.settled();
  assert.match(f.get("msgs").innerHTML,/aria-label="👍 1, you reacted"/);assert.equal((f.get("msgs").innerHTML.match(/data-cseq="1"/g)||[]).length,1);
  f.setTime(12000);f.feature.tick();await f.feature.settled();assert.match(f.get("msgs").innerHTML,/aria-label="👍 1, you reacted"/);f.feature.destroy();
});

test("uncertain reaction retry reuses its exact desired state and idempotency key",async()=>{
  const copy="d".repeat(32),view={...base,access:"write"},posts=[];let fail=true;
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),
    n=>new Uint8Array(n).fill(2),{reactionsApi:async(_path,opts)=>{
      if(opts?.method==="POST"){posts.push(opts.body);if(fail)throw new Error("uncertain");return {seq:2};}
      return {copy_instance:copy,events:[],last:1,next:1,more:false};
    }});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const key=guestKey(view),entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
  const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false},chooser={hidden:true,getBoundingClientRect:()=>({height:80})};
  const emoji={entry,dataset:{reactionChoice:"heart"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?emoji:entry};
  const click=target=>f.dispatchDocument("click",{target,preventDefault(){},stopPropagation(){}});
  click(trigger);click(emoji);await new Promise(resolve=>setImmediate(resolve));fail=false;click(trigger);click(emoji);await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(posts,[JSON.stringify({target:1,emoji:"heart",active:true,key:"0202020202020202"}),JSON.stringify({target:1,emoji:"heart",active:true,key:"0202020202020202"})]);
  f.feature.destroy();
});

test("reaction polling confirms retained events, updates an existing trigger and retires a replaced copy",async()=>{
  const copy="d".repeat(32),replacement="e".repeat(32),view={...base,access:"write",comments_last:1};let page=0;
  const events=[
    {v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:true},
    {v:1,t:"reaction",seq:3,key:"r/0000000000000003",target:1,target_author:"alice",emoji:"thumbs_up",active:false,author:"bob",mine:true},
  ];
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>({copy_instance:page++<2?copy:replacement,events:page===1?[events[0]]:page===2?[events[1]]:[],last:page<3?2:3,next:page<3?2:3,more:false})});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  assert.match(f.get("msgs").innerHTML,/data-copy-instance="d{32}"/);assert.match(f.get("msgs").innerHTML,/aria-label="👍 1, you reacted"/);
  f.setTime(6000);f.feature.tick();await f.feature.settled();assert.doesNotMatch(f.get("msgs").innerHTML,/aria-label="👍 1, you reacted"/);
  f.setTime(12000);f.feature.tick();await f.feature.settled();assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction-entry/);assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction="thumbs_up"/);
  f.setTime(18000);f.feature.tick();await f.feature.settled();assert.equal(page,3);f.feature.destroy();
});

test("a copy replacement during paged reaction catch-up retires the old local controls",async()=>{
  const first="d".repeat(32),replacement="e".repeat(32),view={...base,access:"write",comments_last:1};let reads=0;
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>++reads===1?{copy_instance:first,events:[],last:1,next:1,more:true}:{copy_instance:replacement,events:[],last:1,next:1,more:false}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  assert.equal(reads,2);assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction-entry/);f.feature.destroy();
});

test("reaction copy-change and not-found responses retire UI while other read errors stay readable",async()=>{
  for(const [status,message] of [[409,'{"error":"copy_changed"}'],[404,'{"error":"not_found"}'],[500,'{"error":"busy"}'],[502,'offline']]){
    let reactionReads=0;const view={...base,access:"write",comments_last:1},f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
      async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
      {reactionsApi:async(path)=>{if(path.includes("after=")){reactionReads++;throw Object.assign(new Error(message),{status});}return {seq:3};}});
    f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
    if(status===500||status===502)assert.equal(f.get("guestnote").textContent,"That did not work. It will be tried again.");
    else {assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction-entry/);f.setTime(30000);f.feature.tick();await f.feature.settled();assert.equal(reactionReads,1,"retired reaction copies are not read again");}
    f.feature.destroy();
  }
});

test("relay going offline removes reaction entry controls but keeps received chips readable",async()=>{
  const copy="d".repeat(32),view={...base,access:"write",comments_last:1};let delivery="ok",reads=0;
  const event={v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:false};
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>{reads++;return {copy_instance:copy,events:[event],last:2,next:2,more:false};}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  assert.match(f.get("msgs").innerHTML,/data-reaction-open/);assert.match(f.get("msgs").innerHTML,/aria-label="👍 1"/);
  delivery="offline";f.setTime(30000);f.feature.tick();await f.feature.settled();
  assert.equal(reads,2);assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction-open/);assert.match(f.get("msgs").innerHTML,/aria-label="👍 1"/);f.feature.destroy();
});

test("reaction snapshot copy mismatch retires controls and permission loss removes entry but retains chips",async()=>{
  const stale="f".repeat(32),copy="d".repeat(32),view={...base,access:"write",comments_last:1,people_copy_instance:stale};let calls=0,loseAccess=false;
  const event={v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"heart",active:true,author:"bob",mine:false};
  let unrelatedRemovals=0;const unrelatedChips={innerHTML:"kept reaction"};
  const unrelatedTurn={dataset:{gkey:"another/copy"},querySelector:selector=>selector==="[data-reaction-chips]"?unrelatedChips:selector==="[data-reaction-entry]"?{remove(){unrelatedRemovals++;}}:null};
  const mismatch=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionTurns:[unrelatedTurn],reactionsApi:async()=>({copy_instance:copy,events:[],last:1,next:1,more:false})});
  mismatch.feature.tick();await mismatch.feature.settled();mismatch.open();await mismatch.feature.settled();
  assert.doesNotMatch(mismatch.get("msgs").innerHTML,/data-reaction-entry/);assert.equal(unrelatedChips.innerHTML,"kept reaction");assert.equal(unrelatedRemovals,0);mismatch.feature.destroy();

  const changed={...base,access:"write",comments_last:1,people_copy_instance:copy};
  const permission=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([changed],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,{...changed,access:loseAccess?"read":"write"}),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>({copy_instance:copy,events:calls++?[event]:[],last:2,next:calls?2:1,more:false})});
  permission.feature.tick();await permission.feature.settled();permission.open();await permission.feature.settled();
  assert.match(permission.get("msgs").innerHTML,/data-reaction-open/);loseAccess=true;permission.setTime(6000);permission.feature.tick();await permission.feature.settled();
  assert.doesNotMatch(permission.get("msgs").innerHTML,/data-reaction-open/);assert.match(permission.get("msgs").innerHTML,/aria-label="❤️ 1"/);permission.feature.destroy();
});

test("reaction pages stop on stale and invalid snapshots and respect the page cap",async()=>{
  const view={...base,access:"write",comments_last:1};
  const stale=deferred();let started;const requested=new Promise(resolve=>started=resolve);
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>{started();return stale.promise;}});
  f.feature.tick();await f.feature.settled();f.open();await requested;f.navigate();stale.resolve({copy_instance:"d".repeat(32),events:[],last:1,next:1,more:false});await f.feature.settled();
  assert.doesNotMatch(f.get("msgs").innerHTML,/data-reaction-open/);f.feature.destroy();

  let invalidCalls=0;const invalid=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>{invalidCalls++;return {copy_instance:"invalid",events:[],last:1,next:1,more:false};}});
  invalid.feature.tick();await invalid.feature.settled();invalid.open();await invalid.feature.settled();
  assert.equal(invalidCalls,1);assert.doesNotMatch(invalid.get("msgs").innerHTML,/data-reaction-open/);invalid.feature.destroy();

  let emptyCalls=0;const emptyIdentity=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>{emptyCalls++;return {copy_instance:"",events:[],last:1,next:1,more:false};}});
  emptyIdentity.feature.tick();await emptyIdentity.feature.settled();emptyIdentity.open();await emptyIdentity.feature.settled();
  assert.equal(emptyCalls,1);assert.doesNotMatch(emptyIdentity.get("msgs").innerHTML,/data-reaction-open/);emptyIdentity.feature.destroy();

  let pages=0;const bounded=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async path=>{pages++;const after=Number(new URL(path,"http://scimux").searchParams.get("after"));return {copy_instance:"d".repeat(32),events:[],last:80,next:after+1,more:true};}});
  bounded.feature.tick();await bounded.feature.settled();bounded.open();await bounded.feature.settled();assert.equal(pages,40);bounded.feature.destroy();

  let stalled=0;const noProgress=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),undefined,
    {reactionsApi:async()=>{stalled++;return {copy_instance:"d".repeat(32),events:[],last:5,next:0,more:true};}});
  noProgress.feature.tick();await noProgress.feature.settled();noProgress.open();await noProgress.feature.settled();assert.equal(stalled,1);noProgress.feature.destroy();
});

test("late reaction write is fenced and copy-change acknowledgement retires its chooser",async()=>{
  const copy="d".repeat(32),view={...base,access:"write"};let post,resolvePost,startPost;const postStarted=new Promise(resolve=>startPost=resolve);
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),n=>new Uint8Array(n).fill(3),
    {reactionsApi:async(_path,opts)=>{if(opts?.method==="POST"){post=JSON.parse(opts.body);startPost();return new Promise(resolve=>resolvePost=resolve);}return {copy_instance:copy,events:[],last:1,next:1,more:false};}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const key=guestKey(view),entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
  const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false},chooser={hidden:true,getBoundingClientRect:()=>({height:80})};
  const emoji={entry,dataset:{reactionChoice:"heart"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?emoji:entry};
  f.dispatchDocument("click",{target:trigger,preventDefault(){},stopPropagation(){}});f.dispatchDocument("click",{target:emoji,preventDefault(){},stopPropagation(){}});await postStarted;
  f.navigate();resolvePost({seq:2});await f.feature.settled();assert.equal(post.active,true);f.feature.destroy();

  const calls=[];const staleWrite=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),n=>new Uint8Array(n).fill(4),
    {reactionsApi:async(_path,opts)=>{if(opts?.method==="POST"){calls.push(JSON.parse(opts.body));throw Object.assign(new Error('{"error":"copy_changed"}'),{status:409});}return {copy_instance:copy,events:[],last:1,next:1,more:false};}});
  staleWrite.feature.tick();await staleWrite.feature.settled();staleWrite.open();await staleWrite.feature.settled();
  const e={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?t:selector===".reaction-chooser"?c:null};
  const t={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?t:e,matches:()=>false},c={hidden:true,getBoundingClientRect:()=>({height:80})};
  const choice={entry:e,dataset:{reactionChoice:"heart"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?choice:e};
  staleWrite.dispatchDocument("click",{target:t,preventDefault(){},stopPropagation(){}});staleWrite.dispatchDocument("click",{target:choice,preventDefault(){},stopPropagation(){}});await staleWrite.feature.settled();
  assert.equal(calls.length,1);assert.equal(staleWrite.get("msgs").innerHTML.includes("data-reaction-entry"),false);staleWrite.feature.destroy();
});

test("stale reaction write and read errors cannot close a newly opened chooser",async()=>{
  const copy="d".repeat(32),view={...base,access:"write",comments_last:1};
  const comments=async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1);
  const parts=(key)=>{const chooser={hidden:true,getBoundingClientRect:()=>({height:80})};const entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false};return {entry,trigger,chooser};};
  const click=(f,target)=>f.dispatchDocument("click",{target,preventDefault(){},stopPropagation(){}});

  let rejectPost,postStarted=false;
  const write=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),comments,undefined,
    {reactionsApi:async(_path,opts)=>opts?.method==="POST"?new Promise((_resolve,reject)=>{rejectPost=reject;postStarted=true;}):{copy_instance:copy,events:[],last:1,next:1,more:false}});
  write.feature.tick();await write.feature.settled();write.open();await write.feature.settled();
  const key=guestKey(view),old=parts(key),oldChoice={dataset:{reactionChoice:"heart"},matches:()=>true,closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?oldChoice:old.entry};
  click(write,old.trigger);click(write,oldChoice);await Promise.resolve();assert.equal(postStarted,true,"reaction choice starts the held POST");
  write.navigate();write.open();await write.feature.settled();
  const reopened=parts(key);click(write,reopened.trigger);assert.equal(reopened.chooser.hidden,false);
  rejectPost(Object.assign(new Error('{"error":"copy_changed"}'),{status:409}));await new Promise(resolve=>setImmediate(resolve));await write.feature.settled();
  const writeChooserStayedOpen=!reopened.chooser.hidden;write.feature.destroy();

  let rejectRead,readStarted=false,firstRead=true;
  const read=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),comments,undefined,
    {reactionsApi:async()=>{if(firstRead){firstRead=false;return new Promise((_resolve,reject)=>{rejectRead=reject;readStarted=true;});}return {copy_instance:copy,events:[],last:1,next:1,more:false};}});
  read.feature.tick();await read.feature.settled();read.open();await new Promise(resolve=>setImmediate(resolve));assert.equal(readStarted,true,"first reaction read is held");
  read.navigate();read.open();await new Promise(resolve=>setImmediate(resolve));
  const latest=parts(key);click(read,latest.trigger);assert.equal(latest.chooser.hidden,false);
  rejectRead(Object.assign(new Error('{"error":"copy_changed"}'),{status:409}));await read.feature.settled();
  const readChooserStayedOpen=!latest.chooser.hidden;read.feature.destroy();
  assert.equal(writeChooserStayedOpen,true,"old write failure leaves the reopened chooser open");
  assert.equal(readChooserStayedOpen,true,"old read failure leaves the reopened chooser open");
});

test("invalid, self, read-only and ended reaction destinations never write",async()=>{
  const copy="d".repeat(32);
  for(const scenario of ["wrong-key","wrong-copy","missing-comment","own-comment","read-only","ended","no-selection"]){
    const view={...base,access:scenario==="read-only"?"read":"write",state:scenario==="ended"?"ended":"live",people_copy_instance:copy};let posts=0;
    const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
      async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:scenario==="own-comment",text:"source"}],1),undefined,
      {reactionsApi:async(_path,opts)=>opts?.method==="POST"?(posts++,{seq:2}):{copy_instance:copy,events:[],last:1,next:1,more:false}});
    f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
    const key=guestKey(view),entry={dataset:{rkey:scenario==="wrong-key"?"other/key":key,rtarget:scenario==="missing-comment"?"2":"1",copyInstance:scenario==="wrong-copy"?"e".repeat(32):copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
    const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false},chooser={hidden:true,getBoundingClientRect:()=>({height:80})};
    const emoji={entry,dataset:{reactionChoice:"heart"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?emoji:entry};
    if(scenario==="no-selection")f.navigate();
    f.dispatchDocument("click",{target:trigger,preventDefault(){},stopPropagation(){}});f.dispatchDocument("click",{target:emoji,preventDefault(){},stopPropagation(){}});
    assert.equal(posts,0,scenario);f.feature.destroy();
  }
});

test("a reaction destination whose captured bubble visit is stale never posts",async()=>{
  const copy="d".repeat(32),view={...base,access:"write"};let posts=0,keys=0;
  const bubbleController=createBubbleActionController();
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"source"}],1),n=>{keys++;return new Uint8Array(n).fill(5);},
    {bubbleController,reactionsApi:async(_path,opts)=>{if(opts?.method==="POST")posts++;return {copy_instance:copy,events:[],last:1,next:1,more:false};}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();bubbleController.isCurrentVisit=()=>false;
  const key=guestKey(view),entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
  const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false},chooser={hidden:true,getBoundingClientRect:()=>({height:80})};
  const choice={entry,dataset:{reactionChoice:"heart"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?choice:entry};
  f.dispatchDocument("click",{target:trigger,preventDefault(){},stopPropagation(){}});f.dispatchDocument("click",{target:choice,preventDefault(){},stopPropagation(){}});await f.feature.settled();
  assert.equal(keys,1,"stale visit was fenced after creating its stable retry identity");assert.equal(posts,0);f.feature.destroy();
});

test("pointer input follows mouse and touch and teardown removes its state",async()=>{
  const classes=new Set(),root={classList:{toggle(name,on){if(on)classes.add(name);else classes.delete(name);},remove(name){classes.delete(name);}}};
  const f=nativeViewFixture(async()=>list());f.doc.documentElement=root;f.feature.bind();
  const move=f.get("msgs").listeners.get("pointermove"),down=f.get("msgs").listeners.get("pointerdown");
  move({pointerType:"mouse"});assert.ok(classes.has("reaction-input-mouse"));down({pointerType:"touch"});assert.ok(!classes.has("reaction-input-mouse"));move({});
  f.feature.destroy();assert.ok(!classes.has("reaction-input-mouse"));
});

test("owner timeline reads reactions and adds a reaction without an open shared view",async()=>{
  const copy="d".repeat(32),view={...base,access:"owner",state:"live",people_copy_instance:copy,local_order:0};let posted=null,ownerChanges=0,replaceCopy=false;
  const retained={v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"laughing",active:true,author:"bob",mine:true};
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"owner source"}],1),n=>new Uint8Array(n),
    {selectedNode:()=>"n1",selectedUID:()=>"c",panel:{ownerChanged(){ownerChanges++;}},reactionsApi:async(_path,opts)=>{
      if(opts?.method==="POST"){posted=JSON.parse(opts.body);return {seq:3};}
      return {copy_instance:replaceCopy?"e".repeat(32):copy,events:[retained],last:2,next:2,more:false};
    }});
  f.feature.tick();await f.feature.settled();f.feature.setOwnerShare("n1",{node:"n1",uid:"c",server:"s",generation:"g",state:"active"});await f.feature.settled();
  const snapshot=f.feature.ownerSnapshots()[0];assert.deepEqual(snapshot.reactionState,[{target:1,emoji:"laughing",glyph:"😂",count:1,mine:true}]);assert.ok(ownerChanges>0);
  const key=guestKey(view),entry={dataset:{rkey:key,rtarget:"1",copyInstance:copy},classList:{add(){},remove(){}},contains:()=>true,querySelector:selector=>selector==="[data-reaction-open]"?trigger:selector===".reaction-chooser"?chooser:null};
  const trigger={setAttribute(){},getBoundingClientRect:()=>({top:100,bottom:144}),closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?trigger:entry,matches:()=>false};
  const chooser={hidden:true,getBoundingClientRect:()=>({height:80})},emoji={entry,dataset:{reactionChoice:"laughing"},matches:selector=>selector==="[data-reaction-choice]",closest:selector=>selector==="[data-reaction-open], [data-reaction-choice]"?emoji:entry};
  const click=target=>f.dispatchDocument("click",{target,preventDefault(){},stopPropagation(){}});click(trigger);click(emoji);
  assert.deepEqual(posted,{target:1,emoji:"laughing",active:false,key:"0000000000000000"});
  const before=ownerChanges;replaceCopy=true;f.setTime(6000);f.feature.tick();await f.feature.settled();assert.ok(ownerChanges>before);assert.deepEqual(f.feature.ownerSnapshots()[0].reactionEvents,[]);f.feature.destroy();
});

test("a held owner reaction read cannot update a newly selected chat",async()=>{
  const copy="d".repeat(32),view={...base,access:"owner",state:"live",people_copy_instance:copy,local_order:0};
  let selected="n1",selectedChat="c",ownerChanges=0,reactionReadStarted;
  const pending=deferred(),started=new Promise(resolve=>reactionReadStarted=resolve);
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([view],[{id:"s",delivery:"ok"}]):readAnswer([],1,false,view),
    async()=>commentsAnswer([{seq:1,anchor:0,author:"alice",mine:false,text:"owner source"}],1),n=>new Uint8Array(n),
    {selectedNode:()=>selected,selectedUID:()=>selectedChat,panel:{ownerChanged(){ownerChanges++;}},reactionsApi:async(_path,opts)=>{
      reactionReadStarted();
      return pending.promise;
    }});
  f.feature.tick();
  await started;
  const before=ownerChanges;
  selected="n2";selectedChat="another";
  pending.resolve({copy_instance:copy,events:[{v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:false}],last:2,next:2,more:false});
  await f.feature.settled();
  assert.equal(ownerChanges,before,"response for the previously selected chat caused no owner refresh");
  assert.equal(f.feature.ownerSnapshots().length,0,"the old owner copy is not projected into the newly selected chat");
  f.feature.destroy();
});

test("gate off is retried on a bounded cadence and hides the tab", async () => {
  let calls = 0;
  const f = nativeViewFixture(async () => { calls++; throw Object.assign(new Error("not found"), { status: 404 }); });
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.tabHTML(false), "");
  for (let i = 0; i < 10; i++) { f.setTime((i + 1) * 10000); f.feature.tick(); }
  await f.feature.settled(); assert.equal(calls, 2);
});

test("list polling throttles, ignores equal answers and retains the last list on failure", async () => {
  const pending = deferred();
  const answers = [list(), list([base]), list([base]), new Error("offline"), pending.promise];
  let calls = 0;
  const f = nativeViewFixture(async () => { const a = answers[calls++]; if (a instanceof Error) throw a; return a; });
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.invalidations(), 0); assert.equal(f.feature.tab.tabHTML(false), "");
  f.setTime(9999); f.feature.tick(); assert.equal(calls, 1);
  f.setTime(10000); f.feature.tick(); await f.feature.settled(); assert.equal(f.invalidations(), 1);
  assert.match(f.feature.tab.tabHTML(false), /Shared/); assert.doesNotMatch(f.feature.tab.tabHTML(false), /tabbadge/);
  f.setTime(20000); f.feature.tick(); await f.feature.settled(); assert.equal(f.invalidations(), 1);
  f.setTime(30000); f.feature.tick(); await f.feature.settled(); assert.equal(f.invalidations(), 1); assert.match(f.feature.tab.tabHTML(false), /Shared/);
  f.setTime(40000); f.feature.tick(); f.setTime(60000); f.feature.tick(); assert.equal(calls, 5);
  pending.resolve(list([base, { ...base, chat: "two", unread: true }, { ...base, chat: "three", unread: true }])); await f.feature.settled();
  assert.equal(f.invalidations(), 2); assert.match(f.feature.tab.tabHTML(true), /class="on"/); assert.match(f.feature.tab.tabHTML(false), /aria-label="2 unread">2/);
});

test("groups order and label subscriptions", () => {
  const a = { ...base, server: "a", owner: "a", owner_name: "ALPHA", server_name: "A" };
  const b = { ...base, server: "b", owner: "b", owner_name: "Beta", server_name: "B" };
  const groups = guestGroups([b, a], [{ id: "a", delivery: "offline" }, { id: "b", delivery: "changed" }]);
  assert.equal(groups.length, 2);
  assert.match(JSON.stringify(groups[0]), /offline/); assert.match(JSON.stringify(groups[1]), /not the same server/);
  assert.match(JSON.stringify(guestGroups([{ ...base, owner_name: "" }], [{ id: "s", delivery: "refused" }])), /Unknown person.*access ended/);
  assert.doesNotMatch(JSON.stringify(guestGroups([base], [])), /offline|access ended|not the same server/);
});


test("groups sort by owner name, server name, owner id and server id", () => {
  const v = (owner_name, server_name, owner, server) => ({ ...base, owner_name, server_name, owner, server });
  for (const [first, second] of [
    [v("alpha", "Z", "a", "a"), v("Zulu", "A", "b", "b")],
    [v("Alpha", "A", "a", "a"), v("alpha", "Z", "b", "b")],
    [v("Alpha", "A", "a", "a"), v("alpha", "A", "b", "b")],
    [v("Alpha", "A", "a", "a"), v("alpha", "A", "a", "b")],
  ]) {
    assert.deepEqual(guestGroups([second, first], []).map(g => g.key), [first.server + "/" + first.owner, second.server + "/" + second.owner]);
  }
});

test("items sort live first, then case-insensitive title and first seen", () => {
  const rows = [
    { ...base, chat: "ended", state: "ended", title: "A" },
    { ...base, chat: "z", title: "Z" },
    { ...base, chat: "late", title: "a", first_seen: "2" },
    { ...base, chat: "early", title: "A", first_seen: "1" },
  ];
  const groups = guestGroups(rows, []);
  assert.equal(groups.length, 1);
  assert.deepEqual(groups[0].items.map(v => v.chat), ["early", "late", "z", "ended"]);
});


// Exercises the same native roots wired by app.js, with selection routed through
// the panel callback just as an Activities card routes it in the application.
// A class list for the fake elements (D5 reads and sets chathead classes).
function classListOf() {
  const names = new Set();
  return { add(n) { names.add(n); }, remove(n) { names.delete(n); }, contains(n) { return names.has(n); },
    toggle(n, on) { const value = on === undefined ? !names.has(n) : Boolean(on); if (value) names.add(n); else names.delete(n); return value; } };
}
function nativeViewFixture(api, commentsApi = async () => ({ entries: [], names: {}, next: 0, more: false }), randomBytes = n => new Uint8Array(n), extra = {}) {
  let time = 0, invalidations = 0, selected = "";
  const elements = new Map();
  const docListeners = new Map();
  const doc = { activeElement: null, querySelector: selector => elements.get(selector) || null,
    addEventListener(type,listener) { docListeners.set(type,[...(docListeners.get(type)||[]),listener]); }, removeEventListener(type,listener) { docListeners.set(type,(docListeners.get(type)||[]).filter(fn=>fn!==listener)); } };
  const ids = ["cardlist", "cardtabs", "chattitle", "chatmission", "gueststate", "msgs", "guestmore", "guestnote", "roomrename", "roomsheet", "roomsheet_title", "roomsheettitle", "roomsheetnote", "roomsheetprimary", "roomsheetcancel", "chatmembers", "chatdetails", "infobtn"];
  if (!extra.omitChatHead) ids.push("chathead");
  for (const id of ids) {
    const listeners = new Map();
    const el = { id, innerHTML: "", textContent: "", value: "", disabled: false, hidden: false, dataset: {}, scrollTop: 0, scrollHeight: 1000, clientHeight: 200, listeners, classList: classListOf(),
      addEventListener(type, fn) { listeners.set(type, fn); }, removeEventListener(type) { listeners.delete(type); },
      attrs: {}, title: "", setAttribute(name, value) { this.attrs[name] = String(value); }, getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; },
      focus() { doc.activeElement = el; }, contains(node) { return node === el; }, getBoundingClientRect() { return {left:0, top:0, right:400, bottom:600, width:400, height:600}; },
      querySelector() { return null; }, querySelectorAll() { return []; }, insertAdjacentHTML(_where, html) { this.innerHTML += html; } };
    elements.set("#" + id, el);
  }
  if (!extra.omitChatHead) {
    const head = elements.get("#chathead");
    head.children = [];
    head.appendChild = function(child) { this.children.push(child); child.parentNode = this; return child; };
    head.querySelector = function(sel) {
      const cls = sel.startsWith(".") ? sel.slice(1) : "";
      const walk = node => {
        if (cls && String(node.className || "").split(/\s+/).includes(cls)) return node;
        for (const child of node.children || []) {
          const found = walk(child);
          if (found) return found;
        }
        return null;
      };
      return walk(this);
    };
    doc.createElement = tag => {
      const node = {
        tagName: String(tag).toUpperCase(), className: "", textContent: "", open: false, children: [], parentNode: null, style: { setProperty(name, value) { this[name] = value; } },
        classes: new Set(), attrs: {}, setAttribute(name, value) { node.attrs[name] = String(value); }, getAttribute(name) { return name in node.attrs ? node.attrs[name] : null; },
        classList: { add(...names) { names.forEach(name => node.classes.add(name)); }, remove(...names) { names.forEach(name => node.classes.delete(name)); }, contains(name) { return node.classes.has(name); } },
        focus() { doc.activeElement = node; }, contains(other) { return other === node; }, getBoundingClientRect() { return {left:0, top:0, right:160, bottom:90, width:160, height:90}; },
        appendChild(child) { this.children.push(child); child.parentNode = this; return child; },
        remove() {
          const parent = this.parentNode;
          if (parent?.children) {
            const index = parent.children.indexOf(this);
            if (index >= 0) parent.children.splice(index, 1);
          }
          this.parentNode = null;
        },
      };
      if (extra.disclosureAssigns) {
        let html = "";
        Object.defineProperty(node, "innerHTML", {
          get() { return html; },
          set(value) { html = value; extra.disclosureAssigns.push("disclosure"); },
        });
      } else node.innerHTML = "";
      return node;
    };
  }
  const body = elements.get("#msgs");
  doc.querySelectorAll = selector => {
    if (selector !== "#msgs [data-cseq]" && selector !== "#msgs [data-gkey]") return [];
    /* Chips contain nested spans, so the container match must consume whole chips. */
    const html=body.innerHTML||"", matches=[...html.matchAll(/<span class="reaction-chips" data-reaction-chips>((?:<(?:span|button) class="reaction-chip[^"]*"[^>]*>[\s\S]*?<span>\d+<\/span><\/(?:span|button)>)*)<\/span>/g)];
    return matches.map(match=>{
      const start=html.lastIndexOf('<div class="turn',match.index),head=html.slice(start,match.index),cseq=head.match(/data-cseq="(\d+)"/)?.[1],gkey=head.match(/data-gkey="([^"]+)"/)?.[1];
      const chips={get innerHTML(){return match[1];},set innerHTML(value){body.innerHTML=body.innerHTML.replace(match[0],'<span class="reaction-chips" data-reaction-chips>'+value+'</span>');}};
      const turn={dataset:{cseq,gkey},querySelector:sel=>sel==="[data-reaction-chips]"?chips:sel==="[data-reaction-entry]"?(body.innerHTML.includes('data-reaction-entry')?{dataset:{},remove(){body.innerHTML=body.innerHTML.replace(/<span class="reaction-entry"[\s\S]*?<\/span><\/span>/,"");}}:null):sel===".bubble"?{insertAdjacentHTML(_where,value){body.innerHTML+=value;}}:null,remove(){body.innerHTML=body.innerHTML.replace(head+match[0],"");}};
      return turn;
    }).filter(turn=>selector==="#msgs [data-cseq]"?turn.dataset.cseq!==undefined:turn.dataset.gkey!==undefined).concat(extra.reactionTurns||[]);
  };
  Object.defineProperty(body, "firstElementChild", { get() {
    const html = this.innerHTML || "";
    if (!html) return null;
    if (!html.startsWith('<div class="sharing-notice"')) return { parentNode: this, classList: { contains() { return false; } }, innerHTML: "" };
    return {
      parentNode: this,
      classList: { contains(name) { return name === "sharing-notice"; } },
      get innerHTML() {
        const current = body.innerHTML || "";
        const open = current.indexOf(">");
        const end = current.indexOf("</div>");
        const inner = open < 0 || end < 0 ? "" : current.slice(open + 1, end);
        return extra.reserializeQuotes ? inner.replace(/&quot;/g, '"') : inner;
      },
      set innerHTML(value) {
        const current = body.innerHTML || "";
        const open = current.indexOf(">");
        const end = current.indexOf("</div>");
        if (open < 0 || end < 0) return;
        if (extra.noticeAssigns) extra.noticeAssigns.push("notice");
        body.innerHTML = current.slice(0, open + 1) + value + current.slice(end);
      },
    };
  } });
  Object.defineProperty(body, "children", { configurable: true, get() {
    const pieces = this.innerHTML.split(/(?=<div class="(?:turn |previewtrunc|bubactions))/).filter(Boolean);
    return pieces.map((piece, index) => {
      const read = name => piece.match(new RegExp(`data-${name}="([^"]*)"`))?.[1];
      return { dataset: { seq: read("seq"), cseq: read("cseq"), anchor: read("anchor"), gactions: piece.includes("data-gactions") ? "" : undefined },
        insertAdjacentHTML(_where, html) { pieces.splice(index, 0, html); body.innerHTML = pieces.join(""); } };
    });
  } });
  const routed = (path, opts) => {
    if (path.includes("/reactions?")) {
      if (extra.reactionsApi) return extra.reactionsApi(path, opts);
      const copyInstance = new URL(path, "http://scimux").searchParams.get("copy_instance") || "d".repeat(32);
      return Promise.resolve({copy_instance:copyInstance,events:[],last:0,next:0,more:false});
    }
    return path.includes("/comments?") && opts?.method !== "POST" ? commentsApi(path, opts) : api(path, opts);
  };
  let feature;
  const callbacks = extra.panel || {};
  const panel = { bubbleActions:bubbleActionsHTML, promptIcon:"", preparePrompt() {}, ...callbacks,
    loaded: callbacks.loaded || (() => {}), changed: callbacks.changed || (() => {}), ownerChanged: callbacks.ownerChanged || (() => {}),
    removed() { selected = "local"; callbacks.removed?.(); },
    select(id) { selected = id; callbacks.select?.(id); if (!extra.skipPanelSelect) feature.selectActivity(id); } };
  feature = createGuestFeature({ api: routed, doc, now: () => time, invalidateCards: () => invalidations++, randomBytes, selectedNode: () => "", selectedUID: () => "c", localAgentAvailable: () => true, confirmRemove: extra.confirm || (() => true), ...extra, panel });
  const get = id => elements.get("#" + id);
  feature.bind();
  return { feature, doc, get, actionRoot: "msgs", setTime: n => { time = n; }, invalidations: () => invalidations, selected: () => selected,
    dispatchDocument(type,event) { for (const fn of docListeners.get(type)||[]) fn(event); },
    open(id = "team/" + guestKey(base)) { feature.tab.open(id); },
    leave(id = "team/" + guestKey(base)) { feature.tab.leave(id); },
    navigate(id = "local") { selected = id; feature.selectActivity(id); },
    click(id, target = get(id)) { get(id).listeners.get("click")({ target }); } };
}

test("native reader fixture selects a received activity and uses only normal roots", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer());
  assert.equal(f.doc.querySelector("#sharedview"), null);
  assert.equal(f.doc.querySelector("#sv_text"), null);
  assert.equal("render" in f.feature.tab, false, "Activities owns the shared list renderer");
  for (const id of ["chattitle", "chatmission", "gueststate", "msgs", "guestmore", "guestnote"]) assert.equal(f.doc.querySelector("#" + id), f.get(id));
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(f.selected(), "team/s/o/c/g"); assert.equal(f.feature.tab.selected(), f.selected());
  assert.equal(f.get("chattitle").textContent, "Chat");
  f.navigate(); assert.equal(f.feature.tab.selected(), ""); assert.equal(f.get("msgs").innerHTML, "");
  f.feature.destroy();
});

test("native reader teardown drops pending data and removes native listeners", async () => {
  const held = deferred();
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : held.promise);
  f.feature.tick(); await f.feature.settled(); f.open();
  assert.deepEqual([...f.get("msgs").listeners.keys()].sort(), ["beforeinput", "click", "input", "keydown", "keyup", "pointerdown", "pointermove", "select"], "the editor adds the beforeinput, input, keyup and select listeners the bubbles delegate to");
  assert.equal(f.get("guestmore").listeners.size, 1);
  assert.equal(f.doc.querySelector("#guestremove"), null, "the header button is gone");
  f.feature.destroy();
  assert.equal(f.get("msgs").listeners.size, 0);
  assert.equal(f.get("guestmore").listeners.size, 0);
  held.resolve(readAnswer([{t:"user",seq:1,text:"stale"}],1)); await f.feature.settled();
  assert.doesNotMatch(f.get("msgs").innerHTML, /stale/);
});

test("native reader ignores repeated binding and activation with no selection", async () => {
  let calls = 0;
  const f = nativeViewFixture(async () => { calls++; return list(); });
  f.feature.bind();
  f.click("guestmore");
  const keydown = f.get("msgs").listeners.get("keydown");
  keydown({key:"Enter"});
  const turn = {dataset:{seq:"1"}};
  const bubble = {closest: selector => selector === ".bubble" ? bubble : selector === "[data-seq], [data-cseq]" ? turn : null};
  keydown({key:"Enter", target:bubble, preventDefault() {}});
  f.feature.tick(); await f.feature.settled(); assert.equal(calls, 1);
  f.feature.destroy();
});

test("native reader keeps a held comment page while a People send completes", async () => {
  const held = deferred(), paths = [], view = {...base, access:"write"};
  let posts = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (opts?.method === "POST") { posts++; return {seq:3}; }
    return readAnswer([], 0, false, view);
  }, async path => {
    paths.push(path);
    if (paths.length === 1) return commentsAnswer([{seq:1,anchor:0,author:"a",text:"first"}], 1, true, {a:"Ada"});
    return held.promise;
  });
  f.feature.tick(); await f.feature.settled(); f.open();
  for (let i = 0; i < 20 && paths.length < 2; i++) await Promise.resolve();
  assert.equal(paths.length, 2); assert.match(paths[1], /after=1$/);
  await f.feature.sendPeople("s/o/c/g", "hello");
  assert.equal(posts, 1); assert.equal(paths.length, 2, "sending must not restart a busy reader");
  held.resolve(commentsAnswer([{seq:2,anchor:0,author:"a",text:"second"}], 2, false, {a:"Ada"}));
  await f.feature.settled();
  assert.match(f.get("msgs").innerHTML, /first/); assert.match(f.get("msgs").innerHTML, /second/);
  f.feature.destroy();
});

test("native reader ignores a late error after selecting another received chat", async () => {
  const held = deferred(), other = {...base, chat:"d", title:"Other"};
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([base, other]);
    if (path.includes("/c/g?")) return held.promise;
    return readAnswer([{t:"assistant",seq:1,text:"new chat"}], 1, false, other);
  });
  f.feature.tick(); await f.feature.settled(); f.open(); f.open("team/" + guestKey(other));
  held.reject(new Error('{"error":"copy_damaged"}')); await f.feature.settled();
  assert.equal(f.feature.tab.selected(), "team/" + guestKey(other));
  assert.equal(f.get("chattitle").textContent, "Other");
  assert.match(f.get("msgs").innerHTML, /new chat/); assert.equal(f.get("guestnote").textContent, "");
  f.feature.destroy();
});

test("native reader preserves history and clear seams in the merged timeline", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) :
    readAnswer([{t:"start",seq:1,scope:"from_now"},{t:"user",seq:2,text:"prompt"},{t:"source",seq:3,reason:"clear"}], 3),
    async () => commentsAnswer([{seq:1,anchor:2,author:"p",text:"reply"}], 1, false, {p:"Person"}));
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /Earlier messages are not shared/); assert.match(html, /owner cleared/);
  assert.deepEqual([...html.matchAll(/data-(seq|cseq)="(\d+)"/g)].map(m => m[1] + m[2]), ["seq1", "seq2", "cseq1", "seq3"]);
  assert.match(html, /Person/); assert.match(html, /reply/); f.feature.destroy();
});

const readAnswer = (entries = [], next = 0, more = false, over = {}) => ({ view: { ...base, delivery: "ok", ...over }, entries, last: next, next, more });

test("shared capture retains author, provenance and address", () => {
  const capture = guestModule.guestCapture;
  assert.equal(typeof capture, "function");
  const address = { server: "s", owner: "o", chat: "c", generation: "g", log: "mirror", seq: 1 };
  const entry = { t: "user", seq: 1, text: "hello [asset](scimux-asset:abc)", time: "time", prov: true };
  assert.deepEqual(capture(entry, base, {}), { text: "hello asset", role: "person", who: "Owner", seat: "o", prov: true, from: "Chat", turnTime: "time", team: address });
  assert.deepEqual(capture(entry, { ...base, access: "owner" }, {}), { text: "hello asset", role: "user", prov: true, from: "Chat", turnTime: "time", team: address });
  assert.deepEqual(capture({ t: "assistant", seq: 1, text: "answer", agent: "Agent", time: "time" }, base, {}), { text: "answer", role: "assistant", agent: "Agent", from: "Chat", turnTime: "time", team: address });
  assert.deepEqual(capture({ t: "assistant", seq: 1, text: "answer" }, { ...base, title: "" }, {}), { text: "answer", role: "assistant", from: "Untitled chat", turnTime: undefined, team: address });
  assert.equal(capture({ ...entry, prov: false }, { ...base, owner_name: "" }, {}).who, "Unknown person");
  const comment = { seq: 2, text: "message", at: "then", author: "seat", mine: false };
  const commentAddress = { ...address, log: "comments", seq: 2 };
  assert.deepEqual(capture(comment, base, { seat: "Writer" }), { text: "message", role: "person", who: "Writer", seat: "seat", from: "Chat", turnTime: "then", team: commentAddress });
  assert.equal(capture(comment, base, {}).who, "Unknown person");
  assert.deepEqual(capture({ ...comment, mine: true }, { ...base, access: "owner" }, {}), { text: "message", role: "user", from: "Chat", turnTime: "then", team: commentAddress });
  for (const invalid of [{ t: "start", text: "x" }, { t: "source", text: "x" }, { t: "other", text: "x" }, { t: "user", omitted: "too_large" }, { t: "user" }, { t: "user", text: "" }]) assert.equal(capture(invalid, base, {}), null);
});

test("shared header describes each delivery and access state", () => {
  for (const [v, text] of [
    [{ state: "ended" }, "Sharing ended · saved copy"],
    [{ state: "live", delivery: "ok", access: "read" }, "Can view"],
    [{ state: "live", delivery: "ok", access: "write" }, "Can comment"],
    [{ state: "live", delivery: "offline", access: "read" }, "Can view · offline, showing the saved copy"],
    [{ state: "live", delivery: "offline", access: "write" }, "Can comment · offline, showing the saved copy"],
    [{ state: "live", delivery: "refused" }, "The server ended this computer's access · saved copy"],
    [{ state: "live", delivery: "changed" }, "Not the same server · saved copy"],
  ]) assert.equal(guestStateText(v), text);
});

for (const [access, delivery, from, state] of [
  ["owner", "ok", "Your chat · Server", "Shared by you"],
  ["owner", "offline", "Your chat · Server", "Shared by you · offline, showing the saved copy"],
  ["read", "ok", "From Owner · Server", "Can view"],
  ["write", "offline", "From Owner · Server", "Can comment · offline, showing the saved copy"],
]) {
  if (access !== "owner") test(`shared header for ${access} with ${delivery}`, async () => {
    const view = { ...base, access, delivery };
    const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer([], 0, false, view));
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    assert.equal(f.get("chatmission").textContent, from);
    assert.equal(f.get("gueststate").textContent, state);
  });
  test(`shared state for ${access} with ${delivery}`, () => {
    assert.equal(guestStateText({ state: "live", access, delivery }), state);
  });
}

test("read errors have safe fixed messages", () => {
  for (const [code, text] of [["not_found", "This chat is no longer in your list."], ["copy_damaged", "The saved copy of this chat is damaged and cannot be shown."], ["storage_full", "This computer's storage is full. Free some space to load more."], ["other", "That did not work. It will be tried again."]]) assert.equal(guestErrorText(code), text);
});

test("shared entries render all kinds and escape untrusted content", () => {
  const e = (t, extra = {}) => ({ t, seq: 1, time: "2026-01-01T00:00:00Z", ...extra });
  assert.match(guestEntryHTML(e("start", { scope: "from_now" }), "Owner"), /Earlier messages are not shared/);
  assert.match(guestEntryHTML(e("start"), "Owner"), /Shared with its history/);
  assert.match(guestEntryHTML(e("source", { reason: "clear" }), "Owner"), /owner cleared/);
  assert.match(guestEntryHTML(e("source"), "Owner"), /new session/);
  assert.equal(guestEntryHTML(e("unknown"), "Owner"), "");
  assert.match(guestEntryHTML(e("user", { text: '<&"', prov: true }), '<&"'), /includes forwarded AI text/);
  assert.match(guestEntryHTML(e("user", { text: '<&"' }), '<&"'), /&lt;&amp;&quot;/);
  assert.match(guestEntryHTML(e("user", { omitted: "too_large" }), ""), /Unknown person.*This message was too large to share/);
  assert.match(guestEntryHTML(e("assistant", { omitted: "too_large" }), "Owner"), /Agent.*This message was too large to share/);
  assert.match(guestEntryHTML(e("assistant", { agent: '<&"', text: '```\n<&"\n```\nscimux-asset:abc' }), "Owner"), /&lt;&amp;&quot;/);
  assert.doesNotMatch(guestEntryHTML(e("assistant", { text: "[asset](scimux-asset:abc)" }), "Owner"), /scimux-asset:/);
});

test("native reader: open pages, header and navigation away", async () => {
  const paths = [];
  const f = nativeViewFixture(async (path) => { paths.push(path); if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("after=0")) return readAnswer([{ t: "user", seq: 1, text: "synthetic", time: "" }], 1, true); if (path.endsWith("after=1")) return readAnswer([], 2, true); if (path.endsWith("after=2")) return readAnswer([], 3); return ""; });
  f.feature.tick(); await f.feature.settled(); paths.length = 0;
  f.open(); assert.equal(f.selected(), "team/s/o/c/g"); assert.equal(f.feature.tab.selected(), f.selected());
  await f.feature.settled();
  assert.deepEqual(paths.slice(0, 3), ["/api/team/subscriptions/s/o/c/g?after=0", "/api/team/subscriptions/s/o/c/g?after=1", "/api/team/subscriptions/s/o/c/g?after=2"]);
  assert.equal(f.get("chattitle").textContent, "Chat"); assert.equal(f.get("chatmission").textContent, "From Owner · Server"); assert.equal(f.get("gueststate").textContent, "Can view");
  assert.match(f.get("msgs").innerHTML, /synthetic/);
  f.navigate(); assert.equal(f.feature.tab.selected(), ""); assert.equal(f.get("msgs").innerHTML, "");
});

test("native reader: empty view, paging cap and load more", async () => {
  let reads = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; reads++; if (reads === 41) return readAnswer([], 41, false); return readAnswer([], reads, true); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(reads, 40); assert.equal(f.get("guestmore").hidden, false); assert.match(f.get("msgs").innerHTML, /Nothing has been shared yet/);
  f.click("guestmore"); await f.feature.settled(); assert.equal(reads, 41); assert.equal(f.get("guestmore").hidden, true);
});

test("native reader: late read after navigation is dropped", async () => {
  const pending = deferred();
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); return pending.promise; });
  f.feature.tick(); await f.feature.settled(); f.open();
  f.navigate(); assert.equal(f.feature.tab.selected(), "");
  pending.resolve(readAnswer([{ t: "user", text: "late", seq: 1 }], 1)); await f.feature.settled();
  assert.equal(f.get("msgs").innerHTML, "");
});

test("native reader: read failures show fixed notes and a later success clears them", async () => {
  for (const [code, expected] of [["not_found", "This chat is no longer in your list."], ["copy_damaged", "The saved copy of this chat is damaged and cannot be shown."], ["storage_full", "This computer's storage is full. Free some space to load more."], ["bad-json", "That did not work. It will be tried again."]]) {
    let reads = 0;
    const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); reads++; if (reads === 1) { if (code === "bad-json") throw new Error("not json"); throw new Error(JSON.stringify({ error: code })); } return readAnswer(); });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); assert.equal(f.get("guestnote").textContent, expected);
    if (code !== "not_found") { f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(f.get("guestnote").textContent, ""); }
  }
});


test("native reader: opening another chat drops the first pending answer", async () => {
  const old = deferred(), second = { ...base, chat: "d" };
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base, second]); if (path.includes("/c/g?")) return old.promise; return readAnswer([{ t: "user", text: "second", seq: 1 }], 1, false, second); });
  f.feature.tick(); await f.feature.settled(); f.open();
  f.open("team/" + guestKey(second)); assert.equal(f.feature.tab.selected(), "team/" + guestKey(second)); old.resolve(readAnswer([{ t: "user", text: "stale", seq: 1 }], 1)); await f.feature.settled();
  assert.match(f.get("msgs").innerHTML, /second/); assert.doesNotMatch(f.get("msgs").innerHTML, /stale/);
});

test('shared read cannot paint after the common visit changes away and back', async () => {
 const held=deferred(), controller=createBubbleActionController();controller.selectVisit('team/s/o/c/g');
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):held.promise,undefined,undefined,{bubbleController:controller});
 f.feature.tick();await f.feature.settled();f.open();
 controller.selectVisit('n1');controller.selectVisit('team/s/o/c/g');
 held.resolve(readAnswer([{t:'user',text:'old answer',seq:1}],1));await f.feature.settled();
 assert.doesNotMatch(f.get('msgs').innerHTML,/old answer/);f.feature.destroy();
});

test("native reader: following waits five seconds and never moves focus while reading", async () => {
  let reads = 0;
  const pending = deferred();
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; reads++; if (reads === 2) return pending.promise; return readAnswer(); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.setTime(4999); f.feature.tick(); assert.equal(reads, 1);
  const focused = f.doc.activeElement; f.setTime(5000); f.feature.tick(); assert.equal(reads, 2);
  f.setTime(10000); f.feature.tick(); assert.equal(reads, 2); assert.equal(f.doc.activeElement, focused);
  pending.resolve(readAnswer()); await f.feature.settled(); assert.equal(f.doc.activeElement, focused);
});

test("native reader: seen advances after successful reads and updates badge", async () => {
  const seen = [];
  const f = nativeViewFixture(async (path, opts) => { if (path === "/api/team/subscriptions") return list([{ ...base, unread: true }]); if (path.endsWith("/seen")) { seen.push(opts); return ""; } return readAnswer([{ t: "user", seq: 1, text: "x" }], 1); });
  f.feature.tick(); await f.feature.settled(); const before = f.invalidations(); assert.match(f.feature.tab.tabHTML(false), /1 unread/);
  f.open(); await f.feature.settled();
  assert.equal(seen.length, 1); assert.equal(seen[0].method, "PUT"); assert.deepEqual(JSON.parse(seen[0].body), { mirror: 1 });
  assert.doesNotMatch(f.feature.tab.tabHTML(false), /unread/); assert.equal(f.invalidations(), before + 2); // selection and the seen update each invalidate cards
  f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(seen.length, 1);
});

test("native reader: failed seen is retried after another successful run", async () => {
  let puts = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([{ ...base, unread: true }]); if (path.endsWith("/seen")) { puts++; if (puts === 1) throw new Error("failed"); return ""; } return readAnswer([], 1); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.match(f.feature.tab.tabHTML(false), /1 unread/); assert.equal(puts, 1);
  f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(puts, 2); assert.doesNotMatch(f.feature.tab.tabHTML(false), /unread/);
});

test("native reader: a failed read is not marked and not_found stops following", async () => {
  let reads = 0, puts = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) { puts++; return ""; } reads++; throw new Error('{"error":"not_found"}'); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(reads, 1); assert.equal(puts, 0);
});

test("native reader: ended subscriptions remain readable", async () => {
  let reads = 0;
  const ended = { ...base, state: "ended" };
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([ended]); if (path.endsWith("/seen")) return ""; reads++; return readAnswer([{ t: "user", seq: 1, text: "saved" }], 1, false, ended); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(reads, 1); assert.match(f.get("msgs").innerHTML, /saved/); assert.equal(f.get("gueststate").textContent, "Sharing ended · saved copy");
});


test("native reader: following an initially empty chat replaces the empty message", async () => {
  let reads = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; reads++; if (reads === 1) return readAnswer(); return readAnswer([{ t: "user", seq: 1, text: "new entry" }], 1); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); assert.match(f.get("msgs").innerHTML, /Nothing has been shared yet/);
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.match(f.get("msgs").innerHTML, /new entry/); assert.doesNotMatch(f.get("msgs").innerHTML, /Nothing has been shared yet/);
});

test("native reader: first unread is scrolled into view and later appends respect scroll position", async () => {
  let reads = 0, scrolls = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; reads++; return readAnswer([{ t: "user", seq: reads, text: "entry" }], reads); });
  const body = f.get("msgs"); body.querySelector = () => ({ scrollIntoView(opts) { assert.deepEqual(opts, { block: "start" }); scrolls++; } });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); assert.equal(scrolls, 1);
  body.scrollTop = 0; f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(body.scrollTop, 0);
  body.scrollTop = 750; f.setTime(10000); f.feature.tick(); await f.feature.settled(); assert.equal(body.scrollTop, body.scrollHeight);
});

test("list sorting handles reversed states and writing access", async () => {
  const groups = guestGroups([{ ...base, state: "live" }, { ...base, chat: "ended", state: "ended" }], []);
  assert.deepEqual(groups[0].items.map(v => v.state), ["live", "ended"]);
  const f = nativeViewFixture(async () => list([{ ...base, access: "write" }]));
  f.feature.tick(); await f.feature.settled(); assert.equal(f.feature.tab.activities()[0].access, "write");
});

test("destroy drops an in-flight list answer", async () => {
  const pending = deferred(); const f = nativeViewFixture(() => pending.promise);
  f.feature.tick(); f.feature.destroy(); pending.resolve(list([base])); await f.feature.settled();
  assert.equal(f.invalidations(), 0); assert.equal(f.feature.tab.tabHTML(false), "");
});

test("native reader: empty header fields use their fallbacks", async () => {
  const view = { ...base, title: "", owner_name: "" };
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([view]); return readAnswer([], 0, false, view); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(f.get("chattitle").textContent, "Untitled chat"); assert.equal(f.get("chatmission").textContent, "From Unknown person · Server");
});

test("an initial empty list does not invalidate cards even with server status", async () => {
  const f = nativeViewFixture(async () => list([], [{ id: "s", delivery: "offline" }], true));
  f.feature.tick(); await f.feature.settled(); assert.equal(f.invalidations(), 0); assert.equal(f.feature.tab.tabHTML(false), "");
});


test("native reader: destroy drops pending read and list errors", async () => {
  const read = deferred();
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); return read.promise; });
  f.feature.tick(); await f.feature.settled(); f.open(); f.feature.destroy(); read.resolve(readAnswer([{ t: "user", text: "late", seq: 1 }], 1)); await f.feature.settled();
  assert.doesNotMatch(f.get("msgs").innerHTML, /late/);
  const pending = deferred(), g = nativeViewFixture(() => pending.promise);
  g.feature.tick(); g.feature.destroy(); pending.reject(Object.assign(new Error("off"), { status: 404 })); await g.feature.settled(); assert.equal(g.invalidations(), 0);
});

test("native reader: a partial read mark keeps a newer live entry unread", async () => {
  const view = { ...base, unread: true, mirror_last: 3 };
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([view]); if (path.endsWith("/seen")) return ""; return readAnswer([{ t: "user", seq: 1, text: "x" }], 1, false, view); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); assert.match(f.feature.tab.tabHTML(false), /1 unread/);
});

test("native reader: load more does not overlap a read or retry a missing chat", async () => {
  const pending = deferred(); let reads = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); reads++; return pending.promise; });
  f.feature.tick(); await f.feature.settled(); f.open(); f.click("guestmore"); assert.equal(reads, 1);
  pending.reject(new Error('{"error":"not_found"}')); await f.feature.settled(); f.click("guestmore"); assert.equal(reads, 1);
});

test("native reader: gate turning off during a read hides the tab and sends no read mark", async () => {
  const read = deferred(); let lists = 0, puts = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") { lists++; if (lists === 1) return list([base]); throw Object.assign(new Error("off"), { status: 404 }); } if (path.endsWith("/seen")) { puts++; return ""; } return read.promise; });
  f.feature.tick(); await f.feature.settled(); f.open();
  const before = f.invalidations(); f.setTime(10000); f.feature.tick();
  await Promise.resolve(); await Promise.resolve(); read.resolve(readAnswer([{ t: "user", seq: 1, text: "x" }], 1)); await f.feature.settled();
  assert.equal(puts, 0); assert.equal(f.feature.tab.tabHTML(false), ""); assert.equal(f.invalidations(), before + 1);
});

test("native reader: late read errors and late seen responses do not update a closed view", async () => {
  const read = deferred();
  const a = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); return read.promise; });
  a.feature.tick(); await a.feature.settled(); a.open(); a.navigate(); read.reject(new Error('{"error":"copy_damaged"}')); await a.feature.settled(); assert.equal(a.get("guestnote").textContent, "");
  const seen = deferred();
  const b = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([{ ...base, unread: true }]); if (path.endsWith("/seen")) return seen.promise; return readAnswer([], 1); });
  b.feature.tick(); await b.feature.settled(); b.open(); await Promise.resolve(); b.navigate(); seen.resolve(""); await b.feature.settled(); assert.match(b.feature.tab.tabHTML(false), /1 unread/);
});

test("native reader: a completed read mark tolerates its subscription disappearing", async () => {
  const seen = deferred(); let lists = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") { lists++; if (lists === 1) return list([base]); return list(); } if (path.endsWith("/seen")) return seen.promise; return readAnswer([], 1); });
  f.feature.tick(); await f.feature.settled(); f.open(); await Promise.resolve(); f.setTime(10000); f.feature.tick(); await Promise.resolve(); await Promise.resolve(); seen.resolve(""); await f.feature.settled();
  assert.equal(f.feature.tab.tabHTML(false), "");
});


/* Condition table (condition | test for each deciding half):
 * guestEntryHTML: user || assistant | shared entries render all kinds: user and assistant.
 * cards tab Archived class, carried from the original cardTabsHTML | archived
 * tab active class follows the selected tab: archived and current.
 * cards waiting prefix conditional | shared cards path keeps the list (one waiting),
 * shared cards title has no waiting prefix when nobody is waiting (zero waiting).
 * A newer list request cannot overtake an older one: tick refuses a second load
 * while loading, and destroy drops the pending response.
 */

test("native reader: load more cannot issue requests after the gate turns off", async () => {
  let lists = 0, reads = 0;
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") {
      lists++;
      if (lists === 1) return list([base]);
      return decodeResponse(jsonResponse('{"error":"not_found"}', { status: 404, etag: "" }));
    }
    if (path.endsWith("/seen")) return "";
    reads++; return readAnswer([], 0, true);
  });
  f.feature.tick(); await f.feature.settled(); f.setTime(9000); f.open(); await f.feature.settled();
  assert.equal(reads, 40); f.setTime(10000); f.feature.tick(); await f.feature.settled();
  const before = reads; f.click("guestmore"); await f.feature.settled(); assert.equal(reads, before);
});

test("an omitted field displays the omission message even when empty", () => {
  for (const kind of ["user", "assistant"]) {
    assert.match(guestEntryHTML({ t: kind, seq: 1, omitted: "" }, "Owner"), /This message was too large to share\./);
  }
});

test("removal cancel leaves the copy and keeps the chat selected", async () => {
  let calls=0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); calls++; return readAnswer(); }, undefined, undefined, {confirm:()=>false});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.leave(); assert.equal(calls,1);
  assert.equal(f.feature.tab.selected(),"team/s/o/c/g");
});

test("native removal blocks duplicate deletes and read runs, then calls the panel", async () => {
  const pending = deferred(); let deletes = 0, reads = 0;
  const other = { ...base, chat: "d" };
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base, other]);
    if (opts) { if (opts.method === "DELETE") { deletes++; return pending.promise; } }
    reads++; return readAnswer();
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const before = f.invalidations(); f.leave();
  assert.equal(deletes, 1); f.leave();
  f.setTime(5000); f.feature.tick(); assert.equal(reads, 1); assert.equal(deletes, 1);
  pending.resolve(""); await f.feature.settled();
  assert.equal(f.feature.tab.selected(), ""); assert.equal(f.selected(), "local");
  assert.equal(f.invalidations(), before + 1); assert.match(f.feature.tab.tabHTML(false), /Shared/);
  assert.equal(f.feature.hasActivity("team/s/o/c/g"), false);
});

test("native removal treats not found as success and calls the panel", async () => {
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base]);
    if (opts) { if (opts.method === "DELETE") throw Object.assign(new Error('{"error":"not_found"}'), { status: 404 }); }
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const before = f.invalidations(); f.leave(); await f.feature.settled();
  assert.equal(f.feature.tab.selected(), ""); assert.equal(f.selected(), "local");
  assert.equal(f.feature.tab.tabHTML(false), ""); assert.equal(f.invalidations(), before + 1);
});

test("removal failures keep their note across ticks and allow a retry", async () => {
  for (const [code, expected] of [["unreachable", "The server could not be reached. Try again later."], ["other", "That did not work. Try again."]]) {
    let deletes = 0;
    const f = nativeViewFixture(async (path, opts) => {
      if (path === "/api/team/subscriptions") return list([base]);
      if (opts) { if (opts.method === "DELETE") { deletes++; throw new Error(JSON.stringify({ error: code })); } }
      return readAnswer();
    });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    f.leave(); await f.feature.settled();
    assert.equal(deletes, 1);
    assert.equal(f.get("guestnote").textContent, expected); f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(f.get("guestnote").textContent, expected);
    f.leave(); await f.feature.settled(); assert.equal(deletes, 2); assert.equal(f.get("guestnote").textContent, expected);
  }
});

test("cancelled removal stays selected across a poll", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), undefined, undefined, {confirm:()=>false});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.leave();
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.selected(),"team/s/o/c/g"); assert.equal(f.get("guestnote").textContent, "");
});

test("late successful removal drops its item without changing a different open view", async () => {
  for (const status of [204, 404]) {
    const pending = deferred(), other = { ...base, chat: "d", title: "Other" };
    const f = nativeViewFixture(async (path, opts) => {
      if (path === "/api/team/subscriptions") return list([base, other]);
      if (opts) { if (opts.method === "DELETE") return pending.promise; }
      if (path.includes("/d/g?")) return readAnswer([], 0, false, other);
      return readAnswer();
    });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.leave();
    f.open("team/" + guestKey(other)); await Promise.resolve();
    if (status === 404) pending.reject(Object.assign(new Error('{"error":"not_found"}'), { status: 404 }));
    else pending.resolve("");
    await f.feature.settled(); assert.equal(f.feature.tab.selected(), "team/" + guestKey(other)); assert.equal(f.get("chattitle").textContent, "Other");
    assert.equal(f.feature.hasActivity("team/s/o/c/g"), false);
  }
});

test("late failed removal does not alter the newly opened view", async () => {
  const pending = deferred(), other = { ...base, chat: "d", title: "Other" };
  let deletes = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base, other]);
    if (opts) { if (opts.method === "DELETE") { deletes++; return pending.promise; } }
    return readAnswer([], 0, false, other);
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.leave();
  assert.equal(deletes, 1); f.open("team/" + guestKey(other)); pending.reject(new Error('{"error":"unreachable"}')); await f.feature.settled();
  assert.equal(f.feature.tab.selected(), "team/" + guestKey(other)); assert.equal(f.get("chattitle").textContent, "Other"); assert.equal(f.get("guestnote").textContent, "");
});

test("late failed removal does not affect a local selection", async () => {
  const pending = deferred(); let deletes = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base]);
    if (opts?.method === "DELETE") { deletes++; return pending.promise; }
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.leave(); f.navigate("local");
  const note = f.get("guestnote").textContent;
  pending.reject(new Error('{"error":"unreachable"}')); await f.feature.settled();
  assert.equal(deletes, 1); assert.equal(f.feature.tab.selected(), ""); assert.equal(f.selected(), "local");
  assert.equal(f.get("guestnote").textContent, note); assert.equal(f.feature.hasActivity("team/s/o/c/g"), true);
  f.feature.destroy();
});

test("native removal cannot select an owner copy or delete its chat", async () => {
  const owned = {...base, access:"owner", chat:"owned"}; let deletes = 0, selected = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (opts?.method === "DELETE") deletes++;
    return path === "/api/team/subscriptions" ? list([owned]) : readAnswer([], 0, false, owned);
  }, undefined, undefined, {panel:{select(){selected++}}});
  f.feature.tick(); await f.feature.settled(); f.open("team/" + guestKey(owned));
  f.leave("team/" + guestKey(owned)); await f.feature.settled();
  assert.equal(selected, 0); assert.equal(deletes, 0); assert.equal(f.feature.tab.selected(), "");
  f.feature.destroy();
});

test("late removal after closing drops the chat without reopening the view", async () => {
  for (const status of [204, 404]) {
    const pending = deferred();
    const f = nativeViewFixture(async (path, opts) => {
      if (path === "/api/team/subscriptions") return list([base]);
      if (opts) { if (opts.method === "DELETE") return pending.promise; }
      return readAnswer();
    });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    f.leave(); f.navigate();
    const before = f.invalidations();
    if (status === 404) pending.reject(Object.assign(new Error("not found"), { status: 404 }));
    else pending.resolve("");
    await f.feature.settled(); assert.equal(f.feature.tab.selected(), ""); assert.equal(f.feature.tab.tabHTML(false), ""); assert.equal(f.invalidations(), before + 1);
  }
});

test("a non-JSON removal error uses the generic message", async () => {
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base]);
    if (opts) { if (opts.method === "DELETE") throw new Error("not json"); }
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.leave(); await f.feature.settled();
  assert.equal(f.get("guestnote").textContent, "That did not work. Try again.");
});

test("late removal after destroy has no effects", async () => {
  const pending = deferred(); let deletes = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([base]);
    if (opts) { if (opts.method === "DELETE") { deletes++; return pending.promise; } }
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); f.leave();
  assert.equal(deletes, 1); const before = f.invalidations(); f.feature.destroy(); pending.resolve(""); await f.feature.settled();
  assert.equal(f.invalidations(), before);
});

test("removal controls do nothing when no view is open", async () => {
  let calls = 0;
  const f = nativeViewFixture(async () => { calls++; return list(); });
  f.leave(); f.click("msgs", f.get("msgs"));
  f.feature.tick(); await f.feature.settled(); assert.equal(calls, 1);
});

/* Wave 4c condition table:
 * | condition | test for each half |
 * | none | Wave 4c adds no &&, ||, or ?: condition. |
 */

test("a failed follow read after cancelled removal reports its error", async () => {
  let reads = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (++reads === 2) throw new Error('{"error":"copy_damaged"}'); return readAnswer(); }, undefined, undefined, {confirm:()=>false});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.leave(); f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(reads,2); assert.match(f.get("guestnote").textContent,/damaged/);
});


test("native reader: first shared read without unread entries scrolls to the end", async () => {
  const view = { ...base, seen_mirror: 3, mirror_last: 3 };
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    return readAnswer([{ t: "user", seq: 1, text: "" }], 1, false, view);
  });
  const body = f.get("msgs"); let scrolls = 0;
  body.querySelector = () => ({ scrollIntoView() { scrolls++; } });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(body.scrollTop, body.scrollHeight); assert.equal(scrolls, 0);
});

test("native reader: shared follow scrolls at 80 pixels but not 81", async () => {
  for (const distance of [80, 81]) {
    let reads = 0;
    const f = nativeViewFixture(async path => {
      if (path === "/api/team/subscriptions") return list([base]);
      if (path.endsWith("/seen")) return "";
      reads++;
      if (reads === 1) return readAnswer();
      return readAnswer([{ t: "user", seq: 1, text: "" }], 1);
    });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    const body = f.get("msgs");
    body.scrollTop = body.scrollHeight - body.clientHeight - distance;
    const before = body.scrollTop;
    f.setTime(5000); f.feature.tick(); await f.feature.settled();
    if (distance === 80) assert.equal(body.scrollTop, body.scrollHeight);
    if (distance === 81) assert.equal(body.scrollTop, before);
  }
});

test("owner groups lead shared groups by server name and id", () => {
  const mineA = { ...base, server: "a", server_name: "Lab", owner: "own-a", owner_name: "Self", access: "owner" };
  const mineB = { ...base, server: "b", server_name: "lab", owner: "own-b", owner_name: "Self", access: "owner" };
  const guest = { ...base, server: "g", server_name: "A", owner_name: "Aaron" };
  const groups = guestGroups([guest, mineB, mineA, { ...mineA, owner: "own-again", chat: "two" }], [{ id: "a", delivery: "offline" }, { id: "b", delivery: "refused" }]);
  assert.equal(groups.length, 3);
  assert.match(groups[0].label, /^Mine · Lab · offline$/);
  assert.match(groups[1].label, /^Mine · lab · access ended$/);
  assert.equal(groups[0].items.length, 2);
  assert.equal(groups[2].ownerName, "Aaron");
  assert.match(guestGroups([mineA, guest], [])[0].label, /^Mine/);
  const later = { ...mineA, server: "z", server_name: "Zulu" };
  assert.deepEqual(guestGroups([later, mineA], []).map(group => group.server), ["a", "z"]);
});

test("owner subscriptions do not create a Shared with me tab", async () => {
  const owned = { ...base, access: "owner", unread: true };
  const f = nativeViewFixture(async () => list([owned, { ...owned, chat: "ended", state: "ended" }]));
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.tabHTML(false), "");
  assert.equal(f.feature.tab.mineUnread(), true);
  assert.deepEqual(f.feature.tab.activities(), []);
});

const commentsAnswer = (entries = [], next = 0, more = false, names = {}) => ({ entries, names, last: next, next, more });

test('shared speaker labels identify humans and agent harness without destination suffixes', () => {
  const mine=guestMessageHTML({seq:1,anchor:0,author:'me',mine:true,text:'hello'},{});
  assert.match(mine,/>You<\/div>/);assert.doesNotMatch(mine,/You · People/);
  const agent=guestEntryHTML({t:'assistant',seq:2,text:'answer',agent:'Codex'},'Owner');
  assert.match(agent,/>Codex · agent<\/div>/);
});

test("guest messages escape text names and time and show authorship", () => {
  const entry = { seq: 3, anchor: 1, author: "a", mine: false, at: '<&"', text: '```\n<&"\n```' };
  const other = guestMessageHTML(entry, { a: '<&"' });
  assert.ok(other.includes('class="turn assistant gmsg"'));
  assert.ok(other.includes('data-cseq="3"') && other.includes('data-anchor="1"'));
  assert.ok(other.includes("&lt;&amp;&quot;"));
  assert.ok(other.includes("<pre><code>"));
  assert.ok(guestMessageHTML(entry, {}).includes("Unknown person"));
  const mine = guestMessageHTML({ ...entry, mine: true }, { a: "Name" });
  assert.ok(mine.includes('class="turn user gmsg"'));
  assert.match(mine, />You<\/div>/);
});

test("guest mirror prompts name their human source", () => {
  assert.ok(guestEntryHTML({ t:"user", seq:1, text:"x" }, "Owner").includes("Owner · prompt"));
  assert.ok(guestEntryHTML({ t:"user", seq:1, text:"x", prov:true }, "Owner").includes("Owner · prompt · includes forwarded AI text"));
});

test("native reader: shared view merges both logs by anchor and keeps names", async () => {
  const paths = [], puts = [];
  const view = { ...base, mirror_last:4, comments_last:3, unread:true };
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) { puts.push(JSON.parse(opts.body)); return ""; }
    paths.push(path);
    if (path.endsWith("after=0")) return readAnswer([{ t:"user", seq:1, text:"x" }, { t:"assistant", seq:3, text:"y" }], 3, false, view);
    return readAnswer([{ t:"assistant", seq:4, text:"z" }], 4, false, view);
  }, async path => {
    paths.push(path);
    if (path.endsWith("after=0")) return commentsAnswer([{ seq:1, anchor:1, author:"a", text:"x" }, { seq:2, anchor:1, author:"b", text:"y" }], 2, true, { a:"Ada" });
    if (path.endsWith("after=2")) return commentsAnswer([{ seq:3, anchor:4, author:"a", text:"z" }], 3, false, { b:"Bea" });
    return commentsAnswer([], 3);
  });
  const label = { dataset: { seat: "b" }, textContent: "" };
  f.get("msgs").querySelectorAll = sel => sel === "[data-seat]" ? [label] : [];
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const order = () => [...f.get("msgs").innerHTML.matchAll(/data-(seq|cseq)="(\d+)"/g)].map(m => m[1] + m[2]);
  assert.deepEqual(order(), ["seq1", "cseq1", "cseq2", "seq3", "cseq3"]);
  assert.ok(f.get("msgs").innerHTML.includes("Ada")); assert.equal(label.textContent, "Bea");
  assert.deepEqual(puts[0], { mirror:3, comments:3 });
  assert.ok(paths[0].endsWith("?after=0")); assert.ok(paths[1].endsWith("/comments?after=0")); assert.ok(paths[2].endsWith("/comments?after=2"));
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(order(), ["seq1", "cseq1", "cseq2", "seq3", "seq4", "cseq3"]);
});

test("native reader: comment paging has its own forty-page cap", async () => {
  let calls = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; return readAnswer(); }, async () => { calls++; return commentsAnswer([], calls, true); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(calls, 40); assert.equal(f.get("guestmore").hidden, false);
});

test("native reader: first unread comment scrolls into view", async () => {
  let selector = "", scrolls = 0;
  const view = { ...base, seen_mirror:1, seen_comments:0, comments_last:1 };
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([view]); if (path.endsWith("/seen")) return ""; return readAnswer([{ t:"user", seq:1, text:"x" }], 1, false, view); }, async () => commentsAnswer([{ seq:1, anchor:1, author:"a", text:"x" }], 1));
  f.get("msgs").querySelector = sel => { selector = sel; return { scrollIntoView() { scrolls++; } }; };
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(selector, '[data-cseq="1"]'); assert.equal(scrolls, 1);
});


test("native reader: read marks include only advanced received logs", async () => {
  for (const tc of [
    { mirror:1, comments:0, body:{mirror:1}, access:"read", unread:false },
    { mirror:0, comments:1, body:{comments:1}, access:"read", unread:false },
    { mirror:1, comments:1, body:{mirror:1,comments:1}, access:"read", unread:false },
    { mirror:0, comments:0, body:null, access:"read", unread:false },
    { mirror:1, comments:0, body:{mirror:1}, access:"read", unread:true, pendingComments:2 },
  ]) {
    const seen = [];
    const view = { ...base, access:tc.access, mirror_last:tc.mirror, comments_last:tc.pendingComments || tc.comments, unread:true };
    const f = nativeViewFixture(async (path, opts) => { if (path === "/api/team/subscriptions") return list([view]); if (path.endsWith("/seen")) { seen.push(JSON.parse(opts.body)); return ""; } return readAnswer([], tc.mirror, false, view); }, async () => commentsAnswer([], tc.comments));
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    assert.deepEqual(seen, tc.body ? [tc.body] : []);
    if (tc.body) assert.equal(f.feature.tab.tabHTML(false).includes("unread"), tc.unread);
  }
});

test("native reader: following an empty view replaces it with a new comment", async () => {
  let calls = 0;
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([base]); if (path.endsWith("/seen")) return ""; return readAnswer(); }, async () => { calls++; if (calls === 1) return commentsAnswer(); return commentsAnswer([{ seq:1, anchor:0, author:"a", text:"x" }], 1); });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.ok(f.get("msgs").innerHTML.includes("Nothing has been shared yet."));
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.ok(f.get("msgs").innerHTML.includes('data-cseq="1"'));
  assert.ok(!f.get("msgs").innerHTML.includes("Nothing has been shared yet."));
});

test("native reader: late combined seen answer does not mark a closed view", async () => {
  const seen = deferred(), started = deferred();
  const f = nativeViewFixture(async path => { if (path === "/api/team/subscriptions") return list([{ ...base, unread:true }]); if (path.endsWith("/seen")) { started.resolve(); return seen.promise; } return readAnswer([], 1); });
  f.feature.tick(); await f.feature.settled(); f.open(); await started.promise;
  f.navigate(); seen.resolve(""); await f.feature.settled();
  assert.ok(f.feature.tab.tabHTML(false).includes("1 unread"));
});

test("guest comment keys use eight bytes in lower-case hex", () => {
  assert.equal(guestHexKey(new Uint8Array([0, 1, 15, 16, 127, 128, 254, 255])), "00010f107f80feff");
});














/* Wave 5b condition table:
 * | condition | test for each half |
 * | !morePages && !moreComments | empty view, paging cap and load more (mirror); comment paging has its own forty-page cap (comments) |
 * Mutating either half was caught by the corresponding test.
 */

test("capturable shared bubbles are keyboard reachable", () => {
  assert.match(guestEntryHTML({ t: "user", seq: 1, text: "x" }, "Owner"), /class="bubble"[^>]*tabindex="0"/);
  assert.doesNotMatch(guestEntryHTML({ t: "user", seq: 1, omitted: "too_large" }, "Owner"), /tabindex/);
  assert.doesNotMatch(guestEntryHTML({ t: "start", seq: 1 }, "Owner"), /tabindex/);
  assert.match(guestMessageHTML({ seq: 2, anchor: 1, text: "x", at: "", author: "a" }, {}), /class="bubble"[^>]*tabindex="0"/);
});

function sharedActionBubble(seq) {
  const selected = new Set();
  const turn = { dataset: { seq: String(seq) }, nextElementSibling: null, classList: {
    add(value) { selected.add(value); }, remove(value) { selected.delete(value); }, contains(value) { return selected.has(value); },
  } };
  const bubble = { closest(sel) {
    if (sel === ".bubble") return bubble;
    if (sel === "[data-seq], [data-cseq]") return turn;
    return null;
  } };
  turn.insertAdjacentHTML = (_where, html) => {
    turn.rowHTML = html;
    turn.nextElementSibling = { dataset: { gactions: "" }, remove() { turn.nextElementSibling = null; } };
  };
  return { turn, bubble };
}

test('shared bubble actions reveal the stored sent time and omit absent time', async () => {
 const entries=[{t:'user',seq:1,text:'dated',time:'2026-01-02T03:04:00Z'},{t:'user',seq:2,text:'undated'}];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(entries,2),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo(){}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const dated=sharedActionBubble(1);f.click('msgs',dated.bubble);assert.match(dated.turn.rowHTML,/<div class="bubwhen">[^<]+<\/div>[^]*data-gact=/);
 const undated=sharedActionBubble(2);f.click('msgs',undated.bubble);assert.doesNotMatch(undated.turn.rowHTML,/bubwhen/);f.feature.destroy();
});

test('shared bubbles expose the ordinary action order and icons', async () => {
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo(){},panel:{promptIcon:'INTO',branchIcon:'FORK',copyIcon:'COPY'}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const turn=sharedActionBubble(1);f.click('msgs',turn.bubble);
 const html=turn.turn.rowHTML,actions=[...html.matchAll(/data-gact="(fork|sendto|desc|bookmark|copy)"/g)].map(m=>m[1]);
 assert.deepEqual(actions,['fork','sendto','desc','bookmark','copy']);assert.match(html,/FORK/);assert.match(html,/INTO/);assert.match(html,/COPY/);f.feature.destroy();
});

test('shared file bookmark failures do not commit a misleading bookmark',async()=>{
 for(const mode of ['missing capture','capture error']) {
  const entry={seq:1,anchor:0,author:'a',text:'synthetic',attachments:[{id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.png',mime:'image/png',size:1}]};
  const mutations=[],panel=mode==='capture error'?{captureBookmark:async()=>{throw Error('synthetic capture failure')}}:{};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(),async()=>commentsAnswer([entry],1),undefined,{panel,bookmarks:()=>[],uiMutate:change=>mutations.push(change)});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const item=sharedActionBubble(0);item.turn.dataset={cseq:'1'};f.click('msgs',item.bubble);
  const action={dataset:{gact:'bookmark'},closest:selector=>selector==='[data-gact]'?action:null};f.click('msgs',action);
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(f.get('guestnote').textContent,'Bookmark capture failed — try again.');assert.deepEqual(mutations,[]);f.feature.destroy();
 }
});

test('shared file copy explains whether text can be copied',async()=>{
 for(const text of ['', 'synthetic caption']) {
  const entry={seq:1,anchor:0,author:'a',text,attachments:[{id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1}]};
  const notices=[],copied=[];
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(),async()=>commentsAnswer([entry],1),undefined,{toast:value=>notices.push(value),panel:{copy:value=>copied.push(value)}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  const item=sharedActionBubble(0);item.turn.dataset={cseq:'1'};f.click('msgs',item.bubble);
  const action={dataset:{gact:'copy'},closest:selector=>selector==='[data-gact]'?action:null};f.click('msgs',action);
  assert.deepEqual(copied,text?[text]:[]);
  assert.deepEqual(notices,[text?'This action uses the text; attached files are not included.':'This action does not support files without text.']);f.feature.destroy();
 }
});

test('shared action commands pass captured text to local capability adapters', async () => {
 const calls=[], entry={t:'assistant',seq:1,text:'answer',agent:'Codex',time:'then'};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([entry],1),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo(){},panel:{fork:c=>calls.push(['fork',c]),describe:c=>calls.push(['desc',c]),copy:t=>calls.push(['copy',t])}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 for(const name of ['fork','desc','copy'])f.click('msgs',{dataset:{gact:name},closest:s=>s==='[data-gact]'?{dataset:{gact:name}}:null});
 assert.deepEqual(calls.map(c=>c[0]),['fork','desc','copy']);assert.equal(calls[0][1].team.seq,1);assert.equal(calls[1][1].role,'assistant');assert.equal(calls[2][1],'answer');f.feature.destroy();
});

test('description selection offers only live local nodes and revalidates a chosen target', async () => {
 const chosen=[],nodes=[{id:'local',title:'Local',instance_id:'local-instance'},{id:'closed',title:'Closed',ended_at:'then'}];let menu;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):path==='/api/state'?{nodes}:readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{localNodes:()=>nodes,bookmarks:()=>[],uiMutate(){},openSendTo(){},panel:{chooseDescription:options=>{menu=options},editDescription:(id,c)=>chosen.push([id,c])}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action={dataset:{gact:'desc'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 assert.deepEqual(menu.choices.map(x=>x.id),['local']);menu.onChoose({id:'closed'});assert.deepEqual(chosen,[]);
 menu.onChoose({id:'local'});await new Promise(resolve=>setImmediate(resolve));assert.equal(chosen[0][0],'local');assert.equal(chosen[0][1].text,'human');
  nodes[0].ended_at='then';menu.onChoose({id:'local'});assert.equal(chosen.length,1);
  nodes[0].ended_at='';f.navigate('elsewhere');menu.onChoose({id:'local'});assert.equal(chosen.length,1);f.feature.destroy();
});

test('shared send-to carries its exact source and permits existing local targets only', async () => {
 const sends=[],entry={t:'assistant',seq:1,text:'answer',agent:'Codex'};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([entry],1),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo:x=>sends.push(x)});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action={dataset:{gact:'sendto'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 assert.deepEqual(sends[0].source,{server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:1});assert.equal(sends[0].allowNew,false);f.feature.destroy();
});

test('received bubbles render the common marker for their exact source', async () => {
 const calls=[],f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),async()=>commentsAnswer([{seq:2,anchor:1,text:'comment',author:'a'}],2),undefined,{panel:{sharedMarkers:source=>{calls.push(source);return '<span data-marker-proof></span>'}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal((f.get('msgs').innerHTML.match(/data-marker-proof/g)||[]).length,2);assert.deepEqual(calls.map(x=>[x.log,x.seq]),[['mirror',1],['comments',2]]);f.feature.destroy();
});

test('an omitted shared comment never acquires a source marker', async () => {
 let markerCalls=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(),async()=>commentsAnswer([{seq:1,anchor:0,author:'a',omitted:'too_large'}],1),undefined,{panel:{sharedMarkers:()=>{markerCalls++;return 'marker'}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal(markerCalls,0);assert.doesNotMatch(f.get('msgs').innerHTML,/marker/);f.feature.destroy();
});

test('received marker activation delegates the exact shared identity', async () => {
 const calls=[],f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),undefined,undefined,{panel:{openMarker:(source,kind)=>calls.push({source,kind})}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const turn={dataset:{seq:'1'}},marker={dataset:{bmarker:'bookmark'},closest:s=>s==='[data-bmarker]'?marker:s==='[data-seq], [data-cseq]'?turn:null};f.click('msgs',marker);
 assert.deepEqual(calls,[{source:{server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:1},kind:'bookmark'}]);f.feature.destroy();
});

test('received marker refresh updates its existing bubble without losing focused marker', async () => {
 let html='<div class="bubblemarkers"><button data-bmarker="bookmark"></button></div>',focused=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),undefined,undefined,{panel:{sharedMarkers:()=>html}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const active={dataset:{bmarker:'bookmark'}},old={contains:x=>x===active,remove(){}},replacement={focus(){focused++}},bubble={querySelector:s=>s==='.bubblemarkers'?old:s==='[data-bmarker="bookmark"]'?replacement:null,insertAdjacentHTML(){}};
 f.doc.activeElement=active;f.get('msgs').querySelectorAll=s=>s==='[data-seq], [data-cseq]'?[{dataset:{seq:'1'},querySelector:()=>bubble}]:[];
 html='<div class="bubblemarkers"><button data-bmarker="bookmark">new</button></div>';f.feature.refreshMarkers();assert.equal(focused,1);f.feature.destroy();
});

test('marker refresh ignores unrelated or missing bubbles and updates a comment without stealing focus', async () => {
 let html='<span data-bmarker="bookmark"></span>',inserted=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),async()=>commentsAnswer([{seq:2,anchor:1,text:'comment',author:'a'}],2),undefined,{panel:{sharedMarkers:()=>html}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const bubble={querySelector:()=>null,insertAdjacentHTML:(_where,value)=>inserted.push(value)};
 f.get('msgs').querySelectorAll=()=>[{dataset:{seq:'99'},querySelector:()=>bubble},{dataset:{seq:'1'},querySelector:()=>null},{dataset:{cseq:'2'},querySelector:()=>bubble}];
 html='<span data-bmarker="sendto"></span>';f.feature.refreshMarkers();assert.deepEqual(inserted,[html]);
 f.feature.refreshMarkers();assert.deepEqual(inserted,[html]);f.feature.destroy();
});

test('shared bookmark jump selects the exact sequence even when text is duplicated', async () => {
 const view={...base,access:'write'};const hits=[],scrolls=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'same',author:'a'},{seq:2,anchor:0,text:'same',author:'a'}],2,false,{a:'Writer'}));
 f.get('msgs').querySelector=selector=>{hits.push(selector);return selector.startsWith('[data-cseq=')?{scrollIntoView(){scrolls.push(selector)},classList:{add(){},remove(){}}}:null};
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:2};
 assert.equal(f.feature.jumpToSource(source),true);await f.feature.settled();assert.ok(hits.includes('[data-cseq="2"]'));assert.equal(scrolls.at(-1),'[data-cseq="2"]');
 assert.equal(f.feature.jumpToSource({...source,generation:'stale'}),false);f.feature.destroy();
});

test('jumping to a shared source retires the previous action row', async () => {
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1));
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);assert.ok(item.turn.nextElementSibling);
 assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:1}),true);assert.equal(item.turn.nextElementSibling,null);f.feature.destroy();
});

test('an owner bookmark resolves only through its verified local node and exact shared identity', async () => {
 const view={...base,access:'owner',local_node:'owned'},jumps=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{panel:{ownerJump:(node,source)=>{jumps.push({node,source});return true}}});
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:2};
 assert.equal(f.feature.jumpToSource(source),true);assert.equal(f.selected(),'owned');assert.deepEqual(jumps,[{node:'owned',source}]);
 assert.equal(f.feature.jumpToSource({...source,generation:'stale'}),false);f.feature.destroy();
});

test('bookmark navigation rejects invalid identities and owners without a verified local destination', async () => {
 const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};
 for (const [local_node,ownerJump] of [['',()=>true],['team/s/o/c/g',()=>true],['owned',undefined],['owned',()=>false]]) {
  const view={...base,access:'owner',local_node};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{panel:{ownerJump}});
  f.feature.tick();await f.feature.settled();
  assert.equal(f.feature.jumpToSource(source),false);
  assert.equal(f.feature.jumpToSource(null),false);
  assert.equal(f.feature.jumpToSource({...source,log:'other'}),false);
  assert.equal(f.feature.jumpToSource({...source,seq:0}),false);
  f.feature.destroy();
 }
});

test('bookmark navigation reports a missing mirror instead of matching another bubble', async () => {
 const view={...base,access:'write',unread:false};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view));
 f.feature.tick();await f.feature.settled();
 assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:8}),true);
 await f.feature.settled();assert.match(f.get('guestnote').textContent,/unavailable/i);f.feature.destroy();
});

test('bookmark navigation cannot act when the host declines selection', async () => {
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(),undefined,undefined,{skipPanelSelect:true});
 f.feature.tick();await f.feature.settled();
 assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1}),false);
 assert.equal(f.feature.tab.selected(),'');f.feature.destroy();
});

test('a stalled mirror page cannot keep a bookmark jump polling forever', async () => {
 let reads=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):(reads++,readAnswer([],0,true)));
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:9}),true);await f.feature.settled();
 assert.ok(reads<=40);assert.match(f.get('guestnote').textContent,/unavailable/i);f.feature.destroy();
});

test('an already loaded mirror jumps by sequence and reports an omitted record truthfully', async () => {
 const source={server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:1};
 for (const omitted of [false,true]) {
  const record={t:'assistant',seq:1,text:'answer',...(omitted?{omitted:'too_large'}:{})};let hit='';
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([record],1));
  f.get('msgs').querySelector=selector=>({scrollIntoView(){hit=selector},classList:{add(){},remove(){}}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();hit='';
  assert.equal(f.feature.jumpToSource(source),true);
  if(omitted){assert.equal(hit,'');assert.match(f.get('guestnote').textContent,/unavailable/i);}
  else assert.equal(hit,'[data-seq="1"]');
  f.feature.destroy();
 }
});

test('owner mirror bookmark uses a loaded copy with the exact sequence', async () => {
 const view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:1};let changed=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1,false,view),undefined,undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',panel:{ownerJump:()=>true,ownerChanged:()=>changed++}});
 f.feature.tick();await f.feature.settled();const before=changed;assert.equal(f.feature.jumpToSource(source),true);assert.equal(changed,before+1);f.feature.destroy();
});

test('an owner mirror jump resolves when its requested page arrives', async () => {
 const view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:9};let selected='',unavailable=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([{t:'assistant',seq:9,text:'answer',local_segment:0,local_record:2}],9,false,view),undefined,undefined,{selectedNode:()=>selected,selectedUID:()=>selected?'c':'',panel:{select:id=>{selected=id},ownerJump:()=>true,ownerUnavailable:s=>unavailable.push(s)}});
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource(source),true);f.feature.localIdentityChanged();await f.feature.settled();
 assert.ok(f.feature.ownerSnapshots()[0].mirrors.some(x=>x.seq===9));assert.deepEqual(unavailable,[]);f.feature.destroy();
});

test('owner bookmark loading continues past the page bound until the exact comment arrives', async () => {
 const view={...base,access:'owner',local_node:'n1',unread:false,comments_last:41},source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:41};let selected='';
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async path=>{const seq=Number(path.split('after=')[1])+1;return commentsAnswer([{seq,anchor:0,text:'same',author:'a'}],seq,seq<41,{a:'Writer'});},undefined,{selectedNode:()=>selected,selectedUID:()=>selected?'c':'',panel:{select:id=>{selected=id},ownerJump:()=>true}});
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource(source),true);f.feature.localIdentityChanged();await f.feature.settled();
 assert.ok(f.feature.ownerSnapshots()[0].comments.some(x=>x.seq===41));f.feature.destroy();
});

test('owner bookmark reports an unavailable source when its saved copy cannot be read', async () => {
 const view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:9};let selected='',unavailable=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>{throw Error('offline')},undefined,{selectedNode:()=>selected,selectedUID:()=>selected?'c':'',panel:{select:id=>{selected=id},ownerJump:()=>true,ownerUnavailable:s=>unavailable.push(s)}});
 f.feature.tick();await f.feature.settled();f.feature.jumpToSource(source);f.feature.localIdentityChanged();await f.feature.settled();assert.deepEqual(unavailable,[source]);f.feature.destroy();
});

test('owner bookmark stops stalled mirror and comment pages without inventing a target', async () => {
 for(const log of ['mirror','comments']) {
  const view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log,seq:9};let selected='',unavailable=[];
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,log==='mirror',view),async()=>commentsAnswer([],0,log==='comments'),undefined,{selectedNode:()=>selected,selectedUID:()=>selected?'c':'',panel:{select:id=>{selected=id},ownerJump:()=>true,ownerUnavailable:s=>unavailable.push(s)}});
  f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource(source),true);f.feature.localIdentityChanged();await f.feature.settled();
  assert.deepEqual(unavailable,[source]);f.feature.destroy();
 }
});

test('an owner bookmark loading in an old chat is retired on navigation', async () => {
 const held=deferred(),view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:9};let selected='',unavailable=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):held.promise,undefined,undefined,{selectedNode:()=>selected,selectedUID:()=>selected==='n1'?'c':'',panel:{select:id=>{selected=id},ownerJump:()=>true,ownerUnavailable:s=>unavailable.push(s)}});
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource(source),true);f.feature.localIdentityChanged();selected='other';f.feature.localIdentityChanged();
 held.resolve(readAnswer([],0,false,view));await f.feature.settled();assert.deepEqual(unavailable,[]);f.feature.destroy();
});

test('owner bookmark uses an already loaded copy without a fresh network read', async () => {
 const view={...base,access:'owner',local_node:'n1',unread:false},source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};let reads=0,unavailable=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>{reads++;if(reads>1)throw Error('offline');return commentsAnswer([{seq:1,anchor:0,author:'a',text:'saved'}],1,false)},undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',panel:{ownerJump:()=>true,ownerUnavailable:()=>unavailable++}});
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource(source),true);await f.feature.settled();assert.equal(reads,1);assert.equal(unavailable,0);f.feature.destroy();
});

test('shared bookmark jump continues across bounded comment pages', async () => {
 const view={...base,access:'write',unread:false,comments_last:41,seen_comments:0};const scrolls=[];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async path=>{
  const seq=Number(path.split('after=')[1])+1;return commentsAnswer([{seq,anchor:0,text:'same',author:'a'}],seq,seq<41,{a:'Writer'});
 });
 f.get('msgs').querySelector=selector=>selector==='[data-cseq="41"]'?{scrollIntoView(){scrolls.push(selector)},classList:{add(){},remove(){}}}:null;
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:41}),true);
 await f.feature.settled();assert.deepEqual(scrolls,['[data-cseq="41"]']);f.feature.destroy();
});

test('a jump in an already open chat continues the remaining mirror pages', async () => {
 let scrolled=false;
 const f=nativeViewFixture(async path=>{if(path==='/api/team/subscriptions')return list([base]);const seq=Number(path.split('after=')[1])+1;return readAnswer([{seq,t:'assistant',text:'answer'}],seq,seq<41)});
 f.get('msgs').querySelector=selector=>selector==='[data-seq="41"]'?{scrollIntoView(){scrolled=true},classList:{add(){},remove(){}}}:null;
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:41}),true);await f.feature.settled();assert.equal(scrolled,true);f.feature.destroy();
});

test('a delayed bookmark page cannot scroll or replace a later selection', async () => {
 const held=deferred(),view={...base,access:'write',unread:false};let scrolls=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),()=>held.promise);
 f.get('msgs').querySelector=()=>({scrollIntoView(){scrolls++},classList:{add(){},remove(){}}});
 f.feature.tick();await f.feature.settled();
 assert.equal(f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:2}),true);
 f.navigate();held.resolve(commentsAnswer([{seq:2,text:'late',author:'a'}],2));await f.feature.settled();
 assert.equal(scrolls,0);assert.doesNotMatch(f.get('msgs').innerHTML,/late/);assert.equal(f.selected(),'local');f.feature.destroy();
});

test('shared bookmark jump stops if a paginated source makes no progress', async () => {
 let reads=0;const view={...base,access:'write',unread:false};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>{if(++reads>45)throw Error('too many');return commentsAnswer([],0,true);});
 f.feature.tick();await f.feature.settled();f.feature.jumpToSource({server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:9});await f.feature.settled();
 assert.ok(reads<=40);assert.match(f.get('guestnote').textContent,/unavailable/i);f.feature.destroy();
});

test('renaming a person is offered from a secondary action menu', async () => {
 let menu;const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo(){},panel:{choosePersonAction:opts=>{menu=opts}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 assert.match(item.turn.rowHTML,/data-gact="more"/);assert.doesNotMatch(item.turn.rowHTML,/data-gact="rename"/);
 const action={dataset:{gact:'more'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);assert.deepEqual(menu.choices.map(x=>x.id),['rename']);f.feature.destroy();
});

test('description chooser with no local destinations offers no implicit target', async () => {
 let choices;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{panel:{chooseDescription:menu=>{choices=menu.choices}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action={dataset:{gact:'desc'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);assert.deepEqual(choices,[]);f.feature.destroy();
});

test('description chooser labels an untitled local destination', async () => {
 let choices;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{localNodes:()=>[{id:'n1',instance_id:'one'}],panel:{chooseDescription:menu=>{choices=menu.choices}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action={dataset:{gact:'desc'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);assert.deepEqual(choices,[{id:'n1',label:'Untitled chat'}]);f.feature.destroy();
});

test("shared actions open, close, move, bookmark and send", async () => {
  const stored = [], ops = [], sends = [];
  const entries = [{ t: "user", seq: 1, text: "one", time: "then" }, { t: "assistant", seq: 2, text: "two", agent: "A", time: "then" }];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(entries, 2), undefined, undefined,
    { bookmarks: () => stored, uiMutate: op => { ops.push(op); stored.push(op.bookmark); }, openSendTo: opts => sends.push(opts) });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const first = sharedActionBubble(1), second = sharedActionBubble(2);
  const click = target => f.click("msgs", target);
  click(first.bubble); assert.match(first.turn.rowHTML, /data-gactions/); assert.ok(first.turn.nextElementSibling);
  click(first.bubble); assert.equal(first.turn.nextElementSibling, null);
  click(first.bubble); click(second.bubble); assert.equal(first.turn.nextElementSibling, null); assert.ok(second.turn.nextElementSibling);
  const action = name => ({ dataset: { gact: name }, closest(sel) { return sel === "[data-gact]" ? this : null; } });
  click(action("bookmark")); assert.equal(ops.length, 1); assert.equal(ops[0].bookmark.role, "assistant"); assert.equal(ops[0].bookmark.t, new Date(0).toISOString()); assert.equal(f.get("guestnote").textContent, "Bookmarked.");
  click(action("bookmark")); assert.equal(ops.length, 1); assert.equal(f.get("guestnote").textContent, "Already bookmarked.");
  click(action("sendto")); assert.equal(f.feature.tab.selected(), "team/s/o/c/g"); assert.deepEqual(sends, [{ text: "two", exceptId: "", title: "Send to…", role: "assistant", who: undefined, prov: undefined, source: {server:'s',owner:'o',chat:'c',generation:'g',log:'mirror',seq:2}, allowNew:false }]);
});

test("shared action keyboard, links and ticks keep focus and the row", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "x" }], 1), undefined, undefined, { bookmarks: () => [], uiMutate() {}, openSendTo() {} });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const first = sharedActionBubble(1), missing = sharedActionBubble(99);
  const keydown = f.get("msgs").listeners.get("keydown");
  let prevented = 0;
  keydown({ key: "Enter", target: first.bubble, preventDefault() { prevented++; } });
  assert.equal(prevented, 1); assert.ok(first.turn.nextElementSibling);
  const focus = { focus() { f.doc.activeElement = focus; } }; focus.focus();
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(f.doc.activeElement, focus); assert.ok(first.turn.nextElementSibling);
  const link = { closest(sel) { if (sel === "a") return this; if (sel === ".bubble") return first.bubble; return null; } };
  f.click("msgs", link); assert.ok(first.turn.nextElementSibling);
  keydown({ key: " ", target: first.bubble, preventDefault() { prevented++; } });
  assert.equal(prevented, 2); assert.equal(first.turn.nextElementSibling, null);
  f.click("msgs", missing.bubble); assert.equal(missing.turn.nextElementSibling, null);
  keydown({ key: "Enter", target: { closest() { return null; } }, preventDefault() { assert.fail(); } });
});

test("shared bookmark duplicates compare all six address fields", async () => {
  const address = { server: "s", owner: "o", chat: "c", generation: "g", log: "mirror", seq: 1 };
  for (const field of Object.keys(address)) {
    const stored = [{ team: { ...address, [field]: "different" } }], ops = [];
    const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "x" }], 1), undefined, undefined, { bookmarks: () => stored, uiMutate: op => ops.push(op), openSendTo() {} });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    const bubble = sharedActionBubble(1); f.click("msgs", bubble.bubble);
    const action = { dataset: { gact: "bookmark" }, closest(sel) { return sel === "[data-gact]" ? this : null; } };
    f.click("msgs", action); assert.equal(ops.length, 1, field);
    assert.deepEqual(ops[0].bookmark, { t: new Date(0).toISOString(), text: "x", role: "person", who: "Owner", seat: "o", from: "Chat", turnTime: undefined, team: address });
  }
});

test("shared actions ignore invalid targets and capture comments", async () => {
  const sends = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, omitted: "too_large" }], 1),
    async () => ({ entries: [{ seq: 2, anchor: 1, text: "message", at: "then", author: "seat", mine: false }], names: { seat: "Ann" }, last: 2, next: 2, more: false }), undefined,
    { bookmarks: () => [], uiMutate() {}, openSendTo: opts => sends.push(opts) });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const action = { dataset: { gact: "bookmark" }, closest(sel) { return sel === "[data-gact]" ? this : null; } };
  f.click("msgs", action);
  const orphan = { closest(sel) { return sel === ".bubble" ? this : null; } }; f.click("msgs", orphan);
  const omitted = sharedActionBubble(1); f.click("msgs", omitted.bubble); assert.equal(omitted.turn.nextElementSibling, null);
  const message = sharedActionBubble(0); message.turn.dataset = { cseq: "2" }; f.click("msgs", message.bubble);
  action.dataset.gact = "sendto"; f.click("msgs", action);
  assert.deepEqual(sends, [{ text: "message", exceptId: "", title: "Send to…", role: "person", who: "Ann", prov: undefined, source: {server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:2}, allowNew:false }]);
  const keydown = f.get("msgs").listeners.get("keydown");
  keydown({ key: "a" }); keydown({ key: "Enter", target: message.bubble, preventDefault() {} });
});

test("a later shared entry does not split the action row", async () => {
  let reads = 0;
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([base]);
    if (path.endsWith("/seen")) return "";
    return ++reads === 1 ? readAnswer([{ t: "user", seq: 1, text: "first" }, { t: "user", seq: 3, text: "third" }], 3) : readAnswer([{ t: "user", seq: 2, text: "second" }], 3);
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const body = f.get("msgs");
  body.innerHTML = body.innerHTML.replace('<div class="turn assistant prompt-row" data-seq="3"', '<div class="bubactions" data-gactions><button>bookmark</button></div><div class="turn assistant prompt-row" data-seq="3"');
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.match(body.innerHTML, /data-seq="1"[\s\S]*data-gactions[\s\S]*data-seq="2"[\s\S]*data-seq="3"/);
});

test("shared send keeps focus and ignores unrelated bookmarks", async () => {
  const ops = [], sends = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "synthetic" }], 1), undefined, undefined,
    { bookmarks: () => [{ text: "old" }], uiMutate: op => ops.push(op), openSendTo: opts => sends.push(opts) });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const item = sharedActionBubble(1); f.click("msgs", item.bubble);
  const act = { dataset: { gact: "bookmark" }, closest(sel) { return sel === "[data-gact]" ? this : null; } };
  f.click("msgs", act); assert.equal(ops.length, 1);
  const focus = { focus() { f.doc.activeElement = this; } }; focus.focus();
  act.dataset.gact = "sendto"; f.click("msgs", act);
  assert.equal(f.doc.activeElement, focus); assert.equal(sends.length, 1); assert.equal(sends[0].who, "Owner");
});

/* Wave 6 condition table: condition | each half decides the result.
 * entry.t !== user && entry.t !== assistant | capture: user; assistant and invalid divider.
 * Enter || Space | shared action keyboard: Enter and Space; unrelated key in shared actions ignore.
 * item.team && keys.every | shared send ignores unrelated bookmarks; duplicate fields test matches and differs.
 * comment ? at : time; comment ? comments : mirror | shared capture: comment and mirror.
 * names[author] || Unknown; owner_name || Unknown | shared capture: known and unknown for each.
 * title || Untitled | shared capture: named and empty title.
 * bookmarks who || another person; prov === true ? AI : empty | quoted shared text: named/empty, true/false.
 * bookmark/notes who and from source choices | shared source-line tests: each, both, neither.
 * nt && nt.from || empty; nd ? title : shared | shared snapshot tests: null, local, shared and empty.
 * snapshot && role === person ? speaker : empty | reference sends: null, person, and assistant.
 * snapshot && prov | reference sends: null and person provenance.
 * nt.who || empty in send paths | bookmark pane and notes inbox: named and legacy unnamed.
 */

test("comment author classification holds for guests and owners", () => {
  const message = { seq: 2, text: "x", author: "seat", mine: false };
  for (const access of ["read", "write", "owner"]) {
    assert.equal(guestModule.guestCapture(message, { ...base, access }, { seat: "Ann" }).role, "person");
    assert.equal(guestModule.guestCapture({ ...message, mine: true }, { ...base, access }, {}).role, "user");
  }
});


test("guestName selects local, server and unknown names", () => {
  const guestName = guestModule.guestName;
  assert.equal(typeof guestName, "function");
  assert.equal(guestName("s", "a", "Server", { "s/a": "Local" }), "Local");
  assert.equal(guestName("s", "a", "Server", { "s/a": "" }), "Server");
  assert.equal(guestName("s", "a", "Server", { "s/a": 4 }), "Server");
  assert.equal(guestName("s", "a", "", {}), "Unknown person");
  assert.equal(guestName("s", "a", "Server", undefined), "Server");
});

test("shared labels and capture use local names without renaming own entries", () => {
  const people = { "s/o": "Local owner", "s/a": "Local writer" };
  const prompt = { t: "user", seq: 1, text: "x" }, message = { seq: 2, anchor: 1, text: "y", author: "a", mine: false };
  assert.match(guestModule.guestGroups([base], [], people)[0].label, /Local owner/);
  assert.match(guestModule.guestGroups([{ ...base, access: "owner" }], [], people)[0].label, /^Mine/);
  assert.match(guestModule.guestEntryHTML(prompt, "Owner", "s", "o", people, "read"), /data-seat="o"[^>]*>Local owner/);
  assert.doesNotMatch(guestModule.guestEntryHTML(prompt, "Owner", "s", "o", people, "owner"), /Local owner/);
  assert.match(guestModule.guestMessageHTML(message, { a: "Writer" }, "s", people), /data-seat="a"[^>]*>Local writer/);
  assert.doesNotMatch(guestModule.guestMessageHTML({ ...message, mine: true }, { a: "Writer" }, "s", people), /Local writer/);
  assert.equal(guestModule.guestCapture(prompt, base, {}, people).who, "Local owner");
  assert.equal(guestModule.guestCapture(message, base, { a: "Writer" }, people).who, "Local writer");
  assert.equal(guestModule.guestCapture(prompt, { ...base, access: "owner" }, {}, people).role, "user");
});

test("native shared header and groups use the current local owner name", async () => {
  const people = {"s/o":"Local owner"};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), undefined, undefined, {people:()=>people});
  f.feature.tick(); await f.feature.settled(); assert.match(f.feature.tab.groups()[0].label, /Local owner/);
  f.open(); await f.feature.settled(); assert.equal(f.get("chatmission").textContent, "From Local owner · Server");
});

test("a local name change appears when a new answer arrives", async () => {
  const people = { "s/o": "First" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), undefined, undefined, { people: () => people });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(f.get("chatmission").textContent, "From First · Server");
  people["s/o"] = "Second";
  assert.equal(f.get("chatmission").textContent, "From First · Server");
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(f.get("chatmission").textContent, "From Second · Server");
});

test("shared view receives local people lazily", () => {
  const app = readFileSync(new URL("../js/app.js", import.meta.url), "utf8");
  assert.match(app, /people:\s*\(\)\s*=>\s*getUI\(\)\.people/);
});

test("a read answer invalidates the list when local names changed", async () => {
  const people = { "s/o": "First" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), undefined, undefined, { people: () => people });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const before = f.invalidations(); people["s/o"] = "Second";
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(f.invalidations(), before + 1);
});

test("native shared header and group retain the owner's identity", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), undefined, undefined, {people:()=>({"s/o":"Local"})});
  f.feature.tick(); await f.feature.settled(); assert.equal(f.feature.tab.groups()[0].owner, "o");
  f.open(); await f.feature.settled(); assert.equal(f.get("chatmission").dataset.seat, "o");
});

function sharedRenameBubble(seq, fixture) {
  const selected = new Set();
  const turn = { dataset: { seq: String(seq) }, nextElementSibling: null, classList: {
    add(value) { selected.add(value); }, remove(value) { selected.delete(value); }, contains(value) { return selected.has(value); },
  } };
  const bubble = { closest(sel) { if (sel === ".bubble") return bubble; if (sel === "[data-seq], [data-cseq]" || (sel === "[data-cseq]" && turn.dataset.cseq !== undefined)) return turn; return null; } };
  turn.insertAdjacentHTML = (_where, html) => {
    let inner = html, field = null;
    const renameButton = { focus() { fixture.doc.activeElement = renameButton; } };
    const row = { dataset: { gactions: "" }, remove() { turn.nextElementSibling = null; }, querySelector(sel) {
      if (sel === "[data-grename]") return field;
      if (sel === '[data-gact="more"]') return renameButton;
      return null;
    } };
    Object.defineProperty(row, "innerHTML", { get() { return inner; }, set(value) {
      inner = value;
      const match = /value="([^"]*)"/.exec(value);
      field = match ? { dataset: { grename: "" }, value: match[1].replaceAll("&quot;", '"').replaceAll("&lt;", "<").replaceAll("&gt;", ">").replaceAll("&amp;", "&"), focus() { fixture.doc.activeElement = this; } } : null;
    } });
    turn.nextElementSibling = row;
  };
  return { turn, bubble };
}
function sharedNameAction(f, name) {
  const node = { dataset: { gact: name }, closest(sel) { return sel === "[data-gact]" ? this : null; } };
  f.click("msgs", node);
}

test("person rename edits local names and updates labels without closing the row", async () => {
  for (const [choice, typed, expected] of [["save", " New <&\" ", "New <&\""], ["save", "", ""], ["save", "Owner", ""], ["use", "ignored", ""]]) {
    const people = { "s/o": "Local" }, ops = [];
    const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "x", prov: true }], 1), undefined, undefined, {
      people: () => people, bookmarks: () => [], openSendTo() {}, uiMutate(op) { ops.push(op); if (op.name) people[op.key] = op.name; else delete people[op.key]; },
    });
    const label = { dataset: { seat: "o", prompt: "1", prov: "true" }, textContent: "" };
    f.get("msgs").querySelectorAll = sel => sel === "[data-seat]" ? [label] : [];
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    const bubble = sharedRenameBubble(1, f); f.click("msgs", bubble.bubble);
    assert.match(bubble.turn.nextElementSibling.innerHTML, /data-gact="more"/);
    sharedNameAction(f, "rename"); const row = bubble.turn.nextElementSibling, field = row.querySelector("[data-grename]");
    assert.ok(field); assert.equal(field.value, "Local"); assert.equal(f.doc.activeElement, field); field.value = typed;
    f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(row.querySelector("[data-grename]"), field); assert.equal(field.value, typed);
    const before = f.invalidations(); sharedNameAction(f, choice === "save" ? "name-save" : "name-use");
    assert.deepEqual(ops, [{ k: "person-name", key: "s/o", name: expected }]); assert.equal(f.invalidations(), before + 1);
    const shown = expected || "Owner"; assert.equal(f.get("chatmission").textContent, "From " + shown + " · Server");
    assert.equal(label.textContent, shown + " · prompt · includes forwarded AI text");
    assert.equal(f.doc.activeElement, row.querySelector('[data-gact="more"]'));
  }
});

test('secondary person menu renames only the still-selected discussion', async () => {
 let menu;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{panel:{choosePersonAction:options=>{menu=options}}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const first=sharedRenameBubble(1,f);f.click('msgs',first.bubble);sharedNameAction(f,'more');menu.onChoose({id:'other'});
 assert.equal(first.turn.nextElementSibling.querySelector('[data-grename]'),null);menu.onChoose({id:'rename'});
 assert.ok(first.turn.nextElementSibling.querySelector('[data-grename]'));
 const second=sharedRenameBubble(1,f);f.click('msgs',second.bubble);sharedNameAction(f,'more');const stale=menu;f.navigate();stale.onChoose({id:'rename'});
 assert.equal(f.feature.tab.selected(),'');f.feature.destroy();
});

test("owner comments offer rename only for other people and Escape cancels", async () => {
  const view = { ...base, access: "owner" }, ops = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer([], 0, false, view),
    async () => commentsAnswer([{seq:1,anchor:0,text:"mine",author:"self",mine:true}, {seq:2,anchor:0,text:"other",author:"a",mine:false}], 2, false, {a:"Writer"}), undefined,
    {selectedNode:()=>"n1", people:()=>({}), uiMutate:op=>ops.push(op), bookmarks:()=>[], openSendTo() {}});
  f.feature.tick(); await f.feature.settled();
  const mine = sharedRenameBubble(0, f); mine.turn.dataset = {cseq:"1",gkey:guestKey(view)};
  f.click("msgs", mine.bubble); assert.doesNotMatch(mine.turn.nextElementSibling.innerHTML, /data-gact="more"/); f.click("msgs", mine.bubble);
  const other = sharedRenameBubble(0, f); other.turn.dataset = {cseq:"2",gkey:guestKey(view)};
  f.click("msgs", other.bubble); sharedNameAction(f, "rename");
  const row=other.turn.nextElementSibling, field=row.querySelector("[data-grename]"); assert.equal(field.value,"Writer");
  let prevented=false, stopped=false;
  f.get("msgs").listeners.get("keydown")({key:"Escape",target:field,preventDefault(){prevented=true},stopPropagation(){stopped=true}});
  assert.equal(prevented,true); assert.equal(stopped,true); assert.deepEqual(ops,[]);
  assert.equal(f.doc.activeElement,row.querySelector('[data-gact="more"]')); f.feature.destroy();
});


test("comments refresh can introduce a local-name change", async () => {
  const pending = deferred(), people = { "s/o": "First" }; let reads = 0;
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(),
    async () => ++reads === 1 ? pending.promise : commentsAnswer(), undefined, { people: () => people });
  f.feature.tick(); await f.feature.settled(); f.open();
  await Promise.resolve(); await Promise.resolve();
  const before = f.invalidations(); people["s/o"] = "Second"; pending.resolve(commentsAnswer()); await f.feature.settled();
  assert.equal(f.invalidations(), before + 1); assert.equal(f.get("chatmission").textContent, "From Second · Server");
});

test("incremental comments rename an earlier message in the open view", async () => {
  let reads = 0;
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(),
    async () => ++reads === 1 ? commentsAnswer([{ seq: 1, anchor: 0, author: "a", text: "synthetic" }], 1, false, { a: "Bob" }) : commentsAnswer([], 1, false, { a: "Bobby" }));
  const label = { dataset: { seat: "a" }, textContent: "Bob" };
  f.get("msgs").querySelectorAll = sel => sel === "[data-seat]" ? [label] : [];
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.match(f.get("msgs").innerHTML, /Bob/);
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(label.textContent, "Bobby");
  assert.equal(f.feature.tab.selected(), "team/s/o/c/g");
});

test("rename actions ignore closed, missing and non-person rows", async () => {
  const view = base;
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer([{ t: "assistant", seq: 1, text: "x" }], 1, false, view), undefined, undefined,
    { people: () => ({}), uiMutate() {}, bookmarks: () => [], openSendTo() {} });
  const key = f.get("msgs").listeners.get("keydown");
  const event = { key: "Escape", target: { dataset: { grename: "" } }, preventDefault() {}, stopPropagation() {} };
  key(event);
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); key(event);
  const bubble = sharedRenameBubble(1, f); f.click("msgs", bubble.bubble);
  sharedNameAction(f, "rename"); sharedNameAction(f, "name-save"); key(event);
  assert.equal(f.feature.tab.selected(), "team/s/o/c/g");
});

test("comment rename can restore its server name", async () => {
  const people = { "s/a": "Local" }, ops = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(),
    async () => commentsAnswer([{ seq: 1, anchor: 0, text: "x", author: "a", mine: false }], 1, false, { a: "Writer" }), undefined,
    { people: () => people, uiMutate(op) { ops.push(op); if (op.name) people[op.key] = op.name; else delete people[op.key]; }, bookmarks: () => [], openSendTo() {} });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const bubble = sharedRenameBubble(0, f); bubble.turn.dataset = { cseq: "1" }; f.click("msgs", bubble.bubble);
  sharedNameAction(f, "rename"); bubble.turn.nextElementSibling.querySelector("[data-grename]").value = "Writer"; sharedNameAction(f, "name-save");
  assert.deepEqual(ops, [{ k: "person-name", key: "s/a", name: "" }]);
});

test("new bookmark and send-to use the renamed person's name", async () => {
  const people = {}, ops = [], sends = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "synthetic" }], 1), undefined, undefined, {
    people: () => people, bookmarks: () => [], openSendTo: opts => sends.push(opts),
    uiMutate(op) { ops.push(op); if (op.k === "person-name") people[op.key] = op.name; },
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const bubble = sharedRenameBubble(1, f); f.click("msgs", bubble.bubble); sharedNameAction(f, "rename");
  bubble.turn.nextElementSibling.querySelector("[data-grename]").value = 'New <&"'; sharedNameAction(f, "name-save");
  sharedNameAction(f, "bookmark"); assert.equal(ops[1].bookmark.who, 'New <&"'); assert.equal(ops[1].bookmark.role, "person"); assert.equal(ops[1].bookmark.seat, "o");
  sharedNameAction(f, "sendto"); assert.equal(sends[0].who, 'New <&"'); assert.equal(sends[0].role, "person");
  assert.match(guestModule.guestMessageHTML({ seq: 1, anchor: 0, text: "x", author: "o", mine: false }, { o: "Owner" }, "s", people), /New &lt;&amp;&quot;/);
});

test("a changed local name updates existing message labels on the next answer", async () => {
  const people = { "s/a": "First" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(), async () => commentsAnswer([], 0, false, { a: "Writer" }), undefined, { people: () => people });
  const label = { dataset: { seat: "a" }, textContent: "" };
  f.get("msgs").querySelectorAll = sel => sel === "[data-seat]" ? [label] : [];
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled(); assert.equal(label.textContent, "First");
  people["s/a"] = 'Second <&"'; assert.equal(label.textContent, "First");
  f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(label.textContent, 'Second <&"');
});

test("non-Escape keys leave the shared name editor open", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([{ t: "user", seq: 1, text: "x" }], 1), undefined, undefined,
    { people: () => ({}), uiMutate() {}, bookmarks: () => [], openSendTo() {} });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const bubble = sharedRenameBubble(1, f); f.click("msgs", bubble.bubble); sharedNameAction(f, "rename");
  const row = bubble.turn.nextElementSibling, field = row.querySelector("[data-grename]"); field.closest = () => null;
  let prevented = false; f.get("msgs").listeners.get("keydown")({ key: "Enter", target: field, preventDefault() { prevented = true; } });
  assert.equal(prevented, false); assert.equal(row.querySelector("[data-grename]"), field);
});

test("stale local names do not change the empty shared list", async () => {
  const f = nativeViewFixture(async () => list(), undefined, undefined, { people: () => ({ "s/o": "Local" }) });
  f.feature.tick(); await f.feature.settled(); assert.equal(f.invalidations(), 0); assert.equal(f.feature.tab.tabHTML(false), "");
});

test("renaming a person never sends the local name to team routes", async () => {
  const calls = [], people = {};
  const f = nativeViewFixture(async (path, opts) => { calls.push({ path, body: opts?.body || "" }); if (path === "/api/team/subscriptions") return list([base]); return readAnswer([{ t: "user", seq: 1, text: "x" }], 1); }, undefined, undefined,
    { people: () => people, uiMutate(op) { people[op.key] = op.name; }, bookmarks: () => [], openSendTo() {} });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const bubble = sharedRenameBubble(1, f); f.click("msgs", bubble.bubble); sharedNameAction(f, "rename");
  bubble.turn.nextElementSibling.querySelector("[data-grename]").value = "SyntheticLocalName"; sharedNameAction(f, "name-save");
  f.setTime(10000); f.feature.tick(); await f.feature.settled();
  assert.equal(calls.some(call => (call.path + call.body).includes("SyntheticLocalName")), false);
});



test("native reader: review: a failed later comment page does not discard the first page", async()=>{
 const view={...base,access:'write'};let reads=0; const paths=[];
 const first={seq:1,at:'2026-01-01T00:00:00Z',author:'other',text:'first page message',anchor:0};
 const second={...first,seq:2,text:'second page message'};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async path=>{
  paths.push(path); reads++; if(reads===1)return {entries:[first],names:{other:'Other'},last:2,next:1,more:true};
  if(reads===2)throw new Error('{"error":"unreachable"}');
  return {entries:[second],names:{other:'Other'},last:2,next:2,more:false};
 });
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 f.setTime(5000);f.feature.tick();await f.feature.settled();
 assert.match(f.get('msgs').innerHTML,/first page message/);
 assert.match(f.get('msgs').innerHTML,/second page message/);
 assert.match(paths[1], /after=1$/); assert.match(paths[2], /after=1$/, 'retry resumes from the last rendered page');
});







test("phase 1: subscriptions recover after a gate-off response without a hot loop", async () => {
  let calls = 0;
  const f = nativeViewFixture(async () => { calls++; if (calls === 1) throw Object.assign(new Error("off"), {status:404}); return list([base]); });
  f.feature.tick(); await f.feature.settled();
  f.setTime(9999); f.feature.tick(); await f.feature.settled(); assert.equal(calls, 1);
  f.setTime(10000); f.feature.tick(); await f.feature.settled();
  assert.equal(calls, 2); assert.match(f.feature.tab.tabHTML(false), /Shared/);
});

test("phase 1: explicit refresh queues behind an in-flight request and immediately recovers", async () => {
  const pending = deferred(); let calls = 0;
  const f = nativeViewFixture(async () => { calls++; if (calls === 1) return pending.promise; return list([base]); });
  f.feature.tick(); f.feature.refresh(); f.feature.refresh(); assert.equal(calls,1);
  pending.reject(Object.assign(new Error("off"),{status:404})); await f.feature.settled();
  assert.equal(calls,2); assert.match(f.feature.tab.tabHTML(false),/Shared/);
  f.feature.refresh(); await f.feature.settled(); assert.equal(calls,3);
});

test("activity adapter opens only received subscriptions and uses native navigation", async () => {
  const view = {...base, access:"write"}, owner = {...base,chat:"owned",access:"owner"};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view,owner]) : readAnswer([],0,false,view));
  f.feature.tick(); await f.feature.settled();
  assert.deepEqual(f.feature.tab.activities().map(x=>x.chat),[view.chat]);
  assert.equal(f.feature.tab.mineUnread(),false);
  assert.equal(f.feature.tab.groups().length,1);
  assert.equal(f.feature.tab.selected(),"");
  f.feature.tab.open("team/no/such/chat/g"); assert.equal(f.feature.tab.selected(),"");
  f.feature.tab.open("team/"+guestKey(owner)); assert.equal(f.feature.tab.selected(),"");
  f.feature.tab.open("team/"+guestKey(view)); await f.feature.settled();
  assert.equal(f.feature.tab.selected(),"team/"+guestKey(view));
  assert.equal(f.get("chattitle").textContent,"Chat");
  f.navigate(); assert.equal(f.feature.tab.selected(),"");
});

test('owner unread excludes own comments without hiding an earlier unseen collaborator comment', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:2,seen_comments:0};
  let comments=[{seq:1,anchor:0,author:'o',mine:true,text:'mine'},{seq:2,anchor:0,author:'o',mine:true,text:'mine too'}];
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),
    async()=>commentsAnswer(comments,comments.length,false));
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),false,'own comments are not incoming');
  comments.push({seq:3,anchor:0,author:'other',mine:false,text:'incoming'},{seq:4,anchor:0,author:'o',mine:true,text:'mine later'});
  view.comments_last=4;
  f.feature.refresh(); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),true,'later own comment must not hide incoming');
  f.feature.destroy();
});

test('unchanged classified comment ranges are reused while new sequences are inspected', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0};let reads=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{reads++;return commentsAnswer([{seq:1,mine:true,text:'mine'}],1,false);});
  f.feature.tick();await f.feature.settled();const invalidations=f.invalidations();f.feature.refresh();await f.feature.settled();assert.equal(reads,1);
  assert.equal(f.invalidations(),invalidations,'unchanged classified state does not rebuild cards');
  f.feature.destroy();
});

test('unavailable comment authorship remains unknown rather than inventing an unread message', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{throw Error('offline');});
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),false);
  assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');
  f.feature.destroy();
});

test('received comment unread excludes self while an unseen owner mirror remains unread', async () => {
  const view={...base,access:'write',unread:true,mirror_last:1,seen_mirror:1,comments_last:1,seen_comments:0};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),
    async()=>commentsAnswer([{seq:1,anchor:0,author:'self',mine:true,text:'self'}],1,false));
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.activities()[0].unread,false);
  view.mirror_last=2; f.feature.refresh(); await f.feature.settled();
  assert.equal(f.feature.tab.activities()[0].unread,true);
  f.feature.destroy();
});

test('comment classification detects incoming across pages and never marks them seen', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:3,seen_comments:0};
  const reads=[],writes=[];
  const f=nativeViewFixture(async (path,opts)=>{if(path==='/api/team/subscriptions')return list([view]); if(opts?.method) writes.push(path); return readAnswer();},async path=>{
    reads.push(path);
    if(path.endsWith('after=0')) return commentsAnswer([{seq:1,mine:true,text:'own'}],1,true);
    return commentsAnswer([{seq:2,mine:false,text:'incoming'},{seq:3,mine:true,text:'own'}],3,false);
  });
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),true);
  assert.deepEqual(reads.map(path=>path.split('?')[1]),['after=0','after=1']); assert.deepEqual(writes,[]);
  f.feature.destroy();
});

test("validated reaction records are neutral for unread and never hide an earlier incoming comment", async () => {
  const reaction = {v:1,t:"reaction",seq:2,key:"r/0000000000000002",target:1,target_author:"alice",emoji:"thumbs_up",active:true,author:"bob",mine:false};
  const unreadView={...base,access:"owner",local_node:"local",unread:true,comments_last:2,seen_comments:0};
  const writes=[];
  const incoming=nativeViewFixture(async (path,opts)=>{if(path==="/api/team/subscriptions")return list([unreadView]);if(opts?.method)writes.push(opts.method);return readAnswer();},async()=>({...commentsAnswer([{seq:1,mine:false,text:"incoming"}],2),reactions:[reaction]}));
  incoming.feature.tick();await incoming.feature.settled();
  assert.equal(incoming.feature.tab.ownerUnread("local"),true);
  assert.deepEqual(writes,[]);incoming.feature.destroy();

  const reactionOnlyView={...unreadView,seen_comments:1,comments_last:2};
  const neutral=nativeViewFixture(async (path,opts)=>{if(path==="/api/team/subscriptions")return list([reactionOnlyView]);if(opts?.method)writes.push(opts.method);return readAnswer();},async()=>({...commentsAnswer([],2),reactions:[{...reaction,seq:2,target:1}]}));
  neutral.feature.tick();await neutral.feature.settled();
  assert.equal(neutral.feature.tab.ownerUnreadStatus("local"),"read");
  assert.deepEqual(writes,[]);neutral.feature.destroy();

  const invalidOnlyView={...unreadView,seen_comments:1,comments_last:3};
  const invalidOnly=nativeViewFixture(async (path,opts)=>{if(path==="/api/team/subscriptions")return list([invalidOnlyView]);if(opts?.method)writes.push(opts.method);return readAnswer();},async()=>({...commentsAnswer([],3),reactions:[
    {...reaction,seq:2,author:"alice"},
    {...reaction,seq:3,key:"r/0000000000000003",mine:undefined},
  ]}));
  invalidOnly.feature.tick();await invalidOnly.feature.settled();
  assert.equal(invalidOnly.feature.tab.ownerUnreadStatus("local"),"unknown");assert.deepEqual(writes,[]);invalidOnly.feature.destroy();
});

test('a gap in projected comments is unknown and a later proved incoming record still counts', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:3,seen_comments:0};
  let incoming=false;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>commentsAnswer([{seq:2,mine:!incoming,text:'entry'},{seq:3,mine:true,text:'own'}],3,false));
  f.feature.tick(); await f.feature.settled(); assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');
  incoming=true; f.feature.refresh(); await f.feature.settled(); assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unread');
  f.feature.destroy();
});

test('stale classification cannot overwrite a newer list after a subscription disappears', async () => {
  const gate=deferred(),view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0}; let present=true;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list(present?[view]:[]):readAnswer(),async()=>gate.promise);
  f.feature.tick(); await new Promise(r=>setImmediate(r)); present=false; f.feature.refresh();
  gate.resolve(commentsAnswer([{seq:1,mine:false,text:'incoming'}],1,false)); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),false); f.feature.destroy();
});

test('repeated list refreshes do not start unbounded duplicate comment classifiers', async () => {
  const gate=deferred(),view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0}; let reads=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{reads++;return gate.promise;});
  f.feature.tick(); await new Promise(r=>setImmediate(r));assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');
  for(let i=0;i<8;i++){f.feature.refresh();await new Promise(r=>setImmediate(r));}
  assert.equal(reads,1);
  gate.resolve(commentsAnswer([{seq:1,mine:false,text:'incoming'}],1,false)); await f.feature.settled();
  assert.equal(f.feature.tab.ownerUnread('local'),true); f.feature.destroy();
});

test('destroy releases queued comment classification work without starting it', async () => {
  const gate=deferred(), views=Array.from({length:6},(_,i)=>({...base,chat:'c'+i,access:'owner',local_node:'n'+i,unread:true,comments_last:1,seen_comments:0})); let reads=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list(views):readAnswer(),async()=>{reads++;return gate.promise;});
  f.feature.tick(); await new Promise(r=>setImmediate(r)); assert.equal(reads,4); f.feature.destroy();
  gate.resolve(commentsAnswer([{seq:1,mine:true,text:'own'}],1,false));
  await Promise.race([f.feature.settled(),new Promise((_r,reject)=>setTimeout(()=>reject(Error('queued work did not retire')),100))]);
  assert.equal(reads,4);
});

test('stalled comment reads time out so a later subscription can classify', async () => {
  const views=Array.from({length:5},(_,i)=>({...base,chat:'c'+i,access:'owner',local_node:'n'+i,unread:true,comments_last:1,seen_comments:0}));
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list(views):readAnswer(),
    async path=>path.includes('/c4/')?commentsAnswer([{seq:1,mine:false,text:'incoming'}],1,false):new Promise(()=>{}),undefined,{classificationTimeoutMs:10});
  f.feature.tick();await Promise.race([f.feature.settled(),new Promise((_r,reject)=>setTimeout(()=>reject(Error('classification queue stalled')),200))]);
  assert.equal(f.feature.tab.ownerUnreadStatus('n0'),'unknown');assert.equal(f.feature.tab.ownerUnread('n4'),true);f.feature.destroy();
});

test('classification retains proven incoming evidence when a newer page is malformed', async () => {
  const gate=deferred(), view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0}; let calls=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{
    calls++;if(calls===1)return gate.promise;
    if(calls===2)return commentsAnswer([{seq:1,mine:true,text:'own'},{seq:2,mine:false,text:'incoming'}],2,false);
    return {entries:[{seq:4,mine:true}],next:2,more:false};
  });
  f.feature.tick();await new Promise(r=>setImmediate(r));view.comments_last=2;f.feature.refresh();await new Promise(r=>setImmediate(r));
  gate.resolve(commentsAnswer([{seq:1,mine:true,text:'own'}],1,false));await f.feature.settled();
  assert.equal(calls,2);assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unread');
  view.comments_last=3;f.feature.refresh();await f.feature.settled();assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unread');
  f.feature.destroy();
});

test('comment classification treats malformed or incomplete page evidence as unknown', async () => {
  const cases=[
    {entries:null,next:1}, {entries:[],next:0},
    {entries:[{seq:0,mine:false}],next:1}, {entries:[{seq:2,mine:false}],next:1},
    {entries:[{seq:1}],next:1}, {entries:[],next:1},
  ];
  for (const page of cases) {
    const view={...base,access:'owner',local_node:'local',unread:true,comments_last:1,seen_comments:0};
    const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>page);
    f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');f.feature.destroy();
  }
});

test('comment classification caps catch-up pages and reports unknown until complete', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:41,seen_comments:0};let calls=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{calls++;return commentsAnswer([{seq:calls,mine:true,text:'own'}],calls,true);});
  f.feature.tick();await f.feature.settled();assert.equal(calls,40);assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');f.feature.destroy();
});

test('bounded classification resumes after forty pages instead of rereading the same prefix', async () => {
  const view={...base,access:'owner',local_node:'local',unread:true,comments_last:41,seen_comments:0};let calls=0;
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async path=>{
    calls++;const after=Number(path.split('after=')[1]);const seq=after+1;return commentsAnswer([{seq,mine:seq!==41,text:'entry'}],seq,seq<41);
  });
  f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unknown');
  f.feature.refresh();await f.feature.settled();assert.equal(calls,41);assert.equal(f.feature.tab.ownerUnreadStatus('local'),'unread');f.feature.destroy();
});

test('received unknown status is announced in its tab and group without an unread claim', async () => {
  const view={...base,access:'write',unread:true,mirror_last:1,seen_mirror:1,comments_last:1,seen_comments:0};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer(),async()=>{throw Error('offline');});
  f.feature.tick();await f.feature.settled();assert.match(f.feature.tab.tabHTML(false),/unread status unavailable/);
  assert.equal(f.feature.tab.activities()[0].unread,false);assert.equal(f.feature.tab.groups()[0].items[0].unreadUnknown,true);f.feature.destroy();
});

test("shared list omits owner copies even when a received item exists", async () => {
 const owned = {...base,access:"owner",chat:"owner-only",title:"Owner copy"};
 const f=nativeViewFixture(async()=>list([owned,base])); f.feature.tick(); await f.feature.settled();
 assert.deepEqual(f.feature.tab.activities().map(view=>view.chat), ["c"]);
});

test("panel adapter pages mirror and comments without showing overlay or sending a forged comment", async () => {
  const paths = []; const selected = []; const view = {...base, access:"write"};
  const panel = {ids:{}, loaded(){}, select:id=>selected.push(id), removed(){}};
  const f = nativeViewFixture(async (path, opts) => {
    paths.push([path,opts?.method || "GET"]);
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("after=0")) return readAnswer([{t:"assistant",seq:1,text:"answer"}],1,true,view);
    if (path.endsWith("after=1")) return readAnswer([{t:"user",seq:2,text:"question"}],2,false,view);
    return {};
  }, async () => ({entries:[{seq:1,anchor:1,text:"reply",author:"p",at:"T"}],names:{p:"Person"},next:1,more:false}), undefined, {panel});
  f.feature.tick(); await f.feature.settled();
  f.feature.tab.open("team/s/o/c/g"); assert.deepEqual(selected,["team/s/o/c/g"]);
  f.feature.selectActivity("team/s/o/c/g"); await f.feature.settled();
  assert.equal(f.doc.querySelector("#sharedview"),null);
  assert.match(f.get("msgs").innerHTML,/answer/);
  assert.match(f.get("msgs").innerHTML,/question/);
  assert.match(f.get("msgs").innerHTML,/reply/);
  assert.match(f.get("msgs").innerHTML,/Person/);
  assert.equal(f.doc.querySelector("#sv_send"), null); await f.feature.settled();
  assert.equal(paths.filter(([path,method])=>path.endsWith("/comments") && method === "POST").length,0);
  f.feature.destroy();
});

test("panel send-to keeps the received conversation selected", async () => {
  const sends=[]; const panel={ids:{},loaded(){},select(){},removed(){}};
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions" ? list([base]) : readAnswer([{t:"assistant",seq:1,text:"answer"}],1), undefined, undefined, {panel,openSendTo: value=>sends.push(value)});
  f.feature.tick(); await f.feature.settled(); f.feature.selectActivity("team/s/o/c/g"); await f.feature.settled();
  const bubble=sharedActionBubble(1); f.click("msgs",bubble.bubble);
  const action={dataset:{gact:"sendto"},closest:selector=>selector==="[data-gact]" ? action : null};
  f.click("msgs",action);
  assert.equal(sends.length,1); assert.equal(f.feature.tab.selected(),"team/s/o/c/g");
  f.feature.destroy();
});

test("panel People send posts bounded text with a stable retry key and no controller dispatch", async () => {
  const calls=[]; let fail=true; const store=new Map();
  const storage={getItem:k=>store.get(k)||null,setItem:(k,v)=>store.set(k,v),removeItem:k=>store.delete(k)};
  const view={...base,access:"write",people_copy_instance:"1".repeat(32)};
  const panel={ids:{},loaded(){},select(){},removed(){},changed(){}};
  const f=nativeViewFixture(async(path,opts)=>{
    if(path==="/api/team/subscriptions") return list([view]);
    if(path.endsWith("/comments") && opts?.method==="POST") { calls.push(JSON.parse(opts.body)); if(fail) throw Error("offline"); return {seq:1}; }
    return readAnswer([],3,false,view);
  },undefined,()=>new Uint8Array([1,2,3,4,5,6,7,8]),{panel,storage});
  f.feature.tick(); await f.feature.settled(); f.feature.selectActivity("team/s/o/c/g"); await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable,true);
  await assert.rejects(f.feature.sendPeople("s/o/c/g","hello"),/offline/);
  assert.equal(f.feature.pendingPeopleText().request.text,"hello");
  fail=false; await f.feature.sendPeople("s/o/c/g","hello");
  assert.deepEqual(calls,[{text:"hello",anchor:3,key:"0102030405060708"},{text:"hello",anchor:3,key:"0102030405060708"}]);
  await assert.rejects(f.feature.sendPeople("wrong","hello"));
  f.feature.destroy();
});

test("native People send enforces the UTF-8 byte boundary before posting", async () => {
  const view = {...base, access:"write"}, posts = [];
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (opts?.method === "POST") { posts.push(JSON.parse(opts.body)); return {seq:1}; }
    return readAnswer([], 0, false, view);
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  await assert.rejects(f.feature.sendPeople("s/o/c/g", " \n "), /unavailable/);
  await assert.rejects(f.feature.sendPeople("s/o/c/g", "a".repeat(16383) + "é"), /unavailable/);
  assert.equal(posts.length, 0);
  const allowed = "a".repeat(16382) + "é";
  await f.feature.sendPeople("s/o/c/g", allowed);
  assert.equal(posts.length, 1); assert.equal(posts[0].text, allowed); f.feature.destroy();
});

test("owned comments bind only to stable local record addresses, including duplicate text and seams", () => {
  const turns=[{uid:"u",segment:0,record:4,text:"same",time:"T"},{uid:"u",segment:1,record:9,text:"same",time:"T"}];
  const mirrors=[{seq:1,local_segment:0,local_record:4},{seq:2,local_segment:1,local_record:9}];
  const comments=[{seq:1,anchor:1,text:"first"},{seq:2,anchor:2,text:"second"}];
  assert.deepEqual(guestModule.ownerCommentAnchors("u",turns,mirrors,comments),[{turn:0,comment:comments[0]},{turn:1,comment:comments[1]}]);
  assert.deepEqual(guestModule.ownerCommentAnchors("other",turns,mirrors,comments),[]);
  assert.deepEqual(guestModule.ownerCommentAnchors("u",turns,[],comments),[]);
});

test("owner subscription is selected only by verified share identity and retains local anchors", async () => {
  const owned={...base,access:"owner"}; const changes=[];
  const panel={ids:{},loaded(){},select(){},removed(){},changed(){},ownerChanged(){changes.push(true)}};
  const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?list([owned]):readAnswer([{t:"assistant",seq:1,local_segment:0,local_record:4,text:"mirror"}],1,false,owned),async()=>({entries:[{seq:1,anchor:1,text:"reply",author:"p",at:"T"}],names:{p:"Person"},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1"});
  f.feature.tick(); await f.feature.settled();
  f.feature.setOwnerShare("n1",{node:"n1",uid:"c",server:"s",generation:"g",state:"active"}); await f.feature.settled();
  const data=f.feature.ownerSnapshot();
  assert.equal(data.uid,"c"); assert.equal(data.comments[0].text,"reply"); assert.equal(data.mirrors[0].local_record,4);
  assert.equal(f.feature.peopleContext().owner,true); assert.ok(changes.length);
  f.feature.setOwnerShare("n1",{node:"n1",uid:"c",server:"s",generation:"wrong",state:"active"});
  assert.equal(f.feature.ownerSnapshot(),null);
  f.feature.destroy();
});

test("owner comment bubble keeps author identity in the normal-panel Send-to action", async () => {
  const view={...base,access:'owner'}, sends=[];
  const panel={ids:{},loaded(){},select(){},removed(){},changed(){},ownerChanged(){}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([{t:'assistant',seq:1,local_segment:0,local_record:4,text:'answer'}],1,false,view),async()=>({entries:[{seq:1,anchor:1,text:'reply',author:'p',at:'T'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1",openSendTo: opts=>sends.push(opts)});
  f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
  const turn={dataset:{cseq:'1',gkey:'s/o/c/g'},nextElementSibling:null,classList:{add(){},remove(){}}};
  const bubble={closest:selector=>selector==='.bubble'?bubble:(selector==='[data-seq], [data-cseq]' || selector==='[data-cseq]')?turn:null};
  turn.insertAdjacentHTML=()=>{turn.nextElementSibling={remove(){}}};
  f.click('msgs',bubble);
  const action={dataset:{gact:'sendto'},closest:selector=>selector==='[data-gact]'?action:null}; f.click('msgs',action);
  assert.equal(sends.length,1); assert.equal(sends[0].who,'Person'); assert.equal(sends[0].role,'person');
  f.feature.destroy();
});

test("People comment without a confirmed sequence remains retryable", async () => {
  const store=new Map(), calls=[]; let confirmed=false;
  const storage={getItem:k=>store.get(k)||null,setItem:(k,v)=>store.set(k,v),removeItem:k=>store.delete(k)};
  const view={...base,access:'write'}, panel={ids:{},loaded(){},select(){},removed(){},changed(){}};
  const f=nativeViewFixture(async(path,opts)=>{
    if(path==='/api/team/subscriptions') return list([view]);
    if(path.endsWith('/comments') && opts?.method==='POST'){ calls.push(JSON.parse(opts.body)); return confirmed?{seq:1}:{}; }
    return readAnswer([],1,false,view);
  },undefined,()=>new Uint8Array([1,2,3,4,5,6,7,8]),{panel,storage});
  f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
  await assert.rejects(f.feature.sendPeople('s/o/c/g','text')); assert.equal(f.feature.pendingPeopleText().request.text,'text');confirmed=true; await f.feature.sendPeople('s/o/c/g','text');
  assert.equal(calls.length,2); assert.deepEqual(calls[0],calls[1]); f.feature.destroy();
});

test("owner start anchor uses the verified share cursor including zero anchor and clear seam", () => {
  const turns=[{uid:'u',segment:0,record:2},{uid:'u',segment:1,record:8}];
  const mirrors=[{seq:1,t:'start',local_segment:0,local_record:1},{seq:2,t:'source',local_segment:0,local_record:6}];
  const comments=[{seq:1,anchor:0,text:'early'},{seq:2,anchor:2,text:'after clear'}];
  assert.deepEqual(guestModule.ownerCommentAnchors('u',turns,mirrors,comments),[{turn:-1,comment:comments[0]},{turn:-1,comment:comments[1]}]);
});

test("unchanged owner polls do not rebuild the local timeline", async () => {
  const view={...base,access:'owner',seen_comments:0}; let renders=0, after=0;
  const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){renders++}};
  const f=nativeViewFixture(async path=>{
    if(path==='/api/team/subscriptions') return list([view]);
    if(path.includes('?after=')){ after++; return readAnswer([],0,false,view); }
    return {};
  },async()=>({entries:[],names:{},next:0,more:false}),undefined,{panel,selectedNode:()=>"n1"});
  f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
  const first=renders; f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.ok(after>=2); assert.equal(renders,first); f.feature.destroy();
});

test('owner reads retained and current generations independently after restart', async () => {
  const old={...base,access:'owner',state:'ended',generation:'old',local_node:'n1'}, live={...base,access:'owner',generation:'new',local_node:'n1'};
  const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([old,live]):readAnswer([{t:'assistant',seq:1,local_segment:0,local_record:4,text:'mirror'}],1,false,path.includes('/old?')?old:live),async path=>({entries:[{seq:1,anchor:1,text:path.includes('/old/')?'old reply':'new reply',author:'p',at:'T'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1"});
  f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'new',state:'active'}); await f.feature.settled();
  assert.deepEqual(f.feature.ownerSnapshots().map(x=>x.comments[0].text).sort(),['new reply','old reply']);
  assert.equal(f.feature.peopleContext().key,'s/o/c/new');
  f.feature.setOwnerShare('n1',null); await f.feature.settled();
  assert.equal(f.feature.ownerSnapshots().length,2); assert.equal(f.feature.peopleContext(),null); f.feature.destroy();
});

test('empty current segment places comments at an explicitly identified clear seam', () => {
  const mirrors=[{seq:1,t:'source',local_segment:0,local_record:6}];
  const comments=[{seq:1,anchor:1,text:'after clear'}];
  assert.deepEqual(guestModule.ownerCommentAnchors('u',[],mirrors,comments,{uid:'u',segment:1}),[{turn:-1,comment:comments[0]}]);
  assert.deepEqual(guestModule.ownerCommentAnchors('u',[],mirrors,comments,{uid:'u',segment:2}),[]);
});

test('owner mirror and comments paging never duplicate entries across polls', async () => {
 const view={...base,access:'owner',seen_comments:0}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>{
  if(path==='/api/team/subscriptions') return list([view]);
  if(path.endsWith('after=0')) return readAnswer([{seq:1,t:'assistant',local_segment:0,local_record:1,text:'one'}],1,true,view);
  if(path.endsWith('after=1')) return readAnswer([{seq:2,t:'assistant',local_segment:0,local_record:2,text:'two'}],2,false,view);
  return readAnswer([],2,false,view);
 },async path=>path.endsWith('after=0')?{entries:[{seq:1,anchor:1,text:'first',author:'p'}],names:{p:'Person'},next:1,more:true}:path.endsWith('after=1')?{entries:[{seq:2,anchor:2,text:'second',author:'p'}],names:{},next:2,more:false}:{entries:[],names:{},next:2,more:false},undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
 f.setTime(5000); f.feature.tick(); await f.feature.settled();
 const snapshot=f.feature.ownerSnapshots()[0]; assert.deepEqual(snapshot.mirrors.map(e=>e.seq),[1,2]); assert.deepEqual(snapshot.comments.map(e=>e.seq),[1,2]); f.feature.destroy();
});

test('stale seen counters in unchanged owner polls do not repaint discussion', async () => {
 const view={...base,access:'owner',seen_comments:0}; let renders=0;
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){renders++}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):path.endsWith('/seen')?{}:readAnswer([],0,false,view),async path=>path.endsWith('after=0')?{entries:[{seq:1,anchor:0,text:'hello',author:'p'}],names:{p:'Person'},next:1,more:false}:{entries:[],names:{p:'Person'},next:1,more:false},undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
 const before=renders; f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(renders,before); f.feature.destroy();
});

test('late owner mirror and comment pages cannot repaint a different local chat', async () => {
 for (const phase of ['mirror','comments']) {
  const pending=deferred(), view={...base,access:'owner',local_node:'n1'}, renders=[]; let selected='n1', reached=false;
  const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){renders.push(selected)}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):phase==='mirror'?(reached=true,pending.promise):readAnswer([],0,false,view),async()=>phase==='comments'?(reached=true,pending.promise):{entries:[],names:{},next:0,more:false},undefined,{panel,selectedNode:()=>selected,selectedUID:()=>selected==='n1'?'c':''});
  f.feature.tick(); for(let i=0;i<20 && !reached;i++) await Promise.resolve(); assert.equal(reached,true);
  selected='n2'; f.feature.setOwnerShare('n2',null); const before=renders.length;
  pending.resolve(phase==='mirror'?readAnswer([{seq:1,t:'assistant',text:'old'}],1,false,view):{entries:[{seq:1,anchor:0,text:'old',author:'p'}],names:{p:'Person'},next:1,more:false});
  await f.feature.settled(); assert.equal(renders.length,before); assert.deepEqual(f.feature.ownerSnapshots(),[]); f.feature.destroy();
 }
});

test('late owner file retention cannot apply to a different local chat', async () => {
 const view={...base,access:'owner',local_node:'n1',people_copy_instance:'1'.repeat(32)}, pending=deferred();
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};
 const entry={seq:1,anchor:0,text:'synthetic',author:'p',attachments:[file]};
 let selected='n1',started=false,seen=0,renders=0;
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){renders++}};
 const f=nativeViewFixture(async(path,opts)=>{
  if(path==='/api/team/subscriptions')return {...list([view],[{id:'s',delivery:'ok',people_files:'supported'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};
  if(path.includes('/seen')&&opts?.method==='PUT'){seen++;return {}}
  return readAnswer([],0,false,view);
 },async()=>({entries:[entry],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>selected,selectedUID:()=>selected==='n1'?'c':'',retainPeople:async()=>{started=true;return pending.promise}});
 f.feature.tick();for(let i=0;i<40&&!started;i++)await Promise.resolve();assert.equal(started,true);
 selected='n2';f.feature.setOwnerShare('n2',null);const before=renders;
 pending.resolve({files:{'1/0123456789abcdef':true}});await f.feature.settled();
 assert.equal(renders,before);assert.deepEqual(f.feature.ownerSnapshots(),[]);assert.equal(entry._peopleRetained,undefined);assert.equal(seen,0);
 f.feature.destroy();
});

test('owner permission loss prevents a later comment post', async () => {
 let ended=false, posts=0; const view={...base,access:'owner'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async(path,opts)=>{
  if(path==='/api/team/subscriptions') return list([view]);
  if(path.endsWith('/comments') && opts?.method==='POST'){posts++; return {seq:1};}
  return readAnswer([],0,false,ended?{...view,state:'ended'}:view);
 },async()=>({entries:[],names:{},next:0,more:false}),undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
 assert.equal(f.feature.peopleContext().writable,true); ended=true; f.setTime(5000); f.feature.tick(); await f.feature.settled();
 assert.equal(f.feature.peopleContext().writable,false); await assert.rejects(f.feature.sendPeople('s/o/c/g','forged')); assert.equal(posts,0); f.feature.destroy();
});

test('retained generations order by persisted owner subscription order, not names or timestamps', async () => {
 const old={...base,access:'owner',state:'ended',generation:'zz',local_node:'n1',local_order:1,first_seen:'same'};
 const recent={...base,access:'owner',state:'ended',generation:'aa',local_node:'n1',local_order:2,first_seen:'same'};
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([recent,old]):readAnswer([],0,false,path.includes('/zz?')?old:recent),undefined,undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); assert.deepEqual(f.feature.ownerSnapshots().map(s=>s.view.generation),['zz','aa']); f.feature.destroy();
});

test('owner comment anchored at zero uses durable frontier before mirror start arrives', async () => {
 const view={...base,access:'owner',local_node:'n1',local_frontier:{node:'n1',segment:0,record:1}}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>({entries:[{seq:1,anchor:0,text:'early',author:'p'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); const data=f.feature.ownerSnapshots()[0];
 assert.deepEqual(guestModule.ownerCommentAnchors('c',[{uid:'c',segment:0,record:1},{uid:'c',segment:0,record:2}],data.mirrors,data.comments),[{turn:0,comment:data.comments[0]}]); f.feature.destroy();
});

test('panel subscription removal calls the panel callback and clears its saved selection', async () => {
 const removed=[]; const panel={ids:{},loaded(){},select(){},removed(){removed.push(true)}};
 const f=nativeViewFixture(async(path,opts)=>path==='/api/team/subscriptions'?list([base]):opts?.method==='DELETE'?{}:readAnswer(),undefined,undefined,{panel});
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
 f.leave(); await f.feature.settled(); assert.deepEqual(removed,[true]); assert.equal(f.feature.tab.selected(),''); f.feature.destroy();
});

test('received preview authority accepts only the current associated raster',async()=>{
 const view={...base,people_copy_instance:'1'.repeat(32),access:'read',state:'ended'};
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.png',mime:'image/png',size:1};
 const message={seq:1,anchor:0,author:'a',text:'',attachments:[file]};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([message],1,false));
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const path='/api/team/subscriptions/s/o/c/g/attachments/1/'+file.id+'?copy_instance='+view.people_copy_instance+'&preview=1';
 const turn={dataset:{cseq:'1'}},anchor={dataset:{tkey:file.id},closest:()=>turn,getAttribute:()=>path};
 assert.deepEqual(f.feature.sharedPreview(anchor),{url:path,name:file.name});
 anchor.getAttribute=()=> 'https://example.invalid/forged';assert.equal(f.feature.sharedPreview(anchor),null);
 anchor.getAttribute=()=>path;anchor.dataset.tkey='fedcba9876543210';assert.equal(f.feature.sharedPreview(anchor),null);
 anchor.dataset.tkey=file.id;turn.dataset.cseq='0';assert.equal(f.feature.sharedPreview(anchor),null);
 turn.dataset.cseq='9007199254740992';assert.equal(f.feature.sharedPreview(anchor),null);turn.dataset.cseq='1';
 message._peopleRetained={[file.id]:false};assert.equal(f.feature.sharedPreview(anchor),null);delete message._peopleRetained;
 file.mime='text/html';assert.equal(f.feature.sharedPreview(anchor),null);file.mime='image/png';
 delete anchor.dataset.tkey;assert.equal(f.feature.sharedPreview(anchor),null);anchor.dataset.tkey=file.id;
 assert.equal(f.feature.sharedPreview({dataset:{tkey:file.id},closest:()=>null}),null);
 f.navigate();assert.equal(f.feature.sharedPreview(anchor),null);f.feature.destroy();
});

test('received preview authority refuses a copy without its local identity',async()=>{
 const view={...base,access:'read'},file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.png',mime:'image/png',size:1};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,author:'a',attachments:[file]}],1,false));
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(f.feature.sharedPreview({dataset:{tkey:file.id},closest:()=>({dataset:{cseq:'1'}})}),null);f.feature.destroy();
});

test('received preview authority rejects unavailable assets and damaged descriptors',async()=>{
 const view={...base,people_copy_instance:'1'.repeat(32),access:'read'};let available=false;
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.png',mime:'image/png',size:1};
 const message={seq:1,anchor:0,author:'a',text:'',attachments:[file]};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([message],1,false),undefined,{assetURL:path=>available?path:''});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 const path='/api/team/subscriptions/s/o/c/g/attachments/1/'+file.id+'?copy_instance='+view.people_copy_instance+'&preview=1';
 const turn={dataset:{cseq:'1'}},anchor={dataset:{tkey:file.id},closest:()=>turn,getAttribute:()=>path};
 assert.equal(f.feature.sharedPreview(anchor),null);available=true;assert.ok(f.feature.sharedPreview(anchor));
 file.sha256='damaged';assert.equal(f.feature.sharedPreview(anchor),null);f.feature.destroy();
});

test('removing a People copy carries its captured local identity', async () => {
 const instance='a'.repeat(32),sub={...base,people_copy_instance:instance};let removed='';
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([sub]);if(opts?.method==='DELETE'){removed=path;return {}}return readAnswer([],0,false,{people_copy_instance:instance});});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();f.leave();await f.feature.settled();
 assert.equal(new URL(removed,'http://localhost').searchParams.get('copy_instance'),instance);f.feature.destroy();
});

test('panel selection ignores a repeated id and closes when navigating to a local chat', async () => {
 const panel={ids:{},loaded(){},select(){},removed(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(),undefined,undefined,{panel});
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
 f.feature.selectActivity('team/s/o/c/g'); assert.equal(f.feature.tab.selected(),'team/s/o/c/g');
 f.feature.selectActivity(''); assert.equal(f.feature.tab.selected(),''); f.feature.destroy();
});

test('comment retries replace damaged retry metadata with a fresh key', async () => {
 const data=new Map([['scimux-comment-retry:s/o/c/g','{']]); const storage={getItem:k=>data.get(k)||null,setItem:(k,v)=>data.set(k,v),removeItem:k=>data.delete(k)};
 const view={...base,access:'write'}, panel={ids:{},loaded(){},select(){},removed(){}}; let posted;
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]); if(path.endsWith('/comments') && opts?.method==='POST'){posted=JSON.parse(opts.body);return {seq:1}} return readAnswer([],0,false,view)},undefined,()=>new Uint8Array([1,2,3,4,5,6,7,8]),{panel,storage});
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled(); await f.feature.sendPeople('s/o/c/g','hello');
 assert.equal(posted.key,'0102030405060708'); f.feature.destroy();
});


test('owner reader retries transient failures without painting an error as a comment', async () => {
 const view={...base,access:'owner',local_node:'n1'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}}; let attempts=0;
 const f=nativeViewFixture(async path=>{if(path==='/api/team/subscriptions')return list([view]); attempts++; if(attempts===1) throw Error('offline'); return readAnswer([{seq:1,t:'assistant',local_segment:0,local_record:1,text:'answer'}],1,false,view)},undefined,undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); assert.equal(f.feature.ownerSnapshots()[0].mirrors.length,0);
 f.setTime(5000); f.feature.tick(); await f.feature.settled(); assert.equal(f.feature.ownerSnapshots()[0].mirrors.length,1); f.feature.destroy();
});

test('People send without a selected subscription is rejected before any request', async () => {
 let calls=0; const panel={ids:{},loaded(){},select(){},removed(){}};
 const f=nativeViewFixture(async()=>{calls++;return list()},undefined,undefined,{panel});
 await assert.rejects(f.feature.sendPeople('s/o/c/g','forged'),/unavailable/); assert.equal(calls,0); f.feature.destroy();
});

test('owner anchors preserve record zero as a valid identity', () => {
 const turns=[{uid:'u',segment:0,record:0}], mirror=[{seq:1,t:'user',local_segment:0,local_record:0}], comments=[{seq:1,anchor:1,text:'reply'}];
 assert.deepEqual(guestModule.ownerCommentAnchors('u',turns,mirror,comments),[{turn:0,comment:comments[0]}]);
});

test('a forged owner comment generation cannot select a different retained copy', async () => {
 const view={...base,access:'owner',local_node:'n1'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>({entries:[{seq:1,anchor:0,text:'reply',author:'p'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
 let opened=false; const turn={dataset:{cseq:'1',gkey:'forged'},insertAdjacentHTML(){opened=true}};
 const bubble={closest:selector=>selector==='.bubble'?bubble:(selector==='[data-cseq]'||selector==='[data-seq], [data-cseq]')?turn:null};
 f.click('msgs',bubble); assert.equal(opened,false); f.feature.destroy();
});

test('normal panel keyboard opens a received bubble action without treating Escape as back', async () => {
 const panel={ids:{},loaded(){},select(){},removed(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'answer'}],1),undefined,undefined,{panel});
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
 const {bubble,turn}=sharedActionBubble(1); const handler=f.get('msgs').listeners.get('keydown');
 handler({key:'Enter',target:bubble,preventDefault(){},stopPropagation(){}}); assert.match(turn.rowHTML,/data-gactions/);
 handler({key:'Escape',target:bubble,preventDefault(){},stopPropagation(){}}); assert.equal(f.feature.tab.selected(),'team/s/o/c/g'); f.feature.destroy();
});

test('normal panel Escape restores the rename action without leaving the conversation', async () => {
 const panel={ids:{},loaded(){},select(){},removed(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'words'}],1),undefined,undefined,{panel});
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
 const item=sharedRenameBubble(1,f); f.click('msgs',item.bubble);
 const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null}; f.click('msgs',action);
 const field=item.turn.nextElementSibling.querySelector('[data-grename]'); assert.ok(field);
 f.get('msgs').listeners.get('keydown')({key:'Escape',target:field,preventDefault(){},stopPropagation(){}});
 assert.equal(f.feature.tab.selected(),'team/s/o/c/g'); assert.match(item.turn.nextElementSibling.innerHTML,/data-gact="more"/); f.feature.destroy();
});

test('forged keyboard activation for an unknown owner generation cannot open an action', async () => {
 const view={...base,access:'owner',local_node:'n1'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>({entries:[{seq:1,anchor:0,text:'reply',author:'p'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'}); await f.feature.settled();
 let opened=false; const turn={dataset:{cseq:'1',gkey:'forged'},insertAdjacentHTML(){opened=true}};
 const bubble={closest:selector=>selector==='.bubble'?bubble:selector==='[data-seq], [data-cseq]'?turn:null};
 f.get('msgs').listeners.get('keydown')({key:'Enter',target:bubble,preventDefault(){},stopPropagation(){}}); assert.equal(opened,false); f.feature.destroy();
});

test('sending an owner comment while its reader is busy does not launch a second read', async () => {
 const view={...base,access:'owner',local_node:'n1'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}}; const pending=deferred(); let reads=0,posts=0;
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(path.endsWith('/comments') && opts?.method==='POST'){posts++;return {seq:1}}reads++;return pending.promise},undefined,()=>new Uint8Array(8),{panel,selectedNode:()=>"n1"});
 f.feature.tick(); for(let i=0;i<20 && reads===0;i++)await Promise.resolve(); f.feature.setOwnerShare('n1',{node:'n1',uid:'c',server:'s',generation:'g',state:'active'});
 await f.feature.sendPeople('s/o/c/g','hello'); assert.equal(posts,1); assert.equal(reads,1); pending.resolve(readAnswer([],0,false,view)); await f.feature.settled(); f.feature.destroy();
});

test('owner renders retained progress when a later comment page fails', async () => {
 const view={...base,access:'owner',local_node:'n1'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){renders++}}; let renders=0, phase=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):phase===0?readAnswer([],0,false,view):readAnswer([{seq:1,t:'assistant',local_segment:0,local_record:1,text:'answer'}],1,false,view),async()=>{if(phase)throw Error('offline');return {entries:[{seq:1,anchor:1,text:'reply',author:'p'}],names:{p:'Person'},next:1,more:false}},undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled(); const before=renders; phase=1; f.setTime(5000); f.feature.tick(); await f.feature.settled();
 assert.ok(renders>before); assert.equal(f.feature.ownerSnapshots()[0].mirrors.length,1); f.feature.destroy();
});

test('legacy retained owner copies without frontier metadata match only the current log UID', async () => {
 const view={...base,access:'owner',state:'ended'}, panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([{seq:1,t:'assistant',local_segment:0,local_record:4,text:'answer'}],1,false,view),async()=>({entries:[{seq:1,anchor:1,text:'retained',author:'p'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1",selectedUID:()=>"c"});
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.ownerSnapshots().length,1);assert.equal(f.feature.ownerSnapshots()[0].comments[0].text,'retained');f.feature.destroy();
});

test('legacy comments lacking a durable frontier are identified as unplaced', () => {
 const mirrors=[{seq:1,t:'start'},{seq:2,t:'assistant',local_segment:0,local_record:5}];
 const comments=[{seq:1,anchor:0,text:'zero'},{seq:2,anchor:1,text:'start'},{seq:3,anchor:2,text:'located'}];
 assert.deepEqual(guestModule.ownerUnplacedComments(mirrors,comments),comments.slice(0,2));
});

test('owner prompt capability requires current UID and exact retained copy identity', async () => {
 const view={...base,access:'owner',local_node:'n1'}; let uid='c';
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>({entries:[{seq:1,anchor:0,text:'reply',author:'p'}],names:{p:'Person'},next:1,more:false}),undefined,{panel,selectedNode:()=>"n1",selectedUID:()=>uid});
 f.feature.tick(); await f.feature.settled();
 const local={uid:'c',segment:0,record:1}; const shared={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};
 assert.equal(f.feature.canPreparePrompt(local),true); assert.equal(f.feature.canPreparePrompt(shared),true);
 assert.equal(f.feature.canPreparePrompt({...shared,generation:'other'}),false);
 assert.equal(f.feature.canPreparePrompt({...shared,seq:2}),false);
 uid='other'; assert.equal(f.feature.canPreparePrompt(local),false); assert.equal(f.feature.canPreparePrompt(shared),false);
 f.feature.destroy();
});

test('owner comment prompt action prepares attributed source and recipient forgery cannot prepare', async () => {
 const owner={...base,access:'owner',local_node:'n1'}; const prepared=[];
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){},promptIcon:'I',preparePrompt:(...args)=>prepared.push(args)};
 const comments=async()=>({entries:[{seq:1,anchor:0,text:'reply',author:'p',prov:true}],names:{p:'Alex'},next:1,more:false});
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([owner]):readAnswer([],0,false,owner),comments,undefined,{panel,selectedNode:()=>"n1"});
 f.feature.tick(); await f.feature.settled();
 const turn={dataset:{cseq:'1',gkey:'s/o/c/g'},nextElementSibling:null,classList:{add(){},remove(){}},insertAdjacentHTML(_where,html){this.rowHTML=html; this.nextElementSibling={remove(){}}}};
 const bubble={closest:s=>s==='.bubble'?bubble:(s==='[data-cseq]'||s==='[data-seq], [data-cseq]')?turn:null};
 f.click('msgs',bubble); assert.match(turn.rowHTML,/data-gact="prompt"/);
 const action={dataset:{gact:'prompt'},closest:s=>s==='[data-gact]'?action:null}; f.click('msgs',action);
 assert.equal(prepared.length,1); assert.equal(prepared[0][0].who,'Alex'); assert.equal(prepared[0][0].prov,true);
 assert.deepEqual(prepared[0][1],{server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1});
 assert.equal(prepared[0][2](),true);
 const copy={dataset:{gact:'copy'},closest:s=>s==='[data-gact]'?copy:null};f.click('msgs',copy);
 assert.equal(prepared[0][2](),false,'a later action must retire the preparation callback');
 f.feature.destroy();
 const g=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([],0),comments,undefined,{panel});
 g.feature.tick(); await g.feature.settled(); g.feature.selectActivity('team/s/o/c/g'); await g.feature.settled();
 const gt={dataset:{cseq:'1'},nextElementSibling:null,classList:{add(){},remove(){}},insertAdjacentHTML(_where,html){this.rowHTML=html;this.nextElementSibling={remove(){}}}};
 const gb={closest:s=>s==='.bubble'?gb:s==='[data-seq], [data-cseq]'?gt:null};
 g.click('msgs',gb); assert.doesNotMatch(gt.rowHTML,/data-gact="prompt"/); g.click('msgs',action); assert.equal(prepared.length,1); g.feature.destroy();
});

test('preparing an owner-authored People message retains its own authorship', async () => {
 const owner={...base,access:'owner',local_node:'n1'},prepared=[];
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){},promptIcon:'I',preparePrompt:(...args)=>prepared.push(args)};
 const comments=async()=>({entries:[{seq:1,anchor:0,text:'my own note',author:'self',mine:true,prov:true}],names:{self:'Owner'},next:1,more:false});
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([owner]):readAnswer([],0,false,owner),comments,undefined,{panel,selectedNode:()=>'n1'});
 f.feature.tick();await f.feature.settled();
 const turn={dataset:{cseq:'1',gkey:'s/o/c/g'},nextElementSibling:null,classList:{add(){},remove(){}},insertAdjacentHTML(){this.nextElementSibling={remove(){}}}};
 const bubble={closest:s=>s==='.bubble'?bubble:(s==='[data-cseq]'||s==='[data-seq], [data-cseq]')?turn:null};f.click('msgs',bubble);
 const action={dataset:{gact:'prompt'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 assert.equal(prepared[0][0].role,'user');assert.equal(prepared[0][0].who,undefined);assert.equal(prepared[0][0].prov,true);f.feature.destroy();
});

test('owner marker and unavailable action adapters cannot activate another action', async () => {
 const owner={...base,access:'owner',local_node:'n1'};
 const panel={ids:{},loaded(){},select(){},removed(){},ownerChanged(){},fork:null,preparePrompt:null};
 const comments=async()=>({entries:[{seq:1,anchor:0,text:'reply',author:'p'}],names:{p:'Alex'},next:1,more:false});
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([owner]):readAnswer([],0,false,owner),comments,undefined,{panel,selectedNode:()=>'n1'});
 f.feature.tick();await f.feature.settled();
 const turn={dataset:{cseq:'1',gkey:'s/o/c/g'},nextElementSibling:null,classList:{add(){},remove(){}},insertAdjacentHTML(){this.nextElementSibling={remove(){}}}};
 const bubble={closest:s=>s==='.bubble'?bubble:(s==='[data-cseq]'||s==='[data-seq], [data-cseq]')?turn:null};f.click('msgs',bubble);
 const marker={closest:s=>s==='[data-bmarker]'?marker:null};f.click('msgs',marker);
 for(const name of ['fork','prompt']) {const action={dataset:{gact:name},closest:s=>s==='[data-gact]'?action:null};assert.doesNotThrow(()=>f.click('msgs',action));}
 f.feature.destroy();
});

test('owner prompt capability requires a selected local chat and known UID', () => {
 const f=nativeViewFixture(async()=>list(),undefined,undefined,{selectedNode:()=>'',selectedUID:()=>''});
 assert.equal(f.feature.canPreparePrompt({uid:'c',segment:0,record:1}),false); f.feature.destroy();
 const g=nativeViewFixture(async()=>list(),undefined,undefined,{selectedNode:()=>'n1',selectedUID:()=>''});
 assert.equal(g.feature.canPreparePrompt({uid:'c',segment:0,record:1}),false); g.feature.destroy();
});

test('native reader: new received comments keep the active name editor and its scroll anchor', async () => {
 let next=false;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'user',seq:1,text:'owner words'}],1),async()=>next?commentsAnswer([{seq:1,anchor:1,text:'new comment',author:'p'}],1,false,{p:'Person'}):commentsAnswer());
 f.feature.tick(); await f.feature.settled(); f.feature.selectActivity('team/s/o/c/g'); await f.feature.settled();
 const item=sharedRenameBubble(1,f), body=f.get('msgs');
 item.turn.getBoundingClientRect=()=>({top:900-body.scrollTop});
 f.click('msgs',item.bubble); const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null}; f.click('msgs',action);
 const field=item.turn.nextElementSibling.querySelector('[data-grename]'); field.value='Editing';
 body.scrollTop=800; next=true; f.setTime(5000); f.feature.tick(); await f.feature.settled();
 assert.equal(body.scrollTop,800); assert.equal(item.turn.nextElementSibling.querySelector('[data-grename]'),field); assert.equal(f.doc.activeElement,field); assert.equal(field.value,'Editing');
 assert.match(body.innerHTML,/new comment/); f.feature.destroy();
});

test('native reader: coordinator user scroll during held received poll is not reversed', async () => {
 let next=false; const held=deferred();
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(path.endsWith('after=0')?[{t:'user',seq:1,text:'owner words'}]:[],1),async()=>next?held.promise:commentsAnswer());
 f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/s/o/c/g');await f.feature.settled();
 const item=sharedRenameBubble(1,f),body=f.get('msgs');item.turn.getBoundingClientRect=()=>({top:900-body.scrollTop});
 f.click('msgs',item.bubble);const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 body.scrollTop=800;next=true;f.setTime(5000);f.feature.tick();
 body.scrollTop=600; // user scrolls while the real reader awaits network data
 held.resolve(commentsAnswer([{seq:1,anchor:1,text:'new comment after user scroll',author:'p'}],1,false,{p:'Person'}));
 await f.feature.settled();assert.equal(body.scrollTop,600,'a completed poll must preserve the newer user scroll');f.feature.destroy();
});

test('native reader: received multi-page polling preserves the latest scroll before each insertion', async () => {
 const first=deferred(), second=deferred();let phase=0, reads=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(path.endsWith('after=0')?[{t:'user',seq:1,text:'owner words'}]:[],1),async()=>{if(!phase)return commentsAnswer();return ++reads===1?first.promise:second.promise});
 f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/s/o/c/g');await f.feature.settled();
 const item=sharedRenameBubble(1,f),body=f.get('msgs');item.turn.getBoundingClientRect=()=>({top:900-body.scrollTop});
 f.click('msgs',item.bubble);const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 const input=item.turn.nextElementSibling.querySelector('[data-grename]');input.value='still editing';
 body.scrollTop=800;phase=1;f.setTime(5000);f.feature.tick();body.scrollTop=600;
 first.resolve(commentsAnswer([{seq:1,anchor:1,text:'page one',author:'p'}],1,true,{p:'Person'}));
 for(let i=0;i<20 && reads<2;i++)await Promise.resolve();assert.equal(reads,2);assert.equal(body.scrollTop,600);
 body.scrollTop=400;second.resolve(commentsAnswer([{seq:2,anchor:1,text:'page two',author:'p'}],2,false,{p:'Person'}));
 await f.feature.settled();assert.equal(body.scrollTop,400);assert.equal(f.doc.activeElement,input);assert.equal(input.value,'still editing');assert.match(body.innerHTML,/page one/);assert.match(body.innerHTML,/page two/);f.feature.destroy();
});

test('native reader: received editor opened while a poll waits keeps its current position', async () => {
 const gate=deferred();let waiting=false;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(path.endsWith('after=0')?[{t:'user',seq:1,text:'owner words'}]:[],1),async()=>waiting?gate.promise:commentsAnswer());
 f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/s/o/c/g');await f.feature.settled();
 waiting=true;f.setTime(5000);f.feature.tick();const item=sharedRenameBubble(1,f),body=f.get('msgs');item.turn.getBoundingClientRect=()=>({top:900-body.scrollTop});
 f.click('msgs',item.bubble);const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);body.scrollTop=600;
 gate.resolve(commentsAnswer([{seq:1,anchor:1,text:'arrived',author:'p'}],1,false,{p:'Person'}));await f.feature.settled();
 assert.equal(body.scrollTop,600);assert.equal(f.doc.activeElement,item.turn.nextElementSibling.querySelector('[data-grename]'));assert.match(body.innerHTML,/arrived/);f.feature.destroy();
});

test('native reader: opening an editor during initial multi-page load keeps its position', async () => {
 const gate=deferred();let requested=false;
 const f=nativeViewFixture(async path=>{if(path==='/api/team/subscriptions')return list([base]);if(path.endsWith('after=0'))return readAnswer([{t:'user',seq:1,text:'owner words'}],1,true);requested=true;return gate.promise},undefined);
 f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/s/o/c/g');
 for(let i=0;i<30&&!requested;i++)await Promise.resolve();assert.ok(requested);
 const item=sharedRenameBubble(1,f),body=f.get('msgs');item.turn.getBoundingClientRect=()=>({top:900-body.scrollTop});
 f.click('msgs',item.bubble);const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);body.scrollTop=600;
 const input=item.turn.nextElementSibling.querySelector('[data-grename]');gate.resolve(readAnswer([{t:'assistant',seq:2,text:'later page'}],2,false));await f.feature.settled();
 assert.equal(body.scrollTop,600);assert.equal(f.doc.activeElement,input);assert.match(body.innerHTML,/later page/);f.feature.destroy();
});

test('native reader: canceling a received editor during a poll restores normal bottom following', async () => {
 const gate=deferred();let waiting=false;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer(path.endsWith('after=0')?[{t:'user',seq:1,text:'owner words'}]:[],1),async()=>waiting?gate.promise:commentsAnswer());
 f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/s/o/c/g');await f.feature.settled();
 const item=sharedRenameBubble(1,f),body=f.get('msgs');f.click('msgs',item.bubble);const action={dataset:{gact:'rename'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 const input=item.turn.nextElementSibling.querySelector('[data-grename]');body.scrollTop=800;waiting=true;f.setTime(5000);f.feature.tick();
 body.listeners.get('keydown')({key:'Escape',target:input,preventDefault(){},stopPropagation(){}});
 gate.resolve(commentsAnswer([{seq:1,anchor:1,text:'arrived',author:'p'}],1,false,{p:'Person'}));await f.feature.settled();
 assert.equal(body.scrollTop,body.scrollHeight);assert.match(body.innerHTML,/arrived/);assert.equal(f.doc.activeElement,item.turn.nextElementSibling.querySelector('[data-gact="more"]'));f.feature.destroy();
});

test('coordinator selected received reader recovers after gate loss during an in-flight read', async () => {
 let phase=0,reads=0;const held=deferred();
 const f=nativeViewFixture(async path=>{
  if(path==='/api/team/subscriptions'){
   if(phase===1)throw Object.assign(new Error('temporary unavailable'),{status:404});
   return list([base]);
  }
  if(path.endsWith('/seen'))return {};
  reads++;if(phase===1)return held.promise;
  return readAnswer([],0);
 });
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal(reads,1);
 phase=1;f.setTime(10000);f.feature.tick();
 for(let step=0;step<12;step++)await Promise.resolve();
 held.resolve(readAnswer([],0));await f.feature.settled();assert.equal(reads,2);
 phase=2;f.setTime(20000);f.feature.tick();await f.feature.settled();
 f.setTime(25000);f.feature.tick();await f.feature.settled();
 assert.equal(f.feature.tab.selected(),'team/s/o/c/g');
 assert.ok(reads>=3,'the selected received reader must resume after availability recovers, without switching chats');
 f.feature.destroy();
});

for (const phase of ['mirror', 'comments', 'seen']) for (const outcome of ['error', 'success']) {
  test(`received recovery reserves the new reader after a stale ${phase} ${outcome}`, async () => {
    const view = {...base, access:'write', unread:true, mirror_last:2, comments_last:1};
    const old = deferred(), newer = deferred(); let gate = false, hold = false, recovered = false;
    let reads = 0, comments = 0, seen = 0; const paths = [], marks = [];
    const f = nativeViewFixture(async (path, opts) => {
      if (path === '/api/team/subscriptions') {
        if (gate) throw Object.assign(new Error('off'), {status:404});
        return list([view]);
      }
      if (path.endsWith('/seen')) {
        seen++; marks.push(JSON.parse(opts.body));
        if (hold && phase === 'seen') return old.promise;
        return {};
      }
      paths.push(path); reads++;
      if (recovered) return newer.promise;
      if (hold && phase === 'mirror') return old.promise;
      return readAnswer(hold && phase === 'seen' ? [{t:'user',seq:2,text:'rendered before gate'}] : [{t:'user',seq:1,text:'initial'}], hold && phase === 'seen' ? 2 : 1, false, view);
    }, async path => {
      comments++;
      if (hold && phase === 'comments') return old.promise;
      return commentsAnswer();
    });
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    assert.equal(f.feature.peopleContext().writable, true);
    hold = true; f.setTime(5000); f.feature.tick();
    for (let i=0;i<20;i++) await Promise.resolve();
    gate = true; f.setTime(10000); f.feature.tick();
    for (let i=0;i<20;i++) await Promise.resolve();
    assert.equal(f.feature.peopleContext().writable, false);
    await assert.rejects(f.feature.sendPeople('s/o/c/g','draft'), /unavailable/);
    gate = false; hold = false; f.setTime(20000); f.feature.tick();
    for (let i=0;i<20;i++) await Promise.resolve();
    assert.equal(f.feature.peopleContext().writable, true);
    recovered = true; f.setTime(25000); f.feature.tick();
    for (let i=0;i<20;i++) await Promise.resolve();
    const count = reads;
    if (outcome === 'error') old.reject(new Error('{"error":"not_found"}'));
    else if (phase === 'mirror') old.resolve(readAnswer([{t:'user',seq:99,text:'stale content'}],99,false,view));
    else if (phase === 'comments') old.resolve(commentsAnswer([{seq:99,anchor:1,author:'p',text:'stale content'}],99));
    else old.resolve({});
    for (let i=0;i<20;i++) await Promise.resolve();
    f.setTime(30000); f.feature.tick();
    for (let i=0;i<20;i++) await Promise.resolve();
    assert.equal(reads, count, 'stale completion must not release the newer reader');
    assert.equal(f.feature.peopleContext().writable, true);
    assert.equal(f.feature.tab.selected(), 'team/s/o/c/g');
    assert.doesNotMatch(f.get('guestnote').textContent, /no longer/);
    assert.doesNotMatch(f.get('msgs').innerHTML, /stale content/);
    const cursor = phase === 'seen' ? 2 : 1;
    assert.match(paths.at(-1), new RegExp(`after=${cursor}$`));
    newer.resolve(readAnswer([{t:'assistant',seq:cursor+1,text:'new content'}],cursor+1,false,view));
    await f.feature.settled();
    assert.match(f.get('msgs').innerHTML, /new content/);
    assert.equal((f.get('msgs').innerHTML.match(/new content/g)||[]).length, 1);
    assert.equal(marks.at(-1).mirror,cursor+1);
    assert.ok(comments >= 2); assert.ok(seen >= 2);
    f.feature.destroy();
  });
}

test('received recovery respects missing, ended, and read-only list metadata', async () => {
  let views = [{...base, access:'write'}], gate = false, reads = 0;
  const f = nativeViewFixture(async path => {
    if (path === '/api/team/subscriptions') {
      if (gate) throw Object.assign(new Error('off'), {status:404});
      return list(views);
    }
    if (path.endsWith('/seen')) return {};
    reads++; return readAnswer([],0,false,{...base,access:'write'});
  });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  for (const next of [[], [{...base,access:'read'}], [{...base,access:'write',state:'ended'}]]) {
    gate=true; f.feature.refresh(); await f.feature.settled();
    assert.equal(f.feature.peopleContext().writable,false);
    gate=false; views=next; f.feature.refresh(); await f.feature.settled();
    assert.equal(f.feature.peopleContext().writable,false);
    await assert.rejects(f.feature.sendPeople('s/o/c/g','draft'),/unavailable/);
  }
  views=[]; f.feature.refresh(); await f.feature.settled();
  const before=reads; f.setTime(100000); f.feature.tick(); await f.feature.settled(); assert.equal(reads,before);
  f.feature.destroy();
});

test('received recovery renders new comments once and marks only rendered cursors', async () => {
  const view={...base,access:'write',unread:true,mirror_last:1,comments_last:1};
  const held=deferred(); let gate=false, hold=false, delivered=false; const marks=[], commentPaths=[];
  const f=nativeViewFixture(async (path,opts)=>{
    if(path==='/api/team/subscriptions') { if(gate) throw Object.assign(new Error('off'),{status:404}); return list([view]); }
    if(path.endsWith('/seen')) {marks.push(JSON.parse(opts.body));return {};}
    return readAnswer([{t:'user',seq:1,text:'owner'}],1,false,view);
  },async path=>{
    commentPaths.push(path); if(hold)return held.promise;
    if(delivered)return commentsAnswer([{seq:1,anchor:1,author:'p',text:'new human comment'}],1,false,{p:'Person'});
    return commentsAnswer();
  });
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  hold=true;f.setTime(5000);f.feature.tick();for(let i=0;i<10;i++)await Promise.resolve();
  gate=true;f.setTime(10000);f.feature.tick();for(let i=0;i<10;i++)await Promise.resolve();
  held.resolve(commentsAnswer([{seq:8,anchor:1,author:'p',text:'stale'}],8));await f.feature.settled();
  assert.deepEqual(marks,[{mirror:1}]);
  gate=false;hold=false;delivered=true;f.setTime(20000);f.feature.tick();await f.feature.settled();
  f.setTime(25000);f.feature.tick();await f.feature.settled();
  assert.equal(f.feature.tab.selected(),'team/s/o/c/g');
  assert.match(commentPaths.at(-1),/after=0$/);
  assert.equal((f.get('msgs').innerHTML.match(/new human comment/g)||[]).length,1);
  assert.doesNotMatch(f.get('msgs').innerHTML,/stale/);
  assert.deepEqual(marks,[{mirror:1},{comments:1}]);
  f.feature.destroy();
});

test('received removal asks for local-copy confirmation and sends nothing on cancel', async () => {
  let deletes=0, message='';
  const f=nativeViewFixture(async (path,opts)=>{if(path==='/api/team/subscriptions')return list([base]);if(opts?.method==='DELETE')deletes++;return readAnswer();},undefined,undefined,{confirm:text=>{message=text;return false;}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
  f.leave();assert.match(message,/leav/i);assert.match(message,/copy/i);assert.equal(deletes,0);
  f.feature.destroy();
});

test('owner People comments identify their human destination', () => {
  const html=guestMessageHTML({seq:1,anchor:0,text:'human message',author:'o',mine:true},{},'s',{},'s/o/c/g');
  assert.match(html,/>You<\/div>/);assert.match(html,/human message/);
});

test('removal confirmation cannot delete a different chat selected during the dialog', async () => {
  const other={...base,chat:'other'}; let deletes=0; let f;
  f=nativeViewFixture(async (path,opts)=>{if(path==='/api/team/subscriptions')return list([base,other]);if(opts?.method==='DELETE')deletes++;return readAnswer();},undefined,undefined,{confirm:()=>{f.open('team/'+guestKey(other));return true;}});
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();f.leave();await f.feature.settled();
  assert.equal(deletes,0);assert.equal(f.feature.tab.selected(),'team/'+guestKey(other));f.feature.destroy();
});

test('received shared click ignores a target without closest', async () => {
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer());
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();f.click('msgs',{});
  assert.equal(f.feature.tab.selected(),'team/s/o/c/g');f.feature.destroy();
});

test('owner prompt capability follows the local agent, independent of sharing state', async () => {
 const view={...base,access:'owner',state:'ended',delivery:'offline',local_node:'n1'};let available=false;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'retained',author:'p'}],1),undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',localAgentAvailable:()=>available});
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};
 assert.equal(f.feature.canPreparePrompt(source),false,'closed or missing local agent cannot accept a prompt');
 available=true;assert.equal(f.feature.canPreparePrompt(source),true,'ended sharing and offline relay do not close the local agent');
 f.feature.destroy();
});

test('coordinator: known incoming unread survives a later own append while tail classification is pending', async () => {
 let last=1, reads=0,release;
 const held=new Promise(resolve=>release=resolve);
 const incoming={seq:1,anchor:0,author:'other',mine:false,text:'synthetic incoming'};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([{...base,access:'owner',local_node:'local',mirror_last:0,seen_mirror:0,unread:true,comments_last:last,seen_comments:0}]):readAnswer(),async()=>{if(++reads>1)await held;return commentsAnswer(last===1?[incoming]:[incoming,{seq:2,anchor:0,author:'o',mine:true,text:'synthetic own append'}],last,false);});
 try{
  f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.ownerUnread('local'),true);
  last=2;f.feature.refresh();await new Promise(r=>setImmediate(r));
  assert.equal(f.feature.tab.ownerUnread('local'),true,'a later append cannot revoke already proven incoming unread evidence');
 }finally{release();await f.feature.settled();f.feature.destroy();}
});

test('known incoming evidence is retired when the read position advances past it', async () => {
 let last=1,seen=0;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([{...base,access:'owner',local_node:'local',unread:true,comments_last:last,seen_comments:seen}]):readAnswer(),async path=>{
  const after=Number(path.split('after=')[1]);return after===0?commentsAnswer([{seq:1,mine:false,text:'incoming'}],1,false):commentsAnswer([{seq:2,mine:true,text:'own'}],2,false);
 });
 f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.ownerUnread('local'),true);
 last=2;seen=1;f.feature.refresh();await f.feature.settled();assert.equal(f.feature.tab.ownerUnreadStatus('local'),'read');f.feature.destroy();
});


test('coordinator: shared bubble selection uses the ordinary drag-selection guard', async () => {
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):readAnswer([{t:'assistant',seq:1,text:'Synthetic selectable text'}],1),undefined,undefined,{bookmarks:()=>[],uiMutate(){},openSendTo(){}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 f.doc.getSelection=()=>({isCollapsed:false,toString:()=> 'Synthetic selectable'});
 const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 assert.equal(item.turn.rowHTML,undefined,'selecting text must not toggle bubble actions');
 f.feature.destroy();
});

test('description verification reports unavailable destinations and preserves the current visit', async () => {
 let menu,mode='missing';const notices=[],applied=[],nodes=[{id:'local',instance_id:'one',title:'Local'}];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):path==='/api/state'?(mode==='error'?Promise.reject(Error('offline')):{}):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{toast:value=>notices.push(value),localNodes:()=>nodes,panel:{chooseDescription:value=>menu=value,editDescription:id=>applied.push(id)}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action={dataset:{gact:'desc'},closest:s=>s==='[data-gact]'?action:null};f.click('msgs',action);
 menu.onChoose(menu.choices[0]);await new Promise(resolve=>setImmediate(resolve));assert.equal(notices.length,1);assert.deepEqual(applied,[]);
 mode='error';menu.onChoose(menu.choices[0]);await new Promise(resolve=>setImmediate(resolve));assert.equal(notices.length,2);assert.deepEqual(applied,[]);f.feature.destroy();
});

test('another shared bubble action retires pending description verification', async () => {
 let menu,finish;const selected=[],copies=[],nodes=[{id:'local',instance_id:'one',title:'Local'}];
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([base]):path==='/api/state'?new Promise(resolve=>finish=resolve):readAnswer([{t:'user',seq:1,text:'human'}],1),undefined,undefined,{localNodes:()=>nodes,panel:{chooseDescription:value=>menu=value,editDescription:id=>selected.push(id),copy:text=>copies.push(text)}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const item=sharedActionBubble(1);f.click('msgs',item.bubble);
 const action=name=>({dataset:{gact:name},closest:s=>s==='[data-gact]'?{dataset:{gact:name}}:null});
 f.click('msgs',action('desc'));menu.onChoose(menu.choices[0]);await Promise.resolve();f.click('msgs',action('copy'));finish({nodes});await new Promise(resolve=>setImmediate(resolve));
 assert.deepEqual(selected,[]);assert.deepEqual(copies,['human']);f.feature.destroy();
});

test("People file publication keeps an uncertain manifest immutable across edits", async () => {
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='0123456789abcdef',revision='e'.repeat(64),calls=[],paths=[],values=new Map();let fail=true,rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)},driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:1});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:''}),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(path.split('?')[0].endsWith('/comments')&&opts?.method==='POST'){paths.push(path);calls.push(JSON.parse(opts.body));if(fail)throw Error('offline');return {seq:1};}return readAnswer([],3,false,view);},undefined,()=>new Uint8Array([1,2,3,4,5,6,7,8]),{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/'+key);await f.feature.settled();assert.equal(f.feature.peopleContext().attachments,true);
 const admission={scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}};
 await assert.rejects(f.feature.sendPeople(key,'',[id],'',admission),/offline/);await assert.rejects(f.feature.sendPeople(key,'newer text',['fedcba9876543210'],'',admission),/unconfirmed/i);assert.equal(calls.length,1);assert.equal(f.feature.pendingPeople().text,'');
 fail=false;const receipt=await f.feature.retryPeople();assert.deepEqual(calls,[{text:'',anchor:3,key:'0102030405060708',attachments:[id]},{text:'',anchor:3,key:'0102030405060708',attachments:[id]}]);assert.equal(paths.length,2);for(const path of paths)assert.equal(new URL(path,'http://local.invalid').searchParams.get('copy_instance'),copyInstance);
 assert.equal(recovery.find(row=>row.kind==='publication').state,'pending');const result=await f.feature.finishPeople(receipt);assert.equal(result.state,'completed');assert.equal(result.seq,1);assert.equal(recovery.find(row=>row.kind==='decision').state,'completed');assert.equal(values.size,0);assert.equal(f.feature.pendingPeople(),null);
 }finally{f.feature.destroy();}
});

test("People file capability requires the selected local copy identity", async () => {
 let view={...base,access:"write"};
 const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?{...list([view],[{id:"s",delivery:"ok",people_files:"supported"}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view));
 f.feature.tick();await f.feature.settled();f.feature.selectActivity("team/s/o/c/g");await f.feature.settled();
 assert.equal(f.feature.peopleContext().attachments,false);
 f.feature.destroy();
});

test("damaged People pending data never posts or deletes a retry record", async () => {
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),peopleKey=[server,owner,chat,generation].join('/'),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:'1'.repeat(32)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver);
 const values=new Map(),storage={persistent:true,getItem:key=>values.get(key)??null,setItem:(key,value)=>values.set(key,value),removeItem:key=>values.delete(key)};
 const key='scimux-people-file-pending:'+peopleKey+'::copy:'+view.people_copy_instance;let posts=0;
 const f=nativeViewFixture(async(path,opts)=>{
  if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};
  if(opts?.method==='POST'){posts++;return {seq:0}}
  return readAnswer([],0,false,view);
 },undefined,undefined,{storage,peopleFileStore});
 f.feature.tick();await f.feature.settled();f.open('team/'+peopleKey);await f.feature.settled();
 for(const raw of ['{',JSON.stringify({instance:'',copyInstance:view.people_copy_instance,request:{text:'synthetic',anchor:0,key:'0123456789abcdef',attachments:['0123456789abcdef','0123456789abcdef']}})]) {
  values.set(key,raw);
  assert.throws(()=>f.feature.pendingPeople(),/recovery is unavailable/i);
  await assert.rejects(f.feature.retryPeople(),/recovery is unavailable/i);
  assert.equal(await f.feature.finishPeople({peoplePending:{key,value:'different'}}),false);
  assert.equal(values.get(key),raw);
 }
 assert.equal(posts,0);
 const valid=JSON.stringify({instance:'',copyInstance:view.people_copy_instance,request:{text:'synthetic',anchor:0,key:'0123456789abcdef',attachments:['0123456789abcdef']}});
 values.set(key,valid);await assert.rejects(f.feature.retryPeople(),/delivery is unconfirmed/i);
 assert.equal(posts,1);assert.equal(values.get(key),valid);
 assert.equal(await f.feature.finishPeople(null),false);
 assert.equal(await f.feature.finishPeople({peoplePending:{key:'unrelated',value:valid}}),false);
 storage.persistent=false;assert.equal(f.feature.pendingPeople(),null);
 await assert.rejects(f.feature.retryPeople(),/recovery is unavailable/i);
 assert.equal(values.get(key),valid);assert.equal(posts,1);f.feature.destroy();
});

test('owner People retry preserves copy, configuration and native instance binding',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),peopleKey=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',view={...base,server,owner,chat,generation,access:'owner',local_node:'n1',people_copy_instance:copyInstance};
 const values=new Map(),storage={persistent:true,getItem:key=>values.get(key)??null,setItem:(key,value)=>values.set(key,value),removeItem:key=>values.delete(key)};let native='synthetic-instance',sent,recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver);
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){sent={path,body:JSON.parse(opts.body)};return {seq:3};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore,selectedNode:()=> 'n1',selectedUID:()=>chat,localNodes:()=>[{id:'n1',instance_id:native}]});
 try{f.feature.tick();await f.feature.settled();f.feature.setOwnerShare('n1',{node:'n1',uid:chat,server,generation,state:'active'});await f.feature.settled();const key=`scimux-people-file-pending:${peopleKey}:${native}:${binding}:copy:${copyInstance}`,scope=`people\0${peopleKey}\0binding:${binding}\0copy:${copyInstance}\0n1\0${native}`,request={text:'synthetic',anchor:0,key:'0123456789abcdef',attachments:['fedcba9876543210']},raw=JSON.stringify({instance:native,copyInstance,request});values.set(key,raw);
 const receipt=await f.feature.retryPeople(),url=new URL(sent.path,'http://local.invalid');assert.equal(url.searchParams.get('copy_instance'),copyInstance);assert.equal(url.searchParams.get('chat_instance'),native);assert.deepEqual(sent.body,request);assert.ok(values.has(key));const result=await f.feature.finishPeople(receipt,{scope,current:()=>true});assert.equal(result.state,'completed');assert.equal(result.seq,3);assert.equal(values.get(key),raw);assert.equal(recovery.find(row=>row.kind==='legacy-decision').seq,3);assert.equal(f.feature.pendingPeople().locallyRetired,true);native='';assert.equal(f.feature.pendingPeople(),null);}finally{f.feature.destroy();}
});

test('owner People file publication requires the current native instance',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',native='current',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0n1\0${native}`,id='0123456789abcdef',revision='e'.repeat(64),view={...base,server,owner,chat,generation,access:'owner',local_node:'n1',people_copy_instance:copyInstance};
 const values=new Map(),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let posts=0,rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:1});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'draft'}),admission={scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return {seq:1};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore,selectedNode:()=> 'n1',selectedUID:()=>chat,localNodes:()=>[{id:'other',instance_id:'unrelated'},{id:'n1',instance_id:native}]});
 try{f.feature.tick();await f.feature.settled();f.feature.setOwnerShare('n1',{node:'n1',uid:chat,server,generation,state:'active'});await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'draft',[id],'old',admission),/identity is unavailable/i);assert.equal(posts,0);assert.equal(values.size,0);const receipt=await f.feature.sendPeople(key,'draft',[id],native,admission);assert.equal(posts,1);assert.ok(receipt.peoplePending);assert.equal(receipt.peoplePending.instance,native);assert.equal(values.size,0);}finally{f.feature.destroy();}
});

test("file-only shared comment keeps its exact source and common attachment tile", () => {
 const entry={seq:7,anchor:0,author:"a",at:"2026-01-01T00:00:00Z",text:"",attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.png",mime:"image/png",size:12}]};
 const capture=guestModule.guestCapture(entry,base,{a:"Ada"});
 assert.ok(capture);assert.equal(capture.text,"");assert.equal(capture.team.seq,7);assert.deepEqual(capture.attachments.map(file=>file.id),["0123456789abcdef"]);
 const html=guestMessageHTML(entry,{a:"Ada"},"s",{},"","","s/o/c/g");
 assert.match(html,/class="attthumb"/);assert.match(html,/\/api\/team\/subscriptions\/s\/o\/c\/g\/attachments\/7\/0123456789abcdef\?preview=1/);assert.match(html,/tabindex="0"/);
});

test("shared attachment tiles use the remote asset transport for downloads and previews", () => {
 const entry={seq:7,anchor:0,author:"a",text:"",attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.png",mime:"image/png",size:12}]};
 const html=guestModule.guestMessageHTML(entry,{},"s",{},"","","s/o/c/g",path=>"/remote-asset?path="+encodeURIComponent(path));
 assert.match(html,/href="\/remote-asset\?path=/);assert.match(html,/src="\/remote-asset\?path=/);
});

test("shared attachment with unavailable remote bytes does not link to the current page", () => {
 const entry={seq:7,anchor:0,author:"a",text:"",attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.png",mime:"image/png",size:12}]};
 const html=guestModule.guestMessageHTML(entry,{},"s",{},"","","s/o/c/g",()=>"");
 assert.doesNotMatch(html,/href=""|src=""/);assert.match(html,/unavailable/i);
});

test("a missing local copy identity never creates an unbound file link", () => {
 const entry={seq:7,anchor:0,author:"a",text:"",attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.txt",mime:"text/plain",size:1}]};
 const html=guestModule.guestMessageHTML(entry,{},"s",{},"","","s/o/c/g",path=>path,"");
 assert.match(html,/unavailable/i);assert.doesNotMatch(html,/href="\/api\/team\/subscriptions/);assert.doesNotMatch(html,/data-attachment-retry=/);
});

test("a stale unkept mark without a download URL stays unavailable", () => {
 const file = {id: "0123456789abcdef", sha256: "a".repeat(64), name: "synthetic.txt", mime: "text/plain", size: 12};
 const entry = {seq: 7, anchor: 0, author: "a", text: "", _peopleRetained: {[file.id]: "unkept"}, attachments: [file]};
 const html = guestModule.guestMessageHTML(entry, {}, "s", {}, "", "", "s/o/c/g", () => "");
 assert.match(html, /data-attachment-retry="\/api\/team\/subscriptions\/s\/o\/c\/g\/attachments\/7\/0123456789abcdef"/);
 assert.match(html, /unavailable/i);
 assert.doesNotMatch(html, /Not kept locally/);
 assert.doesNotMatch(html, /href=""/);
});

test("a served file that was not kept locally says so on its tile", () => {
 const file = {id: "0123456789abcdef", sha256: "a".repeat(64), name: "synthetic.txt", mime: "text/plain", size: 12};
 const entry = {seq: 7, anchor: 0, author: "a", text: "", _peopleRetained: {[file.id]: "unkept"}, attachments: [file]};
 const html = guestModule.guestMessageHTML(entry, {}, "s", {}, "", "", "s/o/c/g");
 assert.match(html, /Not kept locally/);
 assert.match(html, /href="\/api\/team\/subscriptions\/s\/o\/c\/g\/attachments\/7\/0123456789abcdef"/);
 assert.doesNotMatch(html, /not retained/i);
 const kept = {...entry, _peopleRetained: {[file.id]: true}};
 const keptHTML = guestModule.guestMessageHTML(kept, {}, "s", {}, "", "", "s/o/c/g");
 assert.doesNotMatch(keptHTML, /Not kept locally/);
 assert.doesNotMatch(keptHTML, /not retained/i);
});

test("a People file that could not be retained is labelled truthfully", () => {
 const entry={seq:7,anchor:0,author:"a",text:"",_peopleRetained:{"0123456789abcdef":false},attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.txt",mime:"text/plain",size:12}]};
 const html=guestModule.guestMessageHTML(entry,{},"s",{},"","","s/o/c/g");
 assert.match(html,/not retained/i);assert.match(html,/retry download/i);
});

test('invalid shared attachment manifests never produce file links',()=>{
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:4194304};
 const oversized=Array.from({length:5},(_,i)=>({...file,id:i.toString(16).padStart(16,'0')}));
 for(const attachments of [null,[],[{...file,name:'../escape'}],[file,file],oversized]) {
  let calls=0;const entry={seq:7,anchor:0,author:'a',text:'synthetic',attachments};
  const html=guestModule.guestMessageHTML(entry,{},'s',{},'','','s/o/c/g',()=>{calls++;return 'blob:unexpected'});
  assert.match(html,/Attachments unavailable/);assert.doesNotMatch(html,/blob:unexpected/);assert.equal(calls,0);
 }
});

test('a malformed shared attachment source key cannot produce a file URL',()=>{
 const entry={seq:7,anchor:0,author:'a',text:'synthetic',attachments:[{id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1}]};
 let calls=0;const html=guestModule.guestMessageHTML(entry,{},'s',{},'','',{invalid:true},()=>{calls++;return 'blob:unexpected'});
 assert.equal(calls,0);assert.doesNotMatch(html,/blob:unexpected|data-attachment-retry/);
});

test("received People files are handed to bounded retention before their page renders", async()=>{
 const view={...base,access:"write",people_copy_instance:"1".repeat(32)};const retained=[];
 const message={seq:1,anchor:0,author:"a",text:"",attachments:[{id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.txt",mime:"text/plain",size:1}]};
 const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?{...list([view],[{id:"s",delivery:"ok",people_files:"supported"}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view),async()=>commentsAnswer([message],1,false),undefined,{retainPeople:async(key,entries)=>{retained.push({key,entries});}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(retained.length,1);assert.equal(retained[0].key,"s/o/c/g");assert.equal(retained[0].entries[0].attachments[0].name,"synthetic.txt");f.feature.destroy();
});

test('received retention failure preserves the discussion without inventing availability',async()=>{
 const view={...base,access:'read',people_copy_instance:'1'.repeat(32)};
 const message={seq:1,anchor:0,author:'a',text:'synthetic retained caption',attachments:[{id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1}]};
 let attempts=0;const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?{...list([view],[{id:'s',delivery:'ok',people_files:'supported'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view),async()=>commentsAnswer([message],1,false),undefined,{retainPeople:async()=>{attempts++;throw Error('synthetic retention failure')}});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(attempts,1);assert.match(f.get('msgs').innerHTML,/synthetic retained caption/);assert.equal(message._peopleRetained,undefined);f.feature.destroy();
});

test('closing or destroying a received panel aborts its in-flight file retention',async()=>{
 for(const action of ['close','destroy']) {
  const view={...base,access:'read',people_copy_instance:'1'.repeat(32)};
  const message={seq:1,anchor:0,author:'a',text:'synthetic stale caption',attachments:[{id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1}]};
  let entered;const started=new Promise(resolve=>{entered=resolve});
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?{...list([view],[{id:'s',delivery:'ok',people_files:'supported'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view),async()=>commentsAnswer([message],1,false),undefined,{retainPeople:async(_key,_entries,signal)=>{entered(signal);return new Promise((_resolve,reject)=>signal.addEventListener('abort',()=>reject(Error('synthetic abort')),{once:true}))}});
  f.feature.tick();await f.feature.settled();f.open();const signal=await started;
  if(action==='close')f.navigate();else f.feature.destroy();
  assert.equal(signal.aborted,true);await f.feature.settled();assert.doesNotMatch(f.get('msgs').innerHTML,/synthetic stale caption/);
  if(action==='close')f.feature.destroy();
 }
});

test("retention results stay scoped to each comment and show missing bytes", async()=>{
 const view={...base,access:"write",people_copy_instance:"1".repeat(32)},file={id:"0123456789abcdef",sha256:"a".repeat(64),name:"synthetic.txt",mime:"text/plain",size:1};
 const first={seq:1,anchor:0,author:"a",text:"",attachments:[file]},second={seq:2,anchor:0,author:"a",text:"",attachments:[{...file,name:"second.txt"}]};
 const f=nativeViewFixture(async path=>path==="/api/team/subscriptions"?{...list([view],[{id:"s",delivery:"ok",people_files:"supported"}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view),async()=>commentsAnswer([first,second],2,false),undefined,{retainPeople:async()=>({files:{"1/0123456789abcdef":true,"2/0123456789abcdef":false}})});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(first._peopleRetained[file.id],true);assert.equal(second._peopleRetained[file.id],false);
 assert.doesNotMatch(guestModule.guestMessageHTML(first,{},"s",{},"","","s/o/c/g"),/not retained/i);
 assert.match(guestModule.guestMessageHTML(second,{},"s",{},"","","s/o/c/g"),/not retained/i);
 f.feature.destroy();
});

test("retention marks a served unkept file on its own tile", async () => {
 const view = {...base, access: "write", people_copy_instance: "1".repeat(32)};
 const file = {id: "0123456789abcdef", sha256: "a".repeat(64), name: "synthetic.txt", mime: "text/plain", size: 1};
 const message = {seq: 1, anchor: 0, author: "a", text: "", attachments: [file]};
 const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? {...list([view], [{id: "s", delivery: "ok", people_files: "supported"}]), people_attachments: {version: 1, max_file_bytes: 4194304, max_files: 16, max_total_bytes: 16777216}} : readAnswer([], 0, false, view), async () => commentsAnswer([message], 1, false), undefined, {retainPeople: async () => ({files: {"1/0123456789abcdef": "unkept"}})});
 f.feature.tick();
 await f.feature.settled();
 f.open();
 await f.feature.settled();
 assert.equal(message._peopleRetained[file.id], "unkept");
 assert.match(f.get("msgs").innerHTML, /Not kept locally/);
 assert.doesNotMatch(f.get("msgs").innerHTML, /not retained/i);
 f.feature.destroy();
});

test('retention results cannot authorize a malformed neighboring comment',async()=>{
 const view={...base,access:'write',people_copy_instance:'1'.repeat(32)},file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};
 const valid={seq:1,anchor:0,author:'a',text:'valid',attachments:[file]},invalid={seq:2,anchor:0,author:'a',text:'invalid',attachments:[{...file,name:'../escape'}]};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?{...list([view],[{id:'s',delivery:'ok',people_files:'supported'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:readAnswer([],0,false,view),async()=>commentsAnswer([valid,invalid],2,false),undefined,{retainPeople:async()=>({files:{'1/0123456789abcdef':true,'2/0123456789abcdef':true}})});
 f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();
 assert.equal(valid._peopleRetained[file.id],true);assert.equal(invalid._peopleRetained,undefined);
 assert.match(guestModule.guestMessageHTML(invalid,{},'s',{},'','','s/o/c/g'),/Attachments unavailable/);f.feature.destroy();
});

test("shared attachment capture does not carry arbitrary paths or URLs", () => {
 const entry={seq:7,anchor:0,author:"a",text:"",attachments:[{id:"0123456789abcdef",name:"synthetic.png",mime:"image/png",size:12,sha256:"a".repeat(64),path:"/synthetic/private",url:"https://example.invalid/file"}]};
 const capture=guestModule.guestCapture(entry,base,{a:"Ada"});
 assert.ok(capture);assert.equal("path" in capture.attachments[0],false);assert.equal("url" in capture.attachments[0],false);assert.equal(capture.attachments[0].id,"0123456789abcdef");
});

test('a verified remote download stays available when raster preview is unavailable',()=>{
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.png',mime:'image/png',size:12};
 const entry={seq:7,anchor:0,author:'a',text:'',attachments:[file]};
 const html=guestModule.guestMessageHTML(entry,{},'s',{},'','','s/o/c/g',path=>path.endsWith('?preview=1')?'':'blob:retained');
 assert.match(html,/synthetic\.png/);assert.match(html,/preview unavailable/i);assert.match(html,/href="blob:retained"/);assert.match(html,/download=/);
});

test('remote unavailable association offers a scoped explicit retry control',()=>{
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};const entry={seq:7,anchor:0,author:'a',text:'',_peopleRetained:{[file.id]:false},attachments:[file]};
 const html=guestModule.guestMessageHTML(entry,{},'s',{},'','','s/o/c/g',()=> '');
 assert.match(html,/data-attachment-retry="\/api\/team\/subscriptions\/s\/o\/c\/g\/attachments\/7\/0123456789abcdef"/);assert.match(html,/>Retry download<\/button>/);
});

test('retained owner file authority binds exact copy, descriptor and native instance',async()=>{
 const view={...base,access:'owner',state:'ended',local_node:'n1',people_copy_instance:'1'.repeat(32)};const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};let subscriptions=[view],binding='one',instance='original';
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list(subscriptions,[{id:'s',people_file_binding:binding}]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'retained',author:'p',attachments:[file]}],1),undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',localAgentAvailable:()=>true,localNodes:()=>[{id:'n1',instance_id:instance}]});
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};
 const scope=f.feature.capturePromptAuthority(source,[file]);assert.ok(scope);assert.equal(scope.current(),true);
 instance='';assert.equal(f.feature.capturePromptAuthority(source,[file]),null);assert.equal(scope.current(),false);instance='original';
 assert.equal(f.feature.capturePromptAuthority(source,[{...file,name:'different'}]),null);assert.equal(f.feature.capturePromptAuthority({...source,generation:'other'},[file]),null);
 instance='replacement';assert.equal(scope.current(),false);instance='original';binding='two';f.setTime(10000);f.feature.tick();await f.feature.settled();assert.equal(scope.current(),false);
 binding='one';subscriptions=[];f.setTime(20000);f.feature.tick();await f.feature.settled();subscriptions=[view];f.setTime(30000);f.feature.tick();await f.feature.settled();assert.equal(scope.current(),false);f.feature.destroy();
});

test('owner preparation authority requires every ordered retained descriptor',async()=>{
 const view={...base,access:'owner',state:'ended',local_node:'n1',people_copy_instance:'1'.repeat(32)};
 const first={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'first.txt',mime:'text/plain',size:1},second={id:'fedcba9876543210',sha256:'b'.repeat(64),name:'second.txt',mime:'text/plain',size:2};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'retained',author:'p',attachments:[first,second]}],1),undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',localAgentAvailable:()=>true,localNodes:()=>[{id:'n1',instance_id:'synthetic-instance'}]});
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};
 const valid=f.feature.capturePromptAuthority(source,[first,second]);assert.ok(valid);assert.equal(valid.current(),true);
 for(const attempted of [null,[],[first],[second,first],[first,{...second,sha256:'c'.repeat(64)}],[first,{...second,size:1}],[first,{...second,mime:'image/png'}]]) assert.equal(f.feature.capturePromptAuthority(source,attempted),null);
 f.feature.destroy();
});

test('owner file preparation refuses a retained copy without its local identity',async()=>{
 const view={...base,access:'owner',state:'ended',local_node:'n1'};
 const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'retained',author:'p',attachments:[file]}],1),undefined,{selectedNode:()=> 'n1',selectedUID:()=> 'c',localAgentAvailable:()=>true,localNodes:()=>[{id:'n1',instance_id:'synthetic-instance'}]});
 f.feature.tick();await f.feature.settled();
 assert.equal(f.feature.capturePromptAuthority({server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1},[file]),null);
 f.feature.destroy();
});

test('retained file authority stops on feature disable, selection or source retirement',async()=>{
 const view={...base,access:'owner',state:'ended',local_node:'n1',people_copy_instance:'1'.repeat(32)};const file={id:'0123456789abcdef',sha256:'a'.repeat(64),name:'synthetic.txt',mime:'text/plain',size:1};let enabled=true,selected='n1',uid='c',agent=true;
 const f=nativeViewFixture(async path=>{if(path==='/api/team/subscriptions'){if(!enabled)throw Object.assign(Error('disabled'),{status:404});return list([view])}return readAnswer([],0,false,view)},async()=>commentsAnswer([{seq:1,anchor:0,text:'retained',author:'p',attachments:[file]}],1),undefined,{selectedNode:()=>selected,selectedUID:()=>uid,localAgentAvailable:()=>agent,localNodes:()=>[{id:'n1',instance_id:'original'}]});
 f.feature.tick();await f.feature.settled();const source={server:'s',owner:'o',chat:'c',generation:'g',log:'comments',seq:1};const scope=f.feature.capturePromptAuthority(source,[file]);assert.ok(scope);assert.equal(scope.current(),true);
 selected='n2';assert.equal(scope.current(),false);selected='n1';uid='other';assert.equal(scope.current(),false);uid='c';agent=false;assert.equal(scope.current(),false);agent=true;
 enabled=false;f.setTime(10000);f.feature.tick();await f.feature.settled();assert.equal(scope.current(),false);assert.equal(f.feature.capturePromptAuthority(source,[file]),null);f.feature.destroy();
});

test('a replacement local copy must retire the failed prior panel even under the same durable chat address', async()=>{
 let phase=0;const original={...base,access:'write',mirror_last:0,seen_mirror:0,people_copy_instance:'a'.repeat(32)},replacement={...original,people_copy_instance:'b'.repeat(32)};
 const capabilities=view=>({...list([view],[{id:base.server,people_files:'supported',people_file_binding:'stable'}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}});
 const f=nativeViewFixture(async(path,opts)=>{
  if(path==='/api/team/subscriptions')return capabilities(phase===2?replacement:original);
  if(opts?.method==='PUT')return {};
  if(phase===1)throw Object.assign(new Error('{"error":"not_found"}'),{status:404});
  return readAnswer([],0,false,phase===2?replacement:original);
 });
 try{
  f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal(f.feature.peopleContext().attachments,true);
  phase=1;f.setTime(5000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.peopleContext().writable,false);
  phase=2;f.feature.refresh();await f.feature.settled();f.open();await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable,true,'explicitly opening the listed replacement must not retain prior not-found failure');
  assert.equal(f.feature.peopleContext().attachments,true,'replacement must use its current copy identity for attachment capability');
  assert.equal(f.get('guestnote').textContent,'');
 }finally{f.feature.destroy();}
});

test('owner copy replacement retires a delayed old history response',async()=>{
 const original={...base,access:'owner',local_node:'n1',people_copy_instance:'a'.repeat(32)},replacement={...original,people_copy_instance:'b'.repeat(32)};
 let view=original,release,entered;const started=new Promise(resolve=>{entered=resolve});
 const f=nativeViewFixture(async path=>{
  if(path==='/api/team/subscriptions')return list([view]);
  if(path.includes('copy_instance='+original.people_copy_instance)){entered();return new Promise(resolve=>{release=()=>resolve(readAnswer([{t:'user',seq:1,text:'old retained'}],1,false,original))})}
  return readAnswer([{t:'user',seq:1,text:'replacement retained'}],1,false,replacement);
 },undefined,undefined,{selectedNode:()=> 'n1'});
 try {
  f.feature.tick();await started;view=replacement;f.feature.refresh();await new Promise(resolve=>setImmediate(resolve));
  release();await f.feature.settled();const snapshots=f.feature.ownerSnapshots();assert.equal(snapshots.length,1);assert.equal(snapshots[0].view.people_copy_instance,replacement.people_copy_instance);
  assert.deepEqual(snapshots[0].mirrors.map(item=>item.text),['replacement retained']);
 } finally {if(release)release();f.feature.destroy()}
});

test('unread evidence from an earlier copy is not reused by its replacement',async()=>{
 const original={...base,access:'write',state:'live',unread:true,comments_last:1,seen_comments:0,mirror_last:0,seen_mirror:0,people_copy_instance:'a'.repeat(32)},replacement={...original,people_copy_instance:'b'.repeat(32)};let view=original;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),async()=>commentsAnswer([{seq:1,anchor:0,text:'synthetic',author:'p',mine:view===replacement}],1,false));
 try {f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.activities()[0].unread,true);view=replacement;f.feature.refresh();await f.feature.settled();assert.equal(f.feature.tab.activities()[0].unread,false)} finally {f.feature.destroy()}
});

test('a delayed received-copy response cannot replace the current panel',async()=>{
 const original={...base,access:'write',people_copy_instance:'a'.repeat(32)},replacement={...original,people_copy_instance:'b'.repeat(32)};let view=original,release,entered;
 const started=new Promise(resolve=>{entered=resolve});
 const f=nativeViewFixture(async path=>{
  if(path==='/api/team/subscriptions')return list([view]);
  if(path.includes('copy_instance='+original.people_copy_instance)){entered();return new Promise(resolve=>{release=()=>resolve(readAnswer([{t:'user',seq:1,text:'old response'}],1,false,original))})}
  return readAnswer([{t:'user',seq:1,text:'replacement response'}],1,false,replacement);
 });
 try {f.feature.tick();await f.feature.settled();f.open();await started;view=replacement;f.feature.refresh();await new Promise(resolve=>setImmediate(resolve));release();await f.feature.settled();assert.match(f.get('msgs').innerHTML,/replacement response/);assert.doesNotMatch(f.get('msgs').innerHTML,/old response/)} finally {if(release)release();f.feature.destroy()}
});

test('refreshing and reselecting an unchanged copy preserves its panel',async()=>{
 const view={...base,access:'write',people_copy_instance:'a'.repeat(32)};let reads=0;
 const f=nativeViewFixture(async path=>{if(path==='/api/team/subscriptions')return list([{...view}]);reads++;return readAnswer([{t:'user',seq:1,text:'stable response'}],1,false,{...view})});
 try {f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();const before=f.get('msgs').innerHTML,count=reads;f.feature.refresh();await f.feature.settled();f.open();await f.feature.settled();assert.equal(f.get('msgs').innerHTML,before);assert.equal(reads,count)} finally {f.feature.destroy()}
});

test('read-position updates carry the selected copy identity',async()=>{
 const view={...base,access:'write',people_copy_instance:'a'.repeat(32),seen_mirror:0,mirror_last:1};const seen=[];
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='PUT'){seen.push(path);return {}}return readAnswer([{t:'user',seq:1,text:'synthetic'}],1,false,view)});
 try {f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal(seen.length,1);assert.equal(new URL(seen[0],'http://local.invalid').searchParams.get('copy_instance'),view.people_copy_instance)} finally {f.feature.destroy()}
});

test('inactive owner exposes exact retained copies for local review without writable authority', async () => {
  const uid='c'.repeat(16), server='a'.repeat(32), owner='b'.repeat(32), copy='d'.repeat(32);
  const view={...base,server,owner,chat:uid,generation:'e'.repeat(16),access:'owner',state:'ended',local_node:'n1',people_copy_instance:copy};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{selectedNode:()=>'n1',selectedUID:()=>uid});
  try {f.feature.tick();await f.feature.settled();assert.deepEqual(f.feature.localReviewContexts?.(),[{key:[server,owner,uid,view.generation].join('/'),copyInstance:copy,binding:'',owner:true}]);assert.equal(f.feature.peopleContext(),null);} finally {f.feature.destroy();}
});

test('owner local review identities follow the listed copy and server binding', async () => {
  const uid='c'.repeat(16), server='a'.repeat(32), owner='b'.repeat(32), generation='e'.repeat(16);
  let view={...base,server,owner,chat:uid,generation,access:'owner',state:'ended',local_node:'n1'};
  let servers=[{id:'other',people_file_binding:'wrong'},{id:server,people_file_binding:'synthetic-binding'}];
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],servers):readAnswer([],0,false,view),undefined,undefined,{selectedNode:()=>'n1',selectedUID:()=>uid});
  try {f.feature.tick();await f.feature.settled();assert.deepEqual(f.feature.localReviewContexts(),[{key:[server,owner,uid,generation].join('/'),copyInstance:'',binding:'synthetic-binding',owner:true}]);view={...view,people_copy_instance:'d'.repeat(32)};servers=[];f.setTime(10000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.localReviewContexts()[0].copyInstance,'d'.repeat(32));assert.equal(f.feature.localReviewContexts()[0].binding,'');} finally {f.feature.destroy();}
});

test('inactive owner reads a retained browser publication under its original binding', async () => {
  const uid='c'.repeat(16),server='a'.repeat(32),owner='b'.repeat(32),copy='d'.repeat(32),native='1'.repeat(32),generation='e'.repeat(16),key=[server,owner,uid,generation].join('/');
  const view={...base,server,owner,chat:uid,generation,access:'owner',state:'ended',local_node:'n1',people_copy_instance:copy},binding='old-binding',storageKey=`scimux-people-file-pending:${key}:${native}:${binding}:copy:${copy}`;
  const request={text:'synthetic retained',anchor:0,key:'2'.repeat(16),attachments:['3'.repeat(16)]},value=JSON.stringify({instance:native,copyInstance:copy,request}),values=new Map([[storageKey,value]]);let writes=0;
  const storage={persistent:true,keys:()=>[...values.keys()],getItem:k=>values.get(k)??null,setItem:()=>{writes++;},removeItem:()=>{writes++;}};
  let reads=0;const f=nativeViewFixture(async path=>{reads++;return path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:'new-binding'}]):readAnswer([],0,false,view);},undefined,undefined,{storage,selectedNode:()=>'n1',selectedUID:()=>uid,localNodes:()=>[{id:'n1',instance_id:native}]});
  try {f.feature.tick();await f.feature.settled();assert.equal(f.feature.peopleContext(),null);const copyContext=f.feature.localReviewContexts()[0],before=reads;assert.equal(typeof f.feature.loaded(),'boolean');const lookup=f.feature.readRetainedPeoplePending || (()=>({entries:[],unavailable:false}));const result=lookup(copyContext);
    assert.equal(result.unavailable,false);assert.equal(result.entries.length,1);assert.deepEqual(result.entries[0],{key,copyInstance:copy,binding,instance:native,storageKey,value,publicationKey:request.key,text:request.text,attachments:request.attachments});result.entries[0].attachments.push('4'.repeat(16));assert.equal(values.get(storageKey),value);assert.equal(writes,0);assert.equal(reads,before);
  } finally {f.feature.destroy();}
});

function retainedPendingLookupFixture() {
  const uid='c'.repeat(16),server='a'.repeat(32),owner='b'.repeat(32),copy='d'.repeat(32),native='1'.repeat(32),generation='e'.repeat(16),key=[server,owner,uid,generation].join('/');
  const view={...base,server,owner,chat:uid,generation,access:'owner',state:'ended',local_node:'n1',people_copy_instance:copy},values=new Map();let keysMode='ok',writes=0,selected='n1',actualNative=native;
  const storage={persistent:true,keys:()=>{if(keysMode==='throw')throw Error('synthetic');if(keysMode==='missing')return null;if(keysMode==='many')return Array(4097).fill('other');return [...values.keys()];},getItem:k=>{if(keysMode==='readfail')throw Error('synthetic');return values.get(k)??null;},setItem:()=>{writes++;},removeItem:()=>{writes++;}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:'new-binding'}]):readAnswer([],0,false,view),undefined,undefined,{storage,selectedNode:()=>selected,selectedUID:()=>uid,localNodes:()=>[{id:'n1',instance_id:actualNative}]});
  const storageKey=(binding,inst=native,copyID=copy,channel=key)=>`scimux-people-file-pending:${channel}:${inst}${binding?':'+binding:''}:copy:${copyID}`;
  const value=(inst=native,copyID=copy,request={text:'synthetic',anchor:0,key:'2'.repeat(16),attachments:['3'.repeat(16)]})=>JSON.stringify({instance:inst,copyInstance:copyID,request});
  return {f,storage,values,storageKey,value,key,copy,native,setMode:v=>{keysMode=v;},setSelected:v=>{selected=v;},setNative:v=>{actualNative=v;},writes:()=>writes};
}

test('readonly retained lookup isolates copies, native instances and malformed slots', async () => {
  const x=retainedPendingLookupFixture();try{x.f.feature.tick();await x.f.feature.settled();const context=x.f.feature.localReviewContexts()[0],good=x.storageKey('old');x.values.set(good,x.value());
    for(const other of [x.storageKey('old','9'.repeat(32)),x.storageKey('old',x.native,'9'.repeat(32)),x.storageKey('old',x.native,x.copy,x.key+'x'),good+':suffix',x.storageKey('wrong:slot')])x.values.set(other,x.value());
    const lookup=x.f.feature.readRetainedPeoplePending || (()=>({entries:[],unavailable:false}));let result=lookup(context);assert.equal(result.entries.length,1);assert.equal(result.entries[0].storageKey,good);assert.equal(result.unavailable,false);
    const bad=x.storageKey('broken');x.values.set(bad,'{');result=lookup(context);assert.equal(result.entries.length,1);assert.equal(result.unavailable,true);assert.equal(x.values.get(bad),'{');
    for(const copy of [{...context,key:context.key+'x'},{...context,copyInstance:'9'.repeat(32)},{...context,owner:false},null])assert.deepEqual(lookup(copy),{entries:[],unavailable:true});
    x.setNative('9'.repeat(32));result=lookup(context);assert.equal(result.entries.length,0);assert.equal(result.unavailable,true);x.setSelected('n2');assert.deepEqual(lookup(context),{entries:[],unavailable:true});assert.equal(x.writes(),0);
  }finally{x.f.feature.destroy();}
});

test('readonly retained lookup reports storage and enumeration failures without writes', async () => {
  const x=retainedPendingLookupFixture();try{x.f.feature.tick();await x.f.feature.settled();const context=x.f.feature.localReviewContexts()[0];x.values.set(x.storageKey('old'),x.value());const lookup=x.f.feature.readRetainedPeoplePending || (()=>({entries:[],unavailable:false}));
    for(const mode of ['missing','throw','many','readfail']){x.setMode(mode);assert.deepEqual(lookup(context),{entries:[],unavailable:true},mode);}x.setMode('ok');x.storage.persistent=false;assert.deepEqual(lookup(context),{entries:[],unavailable:true});assert.equal(x.writes(),0);
  }finally{x.f.feature.destroy();}
});

test('readonly received copy lookup remains bound to the selected received identity', async () => {
  const uid='c'.repeat(16),server='a'.repeat(32),owner='b'.repeat(32),generation='e'.repeat(16),copy='d'.repeat(32),key=[server,owner,uid,generation].join('/'),view={...base,server,owner,chat:uid,generation,access:'read',state:'ended',people_copy_instance:copy};
  let selected='team/'+key,writes=0;const slot=`scimux-people-file-pending:${key}::prior:copy:${copy}`,value=JSON.stringify({instance:'',copyInstance:copy,request:{text:'synthetic',anchor:1,key:'2'.repeat(16),attachments:['3'.repeat(16)]}}),values=new Map([[slot,value]]);
  const storage={persistent:true,keys:()=>[...values.keys()],getItem:k=>values.get(k)??null,setItem:()=>{writes++;},removeItem:()=>{writes++;}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:'current'}]):readAnswer([],0,false,view),undefined,undefined,{storage,selectedNode:()=>selected});
  try {f.feature.tick();await f.feature.settled();f.feature.selectActivity('team/'+key);await f.feature.settled();const context=f.feature.peopleContext(),result=f.feature.readRetainedPeoplePending(context);assert.equal(result.unavailable,false);assert.equal(result.entries.length,1);assert.equal(result.entries[0].binding,'prior');assert.equal(result.entries[0].value,value);selected='team/'+key+'x';assert.deepEqual(f.feature.readRetainedPeoplePending(context),{entries:[],unavailable:true});assert.equal(writes,0);} finally {f.feature.destroy();}
});

test('readonly lookup rejects ambiguous native identifiers and nonboolean owner flags', async () => {
  const x=retainedPendingLookupFixture();try{x.f.feature.tick();await x.f.feature.settled();const context=x.f.feature.localReviewContexts()[0];x.setNative('one:binding');x.values.set(x.storageKey('', 'one:binding'),x.value('one:binding'));assert.deepEqual(x.f.feature.readRetainedPeoplePending(context),{entries:[],unavailable:true});x.setNative(x.native);assert.deepEqual(x.f.feature.readRetainedPeoplePending({...context,owner:'yes'}),{entries:[],unavailable:true});}finally{x.f.feature.destroy();}
});

test('readonly lookup handles empty bindings and vanished enumerated entries', async () => {
  const x=retainedPendingLookupFixture();try{x.f.feature.tick();await x.f.feature.settled();const context=x.f.feature.localReviewContexts()[0],slot=x.storageKey('');x.values.set(slot,x.value());let result=x.f.feature.readRetainedPeoplePending(context);assert.equal(result.entries.length,1);assert.equal(result.entries[0].binding,'');assert.equal(result.unavailable,false);x.storage.keys=()=>[slot,x.storageKey('vanished')];result=x.f.feature.readRetainedPeoplePending(context);assert.equal(result.entries.length,1);assert.equal(result.unavailable,true);assert.equal(x.writes(),0);}finally{x.f.feature.destroy();}
});

// D6c (G9d, plan §2.4: the composer closes after a post or an upload answered 507): a room's
// People file publish answered 507 is the room-full state, through the real send path (the
// composer calls this same sendPeople with the staged file ids and its admission).
test('D6c: a room that answers 507 to a People file publish is the room-full state; the publication is retired and a poll at 98 % keeps it full', async () => {
  const x = await pendingFenceFixture({room:true});
  try {
    const {flight} = await x.start();
    x.posts[0].reject(Object.assign(new Error('{"error":"server_full"}'), {status:507}));
    const rejection = await flight.then(() => null, error => error);
    assert.equal(rejection?.message, 'This group is full — ask the server operator', 'the publish says the group is full');
    assert.equal(x.f.feature.peopleContext().writable, false, 'the room is full for the composer');
    assert.equal(x.f.feature.pendingPeople(), null, 'the refused file message is not offered as an unconfirmed retry');
    assert.equal((await x.state()).pending.length, 0, 'the durable file publication is retired');
    assert.equal(x.f.get('gueststate').textContent, 'This group is full — ask the server operator', 'the header says the group is full');
    assert.equal((await x.files()).length, 1, 'the staged file stays in the composer');
    await x.f.feature.refresh();
    await x.f.feature.settled();
    assert.equal(x.f.feature.peopleContext().writable, false, 'a poll at 98 % keeps the room full');
    assert.equal(x.f.get('gueststate').textContent, 'This group is full — ask the server operator', 'the header still says the group is full after a poll');
  } finally {
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    x.f.feature.destroy();
  }
});

// D6c (upload): plan §2.4. A room's People file upload answered 507 is the room-full state.
// The composer's upload is the real path: composer.addFiles stages the file and POSTs it to
// the room's attachments route; the 507 answer must reach the guest.
// D6c (codes): a 507 is a room refusal only when the body says the room refused (server_full: its
// message log; relay_quota: its blob quota). storage_full is the seat's own disk budget and says
// nothing about the room.
test('D6c: a 507 storage_full on a People file publish is the seat\'s own disk, not the room: the room stays open', async () => {
  const x = await pendingFenceFixture({room:true});
  try {
    const {flight} = await x.start();
    x.posts[0].reject(Object.assign(new Error('{"error":"storage_full"}'), {status:507}));
    const rejection = await flight.then(() => null, error => error);
    assert.equal(rejection?.status, 507, 'the seat\'s own 507 comes through');
    assert.equal(x.f.feature.peopleContext().writable, true, 'the room is not full: the disk is');
  } finally {
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    x.f.feature.destroy();
  }
});

test('D6c: a 507 storage_full on a People file upload is the seat\'s own disk, not the room: the room stays open', async () => {
  const x = await pendingFenceFixture({room:true});
  const f = x.f;
  const uploads = [];
  const roots = {};
  for (const id of ['recovery', 'destinationPeople', 'destinationAgent', 'destination', 'sendbtn', 'promptbar', 'prompt', 'attstage', 'attmenu', 'attimg', 'attfile', 'attadd']) roots[id] = composerElement();
  let composer = null;
  const fetchImpl = refusalWatchingFetch(async path => { uploads.push(String(path)); return new Response(JSON.stringify({error:'storage_full'}), {status:507}); }, f.feature);
  try {
    composer = createComposerFeature({
      roots,
      document: { execCommand: () => false, activeElement: null, body: composerElement(), documentElement: composerElement(), createElement: () => composerElement(), addEventListener() {}, removeEventListener() {} },
      storage: { getItem: () => null, setItem() {}, removeItem() {} },
      sel: () => 'team/' + x.key,
      nodeById: () => null,
      alert: () => {},
      esc: text => String(text),
      icons: {},
      now: () => 1_000_000,
      agentAllowed: () => false,
      peopleContext: () => f.feature.peopleContext(),
      sendPeople: (...args) => f.feature.sendPeople(...args),
      peopleFileStore: x.store,
      randomBytes: () => new Uint8Array([9,8,7,6,5,4,3,2]),
      fetchImpl,
      withCsrf: opts => opts,
      FormData: globalThis.FormData,
      URL: { createObjectURL: () => 'blob:synthetic', revokeObjectURL() {} },
    });
    composer.bind();
    composer.onSelect();
    await f.feature.settled();
    await composer.addFiles([new File(['abc'], 'synthetic.txt', {type:'text/plain'})], 'team/' + x.key);
    for (let i = 0; i < 200 && uploads.length === 0; i++) await new Promise(resolve => setTimeout(resolve, 5));
    await new Promise(resolve => setTimeout(resolve, 50));
    assert.equal(uploads.length, 1, 'the file was uploaded once');
    assert.equal(f.feature.peopleContext().writable, true, 'the seat\'s own disk does not make the room full');
  } finally {
    composer?.destroy();
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    f.feature.destroy();
  }
});

// D6c pins (coverage of the code-check arms): a body that is not JSON is not a room refusal, and
// a 507 for a room that is not open does not close the open room.
test('D6c pin: a non-JSON 507 body is not a room refusal, and a refusal for another room leaves the open room open', async () => {
  assert.equal(guestModule.isRoomRefusal('synthetic text'), false);
  assert.equal(guestModule.isRoomRefusal('{"error":"server_full"}'), true);
  const x = await pendingFenceFixture({room:true});
  try {
    const wrapped = refusalWatchingFetch(async () => new Response('{"error":"server_full"}', {status:507}), x.f.feature);
    const response = await wrapped('/api/team/subscriptions/' + ['f'.repeat(32), 'e'.repeat(32), 'd'.repeat(16), 'c'.repeat(16)].join('/') + '/attachments?stage_id=0123456789abcdef', {method:'POST'});
    assert.equal(response.status, 507, 'the answer passes through unchanged');
    assert.equal(x.f.feature.peopleContext().writable, true, 'another room\'s refusal does not close the open room');
  } finally {
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    x.f.feature.destroy();
  }
});

test('D6c: a room whose People file upload answers 507 is the room-full state, through the composer', async () => {
  const x = await pendingFenceFixture({room:true});
  const f = x.f;
  const uploads = [];
  const roots = {};
  for (const id of ['recovery', 'destinationPeople', 'destinationAgent', 'destination', 'sendbtn', 'promptbar', 'prompt', 'attstage', 'attmenu', 'attimg', 'attfile', 'attadd']) roots[id] = composerElement();
  let composer = null;
  const fetchImpl = async path => { uploads.push(String(path)); return new Response(JSON.stringify({error:'server_full'}), {status:507}); };
  try {
    composer = createComposerFeature({
      roots,
      document: { execCommand: () => false, activeElement: null, body: composerElement(), documentElement: composerElement(), createElement: () => composerElement(), addEventListener() {}, removeEventListener() {} },
      storage: { getItem: () => null, setItem() {}, removeItem() {} },
      sel: () => 'team/' + x.key,
      nodeById: () => null,
      alert: () => {},
      esc: text => String(text),
      icons: {},
      now: () => 1_000_000,
      agentAllowed: () => false,
      peopleContext: () => f.feature.peopleContext(),
      sendPeople: (...args) => f.feature.sendPeople(...args),
      peopleFileStore: x.store,
      randomBytes: () => new Uint8Array([9,8,7,6,5,4,3,2]),
      fetchImpl: refusalWatchingFetch(fetchImpl, f.feature),
      withCsrf: opts => opts,
      FormData: globalThis.FormData,
      URL: { createObjectURL: () => 'blob:synthetic', revokeObjectURL() {} },
    });
    composer.bind();
    composer.onSelect();
    await f.feature.settled();
    await composer.addFiles([new File(['abc'], 'synthetic.txt', {type:'text/plain'})], 'team/' + x.key);
    for (let i = 0; i < 200 && (uploads.length === 0 || f.feature.peopleContext()?.writable !== false); i++) await new Promise(resolve => setTimeout(resolve, 5));
    assert.equal(uploads.length, 1, 'the file was uploaded once');
    assert.match(uploads[0], /\/attachments\?/);
    assert.equal(f.feature.peopleContext().writable, false, 'an upload answered 507 makes the room full');
    assert.equal(f.get('gueststate').textContent, 'This group is full — ask the server operator', 'the header says the group is full');
  } finally {
    composer?.destroy();
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    f.feature.destroy();
  }
});

test('current People pending lookup returns null for an empty current slot', async () => {
  const view={...base,access:'write',people_copy_instance:'1'.repeat(32)},storage={persistent:true,getItem:()=>null,setItem(){},removeItem(){}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{storage});
  try {f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal(f.feature.pendingPeople(),null);}finally{f.feature.destroy();}
});

async function pendingFenceFixture({abortOnSignal=false, room=false}={}) {
  const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='0123456789abcdef',revision='e'.repeat(64),posts=[],values=new Map(),waiters=[];
  let files=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],tail=Promise.resolve(),fail=false,reads=0,random=0;
  const writePeople=fn=>{const operation=tail.then(()=>{if(fail)throw Error('synthetic transaction failure');const next=fn({files,recovery});files=next.files;recovery=next.recovery;return next.value;});tail=operation.then(()=>{},()=>{});return operation;};
  const driver={read:async()=>files,readWrite:fn=>writePeople(({files,recovery})=>{const next=fn(files);return {files:next.rows,recovery,value:next.value};}),writePeople},store=createPeopleFileStore(driver),token=await store.save(scope,id,{name:'synthetic.txt',type:'text/plain',size:2});await store.setStageRevision(scope,id,revision,token);const draft=await store.savePeopleDraft({scope,text:'synthetic'});
  const storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem(){assert.fail('legacy storage must not be removed');}};
  const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance,...(room?{kind:'group',title:'seminar',members:[{seat:owner,access:'write'}],usage:{log_bytes:98,log_max:100,blob_bytes:0,blob_max:100,blobs:0,blobs_max:10}}:{})};
  const api=async(path,options)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(options?.method==='POST'&&path.split('?')[0].endsWith('/comments'))return new Promise((resolve,reject)=>{posts.push({path,options,resolve,reject});for(const waiter of waiters.splice(0))waiter();if(abortOnSignal&&options.signal)options.signal.addEventListener('abort',()=>reject(Error('aborted')),{once:true});});assert.ok(path.startsWith('/api/team/subscriptions/'),'no Agent or unrelated API calls');assert.ok(!options?.method||options.method==='GET');reads++;return readAnswer([],0,false,view);};
  const f=nativeViewFixture(api,undefined,n=>new Uint8Array(n).fill(++random),{storage,peopleFileStore:store});
  const waitPost=async count=>{while(posts.length<count)await new Promise(resolve=>waiters.push(resolve));};
  const admission={scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:snapshot=>{prepared=snapshot;}};let prepared;
  f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();
  async function start(){const flight=f.feature.sendPeople(key,'synthetic',[id],'',admission);flight.catch(()=>{});await waitPost(posts.length+1);assert.equal(prepared.key,key);assert.equal(prepared.copyInstance,copyInstance);assert.equal(prepared.binding,binding);assert.equal(prepared.instance,'');assert.equal(posts.at(-1).path,`/api/team/subscriptions/${key}/comments?copy_instance=${copyInstance}`);assert.deepEqual(JSON.parse(posts.at(-1).options.body),JSON.parse(prepared.value).request);return {flight,snapshot:prepared};}
  async function retry(){const original=f.feature.pendingPeople(),count=posts.length+1,flight=f.feature.retryPeople();flight.catch(()=>{});await Promise.race([waitPost(count),flight.then(()=>{throw Error('retry settled before dispatch');},error=>{throw error;})]);assert.deepEqual(JSON.parse(posts.at(-1).options.body),JSON.parse(original.value).request);assert.equal(posts.at(-1).path,`/api/team/subscriptions/${key}/comments?copy_instance=${copyInstance}`);return {flight};}
  const state=()=>store.listPeopleRecovery(scope);
  const clear=snapshot=>f.feature.clearPeoplePending(snapshot,{scope,proof:{state:'locally_discarded'},current:()=>true});
  return {f,key,scope,id,revision,token,draft,store,storage,values,posts,start,retry,waitPost,state,clear,reads:()=>reads,setFailure:value=>{fail=value;},files:()=>store.list(scope),recovery:()=>recovery};
}

test('exact local pending cleanup removes only the captured value without fabricating receipt', async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),request=JSON.parse(snapshot.value).request;assert.deepEqual(request.attachments,[x.id]);assert.equal(request.text,'synthetic');assert.equal((await x.state()).pending[0].publication,snapshot.publication);assert.deepEqual(await x.clear(snapshot),{state:'retired'});assert.equal((await x.state()).pending.length,0);const decision=x.recovery().find(row=>row.kind==='decision');assert.equal(decision.state,'retired');assert.equal(decision.seq,undefined);assert.deepEqual(decision.request,request);assert.equal((await x.files())[0].fileToken,x.token);assert.equal(x.posts.length,1);x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);}finally{x.f.feature.destroy();}
});

test('local retirement fences held file send and retry even if transport ignores abort',async()=>{
 for(const method of ['send','retry'])for(const outcome of ['success','error']){const x=await pendingFenceFixture();try{const initial=await x.start();let flight=initial.flight;if(method==='retry'){x.posts[0].reject(Error('synthetic offline'));await assert.rejects(flight,/offline/);({flight}=await x.retry());}const snap=initial.snapshot,post=x.posts.at(-1),before=x.reads();assert.deepEqual(x.f.feature.fencePeoplePending(snap),{state:'locally_retired',cancelled:1});assert.equal(post.options.signal.aborted,true);if(outcome==='success')post.resolve({seq:7});else post.reject(Object.assign(Error('offline'),{status:503}));await assert.rejects(flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.equal(x.reads(),before);assert.equal((await x.state()).pending[0].publication,snap.publication);assert.equal((await x.files())[0].fileToken,x.token);}finally{x.f.feature.destroy();}}
});

test('exact cleanup refuses malformed, replaced, vanished and storage-failure snapshots',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot:snap}=await x.start();for(const bad of [null,{}, {...snap,storageKey:'unrelated'}, {...snap,storageKey:snap.storageKey+'x'}, {...snap,value:'{'}, {...snap,publicationKey:'f'.repeat(16)}, {...snap,copyInstance:'2'.repeat(32)}, {...snap,instance:'other'}]){assert.equal(await x.clear(bad),false);assert.equal((await x.state()).pending[0].publication,snap.publication);}const altered={...snap,version:'different'};await assert.rejects(x.clear(altered),/identity/i);x.setFailure(true);await assert.rejects(x.clear(snap),/synthetic transaction failure/);x.setFailure(false);assert.equal((await x.state()).pending[0].publication,snap.publication);assert.equal((await x.files())[0].fileToken,x.token);assert.deepEqual(await x.clear(snap),{state:'retired'});await assert.rejects(x.clear(snap),/identity/i);assert.equal((await x.state()).pending.length,0);x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);}finally{x.f.feature.destroy();}
});

test('local retirement fences every matching flight while preserving newer pending requests',async()=>{
 const x=await pendingFenceFixture();try{const first=await x.start(),second=await x.retry();assert.deepEqual(await x.clear(first.snapshot),{state:'retired'});const newer=await x.start();assert.notEqual(newer.snapshot.publication,first.snapshot.publication);assert.notEqual(newer.snapshot.publicationKey,first.snapshot.publicationKey);assert.deepEqual(x.f.feature.fencePeoplePending(first.snapshot),{state:'locally_retired',cancelled:2});assert.equal(x.posts[0].options.signal.aborted,true);assert.equal(x.posts[1].options.signal.aborted,true);assert.equal(x.posts[2].options.signal.aborted,false);await assert.rejects(x.clear(first.snapshot),/identity/i);assert.equal((await x.state()).pending[0].publication,newer.snapshot.publication);x.posts[0].resolve({seq:2});x.posts[1].reject(Error('synthetic'));x.posts[2].resolve({seq:3});await assert.rejects(first.flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');await assert.rejects(second.flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.equal((await newer.flight).seq,3);assert.deepEqual(x.f.feature.fencePeoplePending(first.snapshot),{state:'locally_retired',cancelled:0});assert.equal((await x.files())[0].fileToken,x.token);}finally{x.f.feature.destroy();}
});

test('finishPeople reports storage failures and retains matching record',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start();x.posts[0].resolve({seq:2});const receipt=await flight;assert.equal(receipt.seq,2);x.setFailure(true);await assert.rejects(x.f.feature.finishPeople(receipt),/synthetic transaction failure/);x.setFailure(false);assert.equal((await x.state()).pending[0].publication,snapshot.publication);assert.equal((await x.files())[0].published,undefined);assert.deepEqual(await x.f.feature.finishPeople(receipt),{state:'completed',seq:2,filesConfirmed:true,draftCleared:true});assert.equal((await x.state()).pending.length,0);assert.equal((await x.files())[0].published,2);}finally{x.f.feature.destroy();}
});

test('exact pending helpers reject structurally ambiguous snapshot identities',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),value=JSON.stringify({request:{text:'synthetic',anchor:0,key:'2'.repeat(16),attachments:['3'.repeat(16)]}}),bad={storageKey:'scimux-people-file-pending:undefined:undefined:copy:undefined',value,publicationKey:'2'.repeat(16),text:'synthetic',attachments:['3'.repeat(16)]};x.values.set(bad.storageKey,value);assert.equal(await x.clear(bad),false);assert.deepEqual(x.f.feature.fencePeoplePending(bad),{state:'unavailable',cancelled:0});assert.equal(x.values.get(bad.storageKey),value);assert.equal((await x.state()).pending[0].publication,snapshot.publication);x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);}finally{x.f.feature.destroy();}
});

test('file fence leaves unrelated scope and text-only requests untouched',async()=>{
 const x=await pendingFenceFixture();try{const {flight:file,snapshot:old}=await x.start(),text=x.f.feature.sendPeople(x.key,'human text');text.catch(()=>{});await x.waitPost(2);assert.equal(x.posts.length,2);for(const update of [{binding:'other'}, {key:['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'f'.repeat(16)].join('/')}, {copyInstance:'4'.repeat(32)}, {instance:'other'}]){const identity={...old,...update,format:'legacy'},body=JSON.parse(old.value);body.instance=identity.instance;body.copyInstance=identity.copyInstance;identity.value=JSON.stringify(body);identity.storageKey=`scimux-people-file-pending:${identity.key}:${identity.instance}${identity.binding?':'+identity.binding:''}:copy:${identity.copyInstance}`;assert.deepEqual(x.f.feature.fencePeoplePending(identity),{state:'locally_retired',cancelled:0});}assert.equal(x.posts[0].options.signal.aborted,false);assert.equal(x.posts[1].options.signal,undefined);assert.deepEqual(x.f.feature.fencePeoplePending(old),{state:'locally_retired',cancelled:1});x.posts[0].reject(Error('synthetic'));x.posts[1].resolve({seq:3});await assert.rejects(file,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.equal((await text).seq,3);assert.equal((await x.state()).pending[0].publication,old.publication);}finally{x.f.feature.destroy();}
});

test('ordinary file request success and failure release their flight and preserve errors',async()=>{
 for(const outcome of ['success','error']){const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),error=Object.assign(Error('synthetic'),{status:409});if(outcome==='success'){x.posts[0].resolve({seq:2});const receipt=await flight;assert.equal(receipt.seq,2);assert.equal(receipt.peoplePending.publication,snapshot.publication);}else{x.posts[0].reject(error);await assert.rejects(flight,e=>e===error&&e.status===409);}assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:0});assert.equal(x.posts[0].options.signal.aborted,false);assert.equal((await x.state()).pending[0].publication,snapshot.publication);}finally{x.f.feature.destroy();}}
});

test('file publication abort propagates promptly and clears the flight registration',async()=>{
 const x=await pendingFenceFixture({abortOnSignal:true});try{const {flight,snapshot}=await x.start();assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:1});await assert.rejects(flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:0});assert.equal((await x.state()).pending[0].publication,snapshot.publication);}finally{x.f.feature.destroy();}
});

test('retirement settles ignored-abort send and retry before transport releases',async()=>{
 for(const mode of ['send','retry'])for(const late of ['success','error']){const x=await pendingFenceFixture();try{const initial=await x.start();let flight=initial.flight;if(mode==='retry'){x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);({flight}=await x.retry());}const post=x.posts.at(-1),reads=x.reads();assert.deepEqual(x.f.feature.fencePeoplePending(initial.snapshot),{state:'locally_retired',cancelled:1});assert.equal(post.options.signal.aborted,true);await assert.rejects(flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.deepEqual(x.f.feature.fencePeoplePending(initial.snapshot),{state:'locally_retired',cancelled:0});assert.equal((await x.state()).pending[0].publication,initial.snapshot.publication);if(late==='success')post.resolve({seq:8});else post.reject(Error('synthetic late error'));await new Promise(resolve=>setImmediate(resolve));assert.equal(x.reads(),reads);}finally{x.posts.forEach(post=>post.resolve({seq:1}));x.f.feature.destroy();}}
});

test('destroy promptly cancels owned ignored-abort file requests without retiring saved retry',async()=>{
 for(const late of ['success','error']){const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),post=x.posts[0];x.f.feature.destroy();assert.equal(post.options.signal.aborted,true);await assert.rejects(flight,e=>e.code==='PEOPLE_FEATURE_CLOSED');assert.equal((await x.state()).pending[0].publication,snapshot.publication);assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:0});if(late==='success')post.resolve({seq:3});else post.reject(Error('synthetic late'));await new Promise(resolve=>setImmediate(resolve));assert.equal((await x.files())[0].published,undefined);}finally{x.posts.forEach(post=>post.resolve({seq:1}));x.f.feature.destroy();}}
});

test('retiring duplicate old flights promptly leaves a newer publication running',async()=>{
 const x=await pendingFenceFixture();try{const first=await x.start(),second=await x.retry();assert.deepEqual(await x.clear(first.snapshot),{state:'retired'});const newer=await x.start();let outcomes=['pending','pending','pending'];const observed=[first.flight,second.flight,newer.flight].map((p,i)=>p.then(()=>{outcomes[i]='success';},e=>{outcomes[i]=e.code;}));assert.deepEqual(x.f.feature.fencePeoplePending(first.snapshot),{state:'locally_retired',cancelled:2});await Promise.all(observed.slice(0,2));assert.deepEqual(outcomes,['PEOPLE_LOCAL_RETIRED','PEOPLE_LOCAL_RETIRED','pending']);assert.equal(x.posts[2].options.signal.aborted,false);assert.deepEqual(x.f.feature.fencePeoplePending(first.snapshot),{state:'locally_retired',cancelled:0});assert.equal((await x.state()).pending[0].publication,newer.snapshot.publication);x.posts[0].resolve({seq:4});x.posts[1].reject(Error('synthetic'));x.posts[2].resolve({seq:5});await Promise.all(observed);assert.deepEqual(outcomes,['PEOPLE_LOCAL_RETIRED','PEOPLE_LOCAL_RETIRED','success']);assert.equal((await x.files())[0].fileToken,x.token);}finally{x.posts.forEach(p=>p.resolve({seq:1}));x.f.feature.destroy();}
});

test('destroy cancels a held retry while another feature instance remains independent',async()=>{
 const x=await pendingFenceFixture(),y=await pendingFenceFixture();try{const prior=await x.start();x.posts[0].reject(Error('synthetic'));await assert.rejects(prior.flight,/synthetic/);const retry=await x.retry(),other=await y.start();x.f.feature.destroy();await assert.rejects(retry.flight,e=>e.code==='PEOPLE_FEATURE_CLOSED');assert.equal(x.posts[1].options.signal.aborted,true);assert.equal(y.posts[0].options.signal.aborted,false);assert.equal((await x.state()).pending[0].publication,prior.snapshot.publication);x.posts[1].resolve({seq:1});y.posts[0].resolve({seq:2});assert.equal((await other.flight).seq,2);assert.equal((await y.state()).pending[0].publication,other.snapshot.publication);}finally{for(const v of [x,y]){v.posts.forEach(p=>p.resolve({seq:1}));v.f.feature.destroy();}}
});

test('destroy after explicit fence retains the retirement outcome',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start();assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:1});x.f.feature.destroy();await assert.rejects(flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.equal((await x.state()).pending[0].publication,snapshot.publication);}finally{x.posts.forEach(p=>p.resolve({seq:1}));x.f.feature.destroy();}
});

test('a transport rejection already queued cannot outrun an explicit fence',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start();x.posts[0].reject(Error('synthetic'));await Promise.resolve();assert.deepEqual(x.f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:1});await assert.rejects(flight,e=>e.code==='PEOPLE_LOCAL_RETIRED');assert.equal((await x.state()).pending[0].publication,snapshot.publication);}finally{x.posts.forEach(p=>p.resolve({seq:1}));x.f.feature.destroy();}
});

test('queued transport rejection and retirement preserve the actual ordering',async()=>{
 for(let ticks=0;ticks<8;ticks++){const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),failure=Object.assign(Error('synthetic'),{status:503}),observed=flight.then(()=>null,e=>e);x.posts[0].reject(failure);for(let i=0;i<ticks;i++)await Promise.resolve();const fenced=x.f.feature.fencePeoplePending(snapshot),result=await observed;if(fenced.cancelled)assert.equal(result.code,'PEOPLE_LOCAL_RETIRED');else assert.equal(result,failure);assert.equal((await x.state()).pending[0].publication,snapshot.publication);}finally{x.posts.forEach(p=>p.resolve({seq:1}));x.f.feature.destroy();}}
});

test('an old closed flight cannot affect a new request after rebinding',async()=>{
 const x=await pendingFenceFixture();try{const old=await x.start();x.f.feature.destroy();await assert.rejects(old.flight,e=>e.code==='PEOPLE_FEATURE_CLOSED');x.f.feature.bind();x.f.open('team/'+x.key);await x.f.feature.settled();const newer=await x.retry();assert.equal(x.posts[1].options.signal.aborted,false);x.posts[0].reject(Error('synthetic late failure'));await new Promise(resolve=>setImmediate(resolve));assert.equal(x.posts[1].options.signal.aborted,false);assert.equal((await x.state()).pending[0].publication,old.snapshot.publication);x.posts[1].resolve({seq:6});assert.equal((await newer.flight).seq,6);}finally{x.posts.forEach(p=>p.resolve({seq:1}));x.f.feature.destroy();}
});

test('retiring an old pending snapshot preserves a newer publication written concurrently',async()=>{
  const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'synthetic',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]);let removals=0,recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],release;
  const storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>{removals++;values.delete(k);}},driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:fn=>new Promise((resolve,reject)=>{release=()=>{try{const next=fn({files:[],recovery});recovery=next.recovery;resolve(next.value);}catch(error){reject(error);}};})},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{storage,peopleFileStore});
  try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const old={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'synthetic',attachments:[id]},next=JSON.parse(value);next.request.key='9'.repeat(16);const newer=JSON.stringify(next);const decision=f.feature.clearPeoplePending(old,{scope:'synthetic-scope',proof:{state:'locally_discarded'},current:()=>true});values.set(storageKey,newer);release();assert.equal(await decision,true);assert.equal(values.get(storageKey),newer);assert.equal(f.feature.pendingPeople().value,newer);assert.equal(f.feature.pendingPeople().publicationKey,'9'.repeat(16));assert.equal(f.feature.pendingPeople().locallyRetired,undefined);assert.equal(removals,0);assert.equal(recovery.find(row=>row.kind==='legacy-decision').snapshot.value,value);}finally{f.feature.destroy();}
});

test('explicit legacy People retirement records a durable decision without deleting its raw value',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'synthetic legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};
 let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const snapshot={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'synthetic legacy',attachments:[id]};const result=await f.feature.clearPeoplePending(snapshot,{scope:'synthetic-scope',proof:{state:'locally_discarded'},current:()=>true});assert.equal(result,true);assert.equal(values.get(storageKey),value);const saved=await peopleFileStore.listPeopleRecovery('synthetic-scope');assert.equal(saved.legacy.length,1);assert.equal(saved.legacy[0].state,'retired');assert.equal(saved.legacy[0].snapshot.value,value);assert.equal(f.feature.pendingPeople().locallyRetired,true);}finally{f.feature.destroy();}
});

test('a durably retired legacy People retry cannot be republished',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const snapshot={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'legacy',attachments:[id]};assert.equal(await f.feature.clearPeoplePending(snapshot,{scope:'synthetic-scope',proof:{state:'locally_discarded'},current:()=>true}),true);await assert.rejects(f.feature.retryPeople(),error=>error.code==='PEOPLE_LOCAL_RETIRED');assert.equal(posts,0);assert.equal(values.get(storageKey),value);}finally{f.feature.destroy();}
});

test('a fresh People feature restores the durable retirement of a preserved legacy retry',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),make=()=>nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 const first=make();let second;try{first.feature.tick();await first.feature.settled();first.open('team/'+key);await first.feature.settled();const snapshot={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'legacy',attachments:[id]};assert.equal(await first.feature.clearPeoplePending(snapshot,{scope:'synthetic-scope',proof:{state:'locally_discarded'},current:()=>true}),true);first.feature.destroy();second=make();second.feature.tick();await second.feature.settled();second.open('team/'+key);await second.feature.settled();await second.feature.refreshPeopleRecovery?.('synthetic-scope');assert.equal(second.feature.pendingPeople().locallyRetired,true);assert.equal(values.get(storageKey),value);}finally{first.feature.destroy();second?.feature.destroy();}
});

test('People file send waits for transactional publication admission before dispatch',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),values=new Map();let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,posts=0,prepared=0;
 const storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)},driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:fn=>{const next=fn({files:rows,recovery});if(hold&&next.recovery.some(row=>row.kind==='publication'&&row.state==='pending')&&!recovery.some(row=>row.kind==='publication'&&row.state==='pending'))return new Promise(resolve=>{release=()=>{rows=next.files;recovery=next.recovery;resolve(next.value);};});rows=next.files;recovery=next.recovery;return Promise.resolve(next.value);}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});
 const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},f=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();hold=true;const flight=f.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{prepared++;}});await new Promise(resolve=>setImmediate(resolve));assert.equal(posts,0);assert.equal(prepared,0);assert.equal(values.size,0);assert.equal(typeof release,'function');hold=false;release();const receipt=await flight;assert.equal(receipt.seq,7);assert.equal(posts,1);assert.equal(prepared,1);assert.equal(values.size,0);assert.equal(recovery.filter(row=>row.kind==='publication'&&row.state==='pending').length,1);}finally{f.feature.destroy();}
});

test('a new People feature reloads an uncertain transactional publication without dispatch',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy slot must not be written')},removeItem(){assert.fail('legacy slot must not be removed')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0;
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});
 const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;throw Error('synthetic offline');}return readAnswer([],0,false,view);},make=()=>nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 const first=make();let second;try{first.feature.tick();await first.feature.settled();first.open('team/'+key);await first.feature.settled();await assert.rejects(first.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}}),/offline/);first.feature.destroy();second=make();second.feature.tick();await second.feature.settled();second.open('team/'+key);await second.feature.settled();await second.feature.refreshPeopleRecovery(scope);const pending=second.feature.pendingPeople();assert.ok(pending);assert.equal(pending.format,'transactional');assert.equal(pending.text,'caption');assert.deepEqual(pending.attachments,[id]);assert.equal(posts,1);}finally{first.feature.destroy();second?.feature.destroy();}
});

test('explicit transactional People retry reuses its frozen request and completes only that publication',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy deletion')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=[];
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});
 const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));if(posts.length===1)throw Error('offline');return {seq:7};}return readAnswer([],0,false,view);},f=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}}),/offline/);const pending=f.feature.pendingPeople();assert.equal(pending.format,'transactional');const receipt=await f.feature.retryPeople();assert.equal(receipt.seq,7);assert.deepEqual(posts[1],posts[0]);assert.deepEqual(await f.feature.finishPeople(receipt),{state:'completed',seq:7,filesConfirmed:true,draftCleared:true});assert.equal(recovery.find(row=>row.publication===pending.publication&&row.kind==='decision').state,'completed');assert.equal((await peopleFileStore.list(scope))[0].published,7);assert.equal(f.feature.pendingPeople(),null);assert.equal(posts.length,2);}finally{f.feature.destroy();}
});

test('a queued transactional People receipt cannot finalize after its composer flight is fenced',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,current=true;
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:fn=>{const run=()=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;};return hold?new Promise((resolve,reject)=>{release=()=>{try{resolve(run());}catch(error){reject(error);}};}):Promise.resolve().then(run);}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});
 const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>path==='/api/team/subscriptions'?{...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}}:opts?.method==='POST'?{seq:7}:readAnswer([],0,false,view),f=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const receipt=await f.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}});hold=true;const operation=f.feature.finishPeople(receipt,{current:()=>current}),rejected=assert.rejects(operation,/cancel/i);current=false;release();await rejected;assert.equal(recovery.find(row=>row.kind==='publication').state,'pending');assert.equal(rows[0].published,undefined);}finally{f.feature.destroy();}
});

test('explicit confirmed legacy People retry records its actual receipt without deleting legacy bytes',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=[];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));return {seq:7};}return readAnswer([],0,false,view);},f=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const receipt=await f.feature.retryPeople();assert.equal(receipt.seq,7);assert.deepEqual(posts,[JSON.parse(value).request]);const result=await f.feature.finishPeople(receipt,{scope,current:()=>true});assert.deepEqual(result,{state:'completed',seq:7,filesConfirmed:false,draftCleared:false});assert.equal(values.get(storageKey),value);const state=await peopleFileStore.listPeopleRecovery(scope);assert.equal(state.legacy[0].state,'completed');assert.equal(state.legacy[0].seq,7);assert.equal(f.feature.pendingPeople().locallyRetired,true);assert.equal(posts.length,1);}finally{f.feature.destroy();}
});

test('transactional retirement fences an already dispatched People post without clearing newer data',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],release,snapshot,posts=0;
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),file={name:'saved.txt',type:'text/plain',size:2},token=await peopleFileStore.save(scope,id,file);await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});
 const view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([view],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return new Promise(resolve=>{release=resolve;});}return readAnswer([],0,false,view);},f=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore});let observed;
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const flight=f.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:value=>{snapshot=value;}});observed=flight.catch(error=>error);await new Promise(resolve=>setImmediate(resolve));assert.equal(posts,1);assert.equal(snapshot.format,'transactional');assert.deepEqual(f.feature.fencePeoplePending(snapshot),{state:'locally_retired',cancelled:1});const result=await f.feature.clearPeoplePending(snapshot,{scope,proof:{state:'locally_discarded'},current:()=>true});assert.equal(result.state,'retired');assert.equal(recovery.find(row=>row.kind==='decision').state,'retired');assert.equal(rows[0].file,file);release({seq:7});assert.equal((await observed).code,'PEOPLE_LOCAL_RETIRED');assert.equal(rows[0].published,undefined);}finally{if(release)release({seq:7});if(observed)await observed;f.feature.destroy();}
});

test('concurrent transactional People publications remain independently reviewable',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,keys:()=>[],getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'}),input={scope,peopleKey:key,head:draft.head,version:draft.version,copyInstance,binding,native:'',request:{key:'2'.repeat(16),text:'caption',anchor:0,attachments:[id]},files:[{id,fileToken:token,stageRevision:revision}]};
 const first=await peopleFileStore.beginPeoplePublication(input),second=await peopleFileStore.beginPeoplePublication({...input,request:{...input.request,key:'4'.repeat(16)}}),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};let selected='team/'+key;
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{storage,peopleFileStore,selectedNode:()=>selected});
 try{f.feature.tick();await f.feature.settled();f.open(selected);await f.feature.settled();await f.feature.refreshPeopleRecovery(scope);const found=f.feature.readRetainedPeoplePending({key,copyInstance,binding,owner:false});assert.equal(found.unavailable,false);assert.deepEqual(found.entries.filter(entry=>entry.format==='transactional').map(entry=>entry.publication).sort(),[first.publication,second.publication].sort());}finally{f.feature.destroy();}
});

test('People recovery keeps prior-binding transactional publications reviewable in the same copy',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,keys:()=>[],getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),publications=[];
 for(const binding of ['old','current']){const scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,token=await peopleFileStore.save(scope,id,{name:binding+'.txt',type:'text/plain',size:2});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:binding});const result=await peopleFileStore.beginPeoplePublication({scope,peopleKey:key,head:draft.head,version:draft.version,copyInstance,binding,native:'',request:{key:(binding==='old'?'2':'4').repeat(16),text:binding,anchor:0,attachments:[id]},files:[{id,fileToken:token,stageRevision:revision}]});publications.push(result.publication);}
 const scope=`people\0${key}\0binding:current\0copy:${copyInstance}\0`,view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:'current'}]):readAnswer([],0,false,view),undefined,undefined,{storage,peopleFileStore,selectedNode:()=> 'team/'+key});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await f.feature.refreshPeopleRecovery(scope);const result=f.feature.readRetainedPeoplePending({key,copyInstance,binding:'current',owner:false});assert.equal(result.unavailable,false);assert.deepEqual(result.entries.filter(entry=>entry.format==='transactional').map(entry=>entry.publication).sort(),publications.sort());assert.deepEqual(result.entries.filter(entry=>entry.format==='transactional').map(entry=>entry.binding).sort(),['current','old']);}finally{f.feature.destroy();}
});

test('text-only People send stays usable without replacing or deleting legacy retry storage',async()=>{
 const view={...base,access:'write'},slot='scimux-comment-retry:s/o/c/g',legacy=JSON.stringify({text:'older synthetic',anchor:0,key:'2'.repeat(16)}),values=new Map([[slot,legacy]]),storage={persistent:true,getItem:key=>values.get(key)??null,setItem:(key,value)=>values.set(key,value),removeItem:key=>values.delete(key)};let posts=0;
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore:null});
 try{f.feature.tick();await f.feature.settled();f.open();await f.feature.settled();assert.equal((await f.feature.sendPeople('s/o/c/g','new synthetic')).seq,7);assert.equal(posts,1);assert.equal(values.get(slot),legacy);}finally{f.feature.destroy();}
});

test('text-only People retry after reload uses the same durable publication key',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy deletion')}};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=[],random=1;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},peopleFileStore=createPeopleFileStore(driver),draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'});let freezes=0;const freeze=peopleFileStore.freezePeopleDraft;peopleFileStore.freezePeopleDraft=async(...args)=>{freezes++;return freeze(...args);};const frozen=await peopleFileStore.freezePeopleDraft({scope,text:'caption',...draft}),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},api=async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));if(posts.length===1)throw Error('offline');return {seq:7};}return readAnswer([],0,false,view);},make=()=>nativeViewFixture(api,undefined,n=>new Uint8Array(n).fill(random++),{storage,peopleFileStore}),admission={scope,head:frozen.head,version:frozen.version,current:()=>true,requireDurableAdmission:true};
 const first=make();let second;try{first.feature.tick();await first.feature.settled();first.open('team/'+key);await first.feature.settled();await assert.rejects(first.feature.sendPeople(key,'caption',undefined,'',admission),/offline/);const original=recovery.find(row=>row.kind==='text-publication'),next=recovery.find(row=>row.key==='allocator').next;first.feature.destroy();second=make();second.feature.tick();await second.feature.settled();second.open('team/'+key);await second.feature.settled();const result=await second.feature.sendPeople(key,'caption',undefined,'',admission);assert.equal(result.seq,7);assert.equal(posts.length,2);assert.deepEqual(posts[1],posts[0]);assert.equal(recovery.find(row=>row.kind==='text-decision').state,'completed');assert.equal(recovery.find(row=>row.kind==='text-decision').publication,original.publication);assert.equal(recovery.find(row=>row.key==='allocator').next,next);assert.equal(freezes,1);assert.equal(result.peopleTextDecision.identity.head,frozen.head);assert.equal(result.peopleTextDecision.identity.requestKey,posts[0].key);}finally{first.feature.destroy();second?.feature.destroy();}
});

test('readonly People cannot dispatch a legacy retry even when it remains reviewable',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:'2'.repeat(16),attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'read',people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.retryPeople(),/unavailable/i);assert.equal(posts,0);assert.equal(values.get(storageKey),value);}finally{f.feature.destroy();}
});

test('People retry rechecks writability after asynchronous recovery loading',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:'2'.repeat(16),attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0,hold=false,release,access='write';
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:fn=>{const run=()=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;};return hold?new Promise((resolve,reject)=>{release=()=>{try{resolve(run());}catch(error){reject(error);}};}):Promise.resolve().then(run);}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access,people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([{...view,access}],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,{...view,access});},undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();hold=true;const flight=f.feature.retryPeople(),rejected=assert.rejects(flight,/unavailable|cancel/i);await new Promise(resolve=>setImmediate(resolve));assert.equal(typeof release,'function');access='read';f.setTime(20000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.peopleContext().writable,false);hold=false;release();await rejected;assert.equal(posts,0);assert.equal(values.get(storageKey),value);}finally{if(release)release();f.feature.destroy();}
});

test('text-only People admission rechecks writability before dispatch',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,access='write',posts=0;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:fn=>{const run=()=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;};return hold?new Promise((resolve,reject)=>{release=()=>{try{resolve(run());}catch(error){reject(error);}};}):Promise.resolve().then(run);}},peopleFileStore=createPeopleFileStore(driver),draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'}),view={...base,server,owner,chat,generation,access,people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([{...view,access}],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,{...view,access});},undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();hold=true;const flight=f.feature.sendPeople(key,'caption',undefined,'',{scope,head:draft.head,version:draft.version,current:()=>true}),rejected=assert.rejects(flight,/cancel|unavailable/i);await new Promise(resolve=>setImmediate(resolve));assert.equal(typeof release,'function');access='read';f.setTime(20000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.peopleContext().writable,false);hold=false;release();await rejected;assert.equal(posts,0);assert.equal(recovery.some(row=>row.kind==='text-publication'),false);}finally{if(release)release();f.feature.destroy();}
});

test('People file admission rechecks writability before dispatch',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='e'.repeat(64),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy delete')}};let rows=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,access='write',posts=0;
 const driver={read:async()=>rows,readWrite:async fn=>{const next=fn(rows);rows=next.rows;return next.value;},writePeople:fn=>{const run=()=>{const next=fn({files:rows,recovery});rows=next.files;recovery=next.recovery;return next.value;};return hold?new Promise((resolve,reject)=>{release=()=>{try{resolve(run());}catch(error){reject(error);}};}):Promise.resolve().then(run);}},peopleFileStore=createPeopleFileStore(driver),token=await peopleFileStore.save(scope,id,{name:'saved.txt',type:'text/plain',size:1});await peopleFileStore.setStageRevision(scope,id,revision,token);const draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'}),view={...base,server,owner,chat,generation,access,people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return {...list([{...view,access}],[{id:server,delivery:'ok',people_files:'supported',people_file_binding:binding}]),people_attachments:{version:1,max_file_bytes:4194304,max_files:16,max_total_bytes:16777216}};if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,{...view,access});},undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();hold=true;const flight=f.feature.sendPeople(key,'caption',[id],'',{scope,head:draft.head,version:draft.version,files:[{id,fileToken:token,stageRevision:revision}],current:()=>true,onPrepared:()=>{}}),rejected=assert.rejects(flight,/cancel|unavailable/i);await new Promise(resolve=>setImmediate(resolve));assert.equal(typeof release,'function');access='read';f.setTime(20000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.peopleContext().writable,false);hold=false;release();await rejected;assert.equal(posts,0);assert.equal(recovery.some(row=>row.kind==='publication'),false);}finally{if(release)release();f.feature.destroy();}
});

test('a legacy decision finishing after its captured lifetime cannot update the new view cache',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,values=new Map([[storageKey,value]]),storage={persistent:true,getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:k=>values.delete(k)};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],release,current=true;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return new Promise(resolve=>{release=()=>resolve(next.value);});}},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const snapshot={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'legacy',attachments:[id]},operation=f.feature.clearPeoplePending(snapshot,{scope:'scope',proof:{state:'locally_discarded'},current:()=>current});assert.ok(recovery.some(row=>row.kind==='legacy-decision'));current=false;release();assert.equal(await operation,false);assert.equal(f.feature.pendingPeople().locallyRetired,undefined);assert.equal(values.get(storageKey),value);}finally{f.feature.destroy();}
});

test('an uncertain in-memory text publication is isolated from a new People copy',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/');let copy='1'.repeat(32),posts=[],random=1;
 const view=()=>({...base,server,owner,chat,generation,access:'write',people_copy_instance:copy}),f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view()],[{id:server,people_file_binding:'binding'}]);if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));if(posts.length===1)throw Error('offline');return {seq:7};}return readAnswer([],0,false,view());},undefined,n=>new Uint8Array(n).fill(random++),{peopleFileStore:null});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'old text'),/offline/);copy='2'.repeat(32);f.setTime(100000);f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();assert.equal(f.feature.pendingPeopleText(),null);assert.equal((await f.feature.sendPeople(key,'new text')).seq,7);assert.equal(posts.length,2);assert.equal(posts[1].text,'new text');assert.notEqual(posts[1].key,posts[0].key);}finally{f.feature.destroy();}
});

test('text-only People remains usable with honest feedback when transactional storage is unavailable',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`;let posts=0,feedback=[];
 const driver=createIndexedDBPeopleDriver({open(){throw Error('synthetic denied storage');}}),peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore,toast:message=>feedback.push(message)});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const result=await f.feature.sendPeople(key,'synthetic',undefined,'',{scope,head:'head',version:'version',current:()=>true});assert.equal(result.seq,7);assert.equal(posts,1);assert.ok(feedback.some(message=>/only while this page remains open/i.test(message)));}finally{f.feature.destroy();}
});

test('corrupt People recovery identity refuses text publication instead of masking the failure',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`;let posts=0,feedback=[];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>fn({files:[],recovery:[]}).value},peopleFileStore=createPeopleFileStore(driver),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance},f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore,toast:message=>feedback.push(message)});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'synthetic',undefined,'',{scope,head:'head',version:'version',current:()=>true}),/identity is unavailable/i);assert.equal(posts,0);assert.deepEqual(feedback,[]);}finally{f.feature.destroy();}
});

test('People file publication without captured transaction admission refuses dispatch',async()=>{
 const x=await pendingFenceFixture();try{await assert.rejects(x.f.feature.sendPeople(x.key,'synthetic',[x.id]),/recovery is unavailable/i);assert.equal(x.posts.length,0);assert.equal((await x.state()).pending.length,0);assert.equal((await x.files())[0].fileToken,x.token);}finally{x.f.feature.destroy();}
});

// Each claimed identity retains the transactional representation of the held send.
// A fence must compare the captured tuple, not just its IDB key and request bytes.
for (const [part, change] of [
  ['binding', s => ({...s,binding:'other',scope:s.scope.replace('binding:binding','binding:other')})],
  ...['server','owner','chat','generation'].map((name,index)=>[name,s=>{const parts=s.key.split('/');parts[index]=(index<2?'e'.repeat(32):'e'.repeat(16));const key=parts.join('/');return {...s,key,scope:s.scope.replace(s.key,key)};}]),
  ['scope', s => ({...s,scope:s.scope+'other'})],
  ['native', s => {const instance='2'.repeat(32),body=JSON.parse(s.value);body.instance=instance;return {...s,instance,value:JSON.stringify(body),scope:s.scope+'native:'+instance};}],
  ['copy', s => {const copyInstance='2'.repeat(32),body=JSON.parse(s.value);body.copyInstance=copyInstance;return {...s,copyInstance,value:JSON.stringify(body),scope:s.scope.replace(s.copyInstance,copyInstance)};}],
  ['publication', s => {const publication='f'.repeat(32)+':7';return {...s,publication,storageKey:'idb:'+publication};}],
  ['head', s => ({...s,head:'f'.repeat(32)+':8'})],
  ['version', s => ({...s,version:'f'.repeat(32)+':9'})],
]) {
  test(`transactional People fence leaves a changed claimed ${part} flight untouched`,async()=>{
    const x=await pendingFenceFixture();let flight;
    try {
      const sent=await x.start();flight=sent.flight;const claimed=change(sent.snapshot),result=x.f.feature.fencePeoplePending(claimed),aborted=x.posts[0].options.signal.aborted;
      const saved=await x.state(),files=await x.files();
      assert.equal(claimed.format,'transactional');
      assert.deepEqual({cancelled:result.cancelled,aborted,pending:saved.pending.map(row=>row.publication),token:files[0].fileToken,revision:files[0].stageRevision,published:files[0].published},
        {cancelled:0,aborted:false,pending:[sent.snapshot.publication],token:x.token,revision:x.revision,published:undefined},`changed ${part} must preserve the captured flight and stored data`);
      x.posts[0].resolve({seq:11});assert.equal((await flight).seq,11);
    } finally {x.posts.forEach(post=>post.resolve({seq:11}));x.f.feature.destroy();if(flight)await flight.catch(()=>{});}
  });
}

test('exact transactional fence cancels matching send and retry while another feature and text flight survive',async()=>{
  const x=await pendingFenceFixture(),y=await pendingFenceFixture();let text;
  try {
    await y.store.savePeopleDraft({scope:'separate synthetic scope',text:'another draft'});
    const first=await x.start(),retry=await x.retry(),other=await y.start();
    assert.notEqual(other.snapshot.publication,first.snapshot.publication);
    text=x.f.feature.sendPeople(x.key,'separate synthetic text');text.catch(()=>{});await x.waitPost(3);
    const result=x.f.feature.fencePeoplePending(first.snapshot);
    assert.equal(result.cancelled,2);assert.equal(x.posts[0].options.signal.aborted,true);assert.equal(x.posts[1].options.signal.aborted,true);
    assert.equal(x.posts[2].options.signal,undefined);assert.equal(y.posts[0].options.signal.aborted,false);
    await assert.rejects(first.flight,error=>error.code==='PEOPLE_LOCAL_RETIRED');await assert.rejects(retry.flight,error=>error.code==='PEOPLE_LOCAL_RETIRED');
    assert.equal((await x.state()).pending[0].publication,first.snapshot.publication);assert.equal((await y.state()).pending[0].publication,other.snapshot.publication);
    assert.equal((await x.files())[0].fileToken,x.token);assert.equal((await y.files())[0].fileToken,y.token);
    x.posts[0].resolve({seq:12});x.posts[1].reject(Error('late synthetic failure'));x.posts[2].resolve({seq:13});y.posts[0].resolve({seq:14});
    assert.equal((await text).seq,13);assert.equal((await other.flight).seq,14);
    assert.equal((await x.files())[0].published,undefined);assert.equal((await y.files())[0].published,undefined);
  } finally {for(const z of [x,y]){z.posts.forEach(post=>post.resolve({seq:1}));z.f.feature.destroy();}if(text)await text.catch(()=>{});}
});

test('legacy People retry fence matches the captured raw publication without requiring a format label',async()=>{
 const x=await pendingFenceFixture(),copyInstance='1'.repeat(32),storageKey=`scimux-people-file-pending:${x.key}::binding:copy:${copyInstance}`,value=JSON.stringify({instance:'',copyInstance,request:{key:'2'.repeat(16),text:'legacy synthetic',anchor:0,attachments:[x.id]}});let flight;
 try{x.values.set(storageKey,value);const snapshot=x.f.feature.pendingPeople();assert.equal(snapshot.format,'legacy');assert.equal(snapshot.value,value);({flight}=await x.retry());const {format,...unlabelled}=snapshot;assert.equal(format,'legacy');assert.deepEqual(x.f.feature.fencePeoplePending(unlabelled),{state:'locally_retired',cancelled:1});assert.equal(x.posts[0].options.signal.aborted,true);await assert.rejects(flight,error=>error.code==='PEOPLE_LOCAL_RETIRED');x.posts[0].resolve({seq:8});assert.equal(x.values.get(storageKey),value);assert.equal((await x.files())[0].fileToken,x.token);assert.equal((await x.files())[0].published,undefined);}finally{x.posts.forEach(post=>post.resolve({seq:1}));x.f.feature.destroy();if(flight)await flight.catch(()=>{});}
});

test('a frozen People text submission is not dispatched when durable admission becomes unavailable',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy deletion')}};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0,unavailable=false;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{if(unavailable)throw Object.assign(Error('synthetic storage unavailable'),{code:'PEOPLE_STORAGE_UNAVAILABLE'});const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},peopleFileStore=createPeopleFileStore(driver),draft=await peopleFileStore.savePeopleDraft({scope,text:'caption'}),frozen=await peopleFileStore.freezePeopleDraft({scope,text:'caption',...draft}),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,n=>new Uint8Array(n).fill(1),{storage,peopleFileStore});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();assert.ok(recovery.some(row=>row.kind==='draft'&&row.version===frozen.version&&row.text==='caption'));assert.ok(recovery.some(row=>row.kind==='draft'&&row.version===draft.version&&row.text==='caption'));unavailable=true;let error;try{await f.feature.sendPeople(key,'caption',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true});}catch(err){error=err;}assert.equal(posts,0,'unavailable durable admission must prevent dispatch');assert.match(error?.message||'',/unavailable/i);}finally{f.feature.destroy();}
});

test('unreadable durable People admission preserves the old request for explicit retry',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],files=[],unavailable=false,posts=[];
 const driver={read:async()=>files,readWrite:async fn=>{const result=fn(files);files=result.rows;return result.value;},writePeople:async fn=>{if(unavailable)throw Object.assign(Error('storage unavailable'),{code:'PEOPLE_STORAGE_UNAVAILABLE'});const result=fn({files,recovery});files=result.files;recovery=result.recovery;return result.value;}},store=createPeopleFileStore(driver),draft=await store.savePeopleDraft({scope,text:'older request'}),frozen=await store.freezePeopleDraft({scope,text:'older request',...draft}),request={key:'4'.repeat(16),text:'older request',anchor:0},identity={scope,peopleKey:key,copyInstance,binding,native:'',...frozen,request},saved=await store.beginPeopleTextPublication(identity);await store.save(scope,'0123456789abcdef',{name:'kept.txt',type:'text/plain',size:3});const before=JSON.stringify({recovery,files}),storage={persistent:true,getItem:()=>null,setItem(){assert.fail('legacy write')},removeItem(){assert.fail('legacy deletion')}};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{storage,peopleFileStore:store});
 try{unavailable=true;f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const admission={scope,...frozen,current:()=>true,requireDurableAdmission:true};await assert.rejects(f.feature.sendPeople(key,'older request',undefined,'',admission),/unavailable/i);assert.equal(posts.length,0);assert.equal(JSON.stringify({recovery,files}),before);unavailable=false;const receipt=await f.feature.sendPeople(key,'older request',undefined,'',admission);assert.equal(receipt.seq,7);assert.deepEqual(posts,[request]);assert.equal(receipt.peopleTextDecision.identity.publication,saved.publication);assert.equal(receipt.peopleTextDecision.identity.requestKey,request.key);assert.equal(files[0].file.name,'kept.txt');}finally{f.feature.destroy();}
});

test('required People text admission rejects missing capability, scope and cancellation before dispatch',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};
 for(const mode of ['no-store','no-begin','wrong-scope','cancelled','preflight']){
  let posts=0,reads=0;const store=mode==='no-store'?null:{listPeopleRecovery:async()=>{reads++;return {textPending:[],pending:[]};},...(mode==='no-begin'?{}:{beginPeopleTextPublication:async()=>{throw Error('unexpected admission');}})};
  const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore:store});
  try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const prior=reads,admission={scope:mode==='wrong-scope'?'wrong':scope,head:'head',version:'version',requireDurableAdmission:true,current:()=>mode!=='cancelled',preflightCurrent:()=>mode!=='preflight'};await assert.rejects(f.feature.sendPeople(key,'caption',undefined,'',admission),/unavailable|cancel/i);assert.equal(posts,0,mode);assert.equal(reads,prior,mode);}finally{f.feature.destroy();}
 }
});

test('required owner People text admission refuses a changed native instance before POST',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0n1\0current`,view={...base,server,owner,chat,generation,access:'owner',local_node:'n1',people_copy_instance:copyInstance};let native='current',posts=0,recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,entered;const ready=new Promise(resolve=>{entered=resolve;});
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const next=fn({files:[],recovery});recovery=next.recovery;return next.value;}},actual=createPeopleFileStore(driver),draft=await actual.savePeopleDraft({scope,text:'caption'}),frozen=await actual.freezePeopleDraft({scope,text:'caption',...draft}),store={...actual,listPeopleRecovery:async s=>{const state=await actual.listPeopleRecovery(s);if(hold){entered();await new Promise(resolve=>{release=resolve;});}return state;}};
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:binding}]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore:store,selectedNode:()=> 'n1',selectedUID:()=>chat,localNodes:()=>[{id:'other',instance_id:'unrelated'},{id:'n1',instance_id:native}]});
 try{f.feature.tick();await f.feature.settled();f.feature.setOwnerShare('n1',{node:'n1',uid:chat,server,generation,state:'active'});await f.feature.settled();hold=true;const flight=f.feature.sendPeople(key,'caption',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true}),rejected=assert.rejects(flight,/cancel/i);await ready;native='replacement';hold=false;release();await rejected;assert.equal(posts,0);assert.ok(recovery.some(row=>row.key==='head:'+frozen.head));}finally{if(release)release();f.feature.destroy();}
});

test('People recovery rejects invalid transactional records without exposing them as pending',async()=>{
 const scope='synthetic-scope',key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),request={key:'2'.repeat(16),text:'caption',anchor:0,attachments:['3'.repeat(16)]},row={scope,kind:'publication',state:'pending',publication:'a'.repeat(32)+':1',peopleKey:key,copyInstance,binding:'binding',native:'',request,files:[{id:'3'.repeat(16)}]};
 for(const invalid of [{...row,scope:'other'},{...row,files:[{id:'4'.repeat(16)}]}]){
  const store={listPeopleRecovery:async()=>({pending:[invalid],textPending:[],legacy:[]})},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});try{await assert.rejects(f.feature.refreshPeopleRecovery(scope),/unavailable/i);assert.equal(f.feature.pendingPeople(),null);}finally{f.feature.destroy();}
 }
});

test('People transactional completion validates scope and retirement without changing saved files',async()=>{
 const key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),revision='a'.repeat(64),dbRows=[],driverState=[{key:'allocator',epoch:'a'.repeat(32),next:1}];let files=dbRows,recovery=driverState;
 const driver={read:async()=>files,readWrite:async fn=>{const next=fn(files);files=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files,recovery});files=next.files;recovery=next.recovery;return next.value;}},store=createPeopleFileStore(driver),token=await store.save(scope,id,{name:'saved.txt',type:'text/plain',size:1});await store.setStageRevision(scope,id,revision,token);const draft=await store.savePeopleDraft({scope,text:'caption'}),request={key:'2'.repeat(16),text:'caption',anchor:0,attachments:[id]},created=await store.beginPeoplePublication({scope,peopleKey:key,copyInstance,binding,native:'',...draft,request,files:[{id,fileToken:token,stageRevision:revision}]}),snapshot={format:'transactional',scope,publication:created.publication,head:draft.head,version:draft.version,key,instance:'',copyInstance,binding,storageKey:'idb:'+created.publication,value:JSON.stringify({instance:'',copyInstance,request}),publicationKey:request.key,text:request.text,attachments:request.attachments},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});
 try{assert.equal(await f.feature.clearPeoplePending(snapshot,{scope:'other',proof:{state:'locally_discarded'},current:()=>true}),false);assert.equal(recovery.find(row=>row.publication===created.publication).state,'pending');const result=await f.feature.clearPeoplePending(snapshot,{scope,proof:{state:'locally_discarded'},current:()=>true});assert.equal(result.state,'retired');assert.equal(recovery.find(row=>row.publication===created.publication).state,'retired');assert.equal((await store.list(scope))[0].fileToken,token);}finally{f.feature.destroy();}
});

test('People recovery refuses unavailable and unauthorized retained refresh',async()=>{
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:null});try{await assert.rejects(f.feature.refreshPeopleRecovery('scope'),/unavailable/i);await assert.rejects(f.feature.refreshRetainedPeopleRecovery(null),/unavailable/i);assert.equal(f.feature.pendingPeople(),null);assert.equal(f.feature.pendingPeopleText(),null);}finally{f.feature.destroy();}
});

test('People retained recovery requires the exact selected copy and reads its actual store',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};let selected='team/'+key,recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},store=createPeopleFileStore(driver),f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:store,selectedNode:()=>selected});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const copy=f.feature.peopleContext();assert.equal(copy.owner,false);await f.feature.refreshRetainedPeopleRecovery(copy);selected='team/other';await assert.rejects(f.feature.refreshRetainedPeopleRecovery(copy),/unavailable/i);selected='team/'+key;await assert.rejects(f.feature.refreshRetainedPeopleRecovery({...copy,copyInstance:'2'.repeat(32)}),/unavailable/i);assert.equal(recovery.length,1);}finally{f.feature.destroy();}
});

test('owner retained People recovery validates native identity and destruction during its read',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',view={...base,server,owner,chat,generation,access:'owner',local_node:'n1',people_copy_instance:copyInstance};let native='current',recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],hold=false,release,entered;const ready=new Promise(resolve=>{entered=resolve;});
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},actual=createPeopleFileStore(driver),store={...actual,listRetainedPeopleRecovery:async input=>{const result=await actual.listRetainedPeopleRecovery(input);if(hold){entered();await new Promise(resolve=>{release=resolve;});}return result;}},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:store,selectedNode:()=> 'n1',selectedUID:()=>chat,localNodes:()=>[{id:'other',instance_id:'unrelated'},{id:'n1',instance_id:native}]});
 try{f.feature.tick();await f.feature.settled();f.feature.setOwnerShare('n1',{node:'n1',uid:chat,server,generation,state:'active'});await f.feature.settled();const copy=f.feature.peopleContext();assert.equal(copy.owner,true);await f.feature.refreshRetainedPeopleRecovery(copy);await assert.rejects(f.feature.refreshRetainedPeopleRecovery({...copy,copyInstance:'2'.repeat(32)}),/unavailable/i);native='';assert.equal(f.feature.pendingPeopleText(),null);await assert.rejects(f.feature.refreshRetainedPeopleRecovery(copy),/unavailable/i);native='current';hold=true;const flight=f.feature.refreshRetainedPeopleRecovery(copy);await ready;f.feature.destroy();hold=false;release();await flight;assert.equal(recovery.length,1);}finally{if(release)release();f.feature.destroy();}
});

test('People pending retirement updates only its exact durable cache entry',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),secondRequest={text:'synthetic',anchor:0,key:'9'.repeat(16),attachments:[x.id]},second=await x.store.beginPeoplePublication({scope:x.scope,peopleKey:x.key,copyInstance:'1'.repeat(32),binding:'binding',native:'',...x.draft,request:secondRequest,files:[{id:x.id,fileToken:x.token,stageRevision:x.revision}]});await x.f.feature.refreshPeopleRecovery(x.scope);assert.equal((await x.state()).pending.length,2);assert.deepEqual(await x.clear(snapshot),{state:'retired'});assert.equal(x.f.feature.pendingPeople().publication,second.publication);assert.equal((await x.state()).pending[0].publication,second.publication);assert.equal((await x.files())[0].fileToken,x.token);assert.equal(x.posts.length,1);x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);}finally{x.f.feature.destroy();}
});

test('retained People recovery maps an actual pending publication into review',async()=>{
 const x=await pendingFenceFixture();let flight,f;try{const started=await x.start();flight=started.flight;const [server,owner,chat,generation]=x.key.split('/'),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:'1'.repeat(32)};f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:'binding'}]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:x.store,selectedNode:()=> 'team/'+x.key});f.feature.tick();await f.feature.settled();f.open('team/'+x.key);await f.feature.settled();const copy=f.feature.peopleContext();await f.feature.refreshRetainedPeopleRecovery(copy);const result=f.feature.readRetainedPeoplePending(copy);assert.equal(result.entries.length,1);assert.equal(result.entries[0].publication,started.snapshot.publication);assert.equal(result.entries[0].value,started.snapshot.value);x.posts[0].reject(Error('synthetic offline'));await assert.rejects(flight,/offline/);}finally{f?.feature.destroy();x.f.feature.destroy();if(flight)await flight.catch(()=>{});}
});

test('People file admission refuses a transaction after feature destruction',async()=>{
 const x=await pendingFenceFixture(),begin=x.store.beginPeoplePublication;let checked=false;
 x.store.beginPeoplePublication=async input=>{x.f.feature.destroy();checked=true;assert.equal(input.current(),false);return begin(input);};
 try{await assert.rejects(x.f.feature.sendPeople(x.key,'synthetic',[x.id],'',{scope:x.scope,head:x.draft.head,version:x.draft.version,files:[{id:x.id,fileToken:x.token,stageRevision:x.revision}],current:()=>true,onPrepared:()=>assert.fail('no admission')}),/cancelled/i);assert.equal(checked,true);assert.equal(x.posts.length,0);assert.equal((await x.state()).pending.length,0);assert.equal((await x.files())[0].fileToken,x.token);}finally{x.f.feature.destroy();}
});

test('People retry stops when another action retires its pending publication during recovery',async()=>{
 const x=await pendingFenceFixture();let flight;try{const started=await x.start();flight=started.flight;x.posts[0].reject(Error('synthetic offline'));await assert.rejects(flight,/offline/);const read=x.store.listPeopleRecovery;let retired=false;x.store.listPeopleRecovery=async scope=>{if(!retired){retired=true;assert.deepEqual(await x.clear(started.snapshot),{state:'retired'});}return read(scope);};await assert.rejects(x.f.feature.retryPeople(),error=>error.code==='PEOPLE_LOCAL_RETIRED');assert.equal(x.posts.length,1);assert.equal((await read(x.scope)).pending.length,0);assert.equal((await x.files())[0].fileToken,x.token);}finally{x.f.feature.destroy();if(flight)await flight.catch(()=>{});}
});

test('People text admission refuses a transaction after feature destruction',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),scope=`people\0${key}\0`,view={...base,server,owner,chat,generation,access:'write'};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0,checked=false;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},actual=createPeopleFileStore(driver),draft=await actual.savePeopleDraft({scope,text:'saved'}),frozen=await actual.freezePeopleDraft({scope,text:'saved',...draft});let f;
 const store={...actual,beginPeopleTextPublication:async input=>{f.feature.destroy();checked=true;assert.equal(input.current(),false);return actual.beginPeopleTextPublication(input);}};
 f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore:store});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'saved',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true}),/cancelled/i);assert.equal(checked,true);assert.equal(posts,0);assert.equal(recovery.filter(row=>row.kind==='text-publication').length,0);assert.ok(recovery.some(row=>row.key==='head:'+frozen.head));}finally{f.feature.destroy();}
});

test('People pending retirement reports lost ownership after its committed store decision',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),decide=x.store.decidePeoplePublication;let current=true;x.store.decidePeoplePublication=async input=>{const result=await decide(input);current=false;return result;};assert.equal(await x.f.feature.clearPeoplePending(snapshot,{scope:x.scope,proof:{state:'locally_discarded'},current:()=>current}),false);assert.equal(x.recovery().find(row=>row.publication===snapshot.publication).state,'retired');assert.equal((await x.files())[0].fileToken,x.token);x.posts[0].reject(Error('synthetic'));await assert.rejects(flight,/synthetic/);}finally{x.f.feature.destroy();}
});

test('People completion refuses invalid receipts and unavailable transactional capability',async()=>{
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:null});try{assert.equal(await f.feature.finishPeople(null),false);assert.equal(await f.feature.finishPeople({seq:0,peoplePending:{}}),false);assert.equal(await f.feature.finishPeople({seq:1,peoplePending:{}},{current:'invalid'}),false);assert.equal(await f.feature.finishPeople({seq:1,peoplePending:{format:'transactional'}}),false);assert.equal(await f.feature.clearPeoplePending(null,{scope:'scope',proof:{state:'locally_discarded'},current:()=>true}),false);}finally{f.feature.destroy();}
});

test('People file confirmation updates only the matching durable cache entry',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start(),secondRequest={text:'synthetic',anchor:0,key:'9'.repeat(16),attachments:[x.id]},second=await x.store.beginPeoplePublication({scope:x.scope,peopleKey:x.key,copyInstance:'1'.repeat(32),binding:'binding',native:'',...x.draft,request:secondRequest,files:[{id:x.id,fileToken:x.token,stageRevision:x.revision}]});await x.f.feature.refreshPeopleRecovery(x.scope);x.posts[0].resolve({seq:7});const receipt=await flight,result=await x.f.feature.finishPeople(receipt);assert.equal(result.state,'completed');assert.equal(result.filesConfirmed,false);assert.equal(x.f.feature.pendingPeople().publication,second.publication);assert.equal((await x.state()).pending[0].publication,second.publication);assert.equal((await x.files())[0].fileToken,x.token);assert.equal(x.recovery().find(row=>row.publication===snapshot.publication).state,'completed');}finally{x.f.feature.destroy();}
});

test('People file confirmation reports lost ownership after its durable decision',async()=>{
 const x=await pendingFenceFixture();try{const {flight,snapshot}=await x.start();x.posts[0].resolve({seq:7});const receipt=await flight,decide=x.store.decidePeoplePublication;let current=true;x.store.decidePeoplePublication=async input=>{const result=await decide(input);current=false;return result;};assert.equal(await x.f.feature.finishPeople(receipt,{current:()=>current}),false);assert.equal(x.recovery().find(row=>row.publication===snapshot.publication).state,'completed');assert.equal((await x.files())[0].published,7);}finally{x.f.feature.destroy();}
});

test('People recovery loads completed legacy decisions without changing their raw retry',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`,id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,snapshot={key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'legacy',attachments:[id]},view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},store=createPeopleFileStore(driver);await store.recordLegacyPeopleDecision({scope,snapshot,proof:{state:'completed',seq:7,text:'legacy',stage_ids:[id]}});const storage={persistent:true,getItem:k=>k===storageKey?value:null,setItem(){assert.fail('legacy overwrite')},removeItem(){assert.fail('legacy delete')}},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view],[{id:server,people_file_binding:binding}]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:store,storage});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await f.feature.refreshPeopleRecovery(scope);const pending=f.feature.pendingPeople();assert.equal(pending.locallyRetired,true);assert.equal(pending.decision.state,'completed');assert.equal(pending.decision.seq,7);assert.equal(storage.getItem(storageKey),value);}finally{f.feature.destroy();}
});

test('People recovery stops before updating caches when destroyed during its store read',async()=>{
 let entered,release;const ready=new Promise(resolve=>{entered=resolve;}),store={listPeopleRecovery:async()=>{entered();await new Promise(resolve=>{release=resolve;});return {pending:[],textPending:[],legacy:[]};}},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});try{const pending=f.feature.refreshPeopleRecovery('scope');await ready;f.feature.destroy();release();assert.equal(await pending,undefined);assert.equal(f.feature.pendingPeople(),null);}finally{if(release)release();f.feature.destroy();}
});

test('People recovery ignores retained inventory that settles after destruction',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),scope=`people\0${key}\0copy:${copyInstance}\0`,view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance};let entered,release;
 const ready=new Promise(resolve=>{entered=resolve;}),store={listPeopleRecovery:async()=>({pending:[],textPending:[],legacy:[]}),listRetainedPeopleRecovery:async()=>{entered();await new Promise(resolve=>{release=resolve;});return [];}};
 const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:store});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const loading=f.feature.refreshPeopleRecovery(scope);await ready;f.feature.destroy();release();assert.equal(await loading,undefined);assert.equal(f.feature.pendingPeople(),null);}finally{if(release)release();f.feature.destroy();}
});

test('People legacy retirement reports lost ownership after recording the actual decision',async()=>{
 const key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),binding='binding',scope='scope',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'legacy',anchor:0,key:publicationKey,attachments:[id]}}),storageKey=`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,snapshot={format:'legacy',key,copyInstance,binding,instance:'',storageKey,value,publicationKey,text:'legacy',attachments:[id]};let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],current=true;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},actual=createPeopleFileStore(driver),store={...actual,recordLegacyPeopleDecision:async input=>{const result=await actual.recordLegacyPeopleDecision(input);current=false;return result;}},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});
 try{assert.equal(await f.feature.clearPeoplePending(snapshot,{scope,proof:{state:'locally_discarded'},current:()=>current}),false);assert.equal(recovery.find(row=>row.kind==='legacy-decision').state,'retired');assert.equal(snapshot.value,value);}finally{f.feature.destroy();}
});

test('legacy People retirement rejects unavailable or nonterminal decision results',async()=>{
 const key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'saved',anchor:0,key:publicationKey,attachments:[id]}}),snapshot={format:'legacy',key,copyInstance,binding,instance:'',storageKey:`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,value,publicationKey,text:'saved',attachments:[id]};
 for(const store of [{},{recordLegacyPeopleDecision:async()=>({state:'pending'})}]){const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});try{assert.equal(await f.feature.clearPeoplePending(snapshot,{scope:'scope',proof:{state:'locally_discarded'},current:()=>true}),false);assert.equal(snapshot.value,value);}finally{f.feature.destroy();}}
});

test('confirmed legacy People completion records the decision without confirming files',async()=>{
 const key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),binding='binding',id='3'.repeat(16),publicationKey='2'.repeat(16),value=JSON.stringify({instance:'',copyInstance,request:{text:'saved',anchor:0,key:publicationKey,attachments:[id]}}),snapshot={format:'legacy',key,copyInstance,binding,instance:'',storageKey:`scimux-people-file-pending:${key}::${binding}:copy:${copyInstance}`,value,publicationKey,text:'saved',attachments:[id]};let proof;
 const store={recordLegacyPeopleDecision:async input=>{proof=input.proof;return {state:'completed'};}},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});
 try{assert.deepEqual(await f.feature.finishPeople({seq:7,peoplePending:snapshot},{scope:'scope'}),{state:'completed',seq:7,filesConfirmed:false,draftCleared:false});assert.deepEqual(proof,{state:'completed',seq:7,text:'saved',stage_ids:[id]});let checks=0;assert.equal(await f.feature.finishPeople({seq:8,peoplePending:snapshot},{scope:'scope',current:()=>++checks===1}),false);assert.equal(proof.seq,8);assert.equal(snapshot.value,value);}finally{f.feature.destroy();}
});

test('People file completion works without a previously loaded cache',async()=>{
 const key=['a'.repeat(32),'b'.repeat(32),'c'.repeat(16),'d'.repeat(16)].join('/'),copyInstance='1'.repeat(32),binding='binding',scope='scope',id='3'.repeat(16),revision='a'.repeat(64);let files=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}];const driver={read:async()=>files,readWrite:async fn=>{const r=fn(files);files=r.rows;return r.value;},writePeople:async fn=>{const r=fn({files,recovery});files=r.files;recovery=r.recovery;return r.value;}},store=createPeopleFileStore(driver),token=await store.save(scope,id,{name:'saved.txt',type:'text/plain',size:1});await store.setStageRevision(scope,id,revision,token);const draft=await store.savePeopleDraft({scope,text:'caption'}),request={key:'2'.repeat(16),text:'caption',anchor:0,attachments:[id]},saved=await store.beginPeoplePublication({scope,peopleKey:key,copyInstance,binding,native:'',...draft,request,files:[{id,fileToken:token,stageRevision:revision}]}),pending={format:'transactional',scope,publication:saved.publication,head:draft.head,version:draft.version,key,instance:'',copyInstance,binding,storageKey:'idb:'+saved.publication,value:JSON.stringify({instance:'',copyInstance,request}),publicationKey:request.key,text:request.text,attachments:request.attachments},f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([]):readAnswer(),undefined,undefined,{peopleFileStore:store});
 try{const result=await f.feature.finishPeople({seq:7,peoplePending:pending});assert.equal(result.state,'completed');assert.equal(recovery.find(row=>row.publication===saved.publication).state,'completed');assert.equal((await store.list(scope))[0].published,7);}finally{f.feature.destroy();}
});

test('People text retry without copy or binding keeps the original durable request',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),scope=`people\0${key}\0`,view={...base,server,owner,chat,generation,access:'write'};delete view.people_copy_instance;let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=[];
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},store=createPeopleFileStore(driver),draft=await store.savePeopleDraft({scope,text:'caption'}),frozen=await store.freezePeopleDraft({scope,text:'caption',...draft}),request={key:'2'.repeat(16),text:'caption',anchor:0},identity={scope,peopleKey:key,copyInstance:'',binding:'',native:'',...frozen,request},saved=await store.beginPeopleTextPublication(identity),f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore:store});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'different',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true}),/unconfirmed/i);assert.equal(posts.length,0);assert.equal(f.feature.pendingPeopleText().publication,saved.publication);const receipt=await f.feature.sendPeople(key,'caption',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true});assert.equal(receipt.seq,7);assert.deepEqual(posts,[request]);assert.equal(receipt.peopleTextDecision.identity.publication,saved.publication);assert.equal(f.feature.pendingPeopleText(),null);}finally{f.feature.destroy();}
});

test('People text with an existing store remains sendable without a copy identity',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),scope=`people\0${key}\0`,view={...base,server,owner,chat,generation,access:'write'};delete view.people_copy_instance;let recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=0;
 const driver={read:async()=>[],readWrite:async fn=>fn([]).value,writePeople:async fn=>{const result=fn({files:[],recovery});recovery=result.recovery;return result.value;}},store=createPeopleFileStore(driver),draft=await store.savePeopleDraft({scope,text:'caption'}),frozen=await store.freezePeopleDraft({scope,text:'caption',...draft}),f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='POST'){posts++;return {seq:7};}return readAnswer([],0,false,view);},undefined,undefined,{peopleFileStore:store});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const context=f.feature.peopleContext();assert.equal(context.writable,true);assert.ok(!context.copyInstance);assert.ok(recovery.some(row=>row.key==='head:'+frozen.head));let error;try{await f.feature.sendPeople(key,'caption',undefined,'',{scope,...frozen,current:()=>true,requireDurableAdmission:true});}catch(err){error=err;}assert.equal(posts,1,'the existing-store text path should not depend on retained-file copy identity');assert.equal(error,undefined);}finally{f.feature.destroy();}
});

test('page-only People retry refuses different text and repeats the original request',async()=>{
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),view={...base,server,owner,chat,generation,access:'write'};const posts=[];
 const f=nativeViewFixture(async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view]);if(opts?.method==='POST'){posts.push(JSON.parse(opts.body));if(posts.length===1)throw Error('synthetic uncertain response');return {seq:7};}return readAnswer([],0,false,view);},undefined,n=>new Uint8Array(n).fill(2),{peopleFileStore:null});
 try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();await assert.rejects(f.feature.sendPeople(key,'first message'),/uncertain/);await assert.rejects(f.feature.sendPeople(key,'newer message'),/unconfirmed/i);assert.equal(posts.length,1);assert.equal((await f.feature.sendPeople(key,'first message')).seq,7);assert.deepEqual(posts[1],posts[0]);}finally{f.feature.destroy();}
});

test('People recovery loads text for missing and invalid copy identities and inventories valid copies',async()=>{
 for(const copy of [undefined,7,'bad-copy','1'.repeat(32)]){
  const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copy},scope=`people\0${key}${copy?'\0copy:'+copy:''}\0`;let inventory=0;
  const store={listPeopleRecovery:async()=>({pending:[],textPending:[{request:{key:'2'.repeat(16),text:'saved',anchor:0}}],legacy:[]}),listRetainedPeopleRecovery:async input=>{inventory++;assert.equal(input.copyInstance,copy);return [];}};
  const f=nativeViewFixture(async path=>path==='/api/team/subscriptions'?list([view]):readAnswer([],0,false,view),undefined,undefined,{peopleFileStore:store});
  try{f.feature.tick();await f.feature.settled();f.open('team/'+key);await f.feature.settled();const result=await f.feature.refreshPeopleRecovery(scope);assert.equal(result.textPending[0].request.text,'saved');assert.equal(f.feature.pendingPeopleText().request.text,'saved');assert.equal(inventory,copy==='1'.repeat(32)?1:0);}finally{f.feature.destroy();}
 }
});

async function durableTextRetirementGuestFixture({room=false}={}) {
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),copyInstance='1'.repeat(32),binding='binding',scope=`people\0${key}\0binding:${binding}\0copy:${copyInstance}\0`;let files=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],random=0,serverBinding=binding;const posts=[],waiters=[];
 const driver={read:async()=>files,readWrite:async fn=>{const next=fn(files);files=next.rows;return next.value;},writePeople:async fn=>{const next=fn({files,recovery});files=next.files;recovery=next.recovery;return next.value;}},store=createPeopleFileStore(driver),draft=await store.savePeopleDraft({scope,text:'saved'}),capture=await store.freezePeopleDraft({scope,text:'saved',...draft}),expected={peopleKey:key,copyInstance,binding,native:'',...capture,request:{text:'saved',anchor:0,key:'2'.repeat(16)}},created=await store.beginPeopleTextPublication({scope,...expected});await store.save(scope,'3'.repeat(16),{name:'kept.txt',type:'text/plain',size:1});
 const storageValues=new Map([['synthetic-legacy','unchanged']]),storage={persistent:true,getItem:k=>storageValues.get(k)??null,setItem:(k,v)=>storageValues.set(k,v),removeItem:()=>assert.fail('legacy deletion')},view={...base,server,owner,chat,generation,access:'write',people_copy_instance:copyInstance,...(room?{kind:'group',title:'seminar',members:[{seat:owner,access:'write'}],usage:{log_bytes:98,log_max:100,blob_bytes:0,blob_max:100,blobs:0,blobs_max:10}}:{})};
 const api=async(path,opts)=>{if(path==='/api/team/subscriptions')return list([view],[{id:server,people_file_binding:serverBinding}]);if(opts?.method==='POST'){assert.equal(path,`/api/team/subscriptions/${key}/comments`);return new Promise((resolve,reject)=>{posts.push({body:JSON.parse(opts.body),resolve,reject});for(const wake of waiters.splice(0))wake();});}assert.ok(!opts?.method||opts.method==='GET');assert.ok(path.startsWith('/api/team/subscriptions/'));return readAnswer([],0,false,view);};
 const make=async(selectedKey=key)=>{let f;f=nativeViewFixture(api,undefined,n=>new Uint8Array(n).fill(++random),{storage,peopleFileStore:store,selectedNode:()=>f?.selected()||''});f.feature.tick();await f.feature.settled();f.open('team/'+selectedKey);await f.feature.settled();assert.equal(f.selected(),'team/'+selectedKey);assert.equal(f.feature.peopleContext()?.key,selectedKey);await f.feature.refreshPeopleRecovery(scope);return f;};
 const waitPost=async count=>{while(posts.length<count)await new Promise(resolve=>waiters.push(resolve));};
 return {store,scope,key,copyInstance,binding,draft,capture,expected,publication:created.publication,posts,waitPost,make,view,setBinding:value=>{serverBinding=value;},storageValues,recovery:()=>recovery,files:()=>files,admission:{scope,...capture,current:()=>true,requireDurableAdmission:true}};
}

for(const outcome of ['success','failure']) test(`guest ignores late ${outcome} from an explicitly retired text flight`,async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;
 try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);assert.deepEqual(x.posts[0].body,x.expected.request);
  const retired=await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});assert.equal(retired.state,'retired');const newer=await x.store.savePeopleDraft({scope:x.scope,text:'saved',head:x.draft.head,expected:x.draft.version}),before=JSON.stringify(x.recovery()),files=JSON.stringify(x.files());
  if(outcome==='success')x.posts[0].resolve({seq:7});else x.posts[0].reject(Error('synthetic late failure'));await assert.rejects(flight);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(JSON.stringify(x.files()),files);assert.ok(x.recovery().some(row=>row.key==='head:'+newer.head&&row.version===newer.version));assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'retired');assert.equal(x.posts.length,1);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

test('stale guest retry after another graph retires its exact text request refuses a fresh publication',async()=>{
 const x=await durableTextRetirementGuestFixture(),first=await x.make(),second=await x.make();let flight,settled=false;
 try{assert.equal(first.feature.pendingPeopleText().publication,x.publication);assert.equal(second.feature.pendingPeopleText().publication,x.publication);assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});const before=JSON.stringify(x.recovery());
  flight=first.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.then(()=>{settled=true;},()=>{settled=true;});for(let i=0;i<4&&!settled&&!x.posts.length;i++)await new Promise(resolve=>setImmediate(resolve));assert.equal(x.posts.length,0);assert.equal(settled,true,'retry must settle without a network request');await assert.rejects(flight,/retired|review|changed/i);assert.equal(x.posts.length,0);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{x.posts.forEach(post=>post.reject(Error('fixture cleanup')));if(flight)await Promise.race([flight.catch(()=>{}),new Promise(resolve=>setImmediate(resolve))]);first.feature.destroy();second.feature.destroy();}
});

// D6 (G9b, G10 dry run): a room's 507 on a People text means nothing was stored. The
// composer's send must not leave the text in "Review unconfirmed People text"; it sets
// the room-full state and the message says so.
test('D6: a room answers a People text 507 with the room-full state, and no unconfirmed text is left for review', async () => {
  const x = await durableTextRetirementGuestFixture({room:true}), f = await x.make();
  let flight;
  try {
    flight = f.feature.sendPeople(x.key, 'saved', undefined, '', x.admission);
    flight.catch(() => {});
    await x.waitPost(1);
    x.posts[0].reject(Object.assign(new Error('{"error":"quota"}'), { status: 507 }));
    const rejection = await flight.then(() => null, error => error);
    assert.equal(rejection?.message, 'This group is full — ask the server operator', 'the room says it is full');
    assert.equal(f.feature.peopleContext().writable, false, 'the composer is off while the group is full');
    assert.equal(f.feature.pendingPeopleText(), null, 'the refused text is not offered as an unconfirmed retry');
    assert.deepEqual((await x.store.listPeopleRecovery(x.scope)).textPending, [], 'the durable retry is retired, not left pending');
  } finally {
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    if (flight) await flight.catch(() => {});
    f.feature.destroy();
  }
});

test('D6 pin: a 507 from a chat that is not a room keeps the ordinary error and its durable retry', async () => {
  const x = await durableTextRetirementGuestFixture(), f = await x.make();
  let flight;
  try {
    flight = f.feature.sendPeople(x.key, 'saved', undefined, '', x.admission);
    flight.catch(() => {});
    await x.waitPost(1);
    x.posts[0].reject(Object.assign(new Error('{"error":"quota"}'), { status: 507 }));
    const rejection = await flight.then(() => null, error => error);
    assert.equal(rejection?.status, 507, 'the ordinary error comes through');
    assert.equal((await x.store.listPeopleRecovery(x.scope)).textPending.length, 1, 'the ordinary path keeps its durable retry, as before');
  } finally {
    x.posts.forEach(post => post.reject(Error('fixture cleanup')));
    if (flight) await flight.catch(() => {});
    f.feature.destroy();
  }
});

test('fresh explicit text send after retirement uses a new key and leaves the old decision',async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;
 try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});const newer=await x.store.savePeopleDraft({scope:x.scope,text:'fresh message'});flight=f.feature.sendPeople(x.key,'fresh message',undefined,'',{scope:x.scope,...newer,current:()=>true,requireDurableAdmission:true});flight.catch(()=>{});await x.waitPost(1);assert.notEqual(x.posts[0].body.key,x.expected.request.key);assert.equal(x.posts[0].body.text,'fresh message');assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'retired');x.posts[0].resolve({seq:8});assert.equal((await flight).seq,8);assert.equal(x.posts.length,1);
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

test('reloaded guest preserves an exact retired text decision and unrelated copy pending',async()=>{
 const x=await durableTextRetirementGuestFixture(),old=await x.make();let fresh;
 try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');const otherScope=`people\0${x.key}\0binding:other\0copy:${'5'.repeat(32)}\0`,draft=await x.store.savePeopleDraft({scope:otherScope,text:'other copy'}),other=await x.store.beginPeopleTextPublication({scope:otherScope,peopleKey:x.key,copyInstance:'5'.repeat(32),binding:'other',native:'',...draft,request:{text:'other copy',anchor:0,key:'6'.repeat(16)}});await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});old.feature.destroy();fresh=await x.make();assert.equal(fresh.feature.pendingPeopleText(),null);assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'retired');assert.equal(x.recovery().find(row=>row.publication===other.publication).state,'pending');assert.equal(x.posts.length,0);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{old.feature.destroy();fresh?.feature.destroy();}
});

test('durable text retry is explicit and uses the original immutable key exactly once',async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;
 try{assert.equal(x.posts.length,0);assert.equal(f.feature.pendingPeopleText().publication,x.publication);await new Promise(resolve=>setImmediate(resolve));assert.equal(x.posts.length,0);flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);assert.deepEqual(x.posts[0].body,x.expected.request);x.posts[0].resolve({seq:7});assert.equal((await flight).seq,7);assert.equal(x.posts.length,1);assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'completed');assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

for(const first of ['complete','retire']) test(`guest text ${first} first fences the competing terminal outcome`,async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;
 try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);const args={scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true};
  if(first==='complete'){x.posts[0].resolve({seq:7});assert.equal((await flight).seq,7);const decision=await x.store.retirePeopleTextPublication(args);assert.equal(decision.state,'completed');assert.equal(decision.seq,7);}else{assert.equal((await x.store.retirePeopleTextPublication(args)).state,'retired');const before=JSON.stringify(x.recovery());x.posts[0].resolve({seq:7});await assert.rejects(flight);assert.equal(JSON.stringify(x.recovery()),before);}
  assert.equal(x.posts.length,1);assert.equal(x.recovery().filter(row=>row.publication===x.publication&&row.kind==='text-decision').length,1);assert.equal(x.files()[0].file.name,'kept.txt');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

for(const outcome of ['success','failure']) test(`late ${outcome} for retired text leaves a newer publication and another generation intact`,async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;
 try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});
  const newerDraft=await x.store.savePeopleDraft({scope:x.scope,text:'saved',head:x.draft.head,expected:x.draft.version}),newer=await x.store.beginPeopleTextPublication({scope:x.scope,peopleKey:x.key,copyInstance:x.copyInstance,binding:x.binding,native:'',...newerDraft,request:{text:'saved',anchor:0,key:'7'.repeat(16)}}),parts=x.key.split('/');parts[3]='e'.repeat(16);const otherKey=parts.join('/'),otherScope=`people\0${otherKey}\0binding:${x.binding}\0copy:${x.copyInstance}\0`,otherDraft=await x.store.savePeopleDraft({scope:otherScope,text:'other generation'}),other=await x.store.beginPeopleTextPublication({scope:otherScope,peopleKey:otherKey,copyInstance:x.copyInstance,binding:x.binding,native:'',...otherDraft,request:{text:'other generation',anchor:0,key:'8'.repeat(16)}}),before=JSON.stringify(x.recovery());
  if(outcome==='success')x.posts[0].resolve({seq:7});else x.posts[0].reject(Error('synthetic late error'));await assert.rejects(flight);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.recovery().find(row=>row.publication===newer.publication).state,'pending');assert.equal(x.recovery().find(row=>row.publication===other.publication).state,'pending');assert.equal(x.posts.length,1);assert.equal(x.files()[0].file.name,'kept.txt');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

for(const reason of ['destroy','current-loss']) test(`guest queued text retirement preserves all pending rows after ${reason}`,async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');const original=x.store.retirePeopleTextPublication;let release,entered,current=true;const ready=new Promise(resolve=>{entered=resolve;});const queued=(async()=>{entered();await new Promise(resolve=>{release=resolve;});return original({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>current});})();await ready;const before=JSON.stringify(x.recovery());if(reason==='destroy')f.feature.destroy();current=false;release();await assert.rejects(queued,/cancel|closed|current/i);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.posts.length,0);}finally{f.feature.destroy();}
});

for(const changed of ['binding','copy','server','owner','chat','generation']) test(`guest does not expose old pending text after ${changed} changes`,async()=>{
 const x=await durableTextRetirementGuestFixture(),first=await x.make();let next;
 try{assert.equal(first.feature.pendingPeopleText().publication,x.publication);first.feature.destroy();if(changed==='binding')x.setBinding('replacement');else if(changed==='copy')x.view.people_copy_instance='5'.repeat(32);else x.view[changed]='f'.repeat(changed==='server'||changed==='owner'?32:16);
  const selected=[x.view.server,x.view.owner,x.view.chat,x.view.generation].join('/');next=await x.make(selected);assert.equal(next.selected(),'team/'+selected);assert.equal(next.feature.peopleContext()?.key,selected);assert.equal(next.feature.pendingPeopleText(),null);assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'pending');assert.equal(x.posts.length,0);assert.equal(x.files()[0].file.name,'kept.txt');
 }finally{first.feature.destroy();next?.feature.destroy();}
});

test('committed old text decision survives navigation without mutating replacement view',async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();try{assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');const newer=await x.store.savePeopleDraft({scope:x.scope,text:'new view text',head:x.draft.head,expected:x.draft.version}),result=await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});assert.equal(result.state,'retired');const before=JSON.stringify(x.recovery());f.navigate('local');assert.equal(f.selected(),'local');await new Promise(resolve=>setImmediate(resolve));assert.equal(JSON.stringify(x.recovery()),before);assert.ok(x.recovery().some(row=>row.key==='head:'+newer.head&&row.version===newer.version));assert.equal(x.recovery().find(row=>row.publication===x.publication).state,'retired');assert.equal(x.posts.length,0);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');}finally{f.feature.destroy();}
});

test('explicit local text retirement records only the reviewed guest identity without requests',async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();try{assert.equal(f.feature.pendingPeopleText().publication,x.publication);assert.equal(typeof x.store.retirePeopleTextPublication,'function','future text retirement API is not implemented');const before=x.recovery().map(row=>structuredClone(row)),files=JSON.stringify(x.files()),result=await x.store.retirePeopleTextPublication({scope:x.scope,publication:x.publication,expected:x.expected,current:()=>true});assert.equal(result.state,'retired');const decision=x.recovery().find(row=>row.publication===x.publication);assert.equal(decision.kind,'text-decision');assert.equal(decision.state,'retired');assert.deepEqual(decision.request,x.expected.request);assert.deepEqual(x.recovery().filter(row=>row!==decision),before.filter(row=>row.publication!==x.publication));assert.equal(JSON.stringify(x.files()),files);assert.equal(x.posts.length,0);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');}finally{f.feature.destroy();}
});

async function retainedTextGuestAdapterFixture({mode='received',oldBinding=false,copyInstance='1'.repeat(32),ownerNative='2'.repeat(32)}={}) {
 const server='a'.repeat(32),owner='b'.repeat(32),chat='c'.repeat(16),generation='d'.repeat(16),key=[server,owner,chat,generation].join('/'),isOwner=mode==='owner-ended',native=isOwner?ownerNative:'',binding='current',savedBinding=oldBinding?'old':binding,scope=`people\0${key}\0binding:${savedBinding}${copyInstance?'\0copy:'+copyInstance:''}\0${isOwner?'n1\0'+native:''}`;let selected=isOwner?'n1':'',instance=native,view={...base,server,owner,chat,generation,access:isOwner?'owner':mode==='readonly'?'read':'write',state:mode.includes('ended')?'ended':'live',...(isOwner?{local_node:'n1'}:{}),people_copy_instance:copyInstance},currentBinding=binding,featureOff=false,files=[],recovery=[{key:'allocator',epoch:'a'.repeat(32),next:1}],posts=[],requests=0,writeCount=0,gate=null;
 const writePeople=async fn=>{writeCount++;const next=fn({files,recovery});files=next.files;recovery=next.recovery;return next.value;},driver={read:async()=>files,readWrite:async fn=>{const next=fn(files);files=next.rows;return next.value;},writePeople},actual=createPeopleFileStore(driver),draft=await actual.savePeopleDraft({scope,text:'saved'}),capture=await actual.freezePeopleDraft({scope,text:'saved',...draft}),request={key:'3'.repeat(16),text:'saved',anchor:0},admitted=await actual.beginPeopleTextPublication({scope,peopleKey:key,copyInstance,binding:savedBinding,native,...capture,request}),row=structuredClone(recovery.find(item=>item.publication===admitted.publication));await actual.save(scope,'4'.repeat(16),{name:'kept.txt',type:'text/plain',size:1});
 const store={...actual,async listRetainedPeopleRecovery(input){const result=await actual.listRetainedPeopleRecovery(input);if(gate?.point==='discovery'&&input.kind==='text-publication'){gate.entered();await gate.wait;}return result;},async retirePeopleTextPublication(input){if(gate?.point==='before'){gate.entered();await gate.wait;}const result=await actual.retirePeopleTextPublication(input);if(gate?.point==='after'){gate.entered();await gate.wait;}return result;}},values=new Map([['synthetic-legacy','unchanged']]),storage={persistent:true,keys:()=>[...values.keys()],getItem:k=>values.get(k)??null,setItem:(k,v)=>values.set(k,v),removeItem:()=>assert.fail('legacy deletion')};
 const api=async(path,opts)=>{requests++;if(path==='/api/team/subscriptions'){if(featureOff)throw Object.assign(Error('synthetic off'),{status:404});return list([view],[{id:server,people_file_binding:currentBinding}]);}if(opts?.method&&opts.method!=='GET'){posts.push({path,method:opts.method});throw Error('unexpected publication or control');}return readAnswer([],0,false,view);};
 const selectedNode=()=>selected,localNodes=()=>[{id:'n1',instance_id:instance,ended_at:''}];
 const make=async()=>{const graph=nativeViewFixture(api,undefined,undefined,{storage,peopleFileStore:store,selectedNode,selectedUID:()=>chat,localNodes,panel:{select:id=>{selected=id;}}});graph.feature.tick();await graph.feature.settled();if(!isOwner){graph.open('team/'+key);await graph.feature.settled();}return graph;};const f=await make();
 const hold=point=>{let release,entered;const wait=new Promise(resolve=>{release=resolve;}),ready=new Promise(resolve=>{entered=resolve;});gate={point,wait,entered};return {ready,release};};
 return {f,make,actual,store,row,draft,capture,scope,key,copyInstance,native,posts,values,selectedNode,localNodes,recovery:()=>recovery,files:()=>files,requests:()=>requests,writes:()=>writeCount,context:()=>isOwner?f.feature.localReviewContexts()[0]:f.feature.peopleContext(),setSelected:value=>{selected=value;},setNative:value=>{instance=value;},setView:value=>{view={...view,...value};},setBinding:value=>{currentBinding=value;},setOff:value=>{featureOff=value;},hold};
}

for(const mode of ['received','readonly','received-ended','owner-ended']) for(const oldBinding of [false,true]) test(`guest discovers and retires ${oldBinding?'prior':'current'} binding text in ${mode}`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode,oldBinding}),{f}=x;try{const copy=x.context(),before=JSON.stringify(x.recovery()),files=JSON.stringify(x.files());assert.ok(copy);if(mode==='owner-ended'){assert.equal(f.feature.peopleContext(),null);assert.equal(copy.binding,'current');assert.equal(x.row.binding,oldBinding?'old':'current');}
  assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');await f.feature.refreshRetainedPeopleRecovery(copy);const result=f.feature.readRetainedPeopleTextPending(copy);assert.equal(result.unavailable,false);assert.ok(result.entries.some(row=>row.publication===x.row.publication&&row.binding===x.row.binding));assert.equal(JSON.stringify(x.recovery()),before);const reviewed=result.entries.find(row=>row.publication===x.row.publication),original=structuredClone(reviewed);reviewed.request.text='caller mutation';reviewed.request.key='f'.repeat(16);reviewed.binding='changed';assert.equal(x.recovery().find(row=>row.publication===x.row.publication).request.text,'saved');const reread=f.feature.readRetainedPeopleTextPending(copy),again=reread.entries.find(row=>row.publication===x.row.publication);assert.deepEqual(again,original);
  const retired=await f.feature.retirePeopleText(x.row,{current:()=>true});assert.equal(retired.state,'retired');assert.equal(x.recovery().find(row=>row.publication===x.row.publication).state,'retired');assert.equal(JSON.stringify(x.files()),files);assert.equal(x.values.get('synthetic-legacy'),'unchanged');assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

for(const change of ['server','owner','chat','generation','copy','native','missing-copy','caller-false','destroy','navigation']) test(`guest text retirement refuses ${change} before mutating the store`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{const copy=x.context();assert.ok(copy);assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const row=structuredClone(x.row);if(['server','owner','chat','generation'].includes(change)){const parts=row.peopleKey.split('/'),index=['server','owner','chat','generation'].indexOf(change);parts[index]='f'.repeat(parts[index].length);row.peopleKey=parts.join('/');}if(change==='copy')row.copyInstance='f'.repeat(32);if(change==='missing-copy')row.copyInstance='';if(change==='native')x.setNative('9'.repeat(32));if(change==='destroy')f.feature.destroy();if(change==='navigation')x.setSelected('other');const before=JSON.stringify(x.recovery()),writes=x.writes();
  await assert.rejects(()=>f.feature.retirePeopleText(row,{current:()=>change!=='caller-false'}),/identity|current|cancel|closed|unavailable|review/i);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.writes(),writes);assert.deepEqual(x.posts,[]);assert.equal(x.values.get('synthetic-legacy'),'unchanged');
 }finally{f.feature.destroy();}
});

for(const change of ['server','owner','chat','generation','copy','binding','native','navigation','destroy','caller-false','rebind']) test(`guest queued text retirement cancels on ${change}`,{timeout:5000},async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;let release;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const gate=x.hold('before');release=gate.release;let current=true;const before=JSON.stringify(x.recovery()),flight=f.feature.retirePeopleText(x.row,{current:()=>current});flight.catch(()=>{});await gate.ready;
  if(['server','owner','chat','generation','copy','binding'].includes(change)){if(change==='copy')x.setView({people_copy_instance:'9'.repeat(32)});else if(change==='binding')x.setBinding('replacement');else x.setView({[change]:'f'.repeat(change==='server'||change==='owner'?32:16)});f.setTime(20000);f.feature.tick();await f.feature.settled();}if(change==='native')x.setNative('9'.repeat(32));if(change==='navigation')x.setSelected('other');if(change==='destroy')f.feature.destroy();if(change==='caller-false')current=false;if(change==='rebind'){f.feature.destroy();f.feature.bind();}release();await assert.rejects(flight,/identity|current|cancel|closed|unavailable|review/i);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);
 }finally{if(release)release();f.feature.destroy();}
});

for(const outcome of ['retired','completed']) test(`guest text retirement repeats exact ${outcome} outcome without extra mutation`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');if(outcome==='completed')await x.actual.finishPeopleTextPublication({scope:x.scope,publication:x.row.publication,expected:x.row,seq:7});const first=await f.feature.retirePeopleText(x.row,{current:()=>true}),before=JSON.stringify(x.recovery());assert.equal(first.state,outcome);if(outcome==='completed')assert.equal(first.seq,7);assert.deepEqual(await f.feature.retirePeopleText(x.row,{current:()=>true}),first);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

for(const change of ['navigation','server','owner','chat','generation','copy','binding','native','destroy','rebind','caller-false']) test(`guest keeps committed text decision and protects ${change} after await`,{timeout:5000},async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;let release;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const gate=x.hold('after');release=gate.release;let current=true;const flight=f.feature.retirePeopleText(x.row,{current:()=>current});flight.catch(()=>{});await gate.ready;assert.equal(x.recovery().find(row=>row.publication===x.row.publication).state,'retired');const before=JSON.stringify(x.recovery());
  if(change==='navigation')x.setSelected('other');if(['server','owner','chat','generation','copy','binding'].includes(change)){if(change==='copy')x.setView({people_copy_instance:'9'.repeat(32)});else if(change==='binding')x.setBinding('replacement');else x.setView({[change]:'f'.repeat(change==='server'||change==='owner'?32:16)});f.setTime(20000);f.feature.tick();await f.feature.settled();}if(change==='native')x.setNative('9'.repeat(32));if(change==='destroy')f.feature.destroy();if(change==='rebind'){f.feature.destroy();f.feature.bind();}if(change==='caller-false')current=false;const newView=f.feature.pendingPeopleText();release();assert.deepEqual(await flight,{state:'retired'});assert.deepEqual(f.feature.pendingPeopleText(),newView);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.recovery().find(row=>row.publication===x.row.publication).state,'retired');assert.deepEqual(x.posts,[]);assert.equal(x.values.get('synthetic-legacy'),'unchanged');
 }finally{if(release)release();f.feature.destroy();}
});

test('two guest graphs share an exact durable text retirement without implicit retry',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'received'}),first=x.f,second=await x.make();try{assert.equal(typeof first.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const result=await second.feature.retirePeopleText(x.row,{current:()=>true});assert.equal(result.state,'retired');const before=JSON.stringify(x.recovery());await assert.rejects(first.feature.sendPeople(x.key,'saved',undefined,'',{scope:x.scope,...x.capture,current:()=>true,requireDurableAdmission:true}),/retired|review|changed|identity/i);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);assert.equal(x.files()[0].file.name,'kept.txt');
 }finally{first.feature.destroy();second.feature.destroy();}
});

for(const change of ['server','owner','chat','generation','copy','native','navigation','destroy']) test(`retained text guest reader refuses ${change} context`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');const copy={...x.context()};await f.feature.refreshRetainedPeopleRecovery(copy);if(['server','owner','chat','generation'].includes(change)){const parts=copy.key.split('/'),index=['server','owner','chat','generation'].indexOf(change);parts[index]='f'.repeat(parts[index].length);copy.key=parts.join('/');}if(change==='copy')copy.copyInstance='9'.repeat(32);if(change==='native')x.setNative('9'.repeat(32));if(change==='navigation')x.setSelected('other');if(change==='destroy')f.feature.destroy();const result=f.feature.readRetainedPeopleTextPending(copy);assert.deepEqual(result.entries,[]);if(change!=='native')assert.equal(result.unavailable,true);assert.equal(x.recovery().find(row=>row.publication===x.row.publication).state,'pending');assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

for(const outcome of ['success','failure']) for(const edit of ['same','different']) test(`guest adapter retirement fences late ${outcome} and preserves ${edit} newer text`,{timeout:5000},async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const snapshot=structuredClone(x.recovery().find(row=>row.publication===x.publication));flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);assert.deepEqual(x.posts[0].body,x.expected.request);assert.equal((await f.feature.retirePeopleText(snapshot,{current:()=>true})).state,'retired');
  const newerText=edit==='same'?'saved':'different',newer=await x.store.savePeopleDraft({scope:x.scope,text:newerText,head:x.draft.head,expected:x.draft.version}),saved=await x.store.beginPeopleTextPublication({scope:x.scope,peopleKey:x.key,copyInstance:x.copyInstance,binding:x.binding,native:'',...newer,request:{key:'7'.repeat(16),text:newerText,anchor:0}}),otherScope=`people\0other\0`,otherDraft=await x.store.savePeopleDraft({scope:otherScope,text:'other'}),other=await x.store.beginPeopleTextPublication({scope:otherScope,peopleKey:x.key,copyInstance:'5'.repeat(32),binding:'other',native:'',...otherDraft,request:{key:'8'.repeat(16),text:'other',anchor:0}}),before=JSON.stringify(x.recovery());
  if(outcome==='success')x.posts[0].resolve({seq:7});else x.posts[0].reject(Error('synthetic late'));await assert.rejects(flight);assert.equal(JSON.stringify(x.recovery()),before);assert.equal(x.recovery().find(row=>row.publication===saved.publication).state,'pending');assert.equal(x.recovery().find(row=>row.publication===other.publication).state,'pending');assert.equal(x.posts.length,1);assert.equal(x.files()[0].file.name,'kept.txt');assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

for(const order of ['completion-first','retirement-first']) test(`guest adapter ${order} reports only the actual text terminal outcome`,{timeout:5000},async()=>{
 const x=await durableTextRetirementGuestFixture(),f=await x.make();let flight;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const snapshot=structuredClone(x.recovery().find(row=>row.publication===x.publication));flight=f.feature.sendPeople(x.key,'saved',undefined,'',x.admission);flight.catch(()=>{});await x.waitPost(1);
  if(order==='completion-first'){x.posts[0].resolve({seq:7});assert.equal((await flight).seq,7);const result=await f.feature.retirePeopleText(snapshot,{current:()=>true});assert.equal(result.state,'completed');assert.equal(result.seq,7);}else{assert.equal((await f.feature.retirePeopleText(snapshot,{current:()=>true})).state,'retired');const before=JSON.stringify(x.recovery());x.posts[0].resolve({seq:7});await assert.rejects(flight);assert.equal(JSON.stringify(x.recovery()),before);}
  assert.equal(x.recovery().filter(row=>row.kind==='text-decision'&&row.publication===x.publication).length,1);assert.equal(x.posts.length,1);assert.equal(x.storageValues.get('synthetic-legacy'),'unchanged');
 }finally{x.posts.forEach(p=>p.reject(Error('fixture cleanup')));if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

for(const field of ['scope','publication','binding','head','version','request.key','request.text','request.anchor']) test(`guest text retirement rejects changed reviewed ${field}`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const row=structuredClone(x.row),target=field.startsWith('request.')?row.request:row,key=field.startsWith('request.')?field.slice(8):field;target[key]=key==='anchor'?1:'changed';const before=JSON.stringify(x.recovery());await assert.rejects(()=>f.feature.retirePeopleText(row,{current:()=>true}),/identity|current|cancel|closed|unavailable|review|conflict/i);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

for(const value of [undefined,null,false,1]) test(`guest text retirement requires a current callback ${String(value)}`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'received'}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const before=JSON.stringify(x.recovery()),writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(x.row,{current:value}),/identity|current|cancel|closed|unavailable|review/i);assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

for(const change of ['server','generation','copy','binding','native','navigation','destroy']) test(`guest discards stale retained text discovery after ${change}`,{timeout:5000},async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;let release;try{assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');const original=x.context(),gate=x.hold('discovery');release=gate.release;const flight=f.feature.refreshRetainedPeopleRecovery(original);flight.catch(()=>{});await gate.ready;
  if(change==='navigation')x.setSelected('other');else if(change==='destroy')f.feature.destroy();else if(change==='native')x.setNative('9'.repeat(32));else {if(change==='copy')x.setView({people_copy_instance:'9'.repeat(32)});else if(change==='binding')x.setBinding('replacement');else x.setView({[change]:'f'.repeat(change==='server'?32:16)});f.setTime(20000);f.feature.tick();await f.feature.settled();}release();await flight.catch(()=>{});const after=f.feature.readRetainedPeopleTextPending(original);assert.deepEqual(after.entries,[]);assert.equal(x.recovery().find(row=>row.publication===x.row.publication).state,'pending');assert.deepEqual(x.posts,[]);
 }finally{if(release)release();f.feature.destroy();}
});

for(const snapshot of [null,undefined,{},'',42,[]]) test(`guest text retirement rejects invalid snapshot ${String(snapshot)}`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const before=JSON.stringify(x.recovery()),writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(snapshot,{current:()=>true}),/identity|unavailable|invalid|review/i);assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

for(const [name,options] of [['missing',undefined],['null',null],['wrong type',42],['empty',{}],['null current',{current:null}],['wrong current',{current:'yes'}]]) test(`guest text retirement rejects ${name} options`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');const before=JSON.stringify(x.recovery()),writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(x.row,options),/identity|current|unavailable|invalid|review/i);assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

test('guest text retirement rejects unavailable Store capability before admission',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');delete x.store.retirePeopleTextPublication;const before=JSON.stringify(x.recovery()),writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(x.row,{current:()=>true}),/unavailable|recovery/i);assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

for(const variant of ['null','undefined','empty','wrong-owner-type','other-owner','binding','key','other-key','empty-copy-instance','copy','copy-type']) test(`retained text guest reader rejects invalid ${variant} copy`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');const good=x.context();await f.feature.refreshRetainedPeopleRecovery(good);let bad={...good};if(variant==='null')bad=null;else if(variant==='undefined')bad=undefined;else if(variant==='empty')bad={};else if(variant==='wrong-owner-type')bad.owner='yes';else if(variant==='other-owner')bad.owner=false;else if(variant==='binding')bad.binding='replacement';else if(variant==='key')bad.key='invalid';else if(variant==='other-key')bad.key='f'.repeat(32)+'/'+good.key.split('/').slice(1).join('/');else if(variant==='empty-copy-instance')bad.copyInstance='';else if(variant==='copy')bad.copyInstance='9'.repeat(32);else bad.copyInstance=42;const before=JSON.stringify(x.recovery()),writes=x.writes();assert.deepEqual(f.feature.readRetainedPeopleTextPending(bad),{entries:[],unavailable:true});assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

for(const state of ['destroyed']) test(`disabled guest ${state} rejects text retirement and unavailable retained read`,async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');const copy=x.context();if(state==='off'){x.setOff(true);f.setTime(20000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.tabHTML(false),'');}else f.feature.destroy();const before=JSON.stringify(x.recovery()),writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(x.row,{current:()=>true}),/closed|unavailable|cancel|off|identity/i);assert.deepEqual(f.feature.readRetainedPeopleTextPending(copy),{entries:[],unavailable:true});assert.equal(x.writes(),writes);assert.equal(JSON.stringify(x.recovery()),before);assert.deepEqual(x.posts,[]);}finally{f.feature.destroy();}
});

test('offline known owner copy permits local retained text discovery and retirement',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true}),f=x.f;try{const copy=x.context(),before=structuredClone(x.recovery()),files=JSON.stringify(x.files()),legacy=x.values.get('synthetic-legacy');assert.equal(f.feature.peopleContext(),null);assert.equal(copy.copyInstance,x.copyInstance);assert.equal(x.row.native,x.native);x.setOff(true);f.setTime(20000);f.feature.tick();await f.feature.settled();assert.equal(f.feature.tab.tabHTML(false),'');assert.deepEqual(x.posts,[]);const requests=x.requests();
  assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');await f.feature.refreshRetainedPeopleRecovery(copy);const result=f.feature.readRetainedPeopleTextPending(copy);assert.equal(result.unavailable,false);assert.deepEqual(result.entries.find(row=>row.publication===x.row.publication),x.row);assert.equal((await f.feature.retirePeopleText(x.row,{current:()=>true})).state,'retired');const decision=x.recovery().find(row=>row.publication===x.row.publication);assert.deepEqual(decision,{...x.row,key:'text-decision:'+x.row.publication,kind:'text-decision',state:'retired'});assert.deepEqual(x.recovery().filter(row=>row!==decision),before.filter(row=>row.publication!==x.row.publication));assert.equal(JSON.stringify(x.files()),files);assert.equal(x.values.get('synthetic-legacy'),legacy);assert.equal(x.requests(),requests);assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

test('ended live owner can review and retire prior-binding text with an empty copy instance',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true,copyInstance:''}),f=x.f;try{const copy=x.context(),before=structuredClone(x.recovery()),files=JSON.stringify(x.files()),legacy=x.values.get('synthetic-legacy'),requests=x.requests();assert.equal(f.feature.peopleContext(),null);assert.equal(copy.copyInstance,'');assert.equal(copy.binding,'current');assert.equal(x.row.copyInstance,'');assert.equal(x.row.binding,'old');assert.equal(x.row.native,x.native);assert.equal(f.feature.pendingPeopleText(),null);
  assert.equal(typeof f.feature.readRetainedPeopleTextPending,'function','future retained text guest API is not implemented');assert.equal(typeof f.feature.retirePeopleText,'function','future text retirement guest API is not implemented');await f.feature.refreshRetainedPeopleRecovery(copy);const result=f.feature.readRetainedPeopleTextPending(copy);assert.equal(result.unavailable,false);assert.deepEqual(result.entries.find(row=>row.publication===x.row.publication),x.row);assert.equal(f.feature.readRetainedPeoplePending(copy).unavailable,true);assert.equal((await f.feature.retirePeopleText(x.row,{current:()=>true})).state,'retired');const decision=x.recovery().find(row=>row.publication===x.row.publication);assert.deepEqual(decision,{...x.row,key:'text-decision:'+x.row.publication,kind:'text-decision',state:'retired'});assert.deepEqual(x.recovery().filter(row=>row!==decision),before.filter(row=>row.publication!==x.row.publication));assert.equal(f.feature.pendingPeopleText(),null);assert.equal(JSON.stringify(x.files()),files);assert.equal(x.values.get('synthetic-legacy'),legacy);assert.equal(x.requests(),requests);assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

async function textRetirementCacheFixture() {
 const x=await durableTextRetirementGuestFixture(),f=await x.make(),otherScope=`people\0${x.key}\0binding:old\0copy:${x.copyInstance}\0`,otherDraft=await x.store.savePeopleDraft({scope:otherScope,text:'prior binding'}),other=await x.store.beginPeopleTextPublication({scope:otherScope,peopleKey:x.key,copyInstance:x.copyInstance,binding:'old',native:'',...otherDraft,request:{key:'9'.repeat(16),text:'prior binding',anchor:0}}),copy=f.feature.peopleContext();assert.equal(f.selected(),'team/'+x.key);assert.equal(copy.key,x.key);await f.feature.refreshPeopleRecovery(x.scope);await f.feature.refreshRetainedPeopleRecovery(copy);assert.equal(f.feature.pendingPeopleText().publication,x.publication);assert.deepEqual(f.feature.readRetainedPeopleTextPending(copy).entries.map(row=>row.publication).sort(),[x.publication,other.publication].sort());return {...x,f,copy,other,otherDraft};
}

test('guest retirement clears exact current text cache while preserving retained prior binding',async()=>{
 const x=await textRetirementCacheFixture(),f=x.f;try{const old=structuredClone(x.recovery().find(row=>row.publication===x.publication)),prior=structuredClone(x.recovery().find(row=>row.publication===x.other.publication)),files=JSON.stringify(x.files()),legacy=x.storageValues.get('synthetic-legacy'),newer=await x.store.savePeopleDraft({scope:x.scope,text:'newer editable',head:x.draft.head,expected:x.draft.version});assert.equal((await f.feature.retirePeopleText(old,{current:()=>true})).state,'retired');assert.equal(f.feature.pendingPeopleText(),null);const retained=f.feature.readRetainedPeopleTextPending(x.copy);assert.equal(retained.unavailable,false);assert.deepEqual(retained.entries,[prior]);assert.equal(x.recovery().find(row=>row.publication===old.publication).state,'retired');assert.deepEqual(x.recovery().find(row=>row.publication===prior.publication),prior);assert.ok(x.recovery().some(row=>row.key==='head:'+newer.head&&row.version===newer.version));assert.equal(JSON.stringify(x.files()),files);assert.equal(x.storageValues.get('synthetic-legacy'),legacy);assert.equal(x.posts.length,0);}finally{f.feature.destroy();}
});

test('late retired-text callback preserves a refreshed newer same-scope pending cache', {timeout:5000},async()=>{
 const x=await textRetirementCacheFixture(),f=x.f,retire=x.store.retirePeopleTextPublication;let release,entered,flight;const ready=new Promise(resolve=>{entered=resolve;});x.store.retirePeopleTextPublication=async args=>{const result=await retire(args);entered();await new Promise(resolve=>{release=resolve;});return result;};
 try{const old=structuredClone(x.recovery().find(row=>row.publication===x.publication)),files=JSON.stringify(x.files()),legacy=x.storageValues.get('synthetic-legacy');flight=f.feature.retirePeopleText(old,{current:()=>true});flight.catch(()=>{});await ready;assert.equal(x.recovery().find(row=>row.publication===old.publication).state,'retired');const draft=await x.store.savePeopleDraft({scope:x.scope,text:'newer message'}),capture=await x.store.freezePeopleDraft({scope:x.scope,text:'newer message',...draft}),newer=await x.store.beginPeopleTextPublication({scope:x.scope,peopleKey:x.key,copyInstance:x.copyInstance,binding:x.binding,native:'',...capture,request:{key:'8'.repeat(16),text:'newer message',anchor:0}});await f.feature.refreshPeopleRecovery(x.scope);await f.feature.refreshRetainedPeopleRecovery(x.copy);assert.equal(f.feature.pendingPeopleText().publication,newer.publication);assert.deepEqual(f.feature.readRetainedPeopleTextPending(x.copy).entries.map(row=>row.publication).sort(),[newer.publication,x.other.publication].sort());const before=JSON.stringify(x.recovery());release();assert.equal((await flight).state,'retired');assert.equal(f.feature.pendingPeopleText().publication,newer.publication);assert.deepEqual(f.feature.readRetainedPeopleTextPending(x.copy).entries.map(row=>row.publication).sort(),[newer.publication,x.other.publication].sort());assert.equal(JSON.stringify(x.recovery()),before);assert.equal(JSON.stringify(x.files()),files);assert.equal(x.storageValues.get('synthetic-legacy'),legacy);assert.equal(x.posts.length,0);
 }finally{if(release)release();if(flight)await flight.catch(()=>{});f.feature.destroy();}
});

test('guest retains and locally retires prior-binding text for an opaque colon native owner',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true,ownerNative:'synthetic:native'}),f=x.f;
 try{
  const copy=x.context(),before=structuredClone(x.recovery()),files=JSON.stringify(x.files()),legacy=x.values.get('synthetic-legacy'),requests=x.requests();
  assert.equal(x.selectedNode(),'n1');assert.deepEqual(x.localNodes().find(node=>node.id===x.selectedNode()),{id:'n1',instance_id:'synthetic:native',ended_at:''});
  assert.equal(f.feature.peopleContext(),null);assert.deepEqual(copy,{key:x.key,copyInstance:x.copyInstance,binding:'current',owner:true});assert.equal(x.row.binding,'old');assert.equal(x.row.native,'synthetic:native');assert.deepEqual(x.recovery().find(row=>row.publication===x.row.publication),x.row);
  await assert.doesNotReject(()=>f.feature.refreshRetainedPeopleRecovery(copy));const retained=f.feature.readRetainedPeopleTextPending(copy);assert.equal(retained.unavailable,false);const reviewed=retained.entries.find(row=>row.publication===x.row.publication);assert.deepEqual(reviewed,x.row);
  assert.deepEqual(await f.feature.retirePeopleText(reviewed,{current:()=>true}),{state:'retired'});const decision=x.recovery().find(row=>row.publication===x.row.publication);assert.deepEqual(decision,{...x.row,key:'text-decision:'+x.row.publication,kind:'text-decision',state:'retired'});assert.deepEqual(x.recovery().filter(row=>row!==decision),before.filter(row=>row.publication!==x.row.publication));assert.equal(JSON.stringify(x.files()),files);assert.equal(x.values.get('synthetic-legacy'),legacy);assert.equal(x.requests(),requests);assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

test('guest rejects prior text retirement when opaque colon native owner is replaced',async()=>{
 const x=await retainedTextGuestAdapterFixture({mode:'owner-ended',oldBinding:true,ownerNative:'synthetic:native'}),f=x.f;
 try{
  const copy=x.context();assert.equal(x.selectedNode(),'n1');assert.equal(x.localNodes().find(node=>node.id===x.selectedNode()).instance_id,x.row.native);assert.equal(x.row.native,'synthetic:native');assert.equal(x.row.binding,'old');assert.deepEqual(copy,{key:x.key,copyInstance:x.copyInstance,binding:'current',owner:true});assert.equal(f.feature.peopleContext(),null);
  await assert.doesNotReject(()=>f.feature.refreshRetainedPeopleRecovery(copy));const reviewed=f.feature.readRetainedPeopleTextPending(copy).entries.find(row=>row.publication===x.row.publication);assert.deepEqual(reviewed,x.row);
  x.setNative('replacement:native');assert.equal(x.localNodes().find(node=>node.id===x.selectedNode()).instance_id,'replacement:native');const before=structuredClone(x.recovery()),files=JSON.stringify(x.files()),legacy=x.values.get('synthetic-legacy'),requests=x.requests();
  await assert.doesNotReject(()=>f.feature.refreshRetainedPeopleRecovery(copy));const retained=f.feature.readRetainedPeopleTextPending(copy);assert.equal(retained.unavailable,false);assert.ok(!retained.entries.some(row=>row.publication===x.row.publication));const writes=x.writes();await assert.rejects(()=>f.feature.retirePeopleText(reviewed,{current:()=>true}),/identity|current|cancel|unavailable|review/i);assert.equal(x.writes(),writes);assert.deepEqual(x.recovery(),before);assert.equal(JSON.stringify(x.files()),files);assert.equal(x.values.get('synthetic-legacy'),legacy);assert.equal(x.requests(),requests);assert.deepEqual(x.posts,[]);
 }finally{f.feature.destroy();}
});

function noticeSlice(html) {
  const end = String(html).indexOf("</div>");
  return end < 0 ? "" : String(html).slice(0, end + 6);
}
function noticeCount(html) {
  return (String(html).match(/class="sharing-notice"/g) || []).length;
}
function termsHref(agent) {
  return (harnessTermsHTML(agent).match(/href="([^"]+)"/) || [])[1] || "";
}
function assertOneNotice(html) {
  assert.equal(noticeCount(html), 1);
  assert.ok(html.startsWith('<div class="sharing-notice"'), html.slice(0, 80));
  const notice = noticeSlice(html);
  assert.equal(notice.includes("data-seq"), false);
  assert.equal(notice.includes("data-cseq"), false);
  assert.equal(notice.includes("data-anchor"), false);
  assert.equal(notice.includes("data-gact"), false);
  assert.equal(notice.includes('class="bubble"'), false);
  assert.doesNotMatch(notice, /supported by|endorsed by|complies with/i);
  return notice;
}
async function openGuest(f, id) {
  f.feature.tick();
  await f.feature.settled();
  if (id) f.open(id); else f.open();
  await f.feature.settled();
}

test("sharing notice known grok read and write", async () => {
  for (const access of ["read", "write"]) {
    const read = deferred();
    const calls = [];
    const view = { ...base, access, owner_name: "Ada" };
    const f = nativeViewFixture(async (path, opts) => {
      calls.push({ path, method: opts?.method || "GET", body: opts?.body || "" });
      if (path === "/api/team/subscriptions") return list([view]);
      if (path.endsWith("/seen")) return "";
      return read.promise;
    });
    f.feature.tick(); await f.feature.settled();
    f.open();
    const loading = f.get("msgs").innerHTML;
    const during = assertOneNotice(loading);
    assert.match(loading, /Loading…/);
    assert.match(during, /Shared by Ada · Includes AI-generated responses/);
    assert.match(during, /Terms depend on the configured provider\./);
    assert.equal(f.get("chathead").children.length, 1);
    assert.equal(f.get("chathead").querySelector(".sharing-disclosure").open, false);
    assert.equal(f.get("chathead").querySelector(".sharing-disclosure").children[0].textContent, "Sharing notice");
    read.resolve(readAnswer([{ t: "assistant", seq: 1, text: "synthetic answer", agent: "grok", time: "2026-01-01T00:00:00Z" }], 1, false, view));
    await f.feature.settled();
    const html = f.get("msgs").innerHTML;
    const notice = assertOneNotice(html);
    assert.match(notice, /Shared by Ada · Created with Grok \(xAI\)/);
    assert.match(notice, new RegExp('href="' + termsHref("grok").replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + '"'));
    assert.match(notice, /target="_blank"/);
    assert.match(notice, /rel="noopener"/);
    assert.match(notice, />provider terms<\/a>/);
    assert.match(notice, /AI responses may be inaccurate\. Verify before relying on them\. Preserve attribution and respect applicable rights and /);
    assert.match(notice, /Only Ada can send to the agent\./);
    assert.doesNotMatch(notice, /Terms depend on the configured provider/);
    assert.match(html, /grok · agent/);
    assert.ok(html.indexOf("sharing-notice") < html.indexOf("data-seq"));
    assert.equal(f.get("chathead").querySelector(".sharing-notice-copy").innerHTML, notice);
    assert.ok(calls.every(call => call.path.startsWith("/api/team/subscriptions")));
    assert.ok(calls.every(call => !String(call.body).includes("Created with") && !String(call.body).includes("sharing-notice")));
    f.feature.destroy();
  }
});

test("sharing notice lists evidenced agents in order", async () => {
  const entries = [
    { t: "user", seq: 2, text: "question" },
    { t: "assistant", seq: 8, text: "muse answer", agent: "muse" },
    { t: "assistant", seq: 4, text: "grok answer", agent: "grok" },
    { t: "assistant", seq: 6, text: "grok again", agent: "grok" },
    { t: "assistant", seq: 5, text: "cursor answer", agent: "cursor" },
    { t: "assistant", seq: 1, text: "claude answer", agent: "claude" },
    { t: "assistant", seq: 3, text: "codex answer", agent: "codex" },
    { t: "assistant", seq: 7, text: "blank", agent: "" },
    { t: "assistant", seq: 9, text: "numeric", agent: 4 },
    { t: "start", seq: 10, scope: "all" },
  ];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer(entries, 10), async () => commentsAnswer([{ seq: 1, anchor: 1, author: "a", text: "not an agent", agent: "claude" }], 1));
  await openGuest(f);
  const notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Created with Claude \(Anthropic\), Codex \(OpenAI\), Grok \(xAI\), Cursor \(Anysphere\), and Muse \(Meta\)/);
  for (const agent of ["claude", "codex", "grok", "cursor", "muse"]) {
    assert.match(notice, new RegExp('href="' + termsHref(agent).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + '"'));
  }
  assert.match(notice, /provider terms \(<a [^>]*>Anthropic<\/a>, <a [^>]*>OpenAI<\/a>, <a [^>]*>xAI<\/a>, <a [^>]*>Anysphere<\/a>, <a [^>]*>Meta<\/a>\)/);
  assert.doesNotMatch(notice, /Terms depend on the configured provider/);
  assert.match(f.get("msgs").innerHTML, /claude · agent/);
  assert.match(f.get("msgs").innerHTML, /grok · agent/);
  assert.doesNotMatch(notice, /Created with Claude \(Anthropic\), Codex \(OpenAI\), Grok \(xAI\), Cursor \(Anysphere\), and Muse \(Meta\).*Created with/);
  const pair = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([
    { t: "assistant", seq: 3, text: "later", agent: "grok" },
    { t: "assistant", seq: 1, text: "earlier", agent: "claude" },
  ], 3));
  await openGuest(pair);
  assert.match(assertOneNotice(pair.get("msgs").innerHTML), /Created with Claude \(Anthropic\) and Grok \(xAI\)/);
  pair.feature.destroy();
  f.feature.destroy();
});

test("sharing notice omits unknown vendors and escapes", async () => {
  const owner = 'Ada <img src=x onerror=alert(1)> "q"';
  const hostile = "<script>agent</script>";
  const view = { ...base, access: "write", owner_name: owner };
  const entries = [
    { t: "assistant", seq: 1, text: "pi answer", agent: "pi" },
    { t: "assistant", seq: 2, text: "open answer", agent: "opencode" },
    { t: "assistant", seq: 3, text: "vibe answer", agent: "vibe" },
    { t: "assistant", seq: 4, text: "dsh answer", agent: "dsh" },
    { t: "assistant", seq: 5, text: "hostile", agent: hostile },
    { t: "assistant", seq: 6, text: "known", agent: "grok" },
  ];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer(entries, 6, false, view));
  await openGuest(f);
  const notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Created with pi, opencode, Mistral Vibe, dsh, &lt;script&gt;agent&lt;\/script&gt;, and Grok \(xAI\)/);
  assert.match(notice, /Shared by Ada &lt;img src=x onerror=alert\(1\)&gt; &quot;q&quot;/);
  assert.match(notice, /Only Ada &lt;img src=x onerror=alert\(1\)&gt; &quot;q&quot; can send to the agent\./);
  assert.doesNotMatch(notice, /<script>|<img /);
  assert.match(notice, /Terms depend on the configured provider\./);
  assert.match(notice, new RegExp('href="' + termsHref("grok").replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + '"'));
  assert.doesNotMatch(notice, /deepseek|cdn\.deepseek/i);
  assert.doesNotMatch(notice, /\(Anthropic\)|\(OpenAI\)|\(Anysphere\)|\(Meta\)|\(DeepSeek\)/);
  assert.match(f.get("msgs").innerHTML, /pi · agent/);
  assert.match(f.get("msgs").innerHTML, /dsh · agent/);
  f.feature.destroy();
});

test("sharing notice fallback for empty ended and offline copies", async () => {
  const cases = [
    { view: { ...base, access: "read" }, entries: [], text: /Nothing has been shared yet/ },
    { view: { ...base, access: "write" }, entries: [{ t: "user", seq: 1, text: "only a person" }], text: /only a person/ },
    { view: { ...base, state: "ended", access: "read" }, entries: [{ t: "assistant", seq: 1, text: "saved", agent: "grok" }], text: /Created with Grok \(xAI\)/ },
    { view: { ...base, state: "live", delivery: "offline", access: "write" }, entries: [{ t: "assistant", seq: 1, text: "saved", agent: "claude" }], text: /Created with Claude \(Anthropic\)/ },
  ];
  for (const item of cases) {
    const f = nativeViewFixture(async path => {
      if (path === "/api/team/subscriptions") return list([item.view]);
      if (path.endsWith("/seen")) return "";
      return readAnswer(item.entries, item.entries.length, false, item.view);
    }, undefined, undefined, { omitChatHead: item.view.state === "ended" });
    await openGuest(f);
    const notice = assertOneNotice(f.get("msgs").innerHTML);
    assert.match(f.get("msgs").innerHTML, item.text);
    if (!item.entries.some(entry => entry.t === "assistant" && entry.agent)) {
      assert.match(notice, /Includes AI-generated responses/);
      assert.match(notice, /Terms depend on the configured provider\./);
      assert.doesNotMatch(notice, /Created with|href=/);
    }
    if (item.view.state === "ended") {
      assert.equal(f.doc.querySelector("#chathead"), null);
      assert.equal(f.get("gueststate").textContent, "Sharing ended · saved copy");
    }
    if (item.view.delivery === "offline") assert.match(f.get("gueststate").textContent, /offline, showing the saved copy/);
    f.feature.destroy();
  }
});

test("sharing notice lifecycle rename switch jump and disclosure", async () => {
  let people = { "s/o": "Ada" };
  let mirrorPage = 0;
  const view = { ...base, access: "read", owner_name: "Server Ada" };
  const other = { ...base, chat: "b", owner: "p", access: "write", owner_name: "Bea <script>" };
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view, other]);
    if (path.endsWith("/seen")) return "";
    if (path.includes("/b/g")) return readAnswer([{ t: "assistant", seq: 1, text: "other", agent: "claude" }], 1, false, other);
    mirrorPage++;
    if (mirrorPage === 1) return readAnswer([{ t: "user", seq: 1, text: "hello" }, { t: "assistant", seq: 3, text: "third", agent: "grok" }], 3, true, view);
    if (mirrorPage <= 40) return readAnswer([], 3, true, view);
    return readAnswer([{ t: "assistant", seq: 2, text: "second", agent: "claude" }], 3, false, view);
  }, undefined, undefined, { people: () => people });
  await openGuest(f);
  let notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Shared by Ada · Created with Grok \(xAI\)/);
  assert.match(f.get("msgs").innerHTML, /grok · agent/);
  const top = f.get("msgs").scrollTop;
  f.get("guestmore").listeners.get("click")({ target: f.get("guestmore") });
  await f.feature.settled();
  notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Created with Claude \(Anthropic\) and Grok \(xAI\)/);
  assert.match(f.get("msgs").innerHTML, /grok · agent/);
  assert.equal((f.get("msgs").innerHTML.match(/grok · agent/g) || []).length, 1);
  assert.equal(f.get("msgs").scrollTop, top);
  assert.ok(f.get("msgs").innerHTML.indexOf('data-seq="2"') < f.get("msgs").innerHTML.indexOf('data-seq="3"'));
  people = { "s/o": "Bea <b>" };
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Shared by Bea &lt;b&gt;/);
  assert.doesNotMatch(notice, /Shared by Ada|Server Ada|<b>/);
  assert.equal(f.get("chathead").children.length, 1);
  assert.equal(f.get("chathead").querySelector(".sharing-notice-copy").innerHTML, notice);
  f.setTime(10000); f.feature.tick(); await f.feature.settled();
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  const scrolls = [];
  f.get("msgs").querySelector = selector => {
    scrolls.push(selector);
    return selector === '[data-seq="2"]' ? { scrollIntoView() { scrolls.push("scrolled:" + selector); }, classList: { add() {}, remove() {} } } : null;
  };
  assert.equal(f.feature.jumpToSource({ server: "s", owner: "o", chat: "c", generation: "g", log: "mirror", seq: 2 }), true);
  await f.feature.settled();
  assert.ok(scrolls.includes('[data-seq="2"]'));
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  assert.ok(f.get("msgs").innerHTML.startsWith('<div class="sharing-notice"'));
  f.open("team/" + guestKey(other)); await f.feature.settled();
  notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.match(notice, /Shared by Bea &lt;script&gt;/);
  assert.match(notice, /Created with Claude \(Anthropic\)/);
  assert.doesNotMatch(notice, /Created with Grok|Ada/);
  assert.equal(f.get("chathead").children.length, 1);
  f.navigate();
  assert.equal(f.get("msgs").innerHTML, "");
  assert.equal(f.get("chathead").querySelector(".sharing-disclosure"), null);
  f.open(); await f.feature.settled();
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  assert.equal(f.get("chathead").children.length, 1);
  f.feature.destroy();
  assert.equal(f.get("chathead").querySelector(".sharing-disclosure"), null);
});

test("sharing notice is not a turn and does not affect actions or sends", async () => {
  const sends = [];
  const seen = [];
  const view = { ...base, access: "write", unread: true, mirror_last: 1, seen_mirror: 0 };
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) { seen.push(opts?.body || ""); return ""; }
    return readAnswer([{ t: "assistant", seq: 1, text: "synthetic answer", agent: "grok" }], 1, false, view);
  }, undefined, undefined, { bookmarks: () => [], uiMutate() {}, openSendTo: value => sends.push(value) });
  await openGuest(f);
  const before = f.get("msgs").scrollTop;
  const notice = assertOneNotice(f.get("msgs").innerHTML);
  assert.doesNotMatch(notice, /tabindex|bubwhen|data-bmarker/);
  const target = { dataset: {}, closest() { return null; } };
  let prevented = false;
  const keydown = f.get("msgs").listeners.get("keydown");
  keydown({ key: "Enter", target, preventDefault() { prevented = true; } });
  keydown({ key: " ", target, preventDefault() { prevented = true; } });
  f.click("msgs", target);
  assert.equal(prevented, false);
  assert.equal(sends.length, 0);
  assert.doesNotMatch(f.get("msgs").innerHTML, /data-gact|bubactions/);
  assert.equal(f.get("msgs").scrollTop, before);
  assert.equal(seen.length, 1);
  assert.deepEqual(JSON.parse(seen[0]), { mirror: 1 });
  assert.doesNotMatch(seen[0], /Created with|sharing-notice|Grok/);
  const bubble = sharedActionBubble(1);
  f.click("msgs", bubble.bubble);
  assert.match(bubble.turn.rowHTML, /data-gact="bookmark"/);
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  f.feature.destroy();
});

test("sharing notice stays off the owner subscription", async () => {
  const owned = { ...base, access: "owner", local_node: "n1" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([owned]) : readAnswer([{ t: "assistant", seq: 1, text: "owned", agent: "grok" }], 1, false, owned), undefined, undefined, { selectedNode: () => "n1", selectedUID: () => "c" });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  assert.equal(f.get("msgs").innerHTML, "");
  assert.equal(f.get("chathead").querySelector(".sharing-disclosure"), null);
  f.feature.destroy();
});

test("sharing notice keeps its dom across unchanged polls", async () => {
  const view = { ...base, owner_name: 'Ada "Q"' };
  let people = {};
  let mode = "open";
  const assigns = [];
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    if (mode === "claude") return readAnswer([{ t: "assistant", seq: 2, text: "later", agent: "claude" }], 2, false, view);
    if (mode === "open") return readAnswer([{ t: "assistant", seq: 1, text: "answer", agent: "grok" }], 1, false, view);
    return readAnswer([], 1, false, view);
  }, undefined, undefined, { people: () => people, reserializeQuotes: true, noticeAssigns: assigns, disclosureAssigns: assigns });
  await openGuest(f);
  const shown = f.get("msgs").firstElementChild.innerHTML;
  assert.match(shown, /Ada "Q"/);
  assert.doesNotMatch(shown, /&quot;/);
  assert.match(f.get("msgs").innerHTML, /Shared by Ada &quot;Q&quot;/);
  const disclosure = f.get("chathead").querySelector(".sharing-disclosure");
  const copy = f.get("chathead").querySelector(".sharing-notice-copy");
  const counts = () => [assigns.filter(item => item === "notice").length, assigns.filter(item => item === "disclosure").length];
  mode = "steady";
  const afterOpen = counts();
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(counts(), afterOpen, "poll rewrote the sharing notice");
  f.setTime(10000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(counts(), afterOpen, "refreshPeople rewrote the sharing notice");
  assert.equal(f.get("chathead").querySelector(".sharing-disclosure"), disclosure);
  assert.equal(f.get("chathead").querySelector(".sharing-notice-copy"), copy);
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  people = { "s/o": 'Bea "R"' };
  const beforeRename = counts();
  f.setTime(15000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(counts().map((value, index) => value - beforeRename[index]), [1, 1]);
  assert.match(f.get("msgs").innerHTML, /Shared by Bea &quot;R&quot;/);
  assert.match(copy.innerHTML, /Shared by Bea &quot;R&quot;/);
  assert.equal(noticeCount(f.get("msgs").innerHTML), 1);
  mode = "claude";
  const beforeAgent = counts();
  f.setTime(20000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(counts().map((value, index) => value - beforeAgent[index]), [1, 1]);
  assert.match(assertOneNotice(f.get("msgs").innerHTML), /Created with Grok \(xAI\) and Claude \(Anthropic\)/);
  assert.match(copy.innerHTML, /Created with Grok \(xAI\) and Claude \(Anthropic\)/);
  assert.equal(f.get("chathead").querySelector(".sharing-notice-copy"), copy);
  f.feature.destroy();
});

test("sharing notice preserves viewport only when its text changes", async () => {
  let people = { "s/o": "Ada" };
  let mode = "open";
  const order = [];
  const real = createBubbleActionController();
  const bubbleController = {
    ...real,
    captureViewport(body, opts) {
      order.push({ op: "capture", anchor: opts.anchor ?? null });
      return real.captureViewport(body, opts);
    },
    restoreViewport(snapshot, opts) {
      order.push({ op: "restore", anchor: opts.anchor ?? null, follow: opts.follow });
      return real.restoreViewport(snapshot, opts);
    },
  };
  const view = { ...base, owner_name: "Server Ada" };
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    if (mode === "open") return readAnswer([{ t: "user", seq: 1, text: "hello" }, { t: "assistant", seq: 2, text: "answer", agent: "grok" }], 2, false, view);
    return readAnswer([], 2, false, view);
  }, undefined, undefined, { people: () => people, noticeAssigns: order, bubbleController });
  await openGuest(f);
  assert.match(f.get("msgs").firstElementChild.innerHTML, /Shared by Ada/);
  order.length = 0;
  mode = "steady";
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(order, []);
  f.get("msgs").scrollTop = 800;
  people = { "s/o": "Bea" };
  f.setTime(10000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(order, [
    { op: "capture", anchor: null },
    "notice",
    { op: "restore", anchor: null, follow: false },
  ]);
  assert.equal(f.get("msgs").scrollTop, 800);
  order.length = 0;
  const bubble = sharedRenameBubble(1, f);
  f.click("msgs", bubble.bubble);
  assert.deepEqual(order, []);
  people = { "s/o": "Cara" };
  f.setTime(15000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(order, [
    { op: "capture", anchor: null },
    "notice",
    { op: "restore", anchor: null, follow: false },
  ]);
  order.length = 0;
  sharedNameAction(f, "rename");
  assert.ok(bubble.turn.nextElementSibling.querySelector("[data-grename]"));
  people = { "s/o": "Dora" };
  f.setTime(20000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(order, [
    { op: "capture", anchor: bubble.turn },
    "notice",
    { op: "restore", anchor: bubble.turn, follow: false },
  ]);
  assert.equal(f.get("msgs").scrollTop, 800);
  f.feature.destroy();
});

/* Instant local reaction feedback. Each scenario runs for the received chat and
   the owner timeline. Writes are held with deferred promises so the sender's
   pending preview is inspected before any confirmation is simulated. */
const INSTANT_COPY = "d".repeat(32);
const instantFlush = () => new Promise(resolve => setImmediate(resolve));
const instantEvent = (seq, fields = {}) => ({ v:1, t:"reaction", seq, key:"r/" + String(seq).padStart(16, "0"), target:1, target_author:"alice", emoji:"thumbs_up", active:true, author:"bob", mine:false, ...fields });
const instantMine = (seq, key, fields = {}) => instantEvent(seq, { author:"me", mine:true, key:"r/" + key, ...fields });
const instantChips = html => [...html.matchAll(/<(?:span|button) class="(reaction-chip[^"]*)" data-reaction="([^"]+)" aria-label="([^"]+)"/g)].map(match => ({ cls:match[1], emoji:match[2], label:match[3] }));
const instantRejected = (status, message = "{}") => Object.assign(new Error(message), { status });
const instantPending = { cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 1, you reacted, pending confirmation" };
const instantConfirmed = { cls:"reaction-chip mine", emoji:"thumbs_up", label:"👍 1, you reacted" };

function instantRelay(copy = INSTANT_COPY, events = []) {
  const relay = { copy, events, posts:[], reads:0, onPost: async () => ({ seq:9 }) };
  relay.reactionsApi = async (path, opts) => {
    if (opts?.method === "POST") {
      const body = JSON.parse(opts.body);
      relay.posts.push(body);
      return relay.onPost(relay.posts.length, body);
    }
    relay.reads++;
    const last = relay.events.reduce((max, event) => Math.max(max, event.seq), 0);
    return { copy_instance:relay.copy, events:relay.events.slice(), last, next:last, more:false };
  };
  return relay;
}

function instantChoose(f, key, copy, emoji, target = 1) {
  const entry = { dataset:{ rkey:key, rtarget:String(target), copyInstance:copy }, classList:{ add(){}, remove(){} }, contains:() => true,
    querySelector:selector => selector === "[data-reaction-open]" ? trigger : selector === ".reaction-chooser" ? chooser : null };
  const trigger = { entry, setAttribute(){}, getBoundingClientRect:() => ({ top:100, bottom:144 }),
    closest:selector => selector === "[data-reaction-open], [data-reaction-choice]" ? trigger : entry, matches:() => false };
  const chooser = { hidden:true, getBoundingClientRect:() => ({ height:80 }) };
  const choice = { entry, dataset:{ reactionChoice:emoji }, matches:selector => selector === "[data-reaction-choice]",
    closest:selector => selector === "[data-reaction-open], [data-reaction-choice]" ? choice : entry };
  const click = element => f.dispatchDocument("click", { target:element, preventDefault(){}, stopPropagation(){} });
  click(trigger);
  click(choice);
}

function instantSurface(kind, relay, { comments = null, noToast = false, bubbleController = undefined } = {}) {
  const toasts = [];
  let seed = 0, time = 0, sel = kind === "owner" ? "n1" : "", hold = null, rebuilds = 0, currentAccess = "write";
  const share = { node:"n1", uid:"c", server:"s", generation:"g", state:"active" };
  const viewFor = () => kind === "owner"
    ? { ...base, access:"owner", state:"live", people_copy_instance:relay.copy, local_order:0 }
    : { ...base, access:currentAccess, comments_last:1, people_copy_instance:relay.copy };
  const commentsRead = path => {
    const after = new URL(path, "http://scimux").searchParams.get("after");
    if (hold && after === "1") return hold.promise;
    if (comments) return comments(path);
    return after === "0" ? commentsAnswer([{ seq:1, anchor:0, author:"alice", mine:false, text:"source" }], 1) : commentsAnswer([], 1);
  };
  const rebuild = () => {
    rebuilds++;
    f.get("msgs").innerHTML = f.feature.ownerSnapshots().flatMap(copy => copy.comments.map(comment => guestMessageHTML({ ...comment, access:copy.view.access, state:copy.view.state }, copy.names, copy.view.server, copy.people, copy.key, "", copy.key, undefined, copy.reactionCopyInstance || "", copy.reactionState || [], copy.online === true))).join("");
  };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([viewFor()], [{ id:"s", delivery:"ok" }]) : readAnswer([], 1, false, viewFor()),
    commentsRead, n => new Uint8Array(n).fill(++seed),
    { reactionsApi:relay.reactionsApi, toast:noToast ? undefined : message => toasts.push(message), bubbleController, selectedNode:() => sel, selectedUID:() => "c",
      panel:{ ownerChanged() { if (kind === "owner") rebuild(); } } });
  const surface = {
    f, toasts, key:guestKey(viewFor()), copy:relay.copy, relay,
    get rebuilds() { return rebuilds; },
    async start() {
      f.feature.tick(); await f.feature.settled();
      if (kind === "owner") f.feature.setOwnerShare("n1", share); else f.open();
      await f.feature.settled(); await instantFlush();
    },
    choose(emoji, target = 1) { instantChoose(f, surface.key, relay.copy, emoji, target); },
    chips() { return instantChips(f.get("msgs").innerHTML); },
    async flush() { await f.feature.settled(); await instantFlush(); },
    async poll() { time += 6000; f.setTime(time); f.feature.tick(); await f.feature.settled(); await instantFlush(); },
    async leave() {
      if (kind === "owner") { sel = "n2"; f.feature.setOwnerShare("n2", null); } else f.navigate();
      await surface.flush();
    },
    async ret() {
      if (kind === "owner") { sel = "n1"; f.feature.setOwnerShare("n1", share); } else f.open();
      await surface.flush();
    },
    holdComments() { hold = deferred(); },
    releaseComments() { const held = hold; hold = null; held.resolve(commentsAnswer([], 1)); },
    setAccess(value) { currentAccess = value; },
    destroy() { f.feature.destroy(); },
  };
  return surface;
}

for (const kind of ["received", "owner"]) {
  test(`${kind}: a pending add renders before the write settles, and only a retained confirmation settles it`, async () => {
    const relay = instantRelay(), held = deferred();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    const rendersBefore = s.rebuilds;
    s.choose("thumbs_up");
    assert.deepEqual(relay.posts, [{ target:1, emoji:"thumbs_up", active:true, key:"0101010101010101" }]);
    assert.deepEqual(s.chips(), [instantPending], "the sender sees the preview while the POST is held");
    assert.equal(relay.events.length, 0, "no fabricated shared state reaches the relay");
    if (kind === "owner") assert.equal(s.rebuilds, rendersBefore, "owner timeline decorations update in place without a transcript rebuild");
    const readsBefore = relay.reads;
    held.resolve({ seq:2 });
    await s.flush();
    assert.equal(relay.reads, readsBefore + 1, "the acknowledgment requests exactly one confirmation read");
    assert.deepEqual(s.chips(), [instantPending], "a POST acknowledgment alone does not confirm");
    await s.poll();
    assert.deepEqual(s.chips(), [instantPending], "an empty ordinary poll leaves the operation unconfirmed");
    relay.events.push(instantMine(2, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [instantConfirmed], "the matching retained event settles the preview with one contribution");
    assert.deepEqual(s.toasts, []);
    s.destroy();
  });

  test(`${kind}: a pending removal updates the count and highlight, and hides a sole chip until rejected`, async () => {
    const relay = instantRelay(INSTANT_COPY, [instantMine(2, "0000000000000002")]);
    relay.onPost = () => Promise.reject(instantRejected(409, '{"error":"not_active"}'));
    const s = instantSurface(kind, relay);
    await s.start();
    assert.deepEqual(s.chips(), [instantConfirmed]);
    s.choose("thumbs_up");
    assert.deepEqual(s.chips(), [], "removing the sole personal reaction hides its chip at once");
    await s.flush();
    assert.deepEqual(s.chips(), [instantConfirmed], "an explicit rejection restores the latest confirmed display");
    assert.deepEqual(s.toasts, ["Reaction was not saved."]);
    s.destroy();
  });

  test(`${kind}: a pending removal keeps other participants' contributions and settles once`, async () => {
    const held = deferred(), relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" }), instantMine(3, "0000000000000003")]);
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine", emoji:"thumbs_up", label:"👍 2, you reacted" }]);
    s.choose("thumbs_up");
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip reaction-pending", emoji:"thumbs_up", label:"👍 1, pending confirmation" }], "only the sender's contribution is subtracted");
    held.resolve({ seq:4 });
    await s.flush();
    relay.events.push(instantMine(4, "0101010101010101", { active:false }));
    await s.poll();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip", emoji:"thumbs_up", label:"👍 1" }]);
    s.destroy();
  });

  test(`${kind}: confirmed counts stay accurate while other participants arrive during a pending add`, async () => {
    const held = deferred(), relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" }), instantEvent(3, { author:"carol" })]);
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    assert.deepEqual(s.chips(), [{ ...instantPending, label:"👍 3, you reacted, pending confirmation" }]);
    relay.events.push(instantEvent(4, { author:"dave" }));
    await s.poll();
    assert.deepEqual(s.chips(), [{ ...instantPending, label:"👍 4, you reacted, pending confirmation" }], "another participant's retained event is kept alongside the preview");
    held.resolve({ seq:5 });
    await s.flush();
    relay.events.push(instantMine(5, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [{ ...instantConfirmed, label:"👍 4, you reacted" }], "confirmation adds the sender once");
    s.destroy();
  });

  test(`${kind}: mismatched, malformed and wrong-actor events never settle the preview`, async () => {
    const relay = instantRelay();
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.flush();
    relay.events.push(instantMine(2, "0202020202020202"), instantMine(3, "0101010101010101", { active:false }));
    await s.poll();
    assert.match(s.f.get("msgs").innerHTML, /aria-label="👍 1, you reacted, pending confirmation"/, "a different key or desired state is not a match");
    relay.events.push(instantEvent(4, { author:"bob", key:"r/0101010101010101" }), instantMine(5, "0101", {}), instantMine(6, "0101010101010101", { emoji:"heart" }));
    await s.poll();
    assert.deepEqual(s.chips().map(chip => chip.label).sort(), ["❤️ 1, you reacted", "👍 2, you reacted, pending confirmation"].sort(), "wrong actor, malformed key and wrong emoji stay unmatched; the sender is not counted twice");
    relay.events.push(instantMine(7, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips().filter(chip => chip.emoji === "thumbs_up"), [{ ...instantConfirmed, label:"👍 2, you reacted" }]);
    s.destroy();
  });

  test(`${kind}: an explicit rejection removes only its preview, restores the confirmed display and reports once`, async () => {
    const relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" })]);
    relay.onPost = () => Promise.reject(instantRejected(403, '{"error":"read_only"}'));
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.flush();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip", emoji:"thumbs_up", label:"👍 1" }]);
    assert.deepEqual(s.toasts, ["Reaction was not saved."]);
    await s.poll();
    assert.equal(relay.posts.length, 1, "a rejected write is not resent automatically");
    s.destroy();
  });

  test(`${kind}: an ambiguous failure stays unconfirmed, is never resent automatically, and creates no interval`, async () => {
    const relay = instantRelay();
    relay.onPost = () => Promise.reject(new Error("network down"));
    const s = instantSurface(kind, relay);
    await s.start();
    const originalSetInterval = globalThis.setInterval;
    let intervals = 0;
    globalThis.setInterval = (...args) => { intervals++; return originalSetInterval(...args); };
    try {
      s.choose("thumbs_up");
      await s.flush();
      assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 1, you reacted, not confirmed" }]);
      assert.deepEqual(s.toasts, [], "an uncertain outcome is not reported as a definite failure");
      await s.poll();
      await s.poll();
      assert.equal(relay.posts.length, 1, "nothing is replayed automatically");
      assert.equal(intervals, 0, "no new periodic timer");
    } finally {
      globalThis.setInterval = originalSetInterval;
    }
    s.destroy();
  });

  test(`${kind}: an explicit retry repeats the exact body and key and never increments the preview twice`, async () => {
    const relay = instantRelay();
    relay.onPost = n => n === 1 ? Promise.reject(new Error("network down")) : { seq:3 };
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.flush();
    s.choose("thumbs_up");
    await s.flush();
    assert.equal(relay.posts.length, 2);
    assert.deepEqual(relay.posts[1], relay.posts[0], "the retry is byte-identical to the uncertain write");
    assert.deepEqual(s.chips(), [{ ...instantPending }], "one preview, one contribution");
    relay.events.push(instantMine(2, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [instantConfirmed]);
    s.destroy();
  });

  test(`${kind}: repeated selection while in flight or awaiting confirmation sends one write`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    s.choose("thumbs_up");
    s.choose("thumbs_up");
    assert.equal(relay.posts.length, 1, "no second POST while the exact operation is in flight");
    assert.deepEqual(s.chips(), [instantPending]);
    held.resolve({ seq:2 });
    await s.flush();
    s.choose("thumbs_up");
    await s.flush();
    assert.equal(relay.posts.length, 1, "an acknowledged operation awaits confirmation rather than writing again");
    assert.deepEqual(s.chips(), [instantPending]);
    s.destroy();
  });

  test(`${kind}: independent emoji operations on one comment do not interfere`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = n => n === 1 ? held.promise : Promise.reject(instantRejected(403, '{"error":"read_only"}'));
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    s.choose("heart");
    await s.flush();
    assert.deepEqual(s.chips(), [instantPending], "the rejected heart leaves no chip and the thumbs-up preview stands");
    assert.deepEqual(s.toasts, ["Reaction was not saved."]);
    held.resolve({ seq:2 });
    await s.flush();
    assert.deepEqual(s.chips(), [instantPending]);
    s.destroy();
  });

  test(`${kind}: a confirmation read before the POST response is not double-counted, and a late rejection changes nothing`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    relay.events.push(instantMine(2, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [instantConfirmed], "the retained event settles the preview before the response arrives");
    held.reject(instantRejected(403, '{"error":"read_only"}'));
    await s.flush();
    assert.deepEqual(s.chips(), [instantConfirmed], "a late rejection cannot roll back a confirmed reaction");
    assert.deepEqual(s.toasts, []);
    s.destroy();
  });

  test(`${kind}: a late error from a superseded operation cannot affect a newer operation on the same emoji`, async () => {
    const first = deferred(), second = deferred(), relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" })]);
    relay.onPost = n => n === 1 ? first.promise : second.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    relay.events.push(instantMine(3, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine", emoji:"thumbs_up", label:"👍 2, you reacted" }]);
    s.choose("thumbs_up");
    assert.deepEqual(relay.posts[1], { target:1, emoji:"thumbs_up", active:false, key:"0202020202020202" });
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip reaction-pending", emoji:"thumbs_up", label:"👍 1, pending confirmation" }]);
    first.reject(instantRejected(403, '{"error":"read_only"}'));
    await s.flush();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip reaction-pending", emoji:"thumbs_up", label:"👍 1, pending confirmation" }], "the newer removal keeps its own preview");
    assert.deepEqual(s.toasts, []);
    s.destroy();
  });

  test(`${kind}: leaving and returning fences a stale rejection and shows only confirmed state`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.leave();
    held.reject(instantRejected(403, '{"error":"read_only"}'));
    await s.flush();
    assert.deepEqual(s.toasts, [], "a stale callback reports nothing after navigation");
    await s.ret();
    assert.deepEqual(s.chips(), [], "a reopened chat shows confirmed state only");
    s.destroy();
  });

  test(`${kind}: destruction fences a late acknowledgment and rejection`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    const html = s.f.get("msgs").innerHTML;
    s.destroy();
    held.reject(instantRejected(403, '{"error":"read_only"}'));
    await instantFlush();
    assert.equal(s.f.get("msgs").innerHTML, html, "a destroyed surface is not repainted");
    assert.deepEqual(s.toasts, []);
  });

  test(`${kind}: an ordinary poll that replaces the view object does not retire a valid operation`, async () => {
    const held = deferred(), relay = instantRelay();
    relay.onPost = () => held.promise;
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.poll();
    const readsBeforeAck = relay.reads;
    held.resolve({ seq:2 });
    await s.flush();
    assert.equal(relay.reads, readsBeforeAck + 1, "the valid operation still requests its confirmation read");
    relay.events.push(instantMine(2, "0101010101010101"));
    await s.poll();
    assert.deepEqual(s.chips(), [instantConfirmed]);
    s.destroy();
  });

  test(`${kind}: the confirmation read coalesces into one follow-up when a read is already running`, async () => {
    const relay = instantRelay();
    const s = instantSurface(kind, relay);
    await s.start();
    s.holdComments();
    const pollStarted = s.poll();
    await instantFlush();
    s.choose("thumbs_up");
    await instantFlush();
    const readsWhileBusy = relay.reads;
    s.releaseComments();
    await pollStarted;
    await s.flush();
    assert.equal(relay.reads, readsWhileBusy + 2, "the held poll's own read plus exactly one coalesced follow-up");
    assert.deepEqual(s.chips(), [instantPending], "the preview survives the coalesced read without a confirmation");
    s.destroy();
  });
}

test("received: a read-only transition gates the preview without cancelling the write, and restoring access reveals it", async () => {
  const held = deferred(), relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" })]);
  relay.onPost = () => held.promise;
  const s = instantSurface("received", relay);
  await s.start();
  s.choose("thumbs_up");
  assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 2, you reacted, pending confirmation" }]);
  s.setAccess("read");
  await s.poll();
  assert.deepEqual(s.chips(), [{ cls:"reaction-chip", emoji:"thumbs_up", label:"👍 1" }], "read-only copies show confirmed state only");
  const readsBeforeAck = relay.reads;
  held.resolve({ seq:3 });
  await s.flush();
  assert.equal(relay.reads, readsBeforeAck, "a read-only copy requests no confirmation read");
  s.setAccess("write");
  await s.poll();
  assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 2, you reacted, pending confirmation" }]);
  relay.events.push(instantMine(4, "0101010101010101"));
  await s.poll();
  assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine", emoji:"thumbs_up", label:"👍 2, you reacted" }]);
  s.destroy();
});

test("owner signature ignores derived pending chips but keeps confirmed reaction inputs", () => {
  const copy = { key:"s/o/c/g", view:{ ...base, access:"owner" }, comments:[{ seq:1 }], reactionEvents:[{ seq:2 }], reactionState:[{ target:1, emoji:"thumbs_up", count:1 }] };
  const signature = guestModule.ownerDiscussionSignature([copy]);
  assert.equal(guestModule.ownerDiscussionSignature([{ ...copy, reactionState:[{ target:1, emoji:"thumbs_up", count:2, mine:true, unconfirmed:"pending" }] }]), signature, "a derived pending chip never forces a transcript rebuild");
  assert.notEqual(guestModule.ownerDiscussionSignature([{ ...copy, reactionEvents:[] }]), signature, "a retained reaction event still rebuilds");
  assert.notEqual(guestModule.ownerDiscussionSignature([{ ...copy, online:false }]), signature, "relay availability still rebuilds");
  assert.deepEqual(copy.reactionState, [{ target:1, emoji:"thumbs_up", count:1 }], "the signature does not mutate its input");
  assert.equal(guestModule.ownerDiscussionSignature(null), "[]");
});

for (const kind of ["received", "owner"]) {
  test(`${kind}: each recognized rejection removes the preview, and each uncertain status keeps it`, async () => {
    const rejected = [[400, '{"error":"bad_request"}'], [403, '{"error":"read_only"}'], [404, '{"error":"not_found"}'], [409, '{"error":"not_active"}'], [413, '{"error":"too_large"}'], [502, '{"error":"refused"}']];
    const uncertain = [[500, '{"error":"storage"}'], [502, '{"error":"offline"}'], [502, '{"error":"changed"}'], [0, "socket hang up"]];
    for (const [status, message] of rejected) {
      const relay = instantRelay();
      relay.onPost = () => Promise.reject(instantRejected(status, message));
      const s = instantSurface(kind, relay);
      await s.start();
      s.choose("thumbs_up");
      await s.flush();
      assert.deepEqual(s.chips(), [], `status ${status} is an explicit rejection`);
      assert.deepEqual(s.toasts, ["Reaction was not saved."]);
      s.destroy();
    }
    for (const [status, message] of uncertain) {
      const relay = instantRelay();
      relay.onPost = () => Promise.reject(status ? instantRejected(status, message) : new Error(message));
      const s = instantSurface(kind, relay);
      await s.start();
      s.choose("thumbs_up");
      await s.flush();
      assert.deepEqual(s.chips(), [{ cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 1, you reacted, not confirmed" }], `status ${status} is uncertain`);
      assert.deepEqual(s.toasts, [], `status ${status} is not reported as a definite failure`);
      s.destroy();
    }
  });

  test(`${kind}: an explicit rejection without a toast callback still restores the confirmed display`, async () => {
    const relay = instantRelay(INSTANT_COPY, [instantEvent(2, { author:"bob" })]);
    relay.onPost = () => Promise.reject(instantRejected(403, '{"error":"read_only"}'));
    const s = instantSurface(kind, relay, { noToast:true });
    await s.start();
    s.choose("thumbs_up");
    await s.flush();
    assert.deepEqual(s.chips(), [{ cls:"reaction-chip", emoji:"thumbs_up", label:"👍 1" }]);
    s.destroy();
  });
}

test("received: a stale visit cannot resend an uncertain operation, and the explicit retry stays available", async () => {
  const bubbleController = createBubbleActionController(), realVisit = bubbleController.isCurrentVisit.bind(bubbleController);
  const relay = instantRelay();
  relay.onPost = n => n === 1 ? Promise.reject(new Error("network down")) : { seq:3 };
  const s = instantSurface("received", relay, { bubbleController });
  await s.start();
  s.choose("thumbs_up");
  await s.flush();
  const uncertain = { cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 1, you reacted, not confirmed" };
  assert.deepEqual(s.chips(), [uncertain]);
  bubbleController.isCurrentVisit = () => false;
  s.choose("thumbs_up");
  await s.flush();
  assert.equal(relay.posts.length, 1, "a fenced click sends nothing");
  assert.deepEqual(s.chips(), [uncertain], "the uncertain state is kept, not discarded");
  bubbleController.isCurrentVisit = realVisit;
  s.choose("thumbs_up");
  await s.flush();
  assert.deepEqual(relay.posts[1], relay.posts[0], "the retry reuses the exact body and key");
  assert.deepEqual(s.chips(), [{ ...instantPending }]);
  s.destroy();
});

/* A success is an acknowledgment only when it carries a usable receipt: the
   appended comment's safe integer sequence, later than the target. Anything else
   stays uncertain, so an explicit retry with the exact body remains available. */
const malformedReceipts = [null, "ok", {}, { seq:0 }, { seq:1 }, { seq:"9" }, { seq:9.5 }, { seq:Number.MAX_SAFE_INTEGER + 2 }];
const uncertainInstant = { cls:"reaction-chip mine reaction-pending", emoji:"thumbs_up", label:"👍 1, you reacted, not confirmed" };
test("received: an unusable receipt after the visit ends stays uncertain, and the retry still reuses the exact body", async () => {
  const bubbleController = createBubbleActionController(), realVisit = bubbleController.isCurrentVisit.bind(bubbleController);
  const held = deferred(), relay = instantRelay();
  relay.onPost = n => n === 1 ? held.promise : { seq:9 };
  const s = instantSurface("received", relay, { bubbleController });
  await s.start();
  s.choose("thumbs_up");
  bubbleController.isCurrentVisit = () => false;
  held.resolve(null);
  await s.flush();
  assert.equal(relay.posts.length, 1, "the write was already in flight and is not repeated");
  bubbleController.isCurrentVisit = realVisit;
  s.choose("thumbs_up");
  await s.flush();
  assert.equal(relay.posts.length, 2, "the operation remained uncertain, so the explicit retry is sent");
  assert.deepEqual(relay.posts[1], relay.posts[0], "the retry reuses the exact body and key");
  assert.deepEqual(s.chips(), [{ ...instantPending }]);
  s.destroy();
});

for (const kind of ["received", "owner"]) {
  for (const receipt of malformedReceipts) {
    test(`${kind}: a success with receipt ${JSON.stringify(receipt)} stays uncertain and an explicit retry reuses the exact body`, async () => {
      const relay = instantRelay();
      relay.onPost = n => n === 1 ? Promise.resolve(receipt) : { seq:9 };
      const s = instantSurface(kind, relay);
      await s.start();
      s.choose("thumbs_up");
      await s.flush();
      assert.deepEqual(s.chips(), [uncertainInstant], "an unusable receipt is not an acknowledgment");
      assert.deepEqual(s.toasts, [], "an ambiguous receipt is not reported as a failure");
      s.choose("thumbs_up");
      await s.flush();
      assert.equal(relay.posts.length, 2, "the explicit retry is sent");
      assert.deepEqual(relay.posts[1], relay.posts[0], "the retry reuses the exact body and key");
      assert.deepEqual(s.chips(), [{ ...instantPending }], "a valid receipt is still not confirmation");
      s.destroy();
    });
  }
}

/* Only a retained event that passes the same validation as the display may settle
   a pending operation. Each record below matches the operation's key, target,
   emoji and direction, and differs from a valid record in exactly one validated
   field, so only the validation decides the outcome. */
const malformedMatches = {
  "a non-positive sequence": instantMine(0, "0101010101010101"),
  "an unsupported version": instantMine(2, "0101010101010101", { v:2 }),
  "an unexpected record type": instantMine(2, "0101010101010101", { t:"comment" }),
  "an unexpected field": instantMine(2, "0101010101010101", { extra:true }),
  "a target author that differs from the comment": instantMine(2, "0101010101010101", { target_author:"mallory" }),
  "a reactor who is the comment author": instantMine(2, "0101010101010101", { author:"alice", target_author:"alice" }),
  "a non-boolean active flag": instantMine(2, "0101010101010101", { active:"true" }),
  "an empty reactor": instantMine(2, "0101010101010101", { author:"" }),
};
for (const kind of ["received", "owner"]) {
  for (const [label, record] of Object.entries(malformedMatches)) {
    test(`${kind}: a malformed retained record that matches the pending write (${label}) does not settle it`, async () => {
      const held = deferred(), relay = instantRelay();
      relay.onPost = () => held.promise;
      const s = instantSurface(kind, relay);
      await s.start();
      s.choose("thumbs_up");
      relay.events.push(record);
      await s.poll();
      assert.deepEqual(s.chips(), [{ ...instantPending }], "the unvalidated record cannot remove the preview");
      held.resolve({ seq:9 });
      await s.flush();
      relay.events.push(instantMine(3, "0101010101010101"));
      await s.poll();
      assert.deepEqual(s.chips(), [{ ...instantConfirmed }], "the validated record settles the operation");
      s.destroy();
    });
  }

  test(`${kind}: a validated removal settles its pending operation even though it leaves no chip`, async () => {
    const relay = instantRelay(INSTANT_COPY, [instantMine(2, "0101010101010101")]);
    const s = instantSurface(kind, relay);
    await s.start();
    s.choose("thumbs_up");
    await s.flush();
    assert.deepEqual(s.chips(), [], "the pending removal hides the sole personal chip");
    relay.events.push(instantMine(3, "0101010101010101", { active:false }));
    await s.poll();
    assert.deepEqual(s.chips(), [], "the validated removal leaves no aggregate chip");
    s.choose("thumbs_up");
    await s.flush();
    assert.equal(relay.posts.length, 2, "a settled removal no longer blocks a new operation");
    assert.equal(relay.posts[1].active, true, "the new operation adds the reaction again");
    s.destroy();
  });
}

/* Participant disclosure through the real guest feature. The chip, turn and bubble are the
   objects the controller reads (dataset, closest, rects, children); the panel is a fixture node. */
function guestDisclosureDom(key, target, emoji) {
  const bubble = { children: [], contains(node) { return this.children.includes(node); },
    appendChild(node) { this.children.push(node); node.parentNode = this; return node; },
    getBoundingClientRect() { return {left:100, top:200, right:300, bottom:340, width:200, height:140}; } };
  const turn = { dataset: {gkey:key, cseq:String(target)}, closest(selector) { return selector === "[data-gkey]" ? turn : null; } };
  const attrs = {};
  const chip = { dataset: {reaction:emoji, rtarget:String(target)}, isConnected: true, focused: false, contains(node) { return node === chip; },
    closest(selector) { return selector === ".reaction-chip" ? chip : selector === "[data-gkey]" ? turn : selector === ".bubble" ? bubble : null; },
    setAttribute(name, value) { attrs[name] = String(value); }, getAttribute(name) { return name in attrs ? attrs[name] : null; },
    focus() { this.focused = true; }, getBoundingClientRect() { return {left:110, top:300, right:150, bottom:320, width:40, height:20}; } };
  return { chip, bubble, turn, attrs };
}
const disclosureClick = (f, target) => f.dispatchDocument("click", { target, preventDefault() {}, stopPropagation() {} });
const reactionEvent = (seq, author, emoji, active, mine = false, target = 1) => ({ v:1, t:"reaction", seq, key:"r/" + seq.toString(16).padStart(16, "0"), target, target_author:"alice", emoji, active, author, mine });

test("a received reaction chip opens a disclosure naming each participant by guest name rules, with you for your own reaction", async () => {
  const copy = "d".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  const events = [reactionEvent(2, "bob", "thumbs_up", true), reactionEvent(3, "carol", "thumbs_up", true), reactionEvent(4, "dave", "thumbs_up", true), reactionEvent(5, "me", "thumbs_up", true, true)];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {alice:"Alice", bob:"Bob Server", carol:"Carol"}), undefined,
    {people:() => ({"s/bob":"Bobby"}), reactionsApi:async () => ({copy_instance:copy, events, last:5, next:5, more:false})});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
  disclosureClick(f, dom.chip);
  const panel = dom.bubble.children[0];
  assert.ok(panel, "the chip click opens one disclosure in its own bubble");
  assert.match(panel.innerHTML, /<li>Bobby<\/li><li>Carol<\/li><li>Unknown person<\/li><li>You<\/li>/, "local override, server name, unknown fallback and own participation");
  assert.match(panel.innerHTML, /Bobby, Carol, Unknown person and you reacted with 👍/);
  assert.doesNotMatch(panel.innerHTML, /r\/0000|author|"bob"/, "no raw identifiers are shown as names");
  f.feature.destroy();
});

test("participants with the same display name stay separate in the disclosure", async () => {
  const copy = "d".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  const events = [reactionEvent(2, "bob-1", "thumbs_up", true), reactionEvent(3, "bob-2", "thumbs_up", true)];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {"bob-1":"Bob", "bob-2":"Bob"}), undefined,
    {reactionsApi:async () => ({copy_instance:copy, events, last:3, next:3, more:false})});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
  disclosureClick(f, dom.chip);
  assert.equal(dom.bubble.children[0].innerHTML.match(/<li>Bob<\/li>/g)?.length, 2);
  f.feature.destroy();
});

test("a pending own add reads 'You — pending confirmation' while its write is held, then settles from the retained readback", async () => {
  const copy = "d".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  const events = [reactionEvent(2, "bob", "thumbs_up", true)];
  const write = deferred(); const posts = [];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {bob:"Bob"}), n => new Uint8Array(n).fill(1),
    {reactionsApi:async (path, opts) => {
      if (opts?.method === "POST") { posts.push(JSON.parse(opts.body)); return write.promise; }
      return {copy_instance:copy, events, last:events.length ? events[events.length - 1].seq : 0, next:events.length ? events[events.length - 1].seq : 0, more:false};
    }});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const key = guestKey(view);
  const trigger = {setAttribute() {}, getBoundingClientRect:() => ({top:100, bottom:144}), closest:selector => selector === "[data-reaction-open], [data-reaction-choice]" ? trigger : entry, matches:() => false};
  const chooser = {hidden:true, getBoundingClientRect:() => ({height:80})};
  const entry = {dataset:{rkey:key, rtarget:"1", copyInstance:copy}, classList:{add(){}, remove(){}}, contains:() => true, querySelector:selector => selector === "[data-reaction-open]" ? trigger : selector === ".reaction-chooser" ? chooser : null};
  const choice = {entry, dataset:{reactionChoice:"thumbs_up"}, matches:selector => selector === "[data-reaction-choice]", closest:selector => selector === "[data-reaction-open], [data-reaction-choice]" ? choice : entry};
  const dom = guestDisclosureDom(key, 1, "thumbs_up");
  disclosureClick(f, dom.chip);
  disclosureClick(f, trigger);
  disclosureClick(f, choice);
  await f.feature.settled();
  assert.deepEqual(posts, [{target:1, emoji:"thumbs_up", active:true, key:"0101010101010101"}]);
  disclosureClick(f, dom.chip);
  const pending = dom.bubble.children[0];
  assert.match(pending.innerHTML, /<li>Bob<\/li><li>You — pending confirmation<\/li>/);
  assert.match(pending.innerHTML, /Your reaction is pending confirmation\./);
  events.push({...reactionEvent(3, "me", "thumbs_up", true, true), key:"r/0101010101010101"});
  write.resolve({seq:3}); await f.feature.settled();
  f.setTime(6000); f.feature.tick(); await f.feature.settled();
  const confirmed = dom.bubble.children[0];
  assert.equal(confirmed, pending, "the open disclosure is refreshed in place");
  assert.match(confirmed.innerHTML, /<li>Bob<\/li><li>You<\/li>/);
  assert.doesNotMatch(confirmed.innerHTML, /pending/);
  f.feature.destroy();
});

test("inspection performs no write or read, leaves the selection and composer alone, and returns no reaction", async () => {
  const copy = "d".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  const requests = [];
  const f = nativeViewFixture(async (path, opts) => { requests.push([path, opts?.method || "GET"]); return path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view); },
    async (path, opts) => { requests.push([path, opts?.method || "GET"]); return commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {bob:"Bob"}); }, undefined,
    {reactionsApi:async (path, opts) => { requests.push([path, opts?.method || "GET"]); return {copy_instance:copy, events:[reactionEvent(2, "bob", "thumbs_up", true)], last:2, next:2, more:false}; }});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const before = JSON.stringify(requests), selected = f.selected(), html = f.get("msgs").innerHTML;
  const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
  disclosureClick(f, dom.chip);
  assert.equal(dom.bubble.children.length, 1, "the first click opens the disclosure from memory");
  disclosureClick(f, dom.chip);
  assert.equal(dom.bubble.children.length, 0, "a second click on the same chip closes the pinned disclosure without a write");
  assert.equal(JSON.stringify(requests), before, "no request is made by inspection");
  assert.equal(f.selected(), selected, "the active chat is unchanged");
  assert.equal(f.get("msgs").innerHTML, html, "the message list is not rebuilt by inspection");
  assert.ok(!requests.some(([, method]) => method === "POST"));
  f.feature.destroy();
});

test("names refresh while the disclosure is open, and a copy replacement closes it", async () => {
  const copy = "d".repeat(32), replacement = "e".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  let replaced = false, people = {"s/bob":"Bob"};
  const events = [reactionEvent(2, "bob", "thumbs_up", true)];
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {bob:"Server Bob"}), undefined,
    {people:() => people, reactionsApi:async () => ({copy_instance:replaced ? replacement : copy, events, last:2, next:2, more:false})});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
  disclosureClick(f, dom.chip);
  assert.match(dom.bubble.children[0].innerHTML, /<li>Bob<\/li>/);
  people = {"s/bob":"Robert"};
  f.setTime(6000); f.feature.tick(); await f.feature.settled();
  assert.match(dom.bubble.children[0].innerHTML, /<li>Robert<\/li>/, "a poll that changes a local name refreshes the open roster");
  replaced = true;
  f.setTime(12000); f.feature.tick(); await f.feature.settled();
  assert.equal(dom.bubble.children.length, 0, "a replaced copy retires the disclosure with its controls");
  f.feature.destroy();
});

test("owner timeline chips on your own messages inspect the owner copy, and navigating away closes the disclosure", async () => {
  const copy = "d".repeat(32), view = {...base, access:"owner", state:"live", people_copy_instance:copy, local_order:0};
  let node = "n1";
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"owner", mine:true, text:"my note"}], 1, false, {bob:"Bob"}), n => new Uint8Array(n),
    {selectedNode:() => node, selectedUID:() => "c", reactionsApi:async () => ({copy_instance:copy, events:[{...reactionEvent(2, "bob", "laughing", true, false), target_author:"owner"}], last:2, next:2, more:false})});
  f.feature.tick(); await f.feature.settled(); f.feature.setOwnerShare("n1", {node:"n1", uid:"c", server:"s", generation:"g", state:"active"}); await f.feature.settled();
  const key = guestKey(view);
  const dom = guestDisclosureDom(key, 1, "laughing");
  disclosureClick(f, dom.chip);
  assert.match(dom.bubble.children[0].innerHTML, /<li>Bob<\/li>/, "the owner copy names participants on your own message");
  node = "local";
  f.feature.ownerSnapshots();
  assert.equal(dom.bubble.children.length, 0, "the owner timeline's next render, after the chat changes, closes the disclosure");
  f.feature.destroy();
});

test("hover previews follow mouse pointers from the document, and destroy removes the handlers", async () => {
  const copy = "d".repeat(32), view = {...base, access:"write", comments_last:1, people_copy_instance:copy};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {bob:"Bob"}), undefined,
    {reactionsApi:async () => ({copy_instance:copy, events:[reactionEvent(2, "bob", "thumbs_up", true)], last:2, next:2, more:false})});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
  f.dispatchDocument("pointerover", {type:"pointerover", pointerType:"touch", target:dom.chip, relatedTarget:null});
  assert.equal(dom.bubble.children.length, 0, "touch never reveals a hover preview");
  f.dispatchDocument("pointerover", {type:"pointerover", pointerType:"mouse", target:dom.chip, relatedTarget:null});
  assert.equal(dom.bubble.children.length, 1);
  assert.match(dom.bubble.children[0].innerHTML, /Bob reacted with 👍/);
  f.dispatchDocument("pointerout", {type:"pointerout", pointerType:"mouse", target:dom.chip, relatedTarget:dom.bubble.children[0]});
  assert.equal(dom.bubble.children.length, 1, "the pointer may move onto the preview");
  f.dispatchDocument("pointerout", {type:"pointerout", pointerType:"mouse", target:dom.bubble.children[0], relatedTarget:null});
  assert.equal(dom.bubble.children.length, 0, "leaving the preview hides it");
  f.feature.destroy();
  f.dispatchDocument("pointerover", {type:"pointerover", pointerType:"mouse", target:dom.chip, relatedTarget:null});
  assert.equal(dom.bubble.children.length, 0, "a destroyed feature ignores pointer events");
});

test("a guest chip is an inspection button whose markup names its target", () => {
  const key = guestKey(base);
  const html = guestMessageHTML({seq:4, anchor:0, author:"bob", mine:false, text:"hello", at:"now"}, {}, "", {}, key, "", "", undefined, "c".repeat(32), [{target:4, emoji:"thumbs_up", glyph:"👍", count:2, mine:false}]);
  assert.match(html, /<button class="reaction-chip" data-reaction="thumbs_up" aria-label="👍 2" aria-description="Show who reacted" type="button" aria-haspopup="dialog" aria-expanded="false" data-rtarget="4">/);
});

test("read-only and ended copies show confirmed participants and inspect without any pending operation", async () => {
  const copy = "d".repeat(32), events = [reactionEvent(2, "bob", "thumbs_up", true), reactionEvent(3, "me", "thumbs_up", true, true)];
  for (const over of [{access:"read"}, {state:"ended"}]) {
    const view = {...base, access:"write", comments_last:1, people_copy_instance:copy, ...over};
    const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
      async () => commentsAnswer([{seq:1, anchor:0, author:"alice", mine:false, text:"source"}], 1, false, {bob:"Bob"}), undefined,
      {reactionsApi:async () => ({copy_instance:copy, events, last:3, next:3, more:false})});
    f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
    const dom = guestDisclosureDom(guestKey(view), 1, "thumbs_up");
    disclosureClick(f, dom.chip);
    assert.match(dom.bubble.children[0].innerHTML, /<li>Bob<\/li><li>You<\/li>/, JSON.stringify(over));
    assert.doesNotMatch(dom.bubble.children[0].innerHTML, /pending|not confirmed/, JSON.stringify(over));
    f.feature.destroy();
  }
});

function laneIndex(extra = {}) {
  return { ...base, chat: "idx", title: "Shared lane · Protein", unread: true, mirror_last: 1, seen_mirror: 0, comments_last: 1, seen_comments: 0, lane: { name: "Protein", color: "#11aa22", chats: [{ chat: "c", created_at: "1" }] }, ...extra };
}

test("a title prefix or a non-object lane stays an ordinary chat", () => {
  const plain = { ...base, chat: "p", title: "Shared lane · Fake" };
  const arrayLane = { ...base, chat: "w", title: "Shared lane · Weird", lane: ["nope"] };
  const textLane = { ...base, chat: "t", title: "Shared lane · Text", lane: "nope" };
  assert.deepEqual(guestGroups([plain, arrayLane, textLane], [])[0].items.map(view => view.chat).sort(), ["p", "t", "w"]);
});

test("an index subscription is left out of its sharer group", () => {
  const groups = guestGroups([laneIndex(), { ...base, unread: false, mirror_last: 0, seen_mirror: 0 }], []);
  const kept = groups[0].items.concat(...groups[0].lanes.map(lane => lane.items));
  assert.deepEqual(kept.map(view => view.chat), ["c"]);
});

test("an index subscription is not pinned", () => {
  const index = laneIndex();
  const chat = { ...base };
  const pinned = guestModule.sharedPinnedOrder([], [index, chat], [guestModule.sharedActivityId(index), guestModule.sharedActivityId(chat)]);
  assert.deepEqual(pinned.map(item => item.id), [guestModule.sharedActivityId(chat)]);
});

test("an index subscription is not a count, a search target, or a jump target", async () => {
  const index = laneIndex({ mirror_last: 0 });
  const chat = { ...base, unread: false, mirror_last: 0, seen_mirror: 0, comments_last: 0 };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([index, chat]) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.activities().some(view => view.chat === "idx"), false);
  assert.doesNotMatch(f.feature.tab.tabHTML(false), /tabbadge/);
  assert.equal(f.feature.hasActivity("team/" + guestKey(index)), false);
  assert.equal(f.feature.jumpToSource({ server: "s", owner: "o", chat: "idx", generation: "g", log: "mirror", seq: 1 }), false);
  f.feature.destroy();
});

test("an index subscription is not classified for unread comments", async () => {
  const index = laneIndex({ mirror_last: 0 });
  const needy = { ...base, chat: "need", unread: true, mirror_last: 0, seen_mirror: 0, comments_last: 1, seen_comments: 0 };
  const paths = [];
  const f = nativeViewFixture(
    async path => path === "/api/team/subscriptions" ? list([index, needy]) : readAnswer(),
    async path => { paths.push(path); return commentsAnswer(); },
  );
  f.feature.tick(); await f.feature.settled();
  assert.equal(paths.some(path => path.includes("/idx/")), false);
  assert.equal(paths.some(path => path.includes("/need/")), true);
  f.feature.destroy();
});

test("the activity list renders a lane sub-group from the feature groups", async () => {
  const index = laneIndex({ lane: { name: "Protein", color: "#11aa22", chats: [{ chat: "two", created_at: "2" }, { chat: "one", created_at: "1" }] } });
  const two = { ...base, chat: "two", title: "Two", unread: false, mirror_last: 0, seen_mirror: 0 };
  const one = { ...base, chat: "one", title: "One", unread: false, mirror_last: 0, seen_mirror: 0 };
  const owner = { ...base, chat: "owned", title: "Owned", access: "owner" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([index, two, one, owner]) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  assert.deepEqual(f.feature.tab.activities().map(view => view.chat), ["two", "one"], "activities stay index-free and owner-free");
  const groups = f.feature.tab.groups();
  assert.equal(groups.length, 1);
  assert.equal(groups.flatMap(group => group.items.concat(...(group.lanes || []).map(lane => lane.items))).some(view => view.access === "owner"), false, "an owner copy stays out of the lane group");
  assert.equal(groups[0].lanes.length, 1);
  assert.equal(groups[0].lanes[0].label, "Protein");
  assert.equal(groups[0].lanes[0].color, "#11aa22");
  assert.deepEqual(groups[0].lanes[0].items.map(view => view.chat), ["one", "two"]);
  const listEl = { innerHTML: "", querySelectorAll() { return []; } };
  const cards = createCardsFeature({
    roots: { tabs: { innerHTML: "", querySelectorAll() { return []; } }, list: listEl },
    document: { title: "", querySelector() { return null; } },
    CSS: { escape: value => value },
    sharedTab: f.feature.tab,
    nodes: () => [], pinned: () => [], archived: () => [],
    cardTab: () => "current", expanded: () => new Set(),
    setInterval: () => 0, clearInterval() {},
  });
  cards.render();
  const html = listEl.innerHTML;
  assert.match(html, /class="attnfold activity-group lane-group lane-indent open" data-activity-group="owner\/s\/o\/lane\/idx"/);
  assert.match(html, /<span class="laneswatch" style="background:#11aa22"><\/span><span class="foldlabel">Protein<\/span>/);
  assert.match(html, /class="card shared-card[^"]*lane-indent[^"]*"\s+id="card-team\/s\/o\/one\/g">[\s\S]*?<span class="stripe" style="background:#11aa22"><\/span>/);
  assert.match(html, /class="card shared-card[^"]*lane-indent[^"]*"\s+id="card-team\/s\/o\/two\/g">[\s\S]*?<span class="stripe" style="background:#11aa22"><\/span>/);
  assert.equal((html.match(/card-team\/s\/o\/one\/g/g) || []).length, 1);
  assert.doesNotMatch(html, /card-team\/s\/o\/idx|card-team\/s\/o\/owned/);
  cards.destroy();
  f.feature.destroy();
});

test("a live lane keeps the chats an ended index also lists", async () => {
  const chats = [{ chat: "a", created_at: "1" }, { chat: "b", created_at: "2" }];
  const earlyIndex = laneIndex({ chat: "aaa", state: "ended", title: "Shared lane · aaa", lane: { name: "aaa", color: "#000000", chats } });
  const oldIndex = laneIndex({ chat: "old", state: "ended", title: "Shared lane · old", lane: { name: "old", color: "#111111", chats } });
  const liveIndex = laneIndex({ chat: "new", title: "Shared lane · new", lane: { name: "new", color: "#11aa22", chats } });
  const liveA = { ...base, chat: "a", title: "A", generation: "g" };
  const liveB = { ...base, chat: "b", title: "B", generation: "g" };
  const endedA = { ...base, chat: "a", title: "A ended", generation: "e", state: "ended" };
  const views = [earlyIndex, oldIndex, liveIndex, liveA, liveB, endedA];
  const deleted = [];
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") {
      deleted.push(path);
      return {};
    }
    return readAnswer([], 0, false, liveA);
  }, undefined, undefined, { confirm: () => true });
  f.feature.tick(); await f.feature.settled();
  assert.deepEqual(f.feature.tab.activities().map(view => view.chat).sort(), ["a", "a", "b"], "activities stay index-free");
  const groups = f.feature.tab.groups();
  assert.deepEqual(groups[0].lanes.map(lane => [lane.label, lane.items.map(item => item.generation + ":" + item.chat)]), [["new", ["g:a", "g:b"]]]);
  assert.deepEqual(groups[0].items.map(item => item.generation + ":" + item.chat), ["e:a"]);
  assert.equal(guestModule.laneForChat(liveA, views).name, "new");
  assert.equal(guestModule.laneForChat(liveA, views).index, "new");
  const listEl = { innerHTML: "", querySelectorAll() { return []; } };
  const cards = createCardsFeature({
    roots: { tabs: { innerHTML: "", querySelectorAll() { return []; } }, list: listEl },
    document: { title: "", querySelector() { return null; } },
    CSS: { escape: value => value },
    sharedTab: f.feature.tab,
    nodes: () => [], pinned: () => [], archived: () => [],
    cardTab: () => "current", expanded: () => new Set(),
    setInterval: () => 0, clearInterval() {},
  });
  cards.render();
  const html = listEl.innerHTML;
  const laneAt = html.indexOf('data-activity-group="owner/s/o/lane/new"');
  const liveAt = html.indexOf('id="card-team/s/o/a/g"');
  const endedAt = html.indexOf('id="card-team/s/o/a/e"');
  assert.ok(laneAt !== -1 && liveAt !== -1 && endedAt !== -1 && laneAt < liveAt && liveAt < endedAt, html);
  assert.equal((html.match(/lane-group/g) || []).length, 1);
  assert.doesNotMatch(html, /lane\/(?:aaa|old)|foldlabel">(?:aaa|old)/);
  cards.destroy();
  f.open("team/" + guestKey(liveA));
  await f.feature.settled();
  f.leave("team/" + guestKey(liveA));
  await f.feature.settled();
  assert.deepEqual(deleted, [
    "/api/team/subscriptions/s/o/a/g",
    "/api/team/subscriptions/s/o/a/e",
    "/api/team/subscriptions/s/o/b/g",
    "/api/team/subscriptions/s/o/new/g",
  ]);
  f.feature.destroy();
});

test("ended indexes alone leave no sharer group", async () => {
  const chats = [{ chat: "a", created_at: "1" }];
  const oldIndex = laneIndex({ chat: "old", state: "ended", owner_name: "Ada", server_name: "lab", title: "Shared lane · old", lane: { name: "old", color: "#111111", chats } });
  const olderIndex = laneIndex({ chat: "older", state: "ended", owner_name: "Ada", server_name: "lab", title: "Shared lane · older", lane: { name: "older", color: "#222222", chats } });
  const plain = { ...base, server: "t", owner: "p", chat: "plain", owner_name: "Bea", server_name: "desk", title: "Plain" };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([oldIndex, olderIndex, plain]) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  assert.deepEqual(f.feature.tab.activities().map(view => view.chat), ["plain"], "activities stay index-free");
  const groups = f.feature.tab.groups();
  assert.deepEqual(groups.map(group => group.key), ["t/p"]);
  const listEl = { innerHTML: "", querySelectorAll() { return []; } };
  const cards = createCardsFeature({
    roots: { tabs: { innerHTML: "", querySelectorAll() { return []; } }, list: listEl },
    document: { title: "", querySelector() { return null; } },
    CSS: { escape: value => value },
    sharedTab: f.feature.tab,
    nodes: () => [], pinned: () => [], archived: () => [],
    cardTab: () => "current", expanded: () => new Set(),
    setInterval: () => 0, clearInterval() {},
  });
  cards.render();
  const html = listEl.innerHTML;
  assert.doesNotMatch(html, /data-activity-group="owner\/s\/o"|foldlabel">Ada/);
  assert.match(html, /data-activity-group="owner\/t\/p"/);
  assert.match(html, /foldlabel">Bea · desk/);
  cards.destroy();
  assert.deepEqual(guestGroups([laneIndex()], []), []);
  f.feature.destroy();
});

test("a lane chat notice names the shared lane", () => {
  const html = guestModule.sharingNoticeHTML("Ada <b>", [], "<img src=x onerror=1>");
  assert.match(html, /Part of Ada &lt;b&gt;'s shared lane &lt;img src=x onerror=1&gt;/);
  assert.doesNotMatch(html, /<img|<b>/);
  assert.doesNotMatch(guestModule.sharingNoticeHTML("Ada", []), /shared lane/);
});

test("opening a lane chat adds the lane to the sharing notice", async () => {
  const index = laneIndex();
  const zeta = { ...base, chat: "zdx", title: "Shared lane · zeta", lane: { name: "zeta", color: "#334455", chats: [{ chat: "c", created_at: "1" }] } };
  const other = { ...base, server: "other", owner: "p", chat: "odx", owner_name: "Zed", server_name: "Other", title: "Shared lane · Other", lane: { name: "Other", color: "#abcdef", chats: [{ chat: "c", created_at: "1" }] } };
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([index, zeta, other, { ...base }]) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  assert.match(f.get("msgs").innerHTML, /Part of Owner's shared lane Protein/);
  assert.doesNotMatch(f.get("msgs").innerHTML, /shared lane zeta|shared lane Other/);
  f.feature.destroy();
});

test("a sharer with no lane has an empty lane list", () => {
  assert.deepEqual(guestGroups([{ ...base }], [])[0].lanes, []);
});

test("lane chats form ordered sub-groups and a chat joins only the first", () => {
  const alpha = { ...base, chat: "adx", title: "Shared lane · Alpha", lane: { name: "Alpha", color: "#334455", chats: [{ chat: "only", created_at: "1" }] } };
  const same = { ...base, chat: "bdx", title: "Shared lane · alpha", lane: { name: "alpha", color: 4, chats: [] } };
  const empty = { ...base, chat: "edx", title: "Shared lane · Empty", lane: { name: 5 } };
  const protein = { ...base, chat: "idx", title: "Shared lane · Protein", lane: { name: "Protein", color: "#11aa22", chats: [null, { chat: "c", created_at: "1" }] } };
  const zeta = { ...base, chat: "zdx", title: "Shared lane · zeta", lane: { name: "zeta", color: "red;background:url(x)", chats: [{ chat: "late", created_at: "2" }, { chat: "early", created_at: "1" }, { chat: "c", created_at: "1" }] } };
  const other = { ...base, server: "other", owner: "p", chat: "odx", owner_name: "Zed", server_name: "Other", title: "Shared lane · Other", lane: { name: "Other", color: "#abcdef", chats: [{ chat: "c", created_at: "1" }] } };
  const early = { ...base, chat: "early", title: "A", first_seen: "1" };
  const late = { ...base, chat: "late", title: "A", first_seen: "2" };
  const chat = { ...base, chat: "c", title: "C" };
  const only = { ...base, chat: "only", title: "Only" };
  const loose = { ...base, chat: "loose", title: "Zed" };
  const groups = guestGroups([zeta, protein, alpha, same, empty, other, late, early, chat, only, loose], []);
  const home = groups.find(group => group.key === "s/o");
  assert.deepEqual(home.lanes.map(lane => [lane.key, lane.label, lane.color, lane.items.map(item => item.chat)]), [
    ["s/o/lane/edx", "", "", []],
    ["s/o/lane/adx", "Alpha", "#334455", ["only"]],
    ["s/o/lane/bdx", "alpha", "", []],
    ["s/o/lane/idx", "Protein", "#11aa22", ["c"]],
    ["s/o/lane/zdx", "zeta", "red;background:url(x)", ["early", "late"]],
  ]);
  assert.deepEqual(home.items.map(item => item.chat), ["loose"]);
  assert.equal(groups.some(group => group.key === "other/p"), false);
  assert.equal(guestModule.laneForChat(chat, [protein, zeta]).name, "Protein");
  assert.equal(guestModule.laneForChat(chat, [other, protein]).index, "idx");
  assert.equal(guestModule.laneForChat(protein, [protein]), null);
  assert.equal(guestModule.laneForChat(null, null), null);
  assert.equal(guestModule.laneForChat(early, [protein]), null);
  assert.equal(guestModule.laneForChat(chat, null), null);
  const uncolored = { ...base, chat: "bdx", lane: { name: "alpha", color: 4, chats: [{ chat: "c", created_at: "1" }] } };
  assert.equal(guestModule.laneForChat(chat, [uncolored]).color, "");
});

function leaveLaneList() {
  const copy = "a".repeat(32);
  const index = laneIndex({ lane: { name: "Protein", color: "#11aa22", chats: [null, { chat: "" }, { chat: "c", created_at: "1" }, { chat: "late", created_at: "2" }, { chat: "missing", created_at: "3" }] } });
  const late = { ...base, chat: "late", title: "Late", people_copy_instance: copy };
  const loose = { ...base, chat: "loose", title: "Loose" };
  return { copy, index, late, loose, views: [index, { ...base }, late, loose, { ...base, server: "other", owner: "p", chat: "late" }, { ...base, owner: "p", chat: "c" }] };
}

test("the sharing section explains lane sharing", () => {
  const readme = readFileSync(new URL("../../README.md", import.meta.url), "utf8");
  const section = readme.slice(readme.indexOf("Team sharing never gives"), readme.indexOf("When People file support"));
  assert.match(section, /share a lane/);
  assert.match(section, /archived chats in that lane stay private/);
  assert.match(section, /new chat started in the lane is shared automatically/);
  assert.match(section, /Leave lane/);
});

test("a plain chat keeps the single-chat leave label", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  assert.equal(f.feature.tab.leaveLabel("team/s/o/c/g"), "Leave shared chat and remove local copy");
  f.feature.destroy();
});

test("a lane chat offers leave lane and deletes the lane after one confirm", async () => {
  const { copy, views } = leaveLaneList();
  const deleted = [];
  let message = "";
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") {
      deleted.push(path);
      if (path.includes("/late/")) throw Object.assign(new Error("missing"), { status: 404 });
      return {};
    }
    return readAnswer();
  }, undefined, undefined, { confirm: text => { message = text; return true; } });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  assert.equal(f.feature.tab.leaveLabel("team/s/o/c/g"), "Leave lane");
  f.leave();
  await f.feature.settled();
  assert.equal(message, "Leave the shared lane Protein and remove its saved chats from this computer? The owner's chats will not be deleted.");
  assert.deepEqual(deleted, [
    "/api/team/subscriptions/s/o/c/g",
    "/api/team/subscriptions/s/o/late/g?copy_instance=" + copy,
    "/api/team/subscriptions/s/o/idx/g",
  ]);
  assert.equal(f.feature.tab.activities().some(view => view.server === "s" && view.owner === "o" && (view.chat === "c" || view.chat === "late")), false);
  assert.equal(f.feature.tab.activities().some(view => view.chat === "loose"), true);
  assert.equal(f.feature.tab.activities().some(view => view.server === "other" && view.chat === "late"), true);
  assert.equal(f.feature.tab.activities().some(view => view.owner === "p" && view.chat === "c"), true);
  f.feature.destroy();
});

test("a finished lane leave keeps the chat the reader moved to", async () => {
  const { views, loose } = leaveLaneList();
  const pending = deferred();
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") return pending.promise;
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  f.leave();
  f.open("team/" + guestKey(loose));
  pending.resolve({});
  await f.feature.settled();
  assert.equal(f.feature.tab.selected(), "team/" + guestKey(loose));
  assert.equal(f.feature.hasActivity("team/s/o/c/g"), false);
  assert.equal(f.feature.hasActivity("team/s/o/late/g"), false);
  f.feature.destroy();
});

test("a lane leave stops on the first failed removal and keeps the local list", async () => {
  for (const [error, note] of [
    [Object.assign(new Error(JSON.stringify({ error: "unreachable" })), { status: 503 }), "The server could not be reached. Try again later."],
    [new Error("not json"), "That did not work. Try again."],
  ]) {
    const { views } = leaveLaneList();
    const deleted = [];
    const f = nativeViewFixture(async (path, opts) => {
      if (path === "/api/team/subscriptions") return list(views);
      if (opts?.method === "DELETE") {
        deleted.push(path);
        if (path.includes("/late/")) throw error;
        return {};
      }
      return readAnswer();
    });
    f.feature.tick(); await f.feature.settled();
    f.open(); await f.feature.settled();
    f.leave();
    await f.feature.settled();
    assert.deepEqual(deleted, ["/api/team/subscriptions/s/o/c/g", "/api/team/subscriptions/s/o/late/g?copy_instance=" + "a".repeat(32)]);
    assert.equal(f.get("guestnote").textContent, note);
    f.leave(); await f.feature.settled();
    assert.equal(deleted.filter(path => path.endsWith("/s/o/c/g")).length, 2);
    assert.equal(f.get("guestnote").textContent, note);
    assert.equal(f.feature.tab.activities().some(view => view.server === "s" && view.owner === "o" && view.chat === "c"), true);
    f.feature.destroy();
  }
});

test("a lane leave that fails after the reader moves on leaves the new view alone", async () => {
  const { views, loose } = leaveLaneList();
  const pending = deferred();
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") return pending.promise;
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  f.leave();
  f.open("team/" + guestKey(loose));
  pending.reject(new Error(JSON.stringify({ error: "unreachable" })));
  await f.feature.settled();
  assert.equal(f.feature.tab.selected(), "team/" + guestKey(loose));
  assert.equal(f.get("guestnote").textContent, "");
  assert.equal(f.feature.tab.activities().some(view => view.server === "s" && view.owner === "o" && view.chat === "c"), true);
  f.feature.destroy();
});

test("a lane leave that finishes after destroy does not refresh the list", async () => {
  const { views } = leaveLaneList();
  const pending = deferred();
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") return pending.promise;
    return readAnswer();
  });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  const before = f.invalidations();
  f.leave();
  f.feature.destroy();
  pending.resolve({});
  await f.feature.settled();
  assert.equal(f.invalidations(), before);
});

test("cancelling a lane leave deletes nothing", async () => {
  const { views } = leaveLaneList();
  let message = "", deletes = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (path === "/api/team/subscriptions") return list(views);
    if (opts?.method === "DELETE") deletes++;
    return readAnswer();
  }, undefined, undefined, { confirm: text => { message = text; return false; } });
  f.feature.tick(); await f.feature.settled();
  f.open(); await f.feature.settled();
  f.leave();
  assert.equal(message, "Leave the shared lane Protein and remove its saved chats from this computer? The owner's chats will not be deleted.");
  assert.equal(deletes, 0);
  f.feature.destroy();
});

/* G5: the shared-tab facade's hub section and its join and direct actions. */
import { hubSections } from "../js/team-hub.js";
const hubFixture = (api, extra = {}) => nativeViewFixture(api, undefined, undefined, { hubSections, ...extra });
const LIST_PATH = "/api/team/subscriptions";
const HUB_SRV = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee';
const HUB_ADA = '11111111111111111111111111111111';
const HUB_BEN = '22222222222222222222222222222222';
const hubRoom = (extra) => ({ server: HUB_SRV, owner: HUB_SRV, server_name: 'lab', owner_name: 'lab', access: 'write', state: 'live', title: 'general', kind: 'general', chat: '0000000000000000', generation: 'g0', first_seen: '2026-11-12T09:30:00Z', mirror_last: 0, comments_last: 0, seen_mirror: 0, seen_comments: 0, ...extra });
const hubDirectory = (joined) => [{ server: HUB_SRV, self: HUB_ADA, rooms: [
  { chat: '0000000000000000', title: 'general', kind: 'general', member_count: 2, joined: true },
  { chat: 'journal-chat', title: 'journal-club', kind: 'group', member_count: 5, joined }], seats: [{ id: HUB_ADA, name: 'Ada' }, { id: HUB_BEN, name: 'Ben' }] }];
const hubAnswer = (subs, joined) => ({ subscriptions: subs, servers: [{ id: HUB_SRV, delivery: 'ok' }], directory: hubDirectory(joined), truncated: false });

test('G5: tab.hub shows the server section from the directory and the room subscriptions', async () => {
  const f = hubFixture(async () => hubAnswer([hubRoom({})], false));
  await f.feature.refresh();
  await f.feature.settled();
  const [section] = f.feature.tab.hub();
  assert.equal(section.key, 'server/' + HUB_SRV);
  assert.equal(section.rooms[0].label, 'general');
  assert.equal(section.rooms[0].activityId, 'team/' + guestKey(hubRoom({})));
  assert.equal(section.rooms[1].activityId, null);
});

test('G5: a listing without a directory or servers has no sections', async () => {
  const f = hubFixture(async () => ({ subscriptions: [hubRoom({})], truncated: false }));
  await f.feature.refresh();
  await f.feature.settled();
  assert.deepEqual(f.feature.tab.hub(), []);
});

test('G5: tab.groups leaves the room subscriptions out of the owner groups', async () => {
  const f = hubFixture(async () => hubAnswer([hubRoom({})], false));
  await f.feature.refresh();
  await f.feature.settled();
  assert.deepEqual(f.feature.tab.groups(), []);
  assert.equal(f.feature.tab.activities().length, 1, 'the room stays in the activities');
});

test('G5: hubJoin joins with one PUT and opens the group once it is listed', async () => {
  const joinedView = hubRoom({ chat: 'journal-chat', generation: 'j1', title: 'journal-club', kind: 'group', first_seen: '2026-11-20T09:30:00Z' });
  const sent = [];
  let joined = false;
  const api = async (path, opts) => {
    sent.push([opts && opts.method ? opts.method : 'GET', path]);
    if (path === LIST_PATH) return hubAnswer(joined ? [hubRoom({}), joinedView] : [hubRoom({})], joined);
    joined = true;
    return joinedView;
  };
  const opened = [];
  const f = hubFixture(api, { panel: { select(id) { opened.push(id); } } });
  await f.feature.refresh();
  await f.feature.settled();
  await f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
  await f.feature.settled();
  assert.equal(sent.filter(([method]) => method === 'PUT').length, 1);
  assert.deepEqual(opened, ['team/' + guestKey(joinedView)]);
});

test('G5: a second hubJoin while the first is pending is ignored', async () => {
  const joinedView = hubRoom({ chat: 'journal-chat', generation: 'j1', title: 'journal-club', kind: 'group' });
  let puts = 0;
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const api = async (path) => {
    if (path === LIST_PATH) return hubAnswer([hubRoom({})], false);
    puts++;
    await gate;
    return joinedView;
  };
  const f = hubFixture(api);
  await f.feature.refresh();
  await f.feature.settled();
  const first = f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
  const second = f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
  release();
  await Promise.all([first, second]);
  assert.equal(puts, 1);
});

test('G5: hubDirect opens the direct chat with one PUT', async () => {
  const direct = hubRoom({ chat: 'chat-ben', generation: 'd1', title: '', kind: 'direct', peer: { seat: HUB_BEN, name: 'Ben' } });
  const sent = [];
  let opened = false;
  const api = async (path, opts) => {
    sent.push([opts && opts.method ? opts.method : 'GET', path]);
    if (path === LIST_PATH) return hubAnswer(opened ? [hubRoom({}), direct] : [hubRoom({})], false);
    opened = true;
    return direct;
  };
  const shown = [];
  const f = hubFixture(api, { panel: { select(id) { shown.push(id); } } });
  await f.feature.refresh();
  await f.feature.settled();
  await f.feature.tab.hubDirect(HUB_SRV, HUB_BEN);
  await f.feature.settled();
  assert.equal(sent.filter(([method]) => method === 'PUT').length, 1);
  assert.deepEqual(shown, ['team/' + guestKey(direct)]);
});

test('G5: a failed join says so in the toast and opens nothing', async () => {
  const toasts = [];
  const api = async (path) => {
    if (path === LIST_PATH) return hubAnswer([hubRoom({})], false);
    throw Object.assign(new Error('{"error":"unreachable"}'), { status: 502 });
  };
  const opened = [];
  const f = hubFixture(api, { toast: text => toasts.push(text), panel: { select(id) { opened.push(id); } } });
  await f.feature.refresh();
  await f.feature.settled();
  await f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
  await f.feature.settled();
  assert.equal(toasts.length, 1);
  assert.match(toasts[0], /server could not be reached/);
  assert.deepEqual(opened, []);
});

test('G5: a failure with another code, or with no code, gets the general text', async () => {
  for (const message of ['{"error":"refused"}', 'not json']) {
    const toasts = [];
    const api = async (path) => {
      if (path === LIST_PATH) return hubAnswer([hubRoom({})], false);
      throw Object.assign(new Error(message), { status: 502 });
    };
    const f = hubFixture(api, { toast: text => toasts.push(text) });
    await f.feature.refresh();
    await f.feature.settled();
    await f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
    await f.feature.settled();
    assert.deepEqual(toasts, ['That did not work. Try again.'], message);
  }
});

/* G6: the room panel, its header actions, the limit line, the composer gate,
   the details list, the leave flow and the rename and create sheet. */
const RS = 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee';
const RADA = '11111111111111111111111111111111';
const RBEN = '22222222222222222222222222222222';
const RCHEN = '33333333333333333333333333333333';
const roomView = (extra) => ({ server: RS, owner: RS, server_name: 'lab', owner_name: 'lab', access: 'write', state: 'live', title: 'seminar', kind: 'group', chat: 'seminar-chat', generation: 'g1', first_seen: '2026-11-12T09:30:00Z', mirror_last: 0, comments_last: 0, seen_mirror: 0, seen_comments: 0, members: [{ seat: RADA, name: 'Ada', access: 'write' }, { seat: RBEN, name: 'Ben', access: 'write' }], ...extra });
const roomDir = (rooms) => [{ server: RS, self: RADA, rooms: rooms || [{ chat: 'seminar-chat', title: 'seminar', kind: 'group', member_count: 2, joined: true }], seats: [{ id: RADA, name: 'Ada' }, { id: RBEN, name: 'Ben' }, { id: RCHEN, name: 'Chen' }] }];
const roomAnswer = (subs, dir) => ({ subscriptions: subs, servers: [{ id: RS, delivery: 'ok' }], directory: dir || roomDir(), truncated: false });
function roomFixture(api, extra = {}) {
  const sheets = [];
  const counts = { closes: 0, confirms: [], selects: [], removed: 0 };
  // A room's read answers its own view (the list is answered by the test's api).
  const reading = async (path, opts) => {
    const read = !opts || !opts.method || opts.method === 'GET';
    if (read && path.startsWith('/api/team/subscriptions/')) {
      const key = path.slice('/api/team/subscriptions/'.length).split('?')[0];
      const listed = (await api('/api/team/subscriptions')).subscriptions.find(view => guestKey(view) === key);
      return readAnswer([], 0, false, listed);
    }
    return api(path, opts);
  };
  const f = nativeViewFixture(reading, undefined, undefined, {
    hubSections,
    openSheet: id => sheets.push(id),
    closeSheets: () => { counts.closes++; },
    confirmRemove: text => { counts.confirms.push(text); return extra.confirmAnswer ?? true; },
    panel: { select(id) { counts.selects.push(id); }, removed() { counts.removed++; } },
    ...extra,
  });
  return { ...f, sheets, counts };
}
async function openRoom(f, view) {
  await f.feature.refresh();
  await f.feature.settled();
  f.feature.selectActivity('team/' + guestKey(view));
  await f.feature.settled();
}
const click = (f, id) => f.get(id).listeners.get('click')();

test('G6: a group header shows its title and "Group · <server>", with no "From" line', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  assert.equal(f.get('chattitle').textContent, 'seminar');
  assert.equal(f.get('chatmission').textContent, 'Group · lab');
  assert.doesNotMatch(f.get('chatmission').textContent, /From/);
});

test('G6: a direct header shows the other person, and yourself for the chat with yourself', async () => {
  const dm = roomView({ chat: 'chat-ben', generation: 'd1', title: '', kind: 'direct', peer: { seat: RBEN, name: 'Ben' } });
  const f = roomFixture(async () => roomAnswer([dm]));
  await openRoom(f, dm);
  assert.equal(f.get('chattitle').textContent, 'Ben');
  assert.equal(f.get('chatmission').textContent, 'Direct chat · lab');
  const me = roomView({ chat: 'chat-me', generation: 'd2', title: '', kind: 'direct', peer: { seat: RADA, name: 'Ada' } });
  const g = roomFixture(async () => roomAnswer([me]));
  await openRoom(g, me);
  assert.equal(g.get('chattitle').textContent, 'Ada (you)');
});

test('G6: a room has no sharing notice; an ordinary shared chat keeps it', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  assert.doesNotMatch(f.get('msgs').innerHTML, /sharing-notice/);
});

test('G6: the status line shows the limit text when the room is high, and the share state otherwise', async () => {
  const high = roomView({ usage: { log_bytes: 96, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } });
  const f = roomFixture(async () => roomAnswer([high]));
  await openRoom(f, high);
  assert.equal(f.get('gueststate').textContent, 'seminar is 96 % full (messages) — ask the server operator');
  const plain = roomView({ usage: { log_bytes: 10, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } });
  const g = roomFixture(async () => roomAnswer([plain]));
  await openRoom(g, plain);
  assert.equal(g.get('gueststate').textContent, '', 'a room below the limit shows no status line (B3)');
});

test('G6: the composer is off when the room is full, and on again when a later list shows it below full', async () => {
  const full = roomView({ usage: { log_bytes: 100, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } });
  let subs = [full];
  const f = roomFixture(async () => roomAnswer(subs));
  await openRoom(f, full);
  assert.equal(f.feature.peopleContext().writable, false);
  subs = [roomView({ usage: { log_bytes: 10, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } })];
  await f.feature.refresh();
  await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable, true);
});

test('G6: a post answered 507 closes the composer until a later list shows the room below full', async () => {
  const v = roomView({});
  let subs = [v];
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer(subs);
    if (opts && opts.method === 'POST') throw Object.assign(new Error('{"error":"storage_full"}'), { status: 507 });
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  assert.equal(f.feature.peopleContext().writable, true);
  await f.feature.sendPeople(guestKey(v), 'hello').catch(() => {});
  assert.equal(f.feature.peopleContext().writable, false);
  subs = [roomView({ usage: { log_bytes: 10, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } })];
  await f.feature.refresh();
  await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable, true);
});

// D5 (G9b, G10 dry run): a room's ⓘ opens its details, which hold only the members
// and the Renamed-by line. app.js used to hide ⓘ and the panel for every received chat,
// so the decision now lives here (syncHeaderButtons) and app.js does not override it.
test('D5: a room shows ⓘ, and ⓘ opens its members and Renamed-by line only', async () => {
  const room = roomView({ renamed_by: RBEN, renamed_by_name: 'Ben', renamed_at: '2026-11-30T09:00:00.000Z' });
  const f = roomFixture(async () => roomAnswer([room]));
  await openRoom(f, room);
  // The state app.js left before D5 for a received chat: ⓘ and the panel hidden.
  f.get('infobtn').hidden = true;
  f.get('chatdetails').hidden = true;
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('infobtn').hidden, false, 'a room shows ⓘ');
  assert.equal(f.get('chathead').classList.contains('room-info'), true, 'the room hides its description controls');
  assert.equal(f.get('chathead').classList.contains('details-open'), false, 'the details start closed');
  let stopped = 0;
  f.dispatchDocument('click', { target: f.get('infobtn'), stopPropagation() { stopped++; } });
  assert.equal(f.get('chathead').classList.contains('details-open'), true, 'ⓘ opens the details');
  assert.equal(f.get('chatdetails').hidden, false);
  assert.equal(f.get('infobtn').attrs['aria-label'], 'hide details');
  assert.match(f.get('chatmembers').innerHTML, /Renamed by Ben/);
  assert.equal(stopped, 1, 'the click does not reach the chat\'s own details toggle');
  f.dispatchDocument('click', { target: f.get('infobtn'), stopPropagation() { stopped++; } });
  assert.equal(f.get('chathead').classList.contains('details-open'), false, 'a second click closes them');
  assert.equal(f.get('infobtn').attrs['aria-label'], 'show details');
});

test('D5: a received chat without a room has no ⓘ, and an own chat keeps its own ⓘ', async () => {
  const room = roomView({});
  const f = roomFixture(async () => roomAnswer([room]));
  f.get('infobtn').hidden = false;
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('infobtn').hidden, true, 'nothing is open, so a received chat has no ⓘ');
  f.get('infobtn').hidden = true;
  f.feature.syncHeaderButtons(false);
  assert.equal(f.get('infobtn').hidden, true, 'an own chat is left to the chat\'s ⓘ');
  f.get('infobtn').hidden = false;
  f.feature.syncHeaderButtons(false);
  assert.equal(f.get('infobtn').hidden, false, 'an own chat\'s ⓘ is not hidden by the guest');
});

// D6b (G9c, real binaries): the composer's send handler, the guest's publish, a list
// poll and the composer's chrome in one fixture. A room at 98 % answers 507 to the send.
// The list poll at 98 % must not reopen the composer: the flag holds while the room is
// high or full, and the header says the group is full.
function composerElement() {
  const attrs = {}, listeners = new Map();
  return {
    id: '', innerHTML: '', textContent: '', get innerText() { return this.textContent; }, value: '', hidden: false, disabled: false, title: '',
    dataset: {}, style: {}, children: [], parentNode: null, classList: classListOf(), attrs,
    setAttribute(name, value) { attrs[name] = String(value); }, getAttribute(name) { return Object.prototype.hasOwnProperty.call(attrs, name) ? attrs[name] : null; },
    addEventListener(type, fn) { listeners.set(type, [...(listeners.get(type) || []), fn]); }, removeEventListener() {}, listeners,
    focus() {}, blur() {}, select() {}, contains(node) { return node === this; }, closest() { return null; },
    querySelector() { return null; }, querySelectorAll() { return []; }, insertAdjacentHTML() {},
    appendChild(child) { this.children.push(child); child.parentNode = this; return child; }, remove() {},
    getBoundingClientRect() { return { left: 0, top: 0, width: 300, height: 40, right: 300, bottom: 40 }; },
    scrollHeight: 40, offsetHeight: 40, clientHeight: 40, scrollTop: 0,
  };
}
const usagePercent = pct => ({ log_bytes: pct, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 });
test('D6b: the composer send of a room at 98 % that answers 507 keeps the room full across list polls, with the draft in the composer', async () => {
  const v = roomView({ usage: usagePercent(98) });
  let composer = null, posts = 0;
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'POST') { posts++; throw Object.assign(new Error('{"error":"server_full"}'), { status: 507 }); }
  };
  const f = roomFixture(api, { panel: { select() {}, removed() {}, changed: () => composer?.refreshDestination() } });
  const alerts = [];
  const roots = {};
  for (const id of ['recovery', 'destinationPeople', 'destinationAgent', 'destination', 'sendbtn', 'promptbar', 'prompt', 'attstage', 'attmenu', 'attimg', 'attfile', 'attadd']) roots[id] = composerElement();
  try {
    await openRoom(f, v);
    composer = createComposerFeature({
      roots,
      document: { execCommand: () => false, activeElement: null, body: composerElement(), documentElement: composerElement(), createElement: () => composerElement(), addEventListener() {}, removeEventListener() {} },
      storage: { getItem: () => null, setItem() {}, removeItem() {} },
      sel: () => 'team/' + guestKey(v),
      nodeById: () => null,
      alert: message => alerts.push(message),
      esc: text => String(text),
      icons: {},
      now: () => 1_000_000,
      agentAllowed: () => false,
      peopleContext: () => f.feature.peopleContext(),
      sendPeople: (...args) => f.feature.sendPeople(...args),
    });
    composer.bind();
    composer.onSelect();
    await f.feature.settled();
    composer.setPromptText('saved text');
    await composer.sendPrompt();
    await f.feature.settled();
    assert.equal(posts, 1, 'the composer posted once');
    assert.ok(alerts.includes('This group is full — ask the server operator'), 'the send says the group is full: ' + alerts.join(' | '));
    assert.equal(f.feature.peopleContext().writable, false, 'the room is full for the composer');
    assert.equal(roots.prompt.attrs.contenteditable, 'false', 'the composer is off');
    assert.equal(roots.promptbar.classList.contains('closed'), true, 'the composer bar is closed');
    assert.equal(composer.promptText(), 'saved text', 'the draft stays in the composer');
    assert.equal(f.get('gueststate').textContent, 'This group is full — ask the server operator', 'the header says the group is full');
    // The list still says 98 %; a poll must keep the room full.
    await f.feature.refresh();
    await f.feature.settled();
    assert.equal(f.feature.peopleContext().writable, false, 'a list at 98 % after the refusal keeps the room full');
    assert.equal(f.get('gueststate').textContent, 'This group is full — ask the server operator', 'the header still says the group is full after a poll');
    composer.refreshDestination();
    assert.equal(roots.prompt.attrs.contenteditable, 'false', 'the composer stays off after a poll');
    assert.equal(composer.promptText(), 'saved text', 'the draft is still in the composer');
  } finally {
    composer?.destroy();
    f.feature.destroy();
  }
});

test('G6: the details list the members A–Z and say who renamed the group', async () => {
  const v = roomView({ renamed_by: RBEN, renamed_by_name: 'Ben', renamed_at: '2026-11-30T09:00:00.000Z' });
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  const items = f.get('chatmembers').innerHTML;
  assert.ok(items.indexOf('Ada') >= 0 && items.indexOf('Ben') > items.indexOf('Ada'), items);
  assert.match(items, /Renamed by Ben/);
});

test('G6: rename in the header and leave on the card follow the room kind: group both; general and a live direct none; an ended direct a local removal', async () => {
  const group = roomView({});
  const f = roomFixture(async () => roomAnswer([group]));
  await openRoom(f, group);
  assert.equal(f.feature.tab.leaveLabel('team/' + guestKey(group)), 'Leave group');
  assert.equal(f.get('roomrename').hidden, false);
  const general = roomView({ chat: '0000000000000000', title: 'general', kind: 'general', generation: 'g0', members: undefined });
  const g = roomFixture(async () => roomAnswer([general], roomDir([{ chat: '0000000000000000', title: 'general', kind: 'general', member_count: 3, joined: true }])));
  await openRoom(g, general);
  assert.equal(g.feature.tab.leaveLabel('team/' + guestKey(general)), '');
  assert.equal(g.get('roomrename').hidden, true);
  const live = roomView({ chat: 'chat-ben', generation: 'd1', title: '', kind: 'direct', peer: { seat: RBEN, name: 'Ben' } });
  const h = roomFixture(async () => roomAnswer([live]));
  await openRoom(h, live);
  assert.equal(h.feature.tab.leaveLabel('team/' + guestKey(live)), '');
  const ended = roomView({ chat: 'chat-ben', generation: 'd1', title: '', kind: 'direct', state: 'ended', peer: { seat: RBEN, name: 'Ben' } });
  const k = roomFixture(async () => roomAnswer([ended]));
  await openRoom(k, ended);
  assert.equal(k.feature.tab.leaveLabel('team/' + guestKey(ended)), 'Remove local copy');
  assert.equal(k.get('roomrename').hidden, true);
});

test('G6: an ordinary shared chat keeps today\'s leave label and no rename', async () => {
  const ordinary = { server: RS, owner: RBEN, owner_name: 'Ben', server_name: 'lab', access: 'write', state: 'live', title: 'Ben chat', chat: 'ben-chat', generation: 'x1', first_seen: '2026-11-12T09:30:00Z', mirror_last: 0, comments_last: 0, seen_mirror: 0, seen_comments: 0 };
  const f = roomFixture(async () => ({ subscriptions: [ordinary], servers: [{ id: RS, delivery: 'ok' }], truncated: false }));
  await openRoom(f, ordinary);
  assert.equal(f.feature.tab.leaveLabel('team/' + guestKey(ordinary)), 'Leave shared chat and remove local copy');
  assert.equal(f.get('roomrename').hidden, true);
});

test('G6: leave asks with the room text; cancel keeps the room open', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]), { confirmAnswer: false });
  await openRoom(f, v);
  f.feature.tab.leave('team/' + guestKey(v));
  assert.deepEqual(f.counts.confirms, ['Leave seminar?']);
  assert.equal(f.feature.tab.selected(), 'team/' + guestKey(v));
  assert.equal(f.counts.removed || 0, 0);
});

test('G6: the last member is told that leaving deletes the group', async () => {
  const v = roomView({ members: [{ seat: RADA, name: 'Ada', access: 'write' }] });
  const f = roomFixture(async () => roomAnswer([v]), { confirmAnswer: false });
  await openRoom(f, v);
  f.feature.tab.leave('team/' + guestKey(v));
  assert.deepEqual(f.counts.confirms, ['You are the last member. Leaving deletes seminar and its messages for everyone.']);
});

test('G6: a leave that succeeds removes the room and moves focus to the list; a second activation is ignored', async () => {
  const v = roomView({});
  let deletes = 0;
  let subs = [v];
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer(subs);
    if (opts && opts.method === 'DELETE') { deletes++; subs = []; return null; }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.leave('team/' + guestKey(v));
  f.feature.tab.leave('team/' + guestKey(v));
  await f.feature.settled();
  assert.equal(deletes, 1);
  assert.equal(f.counts.removed, 1);
  assert.equal(f.doc.activeElement, f.get('cardlist'));
});

test('G6: a failed leave shows the note and can be tried again', async () => {
  const v = roomView({});
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'DELETE') throw Object.assign(new Error('{"error":"unreachable"}'), { status: 502 });
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.leave('team/' + guestKey(v));
  await f.feature.settled();
  assert.equal(f.get('guestnote').textContent, 'The server could not be reached. Try again later.');
  f.feature.tab.leave('team/' + guestKey(v));
  assert.equal(f.counts.confirms.length, 2, 'the failed leave can be repeated');
});

test('G6: the rename sheet is prefilled, and stays disabled with each error text until the title is valid', async () => {
  const v = roomView({});
  const dir = roomDir([{ chat: 'seminar-chat', title: 'seminar', kind: 'group', member_count: 2, joined: true }, { chat: 'journal-chat', title: 'Journal', kind: 'group', member_count: 1, joined: true }]);
  const f = roomFixture(async () => roomAnswer([v], dir));
  await openRoom(f, v);
  click(f, 'roomrename');
  assert.deepEqual(f.sheets, ['#roomsheet']);
  assert.equal(f.get('roomsheettitle').value, 'seminar');
  assert.equal(f.get('roomsheetprimary').disabled, false);
  const cases = [['', 'Use 1–80 characters'], ['bad\u0007', 'No control characters'], [' x', 'No spaces at the start or end'], ['journal', 'A group with this name exists']];
  for (const [title, text] of cases) {
    f.get('roomsheettitle').value = title;
    f.feature.roomSheetInput?.();
    assert.equal(f.get('roomsheetprimary').disabled, true, JSON.stringify(title));
    assert.equal(f.get('roomsheetnote').textContent, text, JSON.stringify(title));
  }
});

test('G6: a rename answered 409 shows the taken text inline, keeps the sheet open and focuses the field', async () => {
  const v = roomView({});
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'PUT') throw Object.assign(new Error('{"error":"title_taken"}'), { status: 409 });
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Other';
  f.feature.roomSheetInput?.();
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.equal(f.get('roomsheetnote').textContent, 'A group with this name exists');
  assert.equal(f.counts.closes, 0);
  assert.equal(f.doc.activeElement, f.get('roomsheettitle'));
});

test('G6: a rename that succeeds updates the header and closes the sheet, focus back on the opener', async () => {
  const v = roomView({});
  let title = 'seminar';
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([roomView({ title })]);
    if (opts && opts.method === 'PUT') { title = 'Seminar II'; return roomView({ title }); }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Seminar II';
  f.feature.roomSheetInput?.();
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.equal(f.get('chattitle').textContent, 'Seminar II');
  assert.equal(f.counts.closes, 1);
  assert.equal(f.doc.activeElement, f.get('roomrename'));
});

test('G6: the cancel button closes the sheet and restores focus to the opener', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  click(f, 'roomrename');
  click(f, 'roomsheetcancel');
  assert.equal(f.counts.closes, 1);
  assert.equal(f.doc.activeElement, f.get('roomrename'));
});

test('G6: a late rename answer after the sheet closed is dropped', async () => {
  const v = roomView({});
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  let title = 'seminar';
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([roomView({ title })]);
    if (opts && opts.method === 'PUT') { await gate; title = 'Late'; return roomView({ title: 'Late' }); }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Late';
  f.feature.roomSheetInput?.();
  click(f, 'roomsheetprimary');
  click(f, 'roomsheetcancel');
  release();
  await f.feature.settled();
  assert.equal(f.get('chattitle').textContent, 'seminar');
});

test('G6: the create sheet from (+) opens a new group and shows it', async () => {
  const v = roomView({});
  const created = roomView({ chat: 'new-chat', generation: 'n1', title: 'Journal club' });
  let makes = false;
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer(makes ? [v, created] : [v]);
    if (opts && opts.method === 'POST') { makes = true; return created; }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.hubNew(RS);
  assert.deepEqual(f.sheets, ['#roomsheet']);
  assert.equal(f.get('roomsheetprimary').textContent, 'Create');
  f.get('roomsheettitle').value = 'Journal club';
  f.feature.roomSheetInput?.();
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.deepEqual(f.counts.selects, ['team/' + guestKey(created)]);
  assert.equal(f.counts.closes, 1);
});

test('G6: a late create answer after the sheet was cancelled opens nothing', async () => {
  const v = roomView({});
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const late = roomView({ chat: 'late', generation: 'l1', title: 'Late' });
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'POST') { await gate; return late; }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.hubNew(RS);
  f.get('roomsheettitle').value = 'Late';
  f.feature.roomSheetInput?.();
  click(f, 'roomsheetprimary');
  click(f, 'roomsheetcancel');
  release();
  await f.feature.settled();
  assert.deepEqual(f.counts.selects, [], 'nothing new opened');
});

test('G6: a poll that removes the open room closes it and reports it removed', async () => {
  const v = roomView({});
  let subs = [v];
  const f = roomFixture(async () => roomAnswer(subs));
  await openRoom(f, v);
  subs = [];
  await f.feature.refresh();
  await f.feature.settled();
  assert.equal(f.counts.removed, 1);
  click(f, 'roomrename');
  assert.deepEqual(f.sheets, [], 'a closed room cannot be renamed');
});

// G6: the header's rename button follows the open view and the selection.
test('G6: syncHeaderButtons follows the open room and whether the chat is received', async () => {
  const group = roomView({});
  const general = roomView({ chat: '0000000000000000', title: 'general', kind: 'general', generation: 'g0', members: undefined });
  const ordinary = { server: RS, owner: RBEN, owner_name: 'Ben', server_name: 'lab', access: 'write', state: 'live', title: 'Ben chat', chat: 'ben-chat', generation: 'x1', first_seen: '2026-11-12T09:30:00Z', mirror_last: 0, comments_last: 0, seen_mirror: 0, seen_comments: 0 };
  const f = roomFixture(async () => roomAnswer([group, general, ordinary], roomDir([{ chat: 'seminar-chat', title: 'seminar', kind: 'group', member_count: 2, joined: true }, { chat: '0000000000000000', title: 'general', kind: 'general', member_count: 3, joined: true }])));
  await f.feature.refresh();
  await f.feature.settled();
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('roomrename').hidden, true, 'no open room: no rename');
  f.feature.selectActivity('team/' + guestKey(group));
  f.feature.syncHeaderButtons(false);
  assert.equal(f.get('roomrename').hidden, true, 'a chat that is not received has no rename');
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('roomrename').hidden, false);
  f.feature.selectActivity('team/' + guestKey(general));
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('roomrename').hidden, true, 'general cannot be renamed');
  f.feature.selectActivity('team/' + guestKey(ordinary));
  f.feature.syncHeaderButtons(true);
  assert.equal(f.get('roomrename').hidden, true);
});

test('G6: Escape closes the room sheet and restores focus to the opener', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheet').listeners.get('keydown')({ key: 'Escape' });
  assert.equal(f.counts.closes, 1);
  assert.equal(f.doc.activeElement, f.get('roomrename'));
});

test('G6: a rename answered after the selection moved on is dropped', async () => {
  const v = roomView({});
  const other = { server: RS, owner: RBEN, owner_name: 'Ben', server_name: 'lab', access: 'write', state: 'live', title: 'Ben chat', chat: 'ben-chat', generation: 'x1', first_seen: '2026-11-12T09:30:00Z', mirror_last: 0, comments_last: 0, seen_mirror: 0, seen_comments: 0 };
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  let title = 'seminar';
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([roomView({ title }), other]);
    if (opts && opts.method === 'PUT') { await gate; title = 'Moved on'; return roomView({ title }); }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Moved on';
  f.feature.roomSheetInput();
  click(f, 'roomsheetprimary');
  f.feature.selectActivity('team/' + guestKey(other));
  release();
  await f.feature.settled();
  assert.equal(f.counts.closes, 0, 'the sheet is not closed for a chat that is no longer open');
  assert.notEqual(f.get('chattitle').textContent, 'Moved on');
});

// G6: a rename or create that fails without a readable code, or with the server unreachable.
test('G6: a sheet answer with no readable code, or an unreachable server, says so inline', async () => {
  const v = roomView({});
  let mode = 'plain';
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'PUT' && mode === 'plain') throw Object.assign(new Error('not json'), { status: 500 });
    if (opts && opts.method === 'PUT') throw Object.assign(new Error('{"error":"unreachable"}'), { status: 502 });
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Other';
  f.feature.roomSheetInput();
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.equal(f.get('roomsheetnote').textContent, 'That did not work. Try again.');
  mode = 'unreachable';
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.equal(f.get('roomsheetnote').textContent, 'The server could not be reached. Try again later.');
  assert.equal(f.counts.closes, 0);
});

// G6: a sheet answer that fails after the sheet was cancelled is dropped.
test('G6: a sheet error that arrives after the sheet was cancelled is dropped', async () => {
  const v = roomView({});
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'PUT') { await gate; throw Object.assign(new Error('{"error":"title_taken"}'), { status: 409 }); }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomrename');
  f.get('roomsheettitle').value = 'Other';
  f.feature.roomSheetInput();
  click(f, 'roomsheetprimary');
  click(f, 'roomsheetcancel');
  release();
  await f.feature.settled();
  assert.equal(f.get('roomsheetnote').textContent, '');
  assert.equal(f.counts.closes, 1, 'only the cancel closed the sheet');
});

// G6: the primary button sends nothing while no sheet is open or the title is invalid.
test('G6: the sheet sends nothing with no sheet open or an invalid title', async () => {
  const v = roomView({});
  let writes = 0;
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method) writes++;
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  click(f, 'roomsheetcancel');
  assert.equal(f.counts.closes, 0, 'cancel with no sheet open closes nothing');
  click(f, 'roomrename');
  f.get('roomsheettitle').value = '';
  f.feature.roomSheetInput();
  click(f, 'roomsheetprimary');
  await f.feature.settled();
  assert.equal(writes, 0);
});

// G6: the room panel's edge cases: a direct chat whose server is not in the
// directory, a direct chat with no peer, an unnamed group at the limit, a rename
// with no date, and a sheet opened or checked with no directory entry.
test('G6: room panel edge cases cover unnamed rooms, missing peers, undated renames and sheets without a directory', async () => {
  const dm = roomView({ chat: 'chat-x', generation: 'x1', title: '', kind: 'direct', peer: { seat: RBEN, name: 'Ben' } });
  const a = roomFixture(async () => roomAnswer([dm], []));
  await openRoom(a, dm);
  assert.equal(a.get('chattitle').textContent, 'Ben');

  const nopeer = roomView({ chat: 'chat-np', generation: 'x2', title: '', kind: 'direct' });
  const b = roomFixture(async () => roomAnswer([nopeer]));
  await openRoom(b, nopeer);
  assert.equal(b.get('chattitle').textContent, 'Someone');

  const unnamed = roomView({ title: '', usage: { log_bytes: 96, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 }, renamed_by: RBEN, renamed_by_name: 'Ben' });
  const c = roomFixture(async () => roomAnswer([unnamed]));
  await openRoom(c, unnamed);
  assert.equal(c.get('chattitle').textContent, 'Untitled chat');
  assert.equal(c.get('gueststate').textContent, 'Untitled chat is 96 % full (messages) — ask the server operator');
  assert.match(c.get('chatmembers').innerHTML, /Renamed by Ben<\/li>/);
  click(c, 'roomrename');
  assert.equal(c.get('roomsheettitle').value, '');
  c.feature.tab.hubNew('dddddddddddddddddddddddddddddddd');
  assert.equal(c.sheets.at(-1), '#roomsheet');
  c.feature.roomSheetInput();
  assert.equal(c.get('roomsheetprimary').disabled, true);
  click(c, 'roomsheetcancel');
  c.feature.roomSheetInput();
  assert.equal(c.get('roomsheetprimary').disabled, true, 'no sheet, nothing to create');
});

// G6b (review-G6 B3, B4, B6): the room panel shows no sharing disclosure, its
// status line is the limit line only, a limit line at high or full is a warning,
// and the sheet shows no error until the user types and submits on Enter.
test('G6b B3: a room has no sharing disclosure in the header', async () => {
  const v = roomView({});
  const f = roomFixture(async () => roomAnswer([v]));
  await openRoom(f, v);
  assert.equal(f.get('chathead').children.length, 0, 'no sharing disclosure is added to the chat header');
});

test('G6b B6: the limit line is a warning at high and full only', async () => {
  for (const [used, warn] of [[10, false], [85, false], [96, true], [100, true]]) {
    const v = roomView({ usage: { log_bytes: used, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 } });
    const f = roomFixture(async () => roomAnswer([v]));
    await openRoom(f, v);
    assert.equal(((f.get('gueststate').className) || '').includes('warn'), warn, 'usage ' + used);
  }
});

test('G6b B4: the sheet shows no error before the user types, and Enter submits a valid title', async () => {
  const v = roomView({});
  let makes = 0;
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'POST') { makes++; return roomView({ chat: 'n', generation: 'n1', title: 'Journal' }); }
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.hubNew(RS);
  assert.equal(f.get('roomsheetnote').textContent, '', 'no error on an untouched field');
  assert.equal(f.get('roomsheetprimary').disabled, true);
  f.get('roomsheettitle').value = '';
  f.get('roomsheettitle').listeners.get('input')();
  assert.equal(f.get('roomsheetnote').textContent, 'Use 1–80 characters', 'the error shows after typing');
  f.get('roomsheettitle').value = 'Journal';
  f.get('roomsheettitle').listeners.get('input')();
  assert.equal(f.get('roomsheetnote').textContent, '');
  f.get('roomsheettitle').listeners.get('keydown')({ key: 'Enter' });
  await f.feature.settled();
  assert.equal(makes, 1, 'Enter submits a valid title');
});

test('G6b B4: Enter does nothing while the title is invalid', async () => {
  const v = roomView({});
  let makes = 0;
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer([v]);
    if (opts && opts.method === 'POST') makes++;
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  f.feature.tab.hubNew(RS);
  f.get('roomsheettitle').value = '';
  f.get('roomsheettitle').listeners.get('keydown')({ key: 'Enter' });
  await f.feature.settled();
  assert.equal(makes, 0);
});

// G7 pins (else-less if arms the branch gate cannot see).
// Each list resets roomFullByPost (G9a D4: an unconditional reset). A list that still
// shows the room full keeps the composer closed through the level, and a later list
// below full reopens it.
test('G7 pin: a list that still shows the room full keeps the composer closed, and one below full reopens it', async () => {
  const v = roomView({});
  const full = { log_bytes: 100, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 };
  const ok = { log_bytes: 10, log_max: 100, blob_bytes: 0, blob_max: 100, blobs: 0, blobs_max: 10 };
  let subs = [v];
  const api = async (path, opts) => {
    if (path === '/api/team/subscriptions') return roomAnswer(subs);
    if (opts && opts.method === 'POST') throw Object.assign(new Error('{"error":"storage_full"}'), { status: 507 });
  };
  const f = roomFixture(api);
  await openRoom(f, v);
  await f.feature.sendPeople(guestKey(v), 'hello').catch(() => {});
  assert.equal(f.feature.peopleContext().writable, false);
  subs = [roomView({ usage: full })];
  await f.feature.refresh();
  await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable, false, 'still full: closed');
  assert.match(f.get('gueststate').textContent, /This group is full/, 'the header is refreshed after the full list');
  subs = [roomView({ usage: ok })];
  await f.feature.refresh();
  await f.feature.settled();
  assert.equal(f.feature.peopleContext().writable, true, 'below full: reopened');
});

// The false arm of hubFailed's toast guard: with no toast callback a failed join
// opens nothing and does not throw.
test('G7 pin: a failed join with no toast callback opens nothing and does not throw', async () => {
  const opened = [];
  const api = async (path) => {
    if (path === LIST_PATH) return hubAnswer([hubRoom({})], false);
    throw Object.assign(new Error('{"error":"unreachable"}'), { status: 502 });
  };
  const f = hubFixture(api, { panel: { select(id) { opened.push(id); } } });
  await f.feature.refresh();
  await f.feature.settled();
  await f.feature.tab.hubJoin(HUB_SRV, 'journal-chat');
  await f.feature.settled();
  assert.deepEqual(opened, []);
});

/* G4: People edits — rendering, in-place updates, owner copies, classification and D7 captures.
   Synthetic fixtures only (Ada, Ben, Chen). The fake DOM is string-based, so in-place updates are
   checked on a turn stub that records every write the sync makes to a rendered bubble. */
const editRecord = (seq, target, text, author = "ben", at = "t" + seq) => ({v:1, t:"edit", seq, key:"e/" + String(seq).padStart(16, "0"), target, text, at, author, mine:false});
const editsAnswer = (entries, next, edits = [], more = false) => ({...commentsAnswer(entries, next, more), edits});
function editTurnStub(cseq, gkey, extra = {}, bodyDataset = {}) {
  const writes = {body:[], label:[], structure:[]};
  const body = {dataset:bodyDataset, set innerHTML(value) { writes.body.push(value); }, get innerHTML() { return ""; }};
  const label = {set innerHTML(value) { writes.label.push(value); }, get innerHTML() { return writes.label.at(-1) ?? ""; }};
  const bubble = {insertAdjacentHTML() { writes.structure.push("bubble-insert"); }, remove() { writes.structure.push("bubble-remove"); }};
  const control = {dataset:{}, remove() { writes.structure.push("control-remove"); }};
  const parts = {"[data-edit-body]":body, "[data-edit-label]":label, "[data-reaction-chips]":{innerHTML:""}, "[data-reaction-entry]":control, ".bubble":bubble};
  return {writes, body, dataset:{cseq:String(cseq), gkey, ...extra}, querySelector: selector => parts[selector] ?? null,
    insertAdjacentHTML() { writes.structure.push("turn-insert"); }, remove() { writes.structure.push("turn-remove"); }};
}

test("a People edit in the same page renders the current text, and a later page updates the rendered bubble in place", async () => {
  const view = {...base, access:"write", comments_last:3, people_copy_instance:undefined};
  const key = guestKey(view), stub = editTurnStub(1, key);
  let polls = 0;
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 0, false, view),
    async path => {
      const after = new URL(path, "http://scimux").searchParams.get("after");
      polls++;
      if (after === "0") return editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}], 1);
      return editsAnswer([], 3, [editRecord(2, 1, "draft v2"), editRecord(3, 1, "draft v3")]);
    }, undefined, {reactionTurns:[stub]});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.equal(polls, 1);
  assert.match(f.get("msgs").innerHTML, /<div class="gtext" data-edit-body><p>draft v1<\/p><\/div>/);
  assert.deepEqual(stub.writes.body, []);
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.equal(polls, 2);
  assert.deepEqual(stub.writes.body, ["<p>draft v3</p>"], "the latest valid edit replaces the text in the rendered node");
  assert.equal(stub.writes.label.at(-1), '<span class="edited-label" title="Edited t3">edited</span>');
  assert.deepEqual(stub.writes.structure, [], "the turn, its bubble, its controls and its chips keep their nodes");
  f.feature.destroy();
});

test("a People edit in the same page renders edited at once, and an edit by anyone but the target author is ignored", async () => {
  const view = {...base, access:"write", comments_last:3, people_copy_instance:undefined};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 0, false, view),
    async () => editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}], 3,
      [editRecord(2, 1, "draft v2"), editRecord(3, 1, "forged", "chen")]));
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /<div class="gtext" data-edit-body data-edit-shown="draft v2"><p>draft v2<\/p><\/div><span data-edit-label><span class="edited-label" title="Edited t2">edited<\/span><\/span>/);
  assert.doesNotMatch(html, /draft v1|forged/);
  f.feature.destroy();
});

test("a turn whose editor is open is not touched by an incoming edit", async () => {
  const view = {...base, access:"write", comments_last:4, people_copy_instance:undefined};
  const key = guestKey(view), editing = editTurnStub(1, key, {editing:""}), idle = editTurnStub(2, key);
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 0, false, view),
    async path => new URL(path, "http://scimux").searchParams.get("after") === "0"
      ? editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}, {seq:2, anchor:0, author:"ben", mine:false, text:"draft v1b", at:"t1b"}], 2)
      : editsAnswer([], 4, [editRecord(3, 1, "draft v2"), editRecord(4, 2, "draft v2b")]), undefined, {reactionTurns:[editing, idle]});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(idle.writes.body, ["<p>draft v2b</p>"], "an idle turn takes the edit");
  assert.deepEqual(editing.writes, {body:[], label:[], structure:[]}, "an open editor's turn is left exactly as it was");
  f.feature.destroy();
});

test("file comments show an edit in place of their caption and keep their files, and an empty edit leaves files only", () => {
  const key = guestKey(base), copy = "c".repeat(32);
  const files = [{id:"a".repeat(16), sha256:"b".repeat(64), size:10, name:"notes.txt", mime:"text/plain"}];
  const captioned = {seq:1, anchor:0, author:"ben", mine:false, text:"caption v1", at:"t1", attachments:files};
  const replaced = guestMessageHTML({...captioned, edit:{text:"draft v2", at:"t2", edited:true}}, {}, "", {}, key, "", "", undefined, copy, [], true);
  assert.match(replaced, /data-edit-shown="draft v2"><p>draft v2<\/p><\/div>/);
  assert.doesNotMatch(replaced, /caption v1/);
  assert.match(replaced, /class="attrow"/);
  assert.match(replaced, /notes\.txt/);
  const emptied = guestMessageHTML({...captioned, edit:{text:"", at:"t2", edited:true}}, {}, "", {}, key, "", "", undefined, copy, [], true);
  assert.match(emptied, /<div class="gtext" data-edit-body data-edit-shown=""><\/div>/);
  assert.doesNotMatch(emptied, /caption v1/);
  assert.match(emptied, /notes\.txt/);
});

test("guest bubbles without an edit carry an empty label slot, and an edit escapes its attribute value", () => {
  const plain = guestMessageHTML({seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}, {}, "", {}, "", "", "", undefined, "", [], true);
  assert.match(plain, /<div class="gtext" data-edit-body>[\s\S]*draft v1[\s\S]*<\/div><span data-edit-label><\/span>/);
  assert.doesNotMatch(plain, /edited/);
  const quoted = guestMessageHTML({seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1", edit:{text:'say "v2"', at:"t2", edited:true}}, {}, "", {}, "", "", "", undefined, "", [], true);
  assert.match(quoted, /data-edit-shown="say &quot;v2&quot;"/);
  assert.match(quoted, /title="Edited t2"/);
});

test("the edited label and the edit body are styled, with the label in the bubble's own colour on owner bubbles", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  assert.match(css, /\.gtext\s*\{[^}]*display:\s*contents/);
  assert.match(css, /\.edited-label\s*\{[^}]*color:\s*var\(--dim\)/);
  assert.match(css, /\.turn\.user \.edited-label\s*\{[^}]*color:\s*inherit/);
});

test("an edit that no longer applies restores the original text of a rendered bubble", async () => {
  const view = {...base, access:"write", comments_last:1, people_copy_instance:undefined};
  const key = guestKey(view), stub = editTurnStub(1, key, {}, {editShown:"draft v2"});
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 0, false, view),
    async () => editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}], 1), undefined, {reactionTurns:[stub]});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  assert.deepEqual(stub.writes.body, ["<p>draft v1</p>"]);
  assert.equal(stub.body.dataset.editShown, undefined, "the rendered edit marker is removed with the edit");
  assert.deepEqual(stub.writes.structure, []);
  f.feature.destroy();
});

test("an owner copy collects People edits, exposes their display state and changes its render when an edit arrives", async () => {
  const copy = "d".repeat(32), view = {...base, access:"owner", state:"live", people_copy_instance:copy, local_order:0};
  let published = false, ownerChanges = 0;
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 1, false, view),
    async path => new URL(path, "http://scimux").searchParams.get("after") === "0"
      ? editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}], 1)
      : editsAnswer([], 2, published ? [editRecord(2, 1, "draft v2")] : []),
    n => new Uint8Array(n), {selectedNode:() => "n1", selectedUID:() => "c", panel:{ownerChanged() { ownerChanges++; }}});
  f.feature.tick(); await f.feature.settled();
  f.feature.setOwnerShare("n1", {node:"n1", uid:"c", server:"s", generation:"g", state:"active"}); await f.feature.settled();
  const before = f.feature.ownerSnapshots()[0];
  assert.equal(before.editState.size, 0);
  assert.deepEqual(before.editEvents, []);
  assert.equal(guestModule.ownerDiscussionSignature([{...before}]), guestModule.ownerDiscussionSignature([{...before, editState:new Map()}]), "the derived display state is never part of the signature");
  const changesBefore = ownerChanges;
  published = true; f.setTime(6000); f.feature.tick(); await f.feature.settled();
  assert.ok(ownerChanges > changesBefore, "an arriving edit changes the owner render");
  const after = f.feature.ownerSnapshots()[0];
  assert.equal(after.editState.get(1).text, "draft v2");
  assert.equal(after.editState.get(1).edited, true);
  assert.equal(after.editEvents.length, 1);
  assert.notEqual(guestModule.ownerDiscussionSignature([after]), guestModule.ownerDiscussionSignature([before]));
  f.feature.destroy();
});

async function classifyPage(page) {
  const view = {...base, access:"owner", local_node:"local", unread:true, comments_last:2, seen_comments:0};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer(), async () => page);
  f.feature.tick(); await f.feature.settled();
  const status = f.feature.tab.ownerUnreadStatus("local");
  f.feature.destroy();
  return status;
}
test("classification counts a valid edit as neutral: alone it is read, beside another person's comment it is unread", async () => {
  const mine = {seq:1, anchor:0, author:"ada", mine:true, text:"own", at:"t1"};
  assert.equal(await classifyPage(editsAnswer([mine], 2, [editRecord(2, 1, "draft v2", "ada")])), "read");
  const incoming = {seq:1, anchor:0, author:"ben", mine:false, text:"incoming", at:"t1"};
  assert.equal(await classifyPage(editsAnswer([incoming], 2, [editRecord(2, 1, "draft v2")])), "unread");
});
test("classification keeps an unexplained or malformed edit as a gap that reads unknown", async () => {
  const mine = {seq:1, anchor:0, author:"ada", mine:true, text:"own", at:"t1"};
  assert.equal(await classifyPage(editsAnswer([mine], 2)), "unknown");
  assert.equal(await classifyPage(editsAnswer([mine], 2, [{...editRecord(2, 1, "x", ""), author:""}])), "unknown");
  assert.equal(await classifyPage(editsAnswer([mine], 2, [{...editRecord(2, 1, "x"), t:"reaction"}])), "unknown");
  assert.equal(await classifyPage(editsAnswer([mine], 2, [{...editRecord(2, 1, "x"), mine:"yes"}])), "unknown");
});

function sharedCommentBubble(seq) {
  const selected = new Set();
  const turn = { dataset: { cseq: String(seq) }, nextElementSibling: null, classList: {
    add(value) { selected.add(value); }, remove(value) { selected.delete(value); }, contains(value) { return selected.has(value); },
  } };
  const bubble = { closest(sel) { return sel === ".bubble" ? bubble : sel === "[data-seq], [data-cseq]" ? turn : null; } };
  turn.insertAdjacentHTML = (_where, html) => { turn.rowHTML = html; turn.nextElementSibling = { dataset: { gactions: "" }, remove() { turn.nextElementSibling = null; } }; };
  return { turn, bubble };
}
test("copy, fork, send to and bookmark receive the current edited text, never the original", async () => {
  const calls = [], bookmarkOps = [], entry = {seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"};
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer([], 0, false, base),
    async () => editsAnswer([entry], 2, [editRecord(2, 1, "draft v2")]), undefined,
    {bookmarks:() => [], uiMutate:op => bookmarkOps.push(op), openSendTo:opts => calls.push(["sendto", opts]),
     panel:{fork:c => calls.push(["fork", c]), copy:t => calls.push(["copy", t])}});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.click("msgs", sharedCommentBubble(1).bubble);
  for (const name of ["copy", "fork", "sendto", "bookmark"]) {
    f.click("msgs", {dataset:{gact:name}, closest: s => s === "[data-gact]" ? {dataset:{gact:name}} : null});
  }
  assert.deepEqual(calls.map(c => c[0]), ["copy", "fork", "sendto"]);
  for (const [, value] of calls) assert.match(JSON.stringify(value), /draft v2/);
  assert.equal(bookmarkOps.length, 1);
  assert.equal(bookmarkOps[0].bookmark.text, "draft v2");
  assert.doesNotMatch(JSON.stringify([calls, bookmarkOps]), /draft v1/);
  f.feature.destroy();
});

/* G5: the edit interaction (plan §7 G5). Each turn is a stub the editor writes into. Its body, label, field, Save
   button and bubble persist across lookups, so a test types, presses keys and clicks through the same listeners the
   page uses. Every case runs against the open view and against an owner copy. */
const EDIT_COPY = "d".repeat(32);
const EDIT_FILE = {id:"a".repeat(16), sha256:"b".repeat(64), size:10, name:"notes.txt", mime:"text/plain"};
const editOwn = (seq, extra = {}) => ({seq, anchor:0, author:"me", mine:true, text:"draft v1", at:"t" + seq, ...extra});
const editRejected = (status, code) => Object.assign(new Error(JSON.stringify({error:code})), {status});
const editDropped = () => new Error("network unreachable");
const editModes = [["open view", false], ["owner copy", true]];
function editTest(name, run) { for (const [mode, owner] of editModes) test(`${name} (${mode})`, () => run(owner)); }

function editStub(entry, gkey) {
  const writes = {body:[], label:[], rows:[]};
  const initial = `<p>${entry.text}</p>`;
  let html = initial, labelHTML = "";
  const bubble = { focused:0, focus() { this.focused++; }, insertAdjacentHTML() {},
    closest: sel => sel === ".bubble" ? bubble : (sel === "[data-cseq]" || sel === "[data-seq], [data-cseq]") ? turn : null };
  /* A textarea-like field. No caret is reported until a test sets one (the rebuild test relies on that), setSelectionRange
     really moves it, and setRangeText replaces a span. */
  const field = { value:entry.text, focused:0, focus() { this.focused++; },
    setSelectionRange(start, end) { this.selectionStart = start; this.selectionEnd = end; },
    setRangeText(text, start, end, mode) {
      this.value = this.value.slice(0, start) + text + this.value.slice(end);
      if (mode === "end") this.selectionStart = this.selectionEnd = start + text.length;
    },
    closest: sel => sel === ".message-editor" ? field : null };
  const save = { disabled:false, dataset:{editAct:"save"} };
  const body = { dataset:{}, get innerHTML() { return html; }, set innerHTML(value) { html = value; writes.body.push(value); } };
  const label = { get innerHTML() { return labelHTML; }, set innerHTML(value) { labelHTML = value; writes.label.push(value); } };
  const parts = {"[data-edit-body]":body, "[data-edit-label]":label, "[data-edit-field]":field, '[data-edit-act="save"]':save,
    ".bubble":bubble, "[data-reaction-chips]":{innerHTML:""}};
  const turn = { dataset:{cseq:String(entry.seq), gkey}, classList:{add() {}, remove() {}}, nextElementSibling:null,
    querySelector: sel => parts[sel] ?? null,
    insertAdjacentHTML(_where, value) { writes.rows.push(value); turn.nextElementSibling = {remove() { turn.nextElementSibling = null; }}; } };
  return { turn, bubble, field, save, writes, initial, html: () => html };
}

/* The relay model: appended records get the next sequence number. `hold` keeps a POST's record out of the reads
   until `release`, which is how a 200 that is not yet visible to a read is modelled. */
function editHarness({ owner = false, entries = [editOwn(1)], over = {}, extra = {}, noExec = false } = {}) {
  const model = { entries:[...entries], edits:[], reactions:[], held:[], hold:false, posts:[], failures:[],
    last:Math.max(...entries.map(entry => entry.seq)) };
  model.visible = model.last;
  const v = {...base, access:"write", state:"live", people_copy_instance:EDIT_COPY, comments_last:model.last, seen_comments:model.last,
    ...(owner ? {access:"owner", local_order:0} : {}), ...over};
  const server = {id:"s", delivery:"ok"};
  let node = "n1", counter = 0;
  const advance = () => { model.last++; model.visible = model.last; return model.last; };
  const publish = record => { model.edits.push({...record, seq:advance()}); };
  const postEdit = (path, opts) => {
    const body = JSON.parse(opts.body);
    model.posts.push({path, body:opts.body});
    const failure = model.failures.shift();
    if (!failure || failure.stored) {
      const record = {v:1, t:"edit", key:"e/" + body.key, target:body.target, text:body.text, at:"t" + (model.last + 1), author:"me", mine:true};
      if (model.hold) model.held.push(record); else publish(record);
    }
    return failure ? Promise.reject(failure.error) : Promise.resolve({seq:model.last + 1});
  };
  const api = (path, opts) => {
    if (path === "/api/team/subscriptions") return Promise.resolve(list([v], [server]));
    if (opts?.method === "POST") return postEdit(path, opts);
    return Promise.resolve(readAnswer([], 0, false, v));
  };
  const cursor = path => Number(new URL(path, "http://scimux").searchParams.get("after"));
  const commentsApi = path => Promise.resolve({entries:model.entries.filter(e => e.seq > cursor(path) && e.seq <= model.visible), names:{}, last:model.visible, next:model.visible, more:false,
    edits:model.edits.filter(e => e.seq > cursor(path) && e.seq <= model.visible)});
  const reactionsApi = path => Promise.resolve({copy_instance:v.people_copy_instance, events:model.reactions.filter(e => e.seq > cursor(path) && e.seq <= model.visible), last:model.visible, next:model.visible, more:false});
  const stubs = entries.map(entry => editStub(entry, guestKey(v)));
  /* The turns #msgs holds now. A rebuild replaces them with freshly rendered turns for the same entries. */
  const turns = {list:stubs.map(stub => stub.turn)};
  const f = nativeViewFixture(api, commentsApi, n => Uint8Array.from({length:n}, (_, i) => (++counter + i) & 255), {
    get reactionTurns() { return turns.list; }, reactionsApi, selectedNode:() => node, selectedUID:() => "c",
    panel:{penIcon:"<i>pen</i>"}, bookmarks:() => [], uiMutate() {}, openSendTo() {}, ...extra });
  /* The browser's undoable insert: it replaces the selection of the field that holds focus (the open editor). */
  if (!noExec) f.doc.execCommand = (name, _ui, text) => {
    const field = stubs.map(stub => stub.field).find(candidate => candidate.focused > 0);
    if (name !== "insertText" || !field) return false;
    field.value = field.value.slice(0, field.selectionStart) + text + field.value.slice(field.selectionEnd);
    field.selectionStart = field.selectionEnd = field.selectionStart + text.length;
    return true;
  };
  return { f, model, stubs, v, server, owner,
    rebuild: (next = entries) => {
      /* #msgs is rewritten wholesale: the chip markup of the old timeline goes with it. */
      f.get("msgs").innerHTML = "";
      const fresh = next.map(entry => editStub(entry, guestKey(v)));
      stubs.splice(0, stubs.length, ...fresh);
      turns.list = fresh.map(stub => stub.turn);
      return fresh;
    },
    setNode: n => { node = n; },
    hold: on => { model.hold = on; },
    release: () => { model.hold = false; for (const record of model.held.splice(0)) publish(record); },
    publishEdit: (target, text, key, author = "me") => publish({v:1, t:"edit", key:"e/" + key, target, text, at:"t" + (model.last + 1), author, mine:author === "me"}),
    publishComment: entry => { model.entries.push({...entry, seq:advance()}); },
    publishReaction: (target, author) => { const seq = advance(); model.reactions.push({v:1, t:"reaction", seq, key:"r/" + String(seq).padStart(16, "0"), target, target_author:"me", emoji:"thumbs_up", active:true, author, mine:author === "me"}); } };
}
async function editStart(h) {
  h.f.feature.tick(); await h.f.feature.settled();
  if (!h.owner) { h.f.open(); await h.f.feature.settled(); }
}
const editRow = (h, i = 0) => h.f.click("msgs", h.stubs[i].bubble);
const editAction = (h, name) => h.f.click("msgs", {dataset:{gact:name}, closest: sel => sel === "[data-gact]" ? {dataset:{gact:name}} : null});
function editType(h, i, value) {
  h.stubs[i].field.value = value;
  h.f.get("msgs").listeners.get("input")({target:h.stubs[i].field});
}
function editKeyEvent(target, key, mods = {}) {
  const event = {target, key, shiftKey:false, altKey:false, metaKey:false, ctrlKey:false, ...mods, prevented:false, stopped:false,
    preventDefault() { event.prevented = true; }, stopPropagation() { event.stopped = true; }};
  return event;
}
const editKeydown = (h, event) => h.f.get("msgs").listeners.get("keydown")(event);
function editActTarget(stub, name, inEditor = true) {
  const el = {dataset:{editAct:name}, closest: sel => sel === "[data-edit-act]" ? el : sel === ".message-editor" && inEditor ? stub.field
    : sel === "[data-cseq]" || sel === "[data-seq], [data-cseq]" ? stub.turn : null};
  return el;
}
const editActClick = (h, i, name, inEditor) => h.f.get("msgs").listeners.get("click")({target:editActTarget(h.stubs[i], name, inEditor)});
const editOpen = async (h, i = 0) => { editRow(h, i); editAction(h, "edit"); await h.f.feature.settled(); };
const editNote = h => h.f.get("guestnote").textContent;

editTest("an own, editable People message offers edit in its action row, and the glyph is passed through", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  editRow(h);
  assert.match(h.stubs[0].writes.rows.at(-1), /data-gact="edit" aria-label="Edit your message"><span><i>pen<\/i><\/span>edit<\/button>/);
  h.f.feature.destroy();
});

editTest("the edit action is withheld from another person's message, an ended share, an offline server and a copy without its instance", async owner => {
  const cases = [
    {entries:[editOwn(1, {author:"ben", mine:false})]},
    {over:{state:"ended"}},
    {offline:true},
    {over:{people_copy_instance:""}},
  ];
  /* The control is the same message while eligible, so a negative below cannot pass merely because the button never exists. */
  const control = editHarness({owner});
  await editStart(control);
  editRow(control);
  assert.match(control.stubs[0].writes.rows.at(-1), /data-gact="edit"/, "control: the eligible message offers edit");
  control.f.feature.destroy();
  for (const c of cases) {
    const h = editHarness({owner, entries:c.entries ?? [editOwn(1)], over:c.over ?? {}});
    if (c.offline) h.server.delivery = "offline";
    await editStart(h);
    editRow(h);
    assert.doesNotMatch(h.stubs[0].writes.rows.at(-1), /data-gact="edit"/, JSON.stringify(c));
    h.f.feature.destroy();
  }
});

test("the edit action is withheld from a read-only share (open view)", async () => {
  const control = editHarness();
  await editStart(control);
  editRow(control);
  assert.match(control.stubs[0].writes.rows.at(-1), /data-gact="edit"/, "control: the writable share offers edit");
  control.f.feature.destroy();
  const h = editHarness({over:{access:"read"}});
  await editStart(h);
  editRow(h);
  assert.doesNotMatch(h.stubs[0].writes.rows.at(-1), /data-gact="edit"/);
  h.f.feature.destroy();
});

editTest("opening the editor shows the displayed text, focuses it, labels it and keeps Save disabled, and the row closes", async owner => {
  const h = editHarness({owner});
  h.publishEdit(1, "draft v2", "aaaaaaaaaaaaaaaa");
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  assert.equal(s.turn.dataset.editing, "");
  assert.equal(s.writes.body.at(-1), editorHTML({text:"draft v2", disabled:true}), "the editor is prefilled with the displayed text");
  assert.equal(s.field.focused, 1);
  assert.equal(s.turn.nextElementSibling, null, "the action row is closed");
  h.f.feature.destroy();
});

editTest("opening a second editor cancels the first, so only one editor is ever open", async owner => {
  const h = editHarness({owner, entries:[editOwn(1), editOwn(2, {text:"draft b"})]});
  await editStart(h);
  const [a, b] = h.stubs;
  await editOpen(h, 0);
  editType(h, 0, "changed");
  await editOpen(h, 1);
  assert.equal(a.turn.dataset.editing, undefined);
  assert.equal(a.writes.body.at(-1), a.initial, "the first bubble shows its text again");
  assert.equal(b.turn.dataset.editing, "");
  h.f.feature.destroy();
});

editTest("the field decides Save: unchanged or blank text stays disabled, a blank file caption is allowed, a change enables it", async owner => {
  const h = editHarness({owner, entries:[editOwn(1), editOwn(2, {text:"caption v1", attachments:[EDIT_FILE]})]});
  await editStart(h);
  const [text, file] = h.stubs;
  await editOpen(h, 0);
  editType(h, 0, "draft v1");
  assert.equal(text.save.disabled, true, "unchanged");
  editType(h, 0, "  \n ");
  assert.equal(text.save.disabled, true, "blank");
  editType(h, 0, "draft v2");
  assert.equal(text.save.disabled, false, "changed");
  await editOpen(h, 1);
  editType(h, 1, "caption v1");
  assert.equal(file.save.disabled, true, "an unchanged caption");
  editType(h, 1, "");
  assert.equal(file.save.disabled, false, "an emptied caption on a file comment keeps its files");
  h.f.feature.destroy();
});

editTest("Escape and Cancel discard the change; Escape stops the key before the chat sees it and returns focus to the bubble", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  const escape = editKeyEvent(s.field, "Escape");
  editKeydown(h, escape);
  assert.equal(escape.prevented, true);
  assert.equal(escape.stopped, true, "the chat does not close");
  assert.equal(s.writes.body.at(-1), s.initial);
  assert.equal(s.turn.dataset.editing, undefined);
  assert.equal(s.bubble.focused, 1, "focus returns to the bubble");
  await editOpen(h);
  editType(h, 0, "draft v3");
  editActClick(h, 0, "cancel");
  assert.equal(s.writes.body.at(-1), s.initial);
  assert.equal(s.turn.dataset.editing, undefined);
  assert.equal(s.bubble.focused, 2, "the Cancel button returns focus the same way");
  assert.equal(h.model.posts.length, 0, "neither path sends anything");
  h.f.feature.destroy();
});

editTest("desktop Enter saves, and Shift+Enter adds a newline", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  const shifted = editKeyEvent(s.field, "Enter", {shiftKey:true});
  editKeydown(h, shifted);
  assert.equal(shifted.prevented, false, "the newline is left to the field");
  assert.equal(h.model.posts.length, 0);
  assert.equal(s.turn.dataset.editing, "", "the editor stays open");
  const enter = editKeyEvent(s.field, "Enter");
  editKeydown(h, enter);
  assert.equal(enter.prevented, true);
  assert.equal(h.model.posts.length, 1, "Enter sends the edit");
  h.f.feature.destroy();
});

editTest("on a phone Enter adds a newline and never saves", async owner => {
  const h = editHarness({owner, extra:{isPhoneTouch:() => true}});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  const enter = editKeyEvent(s.field, "Enter");
  editKeydown(h, enter);
  assert.equal(enter.prevented, false);
  assert.equal(h.model.posts.length, 0);
  assert.equal(s.turn.dataset.editing, "");
  h.f.feature.destroy();
});

editTest("Save sends one request to the copy's edits route, shows Saving…, and is confirmed only by a read-back of its own key", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  h.hold(true);
  editActClick(h, 0, "save");
  assert.equal(h.model.posts.length, 1);
  assert.equal(h.model.posts[0].path, `/api/team/subscriptions/s/o/c/g/edits?copy_instance=${EDIT_COPY}`);
  const sent = JSON.parse(h.model.posts[0].body);
  assert.deepEqual(Object.keys(sent).sort(), ["key", "target", "text"]);
  assert.equal(sent.target, 1);
  assert.equal(sent.text, "draft v2");
  assert.match(sent.key, /^[0-9a-f]{16}$/);
  assert.equal(s.turn.dataset.editing, undefined, "the editor closes at once");
  await h.f.feature.settled();
  assert.match(s.writes.label.at(-1), /edited-saving/);
  assert.match(s.writes.body.at(-1), /draft v2/);
  assert.equal(editNote(h), "", "a 200 alone announces nothing");
  h.release();
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.match(s.writes.label.at(-1), /^<span class="edited-label" title="Edited t\d+">edited<\/span>$/);
  assert.equal(editNote(h), "Message edited.");
  h.f.feature.destroy();
});

editTest("a read-back of another key does not confirm the save", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  h.hold(true);
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  h.publishEdit(1, "from another device", "ffffffffffffffff");
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.match(s.writes.label.at(-1), /edited-saving/, "the save is still waiting");
  assert.equal(editNote(h), "");
  h.release();
  h.f.setTime(20000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.equal(editNote(h), "Message edited.");
  h.f.feature.destroy();
});

editTest("a double Save sends one request", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  editActClick(h, 0, "save");
  editActClick(h, 0, "save");
  assert.equal(h.model.posts.length, 1);
  h.f.feature.destroy();
});

editTest("a definite refusal removes the edit, restores the confirmed text and says why", async owner => {
  const refusals = [
    [400, "bad_request", "the edit was refused"],
    [403, "not_author", "only the author can edit this message"],
    [403, "read_only", "this chat is read-only for you"],
    [404, "not_found", "this message is no longer available"],
    [409, "not_active", "this chat has ended"],
    [409, "copy_changed", "the chat changed; reopen it"],
    [409, "copy_instance_required", "the chat changed; reopen it"],
    [413, "too_large", "the text is too long"],
    [507, "server_full", "the server is full"],
    [400, "unexpected", "the server refused the edit"],
  ];
  for (const [status, code, reason] of refusals) {
    const h = editHarness({owner});
    h.model.failures.push({error:editRejected(status, code)});
    await editStart(h);
    const s = h.stubs[0];
    await editOpen(h);
    editType(h, 0, "draft v2");
    editActClick(h, 0, "save");
    await h.f.feature.settled();
    assert.equal(s.writes.label.at(-1), "", `${code}: no edit label remains`);
    assert.equal(s.writes.body.at(-1), s.initial, `${code}: the confirmed text returns`);
    assert.equal(editNote(h), `Edit not saved: ${reason}`, code);
    h.f.feature.destroy();
  }
});

editTest("an uncertain save (dropped, 502 or 500) shows Not saved with Retry and Discard", async owner => {
  for (const error of [editDropped(), editRejected(502, "refused"), editRejected(500, "internal_error")]) {
    const h = editHarness({owner});
    h.model.failures.push({error});
    await editStart(h);
    const s = h.stubs[0];
    await editOpen(h);
    editType(h, 0, "draft v2");
    editActClick(h, 0, "save");
    await h.f.feature.settled();
    assert.equal(s.writes.label.at(-1), editedLabelHTML({uncertain:true}), String(error.status ?? error.message));
    h.f.feature.destroy();
  }
});

editTest("Retry resends the exact same key and body, and Discard drops the edit without sending again", async owner => {
  const retry = editHarness({owner});
  retry.model.failures.push({error:editDropped()});
  await editStart(retry);
  await editOpen(retry);
  editType(retry, 0, "draft v2");
  editActClick(retry, 0, "save");
  await retry.f.feature.settled();
  editActClick(retry, 0, "retry", false);
  await instantFlush();
  await retry.f.feature.settled();
  assert.equal(retry.model.posts.length, 2);
  assert.equal(retry.model.posts[1].path, retry.model.posts[0].path);
  assert.equal(retry.model.posts[1].body, retry.model.posts[0].body, "the same key and body");
  assert.equal(editNote(retry), "Message edited.");
  retry.f.feature.destroy();

  const discard = editHarness({owner});
  discard.model.failures.push({error:editDropped()});
  await editStart(discard);
  const s = discard.stubs[0];
  await editOpen(discard);
  editType(discard, 0, "draft v2");
  editActClick(discard, 0, "save");
  await discard.f.feature.settled();
  editActClick(discard, 0, "discard", false);
  await discard.f.feature.settled();
  assert.equal(discard.model.posts.length, 1, "Discard sends nothing");
  assert.equal(s.writes.label.at(-1), "");
  assert.equal(s.writes.body.at(-1), s.initial);
  discard.f.feature.destroy();
});

editTest("an uncertain save that the relay did store is confirmed by the next read, without a retry", async owner => {
  const h = editHarness({owner});
  h.model.failures.push({error:editDropped(), stored:true});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  assert.equal(s.writes.label.at(-1), editedLabelHTML({uncertain:true}));
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.match(s.writes.label.at(-1), /class="edited-label"/);
  assert.equal(editNote(h), "Message edited.");
  h.f.feature.destroy();
});

editTest("a poll, a new message, a reaction or another device's edit leaves an open editor and its draft as they were", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2 unsaved");
  const before = {body:s.writes.body.length, label:s.writes.label.length, rows:s.writes.rows.length, html:s.html()};
  h.publishComment({anchor:0, author:"ben", mine:false, text:"hello", at:"t9"});
  h.publishReaction(1, "ben");
  h.publishEdit(1, "draft v9 from another device", "bbbbbbbbbbbbbbbb");
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.equal(s.writes.body.length, before.body, "the bubble body is not rewritten");
  assert.equal(s.writes.label.length, before.label);
  assert.equal(s.writes.rows.length, before.rows);
  assert.equal(s.html(), before.html);
  assert.equal(s.field.value, "draft v2 unsaved", "the draft is kept");
  assert.equal(s.turn.dataset.editing, "");
  if (!owner) assert.match(h.f.get("msgs").innerHTML, /hello/, "the new message still arrives");
  h.f.feature.destroy();
});

editTest("losing the chance to edit disables Save with its reason and keeps the draft", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  Object.assign(h.v, {state:"ended"});
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.equal(s.writes.body.at(-1), editorHTML({text:"draft v2", reason:"This chat can no longer be edited.", disabled:true}));
  editActClick(h, 0, "save");
  assert.equal(h.model.posts.length, 0, "Save does nothing while the reason stands");
  Object.assign(h.v, {state:"live"});
  h.f.setTime(20000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.equal(s.writes.body.at(-1), editorHTML({text:"draft v2", disabled:false}), "the draft is still there and Save returns");
  h.f.feature.destroy();
});

editTest("switching chats discards the editor and its draft without a write, and a stale Save sends nothing", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  const writes = s.writes.body.length;
  if (owner) { h.setNode("n2"); h.f.setTime(20000); }
  else h.f.navigate("local");
  h.f.feature.tick();
  await h.f.feature.settled();
  editActClick(h, 0, "save");
  editKeydown(h, editKeyEvent(s.field, "Enter"));
  assert.equal(h.model.posts.length, 0);
  assert.equal(s.writes.body.length, writes, "no write after the switch");
  h.f.feature.destroy();
});

/* A timeline rebuild replaces #msgs with freshly rendered turns. The editor is put back on the turn that shows the
   same comment, with its draft, reason, caret and focus. */
editTest("an open editor is re-mounted on the rebuilt turn with its draft, caret and focus", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  const old = h.stubs[0];
  old.field.selectionStart = 3;
  old.field.selectionEnd = 5;
  h.f.get("msgs").listeners.get("keyup")({target:old.field});
  const next = h.rebuild()[0];
  const placed = [];
  next.field.setSelectionRange = (start, end) => placed.push([start, end]);
  h.f.doc.activeElement = null;
  h.f.feature.restoreEditor();
  assert.equal(next.turn.dataset.editing, "", "the rebuilt turn is in edit mode");
  const markup = next.writes.body.at(-1);
  assert.match(markup, /<textarea data-edit-field[^>]*>draft v2<\/textarea>/, "the draft is carried over");
  assert.match(markup, /data-edit-act="save"(?! disabled)/, "Save stays enabled for a changed draft");
  assert.equal(next.field.focused, 1, "focus returns to the field, which had fallen to nothing");
  assert.deepEqual(placed, [[3, 5]], "the caret is restored");
  /* The restored editor is the live one: its Save sends the draft. The stub does not parse the markup the browser
     would, so the field takes the draft that markup carries. */
  next.field.value = "draft v2";
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  assert.equal(h.model.posts.length, 1);
  assert.equal(JSON.parse(h.model.posts[0].body).text, "draft v2");
  h.f.feature.destroy();
});

editTest("a rebuild does not take focus from wherever the reader has put it", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  const elsewhere = {focused:0, focus() { this.focused++; }};
  h.f.doc.activeElement = elsewhere;
  const next = h.rebuild()[0];
  h.f.feature.restoreEditor();
  assert.match(next.writes.body.at(-1), /draft v2/, "the draft is still re-mounted");
  assert.equal(next.field.focused, 0);
  assert.equal(h.f.doc.activeElement, elsewhere);
  h.f.feature.destroy();
});

editTest("a rebuild with no caret reported restores focus only", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  /* Opening the editor places the caret through focusAtEnd; this case reports none, as an editor without one would. */
  Object.assign(h.stubs[0].field, {selectionStart:undefined, selectionEnd:undefined});
  editType(h, 0, "draft v2");
  const placed = [];
  const next = h.rebuild()[0];
  next.field.setSelectionRange = (start, end) => placed.push([start, end]);
  h.f.doc.activeElement = null;
  h.f.feature.restoreEditor();
  assert.equal(next.field.focused, 1);
  assert.deepEqual(placed, [], "no selection is written when none was reported");
  h.f.feature.destroy();
});

editTest("a rebuild keeps the reason an editor shows when its chat can no longer be edited", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  h.v.state = "ended";
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  const next = h.rebuild()[0];
  h.f.doc.activeElement = null;
  h.f.feature.restoreEditor();
  const markup = next.writes.body.at(-1);
  assert.match(markup, /This chat can no longer be edited\./);
  assert.match(markup, /data-edit-act="save" disabled/, "Save is disabled while the reason stands");
  assert.match(markup, /<textarea data-edit-field[^>]*>draft v2<\/textarea>/, "the draft stays");
  h.f.feature.destroy();
});

editTest("a rebuild that no longer shows the message ends the editor without a word", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  const old = h.stubs[0];
  const writes = old.writes.body.length;
  h.rebuild([]);
  assert.doesNotThrow(() => h.f.feature.restoreEditor());
  /* With the editor gone, Save on the old field has nothing to send. */
  h.f.get("msgs").listeners.get("click")({target:editActTarget(old, "save")});
  await h.f.feature.settled();
  assert.equal(h.model.posts.length, 0);
  assert.equal(old.writes.body.length, writes);
  h.f.feature.destroy();
});

editTest("restoreEditor leaves an editor whose turn is still shown alone, and does nothing without an editor", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  assert.doesNotThrow(() => h.f.feature.restoreEditor(), "no editor is open");
  await editOpen(h);
  editType(h, 0, "draft v2");
  const shown = h.stubs[0];
  const writes = shown.writes.body.length, focused = shown.field.focused;
  h.f.doc.activeElement = null;
  h.f.feature.restoreEditor();
  assert.equal(shown.writes.body.length, writes, "the turn is not rewritten");
  assert.equal(shown.field.focused, focused, "focus is not moved");
  h.f.feature.destroy();
});

/* Enter is the editor's send key, but while an input method is composing it finishes the composition. */
editTest("an Enter that an input method composition owns neither saves nor is prevented", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  const field = h.stubs[0].field;
  for (const mods of [{isComposing:true}, {keyCode:229}]) {
    const event = editKeyEvent(field, "Enter", mods);
    editKeydown(h, event);
    assert.equal(event.prevented, false, JSON.stringify(mods));
    assert.equal(event.stopped, false, JSON.stringify(mods));
  }
  await h.f.feature.settled();
  assert.equal(h.model.posts.length, 0, "the composing Enter does not save");
  const send = editKeyEvent(field, "Enter");
  editKeydown(h, send);
  assert.equal(send.prevented, true, "a plain Enter still saves (control)");
  await h.f.feature.settled();
  assert.equal(h.model.posts.length, 1);
  h.f.feature.destroy();
});

test("the edited label is sized relative to its bubble text, not in fixed pixels", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  assert.match(css, /\.edited-label\s*\{[^}]*font-size:\s*[\d.]+em/);
  assert.doesNotMatch(css, /\.edited-label\s*\{[^}]*font-size:\s*\d+px/);
});

test("the editor is sized for the bubble, its controls keep 44 px targets, and nothing animates", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  assert.match(css, /\.message-editor textarea\s*\{[^}]*width:\s*100%/);
  assert.match(css, /\.message-editor textarea\s*\{[^}]*font:\s*inherit/);
  assert.match(css, /\.message-editor textarea\s*\{[^}]*min-height:\s*[\d.]+(em|rem)/);
  assert.match(css, /\.message-editor \.edit-act\s*\{[^}]*min-width:\s*44px/);
  assert.match(css, /\.message-editor \.edit-act\s*\{[^}]*min-height:\s*44px/);
  assert.match(css, /\.message-editor \.edit-primary\s*\{[^}]*(background|color)/);
  const rules = css.split("}").filter(rule => /message-edit|edit-act|edit-primary|edited-label/.test(rule));
  assert.ok(rules.length >= 4);
  for (const rule of rules) assert.doesNotMatch(rule, /transition|animation/);
  /* The label keeps its established 12 px style from the rendering gate; the editor and its controls must scale with Dynamic Type. */
  for (const rule of rules.filter(rule => !/edited-label/.test(rule))) assert.doesNotMatch(rule, /font-size:\s*\d+px/, "text sizes scale with Dynamic Type");
});

test("the editor stays legible on the viewer's own teal bubble in both themes", () => {
  const css = readFileSync(new URL("../css/chat.css", import.meta.url), "utf8");
  /* The editor only opens on the viewer's own bubble (--work with white text). Text must not inherit white onto the light surface,
     the hint inherits the bubble text instead of --dim, Save inverts to a surface button, and the row controls get a visible outline. */
  assert.match(css, /\.message-editor textarea\s*\{[^}]*(?<![\w-])color:\s*var\(--ink\)/);
  assert.match(css, /\.message-editor textarea\s*\{[^}]*(?<![\w-])background:\s*var\(--surface\)/);
  assert.doesNotMatch(css, /\.message-editor textarea\s*\{[^}]*(?<![\w-])color:\s*inherit/);
  assert.match(css, /\.turn\.user \.message-edit-hint,\s*\.turn\.user \.message-edit-reason\s*\{[^}]*(?<![\w-])color:\s*inherit/);
  assert.match(css, /\.turn\.user \.message-editor \.edit-primary\s*\{[^}]*(?<![\w-])background:\s*var\(--surface\)/);
  assert.match(css, /\.turn\.user \.message-editor \.edit-primary\s*\{[^}]*(?<![\w-])color:\s*var\(--work\)/);
  assert.match(css, /\.turn\.user \.edit-act\s*\{[^}]*(?<![\w-])border-color:\s*currentColor/);
});

editTest("a file-only message with an empty caption opens an editor that can add text", async owner => {
  const h = editHarness({owner, entries:[editOwn(1, {text:"", attachments:[EDIT_FILE]})]});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  assert.equal(s.turn.dataset.editing, "");
  editType(h, 0, "a caption");
  assert.equal(s.save.disabled, false);
  h.f.feature.destroy();
});

editTest("an Edit button that was offered before the chance ended opens nothing once it has ended", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  editRow(h);
  assert.match(s.writes.rows.at(-1), /data-gact="edit"/, "the row offered edit while the share was live");
  Object.assign(h.v, {state:"ended"});
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  const bodies = s.writes.body.length;
  editAction(h, "edit");
  assert.equal(s.turn.dataset.editing, undefined, "no editor opens");
  assert.equal(s.writes.body.length, bodies);
  h.f.feature.destroy();
});

editTest("a save that fails after the view is torn down announces nothing", async owner => {
  const h = editHarness({owner});
  h.model.failures.push({error:editRejected(403, "read_only")});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  editActClick(h, 0, "save");
  h.f.feature.destroy();
  await h.f.feature.settled();
  assert.equal(editNote(h), "", "the refusal belongs to a view that is gone");
});

editTest("a second Discard of the same uncertain edit does nothing", async owner => {
  const h = editHarness({owner});
  h.model.failures.push({error:editDropped()});
  await editStart(h);
  await editOpen(h);
  editType(h, 0, "draft v2");
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  editActClick(h, 0, "discard", false);
  editActClick(h, 0, "discard", false);
  assert.equal(h.model.posts.length, 1);
  h.f.feature.destroy();
});

editTest("input outside the open editor, or from another field, leaves Save alone", async owner => {
  const h = editHarness({owner, entries:[editOwn(1), editOwn(2, {text:"other"})]});
  await editStart(h);
  const s = h.stubs[0];
  const other = {value:"typed in another field"};
  h.f.get("msgs").listeners.get("input")({target:other});
  await editOpen(h);
  editType(h, 0, "draft v1");
  assert.equal(s.save.disabled, true);
  other.value = "changed elsewhere";
  h.f.get("msgs").listeners.get("input")({target:other});
  assert.equal(s.save.disabled, true, "only the editor's own field decides Save");
  h.f.feature.destroy();
});

editTest("losing the chance while the draft has focus keeps the focus in the redrawn draft", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  editType(h, 0, "draft v2");
  h.f.doc.activeElement = s.field;
  Object.assign(h.v, {state:"ended"});
  h.f.setTime(10000);
  h.f.feature.tick();
  await h.f.feature.settled();
  assert.match(s.writes.body.at(-1), /message-edit-reason/);
  assert.equal(s.field.focused, 2, "the redrawn field is focused again");
  h.f.feature.destroy();
});

editTest("a click in the field edits the text and never opens the bubble's action row", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  const s = h.stubs[0];
  await editOpen(h);
  const rows = s.writes.rows.length;
  h.f.click("msgs", {closest: sel => sel === ".message-editor" ? s.field : sel === "[data-cseq]" || sel === "[data-seq], [data-cseq]" ? s.turn : sel === ".bubble" ? s.bubble : null});
  assert.equal(s.writes.rows.length, rows, "no action row is written");
  assert.equal(s.turn.nextElementSibling, null);
  assert.equal(s.turn.dataset.editing, "", "the editor stays open");
  h.f.feature.destroy();
});

test("leaveLabel names the lane for a lane chat and the single chat otherwise", async () => {
  const single = "Leave shared chat and remove local copy";
  const { views, loose } = leaveLaneList();
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list(views) : readAnswer());
  f.feature.tick(); await f.feature.settled();
  assert.equal(f.feature.tab.leaveLabel("team/s/o/c/g"), "Leave lane");
  assert.equal(f.feature.tab.leaveLabel("team/" + guestKey(loose)), single);
  assert.equal(f.feature.tab.leaveLabel("team/s/o/nope/g"), single);
  f.feature.destroy();
});

test("leave for a chat that is not open asks nothing and sends nothing", async () => {
  const other = { ...base, chat: "d", title: "Other" };
  let asked = 0, reads = 0, writes = 0;
  const f = nativeViewFixture(async (path, opts) => {
    if (opts?.method === "DELETE") writes++;
    if (path === "/api/team/subscriptions") return list([base, other]);
    reads++; return readAnswer();
  }, undefined, undefined, { confirm: () => { asked++; return true; } });
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  const before = reads;
  f.leave("team/" + guestKey(other)); f.leave("team/s/o/none/g"); await f.feature.settled();
  assert.equal(asked, 0); assert.equal(writes, 0); assert.equal(reads, before);
  assert.equal(f.feature.tab.selected(), "team/s/o/c/g"); assert.equal(f.get("chattitle").textContent, "Chat");
  f.feature.destroy();
});

test("the reader runs without a #guestremove button", async () => {
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([base]) : readAnswer());
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.leave(); await f.feature.settled();
  assert.equal(f.feature.tab.selected(), ""); assert.equal(f.doc.querySelector("#guestremove"), null);
  f.feature.destroy();
});

test("a tick after destroy starts no read", async () => {
  let reads = 0;
  const f = nativeViewFixture(async () => { reads++; return list([base]); });
  f.feature.destroy();
  f.feature.tick(); await f.feature.settled();
  assert.equal(reads, 0);
});

/* Emoji conversion in the open editor (plan §6 G3). The beforeinput and keydown events are dispatched to the chat's
   listeners as the browser would, and every case runs against the open view and the owner copy. */
function editBeforeInputEvent(target, data, mods = {}) {
  const event = {target, inputType:"insertText", data, isComposing:false, ...mods, prevented:false,
    preventDefault() { event.prevented = true; }};
  return event;
}
function editBeforeInput(h, event) {
  const listen = h.f.get("msgs").listeners.get("beforeinput");
  assert.equal(typeof listen, "function", "the editor listens for beforeinput on the chat");
  listen(event);
}
/* The state the field is in just before the typed key: the value and caret the user has produced, through the input listener. */
function editSetField(h, value, { start = value.length, end = start } = {}) {
  const field = h.stubs[0].field;
  Object.assign(field, { value, selectionStart:start, selectionEnd:end });
  h.f.get("msgs").listeners.get("input")({target:field});
}
const editPostedText = h => JSON.parse(h.model.posts.at(-1).body).text;

editTest("a closing colon after a shortcode converts it in the open editor, and Save follows the converted text", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :smile");
  const field = h.stubs[0].field;
  const event = editBeforeInputEvent(field, ":");
  editBeforeInput(h, event);
  assert.equal(field.value, "draft v1 😄");
  assert.equal(event.prevented, true);
  assert.equal(h.stubs[0].save.disabled, false);
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  assert.equal(editPostedText(h), "draft v1 😄", "the saved draft is the converted text");
  h.f.feature.destroy();
});

editTest("a space after an emoticon converts it and keeps the space", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :)");
  const event = editBeforeInputEvent(h.stubs[0].field, " ", {data:" "});
  editBeforeInput(h, event);
  assert.equal(h.stubs[0].field.value, "draft v1 😄 ");
  assert.equal(event.prevented, true);
  h.f.feature.destroy();
});

editTest("desktop Enter after a heart emoticon converts it first, so the save sends the converted text", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 <3");
  const field = h.stubs[0].field;
  editKeydown(h, editKeyEvent(field, "Enter"));
  await h.f.feature.settled();
  assert.equal(h.model.posts.length, 1);
  assert.equal(editPostedText(h), "draft v1 ❤️");
  assert.equal(field.value, "draft v1 ❤️");
  h.f.feature.destroy();
});

editTest("Shift+Enter after a smile emoticon converts it and does not save", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :D");
  const event = editKeyEvent(h.stubs[0].field, "Enter", {shiftKey:true});
  editKeydown(h, event);
  await h.f.feature.settled();
  assert.equal(h.stubs[0].field.value, "draft v1 😁");
  assert.equal(h.model.posts.length, 0);
  assert.equal(event.prevented, false, "the newline is left to the browser");
  h.f.feature.destroy();
});

editTest("text being composed by an input method is left alone, both beforeinput and a keydown with keyCode 229", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :smile");
  const composing = editBeforeInputEvent(h.stubs[0].field, ":", {isComposing:true});
  editBeforeInput(h, composing);
  assert.equal(h.stubs[0].field.value, "draft v1 :smile");
  assert.equal(composing.prevented, false);
  editSetField(h, "draft v1 <3");
  const keyEvent = editKeyEvent(h.stubs[0].field, "Enter", {keyCode:229});
  editKeydown(h, keyEvent);
  await h.f.feature.settled();
  assert.equal(h.stubs[0].field.value, "draft v1 <3");
  assert.equal(keyEvent.prevented, false);
  assert.equal(h.model.posts.length, 0);
  h.f.feature.destroy();
});

editTest("a selected range is not converted, and the default is not prevented", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :smile", {start:9, end:15});
  const event = editBeforeInputEvent(h.stubs[0].field, ":");
  editBeforeInput(h, event);
  assert.equal(h.stubs[0].field.value, "draft v1 :smile");
  assert.equal(event.prevented, false);
  h.f.feature.destroy();
});

editTest("paste and text that is not a trigger are not converted", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :smile");
  for (const mods of [{inputType:"insertFromPaste"}, {inputType:"insertText", data:"a"}]) {
    const event = editBeforeInputEvent(h.stubs[0].field, mods.data ?? ":", mods);
    editBeforeInput(h, event);
    assert.equal(h.stubs[0].field.value, "draft v1 :smile", JSON.stringify(mods));
    assert.equal(event.prevented, false, JSON.stringify(mods));
  }
  h.f.feature.destroy();
});

editTest("a beforeinput on another field, or with no editor open, is ignored", async owner => {
  const h = editHarness({owner});
  await editStart(h); await editOpen(h);
  const rename = h.f.get("roomrename");
  rename.value = "draft v1 :smile";
  const other = editBeforeInputEvent(rename, ":");
  editBeforeInput(h, other);
  assert.equal(rename.value, "draft v1 :smile");
  assert.equal(other.prevented, false);
  h.f.feature.destroy();

  const closed = editHarness({owner});
  await editStart(closed);
  closed.stubs[0].field.value = "draft v1 :smile";
  const idle = editBeforeInputEvent(closed.stubs[0].field, ":");
  editBeforeInput(closed, idle);
  assert.equal(closed.stubs[0].field.value, "draft v1 :smile");
  assert.equal(idle.prevented, false);
  closed.f.feature.destroy();
});

editTest("a literal shortcode saved before the editor opens stays literal, and Save stays disabled", async owner => {
  const h = editHarness({owner, entries:[editOwn(1, {text:":smile:"})]});
  await editStart(h); await editOpen(h);
  assert.equal(h.stubs[0].field.value, ":smile:");
  assert.equal(h.stubs[0].writes.body.at(-1), editorHTML({text:":smile:", disabled:true}), "Save is rendered disabled");
  assert.equal(h.model.posts.length, 0);
  h.f.feature.destroy();
});

editTest("teardown removes the beforeinput listener together with input", async owner => {
  const h = editHarness({owner});
  await editStart(h);
  assert.equal(typeof h.f.get("msgs").listeners.get("beforeinput"), "function", "the editor listens for beforeinput on the chat");
  h.f.feature.destroy();
  assert.equal(h.f.get("msgs").listeners.has("beforeinput"), false);
  assert.equal(h.f.get("msgs").listeners.has("input"), false);
  assert.equal(h.f.get("msgs").listeners.size, 0);
});

editTest("without execCommand, the conversion writes the field directly and the draft and Save still follow", async owner => {
  const h = editHarness({owner, noExec:true});
  await editStart(h); await editOpen(h);
  editSetField(h, "draft v1 :smile");
  const event = editBeforeInputEvent(h.stubs[0].field, ":");
  editBeforeInput(h, event);
  assert.equal(h.stubs[0].field.value, "draft v1 😄");
  assert.equal(event.prevented, true);
  assert.equal(h.stubs[0].save.disabled, false);
  editActClick(h, 0, "save");
  await h.f.feature.settled();
  assert.equal(editPostedText(h), "draft v1 😄");
  h.f.feature.destroy();
});

/* Compact heads for people, rooms, and a guest's view of a shared chat.
   Today's text is asserted first so a bad fixture fails before the missing head. */
const THEME_ISO = "2026-06-15T09:23:00.000Z";
const THEME_BEN = "b".repeat(64);
const THEME_ADA = "a".repeat(64);

function themeColour(html) {
  const found = html.match(/class="(c[0-3])"/);
  assert.ok(found, "seat colour class");
  return found[1];
}

test("a person's own comment is headed without a tag", () => {
  const html = guestMessageHTML({ seq: 1, anchor: 0, author: THEME_ADA, mine: true, text: "mine note", at: THEME_ISO }, { [THEME_ADA]: "Ada" }, "lab");
  assert.match(html, /mine note/);
  assert.match(html, />You</);
  assert.match(html, /data-sender="person:me"/, "your comment is person:me");
  assert.match(html, new RegExp(`<span class="you" data-head-initial="${THEME_ADA}">A</span>`));
  assert.doesNotMatch(html, /data-head-seat|PROMPT|AGENT/);
  const unnamed = guestMessageHTML({ seq: 1, anchor: 0, author: THEME_ADA, mine: true, text: "bare", at: THEME_ISO }, {}, "lab");
  assert.match(unnamed, /<span class="you"(?: data-head-initial="[^"]*")?>Y<\/span>/);
});

test("another person's comment uses the seat colour and no tag", () => {
  const html = guestMessageHTML({ seq: 2, anchor: 0, author: THEME_BEN, mine: false, text: "ben note", at: THEME_ISO }, { [THEME_BEN]: "Ben" }, "lab");
  assert.match(html, /ben note/);
  assert.match(html, />Ben</);
  assert.match(html, new RegExp(`data-sender="person:${THEME_BEN}"`), "the other person is keyed by seat");
  assert.match(html, new RegExp(`<span class="tname" data-head-seat="${THEME_BEN}">Ben</span>`));
  assert.match(html, new RegExp(`class="c[0-3]" data-head-initial="${THEME_BEN}">B</span>`));
  assert.doesNotMatch(html, /AGENT|PROMPT/);
});

test("a comment with no name or seat says Unknown person on the first colour", () => {
  const html = guestMessageHTML({ seq: 3, anchor: 0, author: "", mine: false, text: "anon note", at: "" }, {}, "lab");
  assert.match(html, /anon note/);
  assert.match(html, /Unknown person/);
  assert.match(html, /data-sender="person:"/);
  assert.match(html, /<span class="tname">Unknown person<\/span>/);
  assert.match(html, /<span class="c0">U<\/span>/);
  assert.doesNotMatch(html, /<time>/);
});

test("comment heads escape the name and seat and keep the colour when the name changes", () => {
  const seat = 's"<&';
  const html = guestMessageHTML({ seq: 4, anchor: 0, author: seat, mine: false, text: "marked", at: THEME_ISO }, { [seat]: 'A <&"' }, "lab");
  assert.match(html, /A &lt;&amp;&quot;/);
  assert.match(html, /data-seat="s&quot;&lt;&amp;"/);
  assert.match(html, /data-head-seat="s&quot;&lt;&amp;"/);
  assert.match(html, /data-head-initial="s&quot;&lt;&amp;">A<\/span>/);
  const stable = "c".repeat(64);
  const ada = guestMessageHTML({ seq: 1, anchor: 0, author: stable, mine: false, text: "x", at: THEME_ISO }, { [stable]: "Ada" }, "lab");
  const dana = guestMessageHTML({ seq: 1, anchor: 0, author: stable, mine: false, text: "x", at: THEME_ISO }, { [stable]: "Dana" }, "lab");
  assert.equal(themeColour(ada), themeColour(dana));
  const seen = new Set(["d", "e", "f", "0", "1", "2", "3", "4"].map(ch => {
    const key = ch.repeat(64);
    return themeColour(guestMessageHTML({ seq: 1, anchor: 0, author: key, mine: false, text: "x", at: THEME_ISO }, { [key]: "Chen" }, "lab"));
  }));
  assert.ok(seen.size >= 2);
});

test("a guest transcript heads the owner's prompt and the agent, and a source line stays a seam", () => {
  const user = guestEntryHTML({ t: "user", seq: 1, text: "owner prompt", time: THEME_ISO }, "Ada", "lab", THEME_ADA, {}, "read");
  assert.match(user, /owner prompt/);
  assert.match(user, /Ada · prompt/);
  assert.match(user, new RegExp(`data-sender="user:${THEME_ADA}"`), "the owner's prompt is user, and not yours");
  assert.match(user, /PROMPT/);
  assert.match(user, /prompt-row/);
  assert.match(user, new RegExp(`data-head-seat="${THEME_ADA}">Ada</span>`));
  assert.doesNotMatch(user, />You</);
  const agent = guestEntryHTML({ t: "assistant", seq: 2, text: "agent reply", agent: "codex", time: THEME_ISO }, "Ada", "lab", THEME_ADA, {}, "read");
  assert.match(agent, /agent reply/);
  assert.match(agent, /codex · agent/);
  assert.match(agent, /data-sender="agent:codex"/);
  assert.match(agent, />AGENT</);
  assert.match(agent, /class="agent-logo"/);
  assert.match(agent, /badge-mono/);
  assert.match(agent, /badge-accent/);
  assert.doesNotMatch(agent, /prompt-row/);
  const seam = guestEntryHTML({ t: "source", seq: 3, reason: "clear" }, "Ada");
  assert.match(seam, /cleared the conversation/);
  assert.doesNotMatch(seam, /data-sender/);
});

function installRunDOM(body) {
  let html = body.innerHTML || "";
  let nodes = [];
  function decode(value) {
    return value.replace(/&amp;/g, "&").replace(/&lt;/g, "<").replace(/&quot;/g, '"');
  }
  function piecesOf(value) {
    return String(value).split(/(?=<div class="(?:turn |previewtrunc|bubactions))/).filter(Boolean);
  }
  function makeNode(piece, index) {
    const read = name => {
      const found = piece.match(new RegExp(`data-${name}="([^"]*)"`));
      return found ? decode(found[1]) : undefined;
    };
    const className = (piece.match(/<div\s+class="([^"]*)"/) || [, ""])[1];
    const classes = new Set(className.split(/\s+/).filter(Boolean));
    const node = {
      className,
      dataset: {
        seq: read("seq"), cseq: read("cseq"), anchor: read("anchor"), sender: read("sender"), t: read("t"),
        gactions: piece.includes("data-gactions") ? "" : undefined,
      },
    };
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
    node.matches = sel => (sel === ".turn" && classes.has("turn")) || (sel === ".bubactions" && classes.has("bubactions"));
    node.insertAdjacentHTML = (_where, chunk) => {
      const parts = piecesOf(html);
      parts.splice(index, 0, chunk);
      body.innerHTML = parts.join("");
    };
    return node;
  }
  function rebuild(value) {
    html = String(value ?? "");
    nodes = piecesOf(html).map((piece, index) => makeNode(piece, index));
  }
  rebuild(html);
  Object.defineProperty(body, "innerHTML", {
    configurable: true,
    get() { return html; },
    set(value) { rebuild(value); },
  });
  Object.defineProperty(body, "children", {
    configurable: true,
    get() { return nodes; },
  });
}

function themeView(extra) {
  return { ...base, server: "lab", server_name: "lab", owner: THEME_ADA, owner_name: "Ada", chat: "chat", generation: "g1", title: "seminar", access: "write", state: "live", ...extra };
}

test("a room groups two comments and a source line breaks two agent rows", async () => {
  const view = themeView({ kind: "group", members: [{ seat: THEME_BEN, name: "Ben", access: "write" }] });
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    return readAnswer([
      { t: "assistant", seq: 1, text: "first reply", agent: "codex", time: THEME_ISO },
      { t: "source", seq: 2, reason: "clear" },
      { t: "assistant", seq: 3, text: "second reply", agent: "codex", time: "2026-06-15T09:24:00.000Z" },
    ], 3, false, view);
  }, async () => commentsAnswer([
    { seq: 1, anchor: 1, author: THEME_BEN, mine: false, text: "ben note", at: "2026-06-15T09:25:00.000Z" },
    { seq: 2, anchor: 1, author: THEME_BEN, mine: false, text: "ben again", at: "2026-06-15T09:26:00.000Z" },
  ], 2, false, { [THEME_BEN]: "Ben" }));
  installRunDOM(f.get("msgs"));
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /ben note/);
  assert.match(html, /ben again/);
  assert.match(html, /first reply/);
  assert.match(html, /second reply/);
  assert.match(html, new RegExp(`data-sender="person:${THEME_BEN}"`), "room comments are person rows");
  const again = f.get("msgs").children.find(node => node.dataset?.cseq === "2");
  assert.ok(again);
  assert.equal(again.classList.contains("cont"), true, "the second comment continues the run");
  const secondAgent = f.get("msgs").children.find(node => node.dataset?.seq === "3");
  assert.equal(secondAgent.classList.contains("cont"), false, "a source line breaks the agent run");
  f.feature.destroy();
});

test("a direct chat uses the same person head", async () => {
  const view = themeView({ kind: "direct", title: "", peer: { seat: THEME_BEN, name: "Ben" } });
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    return readAnswer([], 0, false, view);
  }, async () => commentsAnswer([
    { seq: 1, anchor: 0, author: THEME_BEN, mine: false, text: "direct note", at: THEME_ISO },
  ], 1, false, { [THEME_BEN]: "Ben" }));
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /direct note/);
  assert.match(html, new RegExp(`data-sender="person:${THEME_BEN}"`), "a direct chat comment is a person row");
  f.feature.destroy();
});

test("a shared chat shows the owner's prompt as theirs and the agent with its logo", async () => {
  const view = themeView({ access: "read", kind: undefined, title: "Chat" });
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    return readAnswer([
      { t: "user", seq: 1, text: "owner prompt", time: THEME_ISO },
      { t: "assistant", seq: 2, text: "agent reply", agent: "codex", time: "2026-06-15T09:24:00.000Z" },
    ], 2, false, view);
  });
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /owner prompt/);
  assert.match(html, /agent reply/);
  assert.match(html, new RegExp(`data-sender="user:${THEME_ADA}"`), "the guest sees the owner's prompt");
  assert.match(html, /data-sender="agent:codex"/);
  assert.match(html, /class="agent-logo"/);
  assert.match(html, /badge-mono/);
  assert.match(html, /badge-accent/);
  assert.doesNotMatch(html, /data-sender="user:me"/);
  f.feature.destroy();
});

test("refreshPeople renames the compact head on name-save and name-use without moving the colour", async () => {
  const people = { ["lab/" + THEME_ADA]: "Ada" };
  const view = themeView({ access: "read" });
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer([{ t: "user", seq: 1, text: "owner prompt", time: THEME_ISO, prov: true }], 1, false, view), undefined, undefined, {
    people: () => people, bookmarks: () => [], openSendTo() {},
    uiMutate(op) { if (op.name) people[op.key] = op.name; else delete people[op.key]; },
  });
  const gwho = { dataset: { seat: THEME_ADA, prompt: "1", prov: "true" }, textContent: "" };
  const head = { dataset: { headSeat: THEME_ADA }, textContent: "Ada" };
  const initial = { dataset: { headInitial: THEME_ADA }, textContent: "A", className: "c2" };
  f.get("msgs").querySelectorAll = sel => {
    const out = [];
    if (/\[data-seat\]/.test(sel)) out.push(gwho);
    if (sel.includes("[data-head-seat]")) out.push(head);
    if (sel.includes("[data-head-initial]")) out.push(initial);
    return out;
  };
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const bubble = sharedRenameBubble(1, f);
  f.click("msgs", bubble.bubble);
  sharedNameAction(f, "rename");
  bubble.turn.nextElementSibling.querySelector("[data-grename]").value = "Dana";
  sharedNameAction(f, "name-save");
  assert.equal(gwho.textContent, "Dana · prompt · includes forwarded AI text");
  assert.equal(head.textContent, "Dana", "name-save updates the compact name");
  assert.equal(initial.textContent, "D");
  assert.equal(initial.className, "c2");
  assert.equal(head.dataset.seat, undefined);
  sharedNameAction(f, "rename");
  bubble.turn.nextElementSibling.querySelector("[data-grename]").value = "ignored";
  sharedNameAction(f, "name-use");
  assert.equal(head.textContent, "Ada", "name-use restores the server name");
  assert.equal(initial.textContent, "A");
  assert.equal(initial.className, "c2");
  f.feature.destroy();
});

test("a prov prompt carries the forwarded note on the compact head and a name-save keeps it", async () => {
  const prov = guestEntryHTML({ t: "user", seq: 1, text: "owner prompt", time: THEME_ISO, prov: true }, "Ada", "lab", THEME_ADA, {}, "read");
  assert.match(prov, /<span class="ttag">PROMPT<\/span><span class="tnote">includes forwarded AI text<\/span>/);
  assert.match(prov, /Ada · prompt · includes forwarded AI text/);
  const plain = guestEntryHTML({ t: "user", seq: 1, text: "owner prompt", time: THEME_ISO }, "Ada", "lab", THEME_ADA, {}, "read");
  assert.doesNotMatch(plain, /class="tnote"/);
  assert.doesNotMatch(plain, /includes forwarded AI text/);
  const owner = guestEntryHTML({ t: "user", seq: 1, text: "mine", time: THEME_ISO, prov: true }, "Ada", "lab", THEME_ADA, {}, "owner");
  assert.match(owner, /<span class="tnote">includes forwarded AI text<\/span>/);

  const people = { ["lab/" + THEME_ADA]: "Ada" };
  const view = themeView({ access: "read" });
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view]) : readAnswer([{ t: "user", seq: 1, text: "owner prompt", time: THEME_ISO, prov: true }], 1, false, view), undefined, undefined, {
    people: () => people, bookmarks: () => [], openSendTo() {},
    uiMutate(op) { if (op.name) people[op.key] = op.name; else delete people[op.key]; },
  });
  const gwho = { dataset: { seat: THEME_ADA, prompt: "1", prov: "true" }, textContent: "" };
  const msgs = f.get("msgs");
  msgs.querySelectorAll = sel => {
    const out = [];
    if (/\[data-seat\]/.test(sel)) out.push(gwho);
    if (!sel.includes("data-head-seat") && !sel.includes("data-head-initial")) return out;
    const html = msgs.innerHTML;
    const head = html.match(/<span class="tname" data-head-seat="([^"]*)">([^<]*)<\/span>/);
    const initial = html.match(/<span class="(c[0-3]|you)" data-head-initial="([^"]*)">([^<]*)<\/span>/);
    if (head) out.push({
      dataset: { headSeat: head[1] },
      get textContent() {
        const now = msgs.innerHTML.match(/<span class="tname" data-head-seat="[^"]*">([^<]*)<\/span>/);
        return now ? now[1] : "";
      },
      set textContent(value) {
        msgs.innerHTML = msgs.innerHTML.replace(/<span class="tname" data-head-seat="([^"]*)">[^<]*<\/span>/, `<span class="tname" data-head-seat="$1">${value}</span>`);
      },
    });
    if (initial) out.push({
      dataset: { headInitial: initial[2] },
      className: initial[1],
      get textContent() {
        const now = msgs.innerHTML.match(/data-head-initial="[^"]*">([^<]*)<\/span>/);
        return now ? now[1] : "";
      },
      set textContent(value) {
        msgs.innerHTML = msgs.innerHTML.replace(/(<span class="(?:c[0-3]|you)" data-head-initial="[^"]*">)[^<]*(<\/span>)/, `$1${value}$2`);
      },
    });
    return out;
  };
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const rendered = msgs.innerHTML;
  assert.match(rendered, /<span class="ttag">PROMPT<\/span><span class="tnote">includes forwarded AI text<\/span>/);
  const colour = rendered.match(/class="(c[0-3])" data-head-initial="/)[1];
  const bubble = sharedRenameBubble(1, f);
  f.click("msgs", bubble.bubble);
  sharedNameAction(f, "rename");
  bubble.turn.nextElementSibling.querySelector("[data-grename]").value = "Dana";
  sharedNameAction(f, "name-save");
  assert.equal(gwho.textContent, "Dana · prompt · includes forwarded AI text");
  assert.match(msgs.innerHTML, new RegExp(`<span class="tname" data-head-seat="${THEME_ADA}">Dana</span>`));
  assert.match(msgs.innerHTML, /<span class="tnote">includes forwarded AI text<\/span>/);
  assert.match(msgs.innerHTML, new RegExp(`class="${colour}" data-head-initial="${THEME_ADA}">D</span>`));
  f.feature.destroy();
});

test("rebuilding the sharing notice keeps the comment group", async () => {
  const view = themeView({ access: "read", kind: undefined, title: "Chat" });
  const f = nativeViewFixture(async path => {
    if (path === "/api/team/subscriptions") return list([view]);
    if (path.endsWith("/seen")) return "";
    return readAnswer([], 0, false, view);
  }, async () => commentsAnswer([
    { seq: 1, anchor: 0, author: THEME_BEN, mine: false, text: "ben note", at: "2026-06-15T09:25:00.000Z" },
    { seq: 2, anchor: 0, author: THEME_BEN, mine: false, text: "ben again", at: "2026-06-15T09:26:00.000Z" },
  ], 2, false, { [THEME_BEN]: "Ben" }));
  installRunDOM(f.get("msgs"));
  f.feature.tick(); await f.feature.settled();
  f.open("team/" + guestKey(view)); await f.feature.settled();
  const html = f.get("msgs").innerHTML;
  assert.match(html, /ben note/);
  assert.match(html, /ben again/);
  assert.match(html, new RegExp(`data-sender="person:${THEME_BEN}"`));
  const before = f.get("msgs").children.find(node => node.dataset?.cseq === "2");
  assert.equal(before.classList.contains("cont"), true);
  const at = html.indexOf('<div class="turn ');
  assert.ok(at > 0, "the sharing notice precedes the turns");
  f.get("msgs").innerHTML = html.slice(at);
  f.setTime(6000);
  f.feature.tick();
  await f.feature.settled();
  const after = f.get("msgs").children.find(node => node.dataset?.cseq === "2");
  assert.equal(after.classList.contains("cont"), true, "the notice rebuild runs markRuns again");
  f.feature.destroy();
});

/* ---------- copy button on fenced code in shared bubbles ---------- */

test("code copy: People messages, shared agent and prompt turns render fenced blocks with a copy button", async () => {
  const { md } = await import("../js/format.js");
  const text = "try\n```\ngit status\n```";
  const comment = guestMessageHTML({ seq: 1, anchor: 0, author: "ben", mine: false, text, at: "t1" }, {});
  assert.ok(comment.includes(`<div class="gtext" data-edit-body>${md(text, { codeCopy: true })}</div>`));
  const edited = guestMessageHTML({ seq: 1, anchor: 0, author: "ben", mine: true, text: "old", at: "t1", edit: { text, at: "t2", edited: true } }, {});
  assert.ok(edited.includes(md(text, { codeCopy: true })), "the shown edit text gets the button too");
  const agent = guestEntryHTML({ t: "assistant", seq: 2, text, agent: "Codex" }, "Owner");
  assert.ok(agent.includes(md(text, { codeCopy: true })));
  const prompt = guestEntryHTML({ t: "user", seq: 3, text, seat: "ann" }, "Owner");
  assert.ok(prompt.includes(md(text, { codeCopy: true })));
  for (const html of [comment, edited, agent, prompt]) assert.equal((html.match(/data-code-copy/g) || []).length, 1);
  assert.doesNotMatch(guestEntryHTML({ t: "assistant", seq: 4, omitted: "size", agent: "Codex" }, "Owner"), /data-code-copy/);
});

test("code copy: an incoming People edit rewrites the bubble body with the copy button", async () => {
  const { md } = await import("../js/format.js");
  const view = {...base, access:"write", comments_last:2, people_copy_instance:undefined};
  const key = guestKey(view), stub = editTurnStub(1, key);
  const fenced = "now\n```\nnpm ci\n```";
  const f = nativeViewFixture(async path => path === "/api/team/subscriptions" ? list([view], [{id:"s", delivery:"ok"}]) : readAnswer([], 0, false, view),
    async path => new URL(path, "http://scimux").searchParams.get("after") === "0"
      ? editsAnswer([{seq:1, anchor:0, author:"ben", mine:false, text:"draft v1", at:"t1"}], 1)
      : editsAnswer([], 2, [editRecord(2, 1, fenced)]), undefined, {reactionTurns:[stub]});
  f.feature.tick(); await f.feature.settled(); f.open(); await f.feature.settled();
  f.setTime(5000); f.feature.tick(); await f.feature.settled();
  assert.deepEqual(stub.writes.body, [md(fenced, { codeCopy: true })]);
  f.feature.destroy();
});
