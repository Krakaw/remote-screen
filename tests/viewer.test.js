const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {test} = require("node:test");
const vm = require("node:vm");
const {PlaybackPolicy, RegionLayer} = require("../web/stream.js");
const source = readFileSync(require.resolve("../web/app.js"), "utf8");

// Run the viewer's real form and socket handlers without a display or a browser.
async function loadViewer(storage, hash = "") {
  const elements = new Map();
  const $ = id => {
    if (!elements.has(id)) elements.set(id, {
      hidden: true, options: [], value: "", focus() {}, select() {},
      setAttribute() {}, removeAttribute() {}, getContext() { return null; }
    });
    return elements.get(id);
  };
  $("#size").value = "1280 × 720";
  let socket;
  const page = {
    PlaybackPolicy, RegionLayer, async setupDownloads() {},
    document: {querySelector: $, querySelectorAll: () => [], addEventListener() {}},
    window: {addEventListener() {}, RTCPeerConnection: true},
    screen: {}, devicePixelRatio: 1, localStorage: storage,
    location: {hash}, history: {replaceState() { page.location.hash = ""; }},
    fetch: async () => ({ok: true, json: () => ({Platform: "darwin"})}),
    AbortSignal, setTimeout, clearTimeout, clearInterval,
    WebSocket: class {
      constructor() { socket = this; }
      send() {}
      close() { this.onclose(); }
    },
    RTCPeerConnection: class {
      async setRemoteDescription() {}
      async createAnswer() {}
      async setLocalDescription() {}
      close() {}
    }
  };
  page.navigator = {};
  page.desktopPlatform = () => "windows";
  vm.runInNewContext(source, page);
  await new Promise(resolve => setImmediate(resolve));
  return {
    $, connect(code = $("#pin").value) {
      $("#pin").value = code;
      $("#pin").oninput();
      $("form").onsubmit({preventDefault() {}});
      return socket;
    }
  };
}

function memoryStorage() {
  const values = new Map();
  return {
    getItem: key => values.get(key),
    setItem: (key, value) => values.set(key, value),
    removeItem: key => values.delete(key)
  };
}

test("an accepted code survives viewer and host disconnects, then reloads until forgotten", async () => {
  const storage = memoryStorage();
  const {connect, $} = await loadViewer(storage);
  for (const side of ["viewer", "host"]) {
    const socket = side === "viewer" ? connect("01234567") : connect();
    await socket.onmessage({data: '{"type":"offer"}'});
    if (side === "viewer") $("#leave").onclick();
    else socket.onclose();
    assert.equal($("#pin").value, "0123 4567");
    assert.equal($("#connect").disabled, false);
  }
  const link = await loadViewer(storage, "#12345678");
  assert.equal(link.$("#pin").value, "1234 5678");
  await link.connect("12345678").onmessage({data: '{"error":"Incorrect","invalidCode":true}'});
  const reload = await loadViewer(storage);
  assert.equal(reload.$("#pin").value, "0123 4567");
  reload.$("#forget").onclick();
  assert.equal((await loadViewer(storage)).$("#pin").value, "");
});

test("the host can invalidate a saved code, but a network error keeps it", async () => {
  const storage = memoryStorage();
  storage.setItem("pairingCode", "12345678");
  const {connect} = await loadViewer(storage);
  connect().onclose();
  assert.equal((await loadViewer(storage)).$("#pin").value, "1234 5678");
  await connect().onmessage({data: '{"error":"Incorrect","invalidCode":true}'});
  assert.equal((await loadViewer(storage)).$("#pin").value, "");
});

test("a viewer with blocked storage can still disconnect and reconnect", async () => {
  const {connect, $} = await loadViewer(undefined);
  const socket = connect("12345678");
  await socket.onmessage({data: '{"type":"offer"}'});
  $("#leave").onclick();
  assert.equal($("#pin").value, "1234 5678");
  assert.equal($("#connect").disabled, false);
  connect().onclose();
  assert.equal($("#pin").value, "1234 5678");
});
