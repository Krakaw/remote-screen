"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {PlaybackPolicy, RegionLayer, videoStats, intervalStats} = require("../web/stream.js");

test("Auto ignores short scrolls, tiny static frames and large single keyframes", () => {
  const p = new PlaybackPolicy();
  for (const [frames,bytes] of [[30,90000],[30,90000],[0,0],[1,300000],[30,1000],[30,1000],[30,1000]]) {
    assert.equal(p.sample(500,frames,bytes),false);
  }
  for (const result of [false,false,true]) assert.equal(p.sample(500,12,15000),result);
  for (let i=0;i<5;i++) assert.equal(p.sample(500,0,0),true);
  assert.equal(p.sample(500,0,0),false);
});

test("Diagnostics use interval deltas, selected pair and unavailable idle metrics", () => {
  const r={timestamp:1500,framesDecoded:100,bytesReceived:600000,packetsLost:3,packetsReceived:298,
    jitterBufferEmittedCount:90,jitterBufferDelay:4,kind:"video",type:"inbound-rtp"};
  const prev={timestamp:1000,framesDecoded:70,bytesReceived:100000,packetsLost:1,packetsReceived:200,
    jitterBufferEmittedCount:60,jitterBufferDelay:2.5};
  const stats = new Map([["in",r],["transport",{type:"transport",selectedCandidatePairId:"selected"}],
    ["selected",{currentRoundTripTime:0.024}]]);
  assert.deepEqual(videoStats(stats),{inbound:r,rtt:24});
  const s=intervalStats(r,prev,91,62);
  assert.deepEqual([s.fps,s.rate,s.loss,s.buffer],[58,8,2,50]);
  const idle=intervalStats({...r,timestamp:2000},r,91,91);
  assert(Number.isNaN(idle.buffer) && Number.isNaN(idle.loss));
});

test("Region updates preserve adjacent pixels and discard stale decodes", async () => {
  const drawn=[],pending=[];
  const ctx={clearRect(){},drawImage(bmp,x,y){drawn.push([x,y]);}};
  const layer=new RegionLayer({getContext(){return ctx;}});
  layer.size(2560,1600);
  global.createImageBitmap = () => new Promise(resolve=>pending.push(resolve));
  const bmp={width:256,height:64,close(){}};
  layer.header("tile 69 2");
  await layer.chunk(new Uint8Array(1));
  layer.header("tile 67 0");
  const end=layer.chunk(new Uint8Array(1));
  pending.shift()(bmp);
  await end;
  assert.deepEqual(drawn,[[2304,1536]]);
  layer.header("tile 68 1");
  const late=layer.chunk(new Uint8Array(1));
  layer.header("tile 68 0");
  pending.shift()(bmp);
  await late;
  assert.equal(drawn.length,1);
  assert(layer.visible.has(69));
  layer.header("tile 69 0");
  assert.equal(layer.canvas.hidden,true);
  for(const header of ["tile 70 1","tile 2 400000","tile -1 1"]) {
    layer.header(header);
    assert.equal(layer.transfer,null);
  }
  layer.header("tile 1 1");
  const old=layer.chunk(new Uint8Array(1));
  layer.clear();
  pending.shift()({...bmp,height:256});
  await old;
  assert.equal(drawn.length,1);
  delete global.createImageBitmap;
});

test("Browser and native clients agree on message and playback fixtures", () => {
  const fixture = require("./protocol.json");
  const policy = new PlaybackPolicy();
  for (const [ms,frames,bytes,video] of fixture.activity)
    assert.equal(policy.sample(ms,frames,bytes),video);
  const layer = new RegionLayer({getContext(){return {};}});
  layer.size(fixture.pairing.Width,fixture.pairing.Height);
  layer.header(fixture.tile);
  assert.equal(layer.transfer.id,69);
  assert.equal(layer.transfer.remaining,8);
  layer.header(fixture.clear);
  assert.equal(layer.transfer,null);
});
