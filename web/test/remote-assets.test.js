import test from 'node:test';
import assert from 'node:assert/strict';
import { createRemoteAssetTransport } from '../js/bootstrap.js';

test('remote chat images arrive over the channel before the chat renders', async () => {
  const path = '/api/nodes/drive/assets/a_plot';
  const calls = [];
  const blobs = [];
  const transport = createRemoteAssetTransport({
    channel: async url => {
      calls.push(url);
      if (url === path) return new Response(new Uint8Array([137,80,78,71]), {headers: {'Content-Type':'image/png'}});
      return new Response(JSON.stringify({assets: {a_plot: {url: path}}, turns: []}));
    },
    assets: new Map([['/icon.svg', 'blob:icon']]),
    createObjectURL: blob => { blobs.push(blob); return 'blob:plot'; },
  });
  await (await transport.fetchImpl('/api/nodes/drive/chat')).json();
  assert.equal(transport.assetURL(path), 'blob:plot');
  assert.equal(blobs[0].type, 'image/png');
  assert.deepEqual([...new Uint8Array(await blobs[0].arrayBuffer())], [137,80,78,71]);
  await (await transport.fetchImpl('/api/nodes/drive/chat')).json();
  assert.equal(calls.filter(url => url === path).length, 1);
  assert.equal(transport.assetURL('/icon.svg'), 'blob:icon');
  assert.equal(transport.assetURL('/missing'), '');
});

test('missing assets can retry and external asset URLs never leave the channel', async () => {
  let attempts = 0;
  const path = '/api/nodes/drive/assets/a_plot';
  const transport = createRemoteAssetTransport({
    channel: async url => {
      if (url === path) return ++attempts === 1 ? new Response('', {status:404}) : new Response('png');
      assert.equal(url, '/api/nodes/drive/chat');
      return new Response(JSON.stringify({assets: {a: {url:path}, b: {url:'https://elsewhere/image.png'}}}));
    }, assets: new Map(), createObjectURL: () => 'blob:retry',
  });
  await (await transport.fetchImpl('/api/nodes/drive/chat')).json();
  assert.equal(transport.assetURL(path), '');
  await (await transport.fetchImpl('/api/nodes/drive/chat')).json();
  assert.equal(transport.assetURL(path), 'blob:retry');
});

test('remote native upload prepares only returned managed attachment leaves', async()=>{
 const calls=[],assets=new Map(),path='/api/nodes/drive/attachments/01234567-synthetic.txt';
 const transport=createRemoteAssetTransport({assets,createObjectURL:()=> 'blob:synthetic',channel:async(url,options)=>{calls.push({url,method:options?.method});
  if(url==='/api/nodes/drive/attachments')return new Response(JSON.stringify({attachments:[{path:'/managed/01234567-synthetic.txt',mime:'text/plain'}]}));
  assert.equal(url,path);return new Response('synthetic',{headers:{'Content-Type':'application/octet-stream'}});
 }});
 await (await transport.fetchImpl('/api/nodes/drive/attachments',{method:'POST'})).json();
 assert.equal(transport.assetURL(path),'blob:synthetic');assert.equal(calls.length,2);
});

test('DP-4 retryAsset loads a local file over the channel when the page does not have it, once, and an arbitrary URL never leaves', async () => {
  const path = '/api/nodes/poller-timeout/assets/aaaaaaaaaaaaaaaa';
  const calls = [];
  const transport = createRemoteAssetTransport({
    channel: async url => { calls.push(url); return new Response('plan', {headers: {'Content-Type': 'text/markdown'}}); },
    assets: new Map(), createObjectURL: blob => 'blob:plan-' + blob.size,
  });
  assert.equal(transport.assetURL(path), '', 'not on the page yet');
  assert.equal(await transport.retryAsset(path), 'blob:plan-4', 'the bytes arrive over the channel and get an object URL');
  assert.equal(transport.assetURL(path), 'blob:plan-4');
  assert.equal(await transport.retryAsset(path), 'blob:plan-4');
  assert.deepEqual(calls, [path], 'fetched once');
  assert.equal(await transport.retryAsset('https://elsewhere/plan.md'), '', 'an arbitrary URL never leaves the channel');
  assert.deepEqual(calls, [path]);
});

test('DP-4 retryAsset answers "" for a path that is not a string', async () => {
  const transport = createRemoteAssetTransport({ channel: async () => new Response('x'), assets: new Map(), createObjectURL: () => 'blob:x' });
  assert.equal(await transport.retryAsset(undefined), '');
  assert.equal(await transport.retryAsset(42), '');
});
