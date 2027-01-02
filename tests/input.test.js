const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {test} = require("node:test");
const vm = require("node:vm");
const source = readFileSync(require.resolve("../web/app.js"), "utf8");

async function dashboard() {
  const fields = new Map();
  const element = () => ({
    hidden: true, style: {}, children: [], classList: {add() {}, remove() {}, toggle() {}}, add() {}, replaceChildren() {},
    append(child) { this.children.push(child); }, remove() {}, setAttribute() {}, setPointerCapture() {}
  });
  function $(id) {
    if (!fields.has(id)) fields.set(id, element());
    return fields.get(id);
  }
  const rows = [];
  $("#inputRow").content = {firstElementChild: {cloneNode() {
    const parts = new Map();
    return {querySelector(name) {
      if (!parts.has(name)) parts.set(name, element());
      return parts.get(name);
    }};
  }}};
  $("#inputs").append = row => rows.push(row);
  $("#inputs").replaceChildren = () => { rows.length = 0; };
  const part = (name, row = 0) => rows[row].querySelector(name);
  const info = {
    Platform: "darwin", Code: "00001111", URLs: [], Fingerprint: "abc",
    Displays: [], InputSharing: true, Inputs: [], InputError: ""
  };
  let poll, offline = false;
  const actions = [];
  vm.runInNewContext(source, {
    document: {querySelector: $, createElement: element}, async setupDownloads() {}, AbortSignal,
    setTimeout(fn) { poll = fn; },
    async fetch(url, options) {
      if (url === "/control") {
        const request = JSON.parse(options.body);
        actions.push(request);
        const stale = !info.Inputs.some(s => s.ID === request.ID);
        return {ok: !stale, status: stale ? 409 : 204};
      }
      return {ok: !offline, json: () => info};
    }
  });
  await new Promise(resolve => setImmediate(resolve));
  return {$, rows, part, info, actions, refresh: () => poll(), disconnect: () => { offline = true; }};
}

test("input approval and focus update independently of the display list", async () => {
  const {$, part, info, actions, refresh, disconnect} = await dashboard();
  assert.equal($("#inputSharing").hidden, false);
  assert.equal(part(".approve").hidden, true);
  assert.equal(part(".stop").hidden, true);
  info.Inputs = [{ID: 1, IP: "192.168.1.2", Pending: true, Check: "002765", Side: "left"}];
  await refresh();
  assert.equal(part("output").value, "002765");
  assert.equal(part(".approve").hidden, false);
  assert.equal(part(".stop").textContent, "Decline");
  assert.match(part("strong").textContent, /192\.168\.1\.2.*Left/);
  const approveFirst = part(".approve").onclick;
  info.Inputs = [{...info.Inputs[0], ID: 2, Check: "003456"}];
  await approveFirst();
  assert.deepEqual(actions.pop(), {Action: "approveInput", ID: 1});
  assert.equal(part("output").value, "003456");
  assert.equal($("#online").textContent, "Host online");
  info.Inputs = [{...info.Inputs[0], Pending: false, Ready: true}];
  await part(".approve").onclick();
  assert.deepEqual(actions.pop(), {Action: "approveInput", ID: 2});
  assert.equal(part("output").value, "");
  assert.equal(part(".approve").hidden, true);
  assert.match(part("strong").textContent, /Controlling the Mac/);
  info.Inputs = [{...info.Inputs[0], Remote: true}];
  await refresh();
  assert.match(part("strong").textContent, /Controlling the PC/);
  assert.equal(part(".stop").textContent, "Stop sharing");
  info.Inputs = [];
  info.InputError = "Check Accessibility";
  await part(".stop").onclick();
  assert.deepEqual(actions.pop(), {Action: "stopInput", ID: 2});
  assert.equal(part("p").textContent, "Check Accessibility");
  assert.equal(part(".stop").hidden, true);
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
  const {$, part, info, actions, refresh} = await dashboard();
  info.Inputs = [{ID: 11, Pending: true, Remember: true, IP: "192.168.1.2", Side: "right", Check: "001122"}];
  await refresh();
  assert.match(part(".approve").textContent, /Pair/);
  assert.match(part("p").textContent, /automatically/);
  info.Inputs = [{ID: 11, Name: "desk", IP: "192.168.1.2", Side: "right", Paired: true, Offline: true}];
  await refresh();
  assert.equal(part(".approve").hidden, true);
  assert.equal(part("output").value, "");
  assert.equal(part(".stop").hidden, false);
  assert.match(part(".stop").textContent, /Unpair/);
  assert.match(part("strong").textContent, /Paired with desk · 192/);
  assert.doesNotMatch($("#rotate").title, /stop input/);
  await part(".stop").onclick();
  assert.deepEqual(actions.pop(), {Action: "stopInput", ID: 11});
});

test("each PC has its own row and controls", async () => {
  const {$, rows, part, info, actions, refresh} = await dashboard();
  info.Inputs = [
    {ID: 4, Name: "desk", IP: "192.168.1.2", Side: "right", Paired: true, Ready: true, Remote: true},
    {ID: 5, Name: "sofa", IP: "192.168.1.3", Side: "left", Paired: true, Ready: true}
  ];
  await refresh();
  assert.equal(rows.length, 2);
  assert.match(part("strong", 0).textContent, /Controlling the PC · desk/);
  assert.match(part("strong", 1).textContent, /Controlling desk · sofa/);
  assert.doesNotMatch($("#rotate").title, /stop input/);
  const button = part(".stop", 1);
  await refresh();
  assert.equal(part(".stop", 1), button, "polling replaced an unchanged button");
  await button.onclick();
  assert.deepEqual(actions.pop(), {Action: "stopInput", ID: 5});
  info.Inputs = [...info.Inputs, {ID: 6, IP: "192.168.1.4", Side: "above", Pending: true, Check: "004455"}];
  await refresh();
  assert.equal(part(".approve", 1).hidden, true);
  assert.equal(part(".approve", 2).hidden, false);
  assert.match($("#rotate").title, /stop input/);
});

test("dragging a PC sends its new place in Mac coordinates", async () => {
  const {$, info, actions, refresh} = await dashboard();
  const place = (x, y, right, bottom) => ({Min: {X: x, Y: y}, Max: {X: right, Y: bottom}});
  info.Screens = [place(0, 0, 1000, 800)];
  info.Inputs = [
    {ID: 7, Name: "desk", Side: "right", Paired: true, Ready: true, Place: place(1000, 0, 2000, 500)},
    {ID: 8, Name: "keys", Side: "shortcut", Paired: true, Ready: true, Place: place(0, 0, 0, 0)}
  ];
  await refresh();
  const desk = $("#desk");
  assert.equal($("#layout").hidden, false);
  assert.equal(desk.children.length, 2, "a shortcut-only PC has no place");
  desk.clientWidth = 300; // 3000 points across, with room on each side
  const pc = desk.children[1];
  const drag = async (target, x, y, type = "pointerup") => {
    pc.onpointerdown({button: 0, pointerId: 1, target, clientX: 50, clientY: 50});
    pc.onpointermove({clientX: 50 + x, clientY: 50 + y});
    const left = pc.style.left;
    await refresh();
    assert.equal(pc.style.left, left, "polling moved the PC mid-drag");
    await pc["on" + type]({type});
    return actions.pop();
  };
  assert.deepEqual(await drag(pc, -150, 20), {Action: "placeInput", ID: 7, Place: {X: -500, Y: 200, Width: 1000}});
  assert.deepEqual(await drag(pc.children[1], -50, 0), {Action: "placeInput", ID: 7, Place: {X: 1000, Y: 0, Width: 500}});
  assert.equal(await drag(pc, 0, 0), undefined, "a click moved the PC");
  assert.equal(await drag(pc, 30, 0, "pointercancel"), undefined);
  await pc.onkeydown({key: "ArrowDown", preventDefault() {}});
  assert.deepEqual(actions.pop(), {Action: "placeInput", ID: 7, Place: {X: 1000, Y: 10, Width: 1000}});
});
