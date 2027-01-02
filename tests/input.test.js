const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {test} = require("node:test");
const vm = require("node:vm");
const source = readFileSync(require.resolve("../web/app.js"), "utf8");

async function dashboard() {
  const fields = new Map();
  function $(id) {
    if (!fields.has(id)) fields.set(id, {
      hidden: true, classList: {add() {}, remove() {}}, add() {}, replaceChildren() {}
    });
    return fields.get(id);
  }
  const info = {
    Platform: "darwin", Code: "00001111", URLs: [], Fingerprint: "abc",
    Displays: [], InputSharing: true, Input: {}
  };
  let poll, offline = false;
  const actions = [];
  vm.runInNewContext(source, {
    document: {querySelector: $}, async setupDownloads() {}, AbortSignal,
    setTimeout(fn) { poll = fn; },
    async fetch(url, options) {
      if (url === "/control") {
        const request = JSON.parse(options.body);
        actions.push(request);
        const stale = info.Input.ID !== request.ID;
        return {ok: !stale, status: stale ? 409 : 204};
      }
      return {ok: !offline, json: () => info};
    }
  });
  await new Promise(resolve => setImmediate(resolve));
  return {$, info, actions, refresh: () => poll(), disconnect: () => { offline = true; }};
}

test("input approval and focus update independently of the display list", async () => {
  const {$, info, actions, refresh, disconnect} = await dashboard();
  assert.equal($("#inputSharing").hidden, false);
  assert.equal($("#approveInput").hidden, true);
  assert.equal($("#stopInput").hidden, true);
  info.Input = {ID: 1, IP: "192.168.1.2", Pending: true, Check: "002765", Side: "left"};
  await refresh();
  assert.equal($("#inputCheck").value, "002765");
  assert.equal($("#approveInput").hidden, false);
  assert.equal($("#stopInput").textContent, "Decline");
  assert.match($("#inputStatus").textContent, /192\.168\.1\.2.*Left/);
  const approveFirst = $("#approveInput").onclick;
  info.Input = {...info.Input, ID: 2, Check: "003456"};
  await approveFirst();
  assert.deepEqual(actions.pop(), {Action: "approveInput", ID: 1});
  assert.equal($("#inputCheck").value, "003456");
  assert.equal($("#online").textContent, "Host online");
  info.Input = {...info.Input, Pending: false, Ready: true};
  await $("#approveInput").onclick();
  assert.deepEqual(actions.pop(), {Action: "approveInput", ID: 2});
  assert.equal($("#inputCheck").value, "");
  assert.equal($("#approveInput").hidden, true);
  assert.match($("#inputStatus").textContent, /Controlling the Mac/);
  info.Input.Remote = true;
  await refresh();
  assert.match($("#inputStatus").textContent, /Controlling the PC/);
  assert.equal($("#stopInput").textContent, "Stop sharing");
  info.Input = {Error: "Check Accessibility"};
  await $("#stopInput").onclick();
  assert.deepEqual(actions.pop(), {Action: "stopInput", ID: 2});
  assert.equal($("#inputInfo").textContent, "Check Accessibility");
  assert.equal($("#stopInput").hidden, true);
  info.InputSharing = false;
  await refresh();
  assert.equal($("#inputSharing").hidden, true);
  info.InputSharing = true;
  await refresh();
  disconnect();
  await refresh();
  assert.equal($("#inputSharing").hidden, true);
  assert.equal($("#online").textContent, "Host offline");
});

test("paired input stays visible and revocable while offline", async () => {
  const {$, info, actions, refresh} = await dashboard();
  info.Input = {ID: 11, Pending: true, Remember: true, IP: "192.168.1.2", Side: "right", Check: "001122"};
  await refresh();
  assert.match($("#approveInput").textContent, /Pair/);
  assert.match($("#inputInfo").textContent, /automatically/);
  info.Input = {ID: 11, Name: "desk", IP: "192.168.1.2", Side: "right", Paired: true, Offline: true};
  await refresh();
  assert.equal($("#approveInput").hidden, true);
  assert.equal($("#inputCheck").value, "");
  assert.equal($("#stopInput").hidden, false);
  assert.match($("#stopInput").textContent, /Unpair/);
  assert.match($("#inputStatus").textContent, /Paired with desk · 192/);
  assert.doesNotMatch($("#rotate").title, /stop input/);
  await $("#stopInput").onclick();
  assert.deepEqual(actions.pop(), {Action: "stopInput", ID: 11});
});
