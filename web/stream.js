"use strict";

// Only change modes after sustained activity. Idle keyframes, blinking text
// and short scrolls should not continually change Chrome's playout delay.
class PlaybackPolicy {
  constructor() {
    this.video = false;
    this.active = 0;
    this.quiet = 0;
  }
  sample(dt, frames, bytes) {
    if (dt <= 0 || dt > 2000) {
      this.active = this.quiet = 0;
      return this.video;
    }
    const moving = frames * 1000 >= 17 * dt && bytes >= frames * 420;
    this.active = moving ? this.active + dt : 0;
    this.quiet = moving ? 0 : this.quiet + dt;
    if (this.active >= 1400) this.video = true;
    if (this.quiet >= 3000) this.video = false;
    return this.video;
  }
}

// One transparent canvas in the same physical pixel space as the video.
// An update to a tile cancels any earlier decode for that tile alone.
class RegionLayer {
  constructor(canvas) {
    this.canvas = canvas;
    this.ctx = canvas.getContext("2d");
    this.versions = new Map();
    this.visible = new Set();
    this.pending = new Map();
    this.total = 0;
    this.transfer = null;
  }
  clear() {
    this.versions.clear();
    this.visible.clear();
    for (const bmp of this.pending.values()) bmp.close();
    this.pending.clear();
    this.transfer = null;
    this.ctx?.clearRect(0, 0, this.canvas.width, this.canvas.height);
    this.canvas.hidden = true;
    this.total = 0;
  }
  size(width, height) {
    if (!width || !height || width*height > 16777216) return;
    if (this.total) this.clear();
    this.canvas.width = width;
    this.canvas.height = height;
    this.columns = Math.ceil(width/256);
    this.total = this.columns * Math.ceil(height/256);
    for (const [id, bmp] of this.pending) this.paint(id, bmp);
    this.pending.clear();
  }
  paint(id, bmp) {
    if (!this.total) {
      this.pending.set(id, bmp);
      return;
    }
    const x = id % this.columns * 256;
    const y = Math.floor(id / this.columns) * 256;
    if (id < this.total && bmp.width === Math.min(256, this.canvas.width-x) &&
        bmp.height === Math.min(256, this.canvas.height-y)) {
      this.ctx.drawImage(bmp, x, y);
      this.visible.add(id);
      this.canvas.hidden = false;
    }
    bmp.close();
  }
  header(text) {
    const match = /^tile (\d{1,4}) (\d{1,6})$/.exec(text);
    if (!match) { this.transfer = null; return; }
    const id = Number(match[1]), remaining = Number(match[2]);
    if (id >= (this.total || 1024) || remaining > 300*1024) { this.transfer = null; return; }
    if (remaining || this.transfer?.id === id) this.transfer = null;
    this.versions.delete(id);
    this.pending.get(id)?.close();
    this.pending.delete(id);
    if (this.visible.delete(id)) {
      this.ctx.clearRect(id % this.columns * 256, Math.floor(id / this.columns) * 256, 256, 256);
      this.canvas.hidden = !this.visible.size;
    }
    if (remaining) {
      const version = {};
      this.versions.set(id, version);
      this.transfer = {id, version, remaining, chunks:[]};
    }
  }
  async chunk(data) {
    const part = this.transfer;
    if (!part || !data.byteLength || data.byteLength > Math.min(12*1024, part.remaining)) {
      this.transfer = null;
      return;
    }
    part.chunks.push(data);
    part.remaining -= data.byteLength;
    if (part.remaining) return;
    this.transfer = null;
    try {
      const bmp = await createImageBitmap(new Blob(part.chunks, {type:"image/png"}));
      if (this.versions.get(part.id) === part.version) this.paint(part.id, bmp);
      else bmp.close();
    } catch { /* Leave the live video exposed if decoding failed. */ }
  }
}

function videoStats(stats) {
  let inbound, pair;
  stats.forEach(s => {
    if (s.type === "inbound-rtp" && s.kind === "video") inbound = s;
    if (s.type === "transport" && s.selectedCandidatePairId) pair = stats.get(s.selectedCandidatePairId);
    if (!pair && s.type === "candidate-pair" && s.nominated && s.state === "succeeded") pair = s;
  });
  return {inbound, rtt:pair?.currentRoundTripTime * 1000};
}

function intervalStats(r, prev, count, lastCount) {
  const dt = r.timestamp - prev.timestamp;
  const bytes = Math.max(0, r.bytesReceived - prev.bytesReceived);
  const frames = Math.max(0, r.framesDecoded - prev.framesDecoded);
  const emitted = r.jitterBufferEmittedCount - prev.jitterBufferEmittedCount;
  const lost = Math.max(0, r.packetsLost - prev.packetsLost);
  const packets = r.packetsReceived - prev.packetsReceived + lost;
  return {
    dt, bytes, frames,
    fps: Math.round(Math.max(0, count-lastCount)*1000/dt),
    rate: bytes*8/dt/1000,
    loss: packets > 0 ? lost*100/packets : NaN,
    buffer: emitted > 0 ? (r.jitterBufferDelay-prev.jitterBufferDelay)*1000/emitted : NaN
  };
}

if (typeof module !== "undefined") module.exports = {PlaybackPolicy, RegionLayer, videoStats, intervalStats};
