"use strict";
const $ = selector => document.querySelector(selector);
const guide = $("#setupDialog");
$("#guide").onclick = () => guide.showModal();
$("#close").onclick = () => guide.close();

const setup = {
  darwin: "For extra displays, allow Screen & System Audio Recording on the Mac. For sharing the Mac’s mouse and keyboard with a PC, allow Accessibility. Check the host app or terminal in Privacy & Security and restart it if prompted.",
  windows: "Install the full 64-bit GStreamer runtime and Virtual Display Driver (MttVDD). In Virtual Driver Control, add one screen per viewer. In Windows Display settings, extend each screen and select its resolution. Keep the primary display physical.",
  linux: "Use a GNOME Wayland session with PipeWire and GStreamer, including H.264 plugins. Each viewer creates a temporary display."
};

function notice(message) {
  $("#notice").textContent = message;
  $("#notice").hidden = !message;
}
async function state() {
  const result = await fetch("/mode", {signal: AbortSignal.timeout(5000)});
  if (!result.ok) throw new Error("Host unavailable");
  return result.json();
}
async function start() {
  const info = await state();
  const host = !!info.Code;
  // Downloads are optional and must never delay pairing.
  setupDownloads().catch(() => {});
  $("#setup").textContent = setup[info.Platform];
  if (info.Demo) notice("Test pattern only. No desktop will be created or captured.");
  else if (host ? !info.Fingerprint : location.protocol !== "https:") notice("Unencrypted pairing. Use only on a trusted network.");
  if (host) dashboard(info);
  else viewer(info);
}

function dashboard(info) {
  document.title = (info.Name || "Host") + " · Remote Screen";
  $("#host").hidden = false;
  const urls = $("#urls");
  for (const url of info.URLs) urls.add(new Option(url, url));
  $("#security").hidden = !info.Fingerprint;
  $("#fingerprint").textContent = info.Fingerprint;
  $("#platform").textContent = info.Demo ? "" : setup[info.Platform];
  let code = info.Code;
  // Fragment keeps the code out of server logs and the Referer header.
  const link = () => urls.value + "/#" + code;
  $("#copyURL").onclick = async () => {
    try {
      await navigator.clipboard.writeText(link());
      $("#copyURL").textContent = "✓";
      setTimeout(() => $("#copyURL").innerHTML = '<svg><use href="#copy"/></svg>', 1500);
    } catch { window.prompt("Copy viewer address", link()); }
  };
  $("#rotate").onclick = () => control("rotate");
  function renderInput(s, active) {
    const row = $("#inputRow").content.firstElementChild.cloneNode(true);
    const approve = row.querySelector(".approve"), stop = row.querySelector(".stop");
    const status = row.querySelector("strong"), details = row.querySelector("p"), check = row.querySelector("output");
    $("#inputs").append(row);
    approve.hidden = !s.Pending;
    stop.hidden = !s.ID;
    check.hidden = !s.Pending;
    check.value = s.Pending ? s.Check : "";
    stop.textContent = s.Pending ? "Decline" : s.Paired ? "Unpair PC" : "Stop sharing";
    approve.textContent = s.Remember ? "Numbers match · Pair" : "Numbers match · Allow";
    stop.onclick = () => control("stopInput", s.ID);
    approve.onclick = () => control("approveInput", s.ID);
    if (!s.ID) {
      status.textContent = s.Error ? "Sharing stopped" : "Use your Mac’s controls on a Windows or Linux PC";
      details.textContent = s.Error || "Choose Share mouse and keyboard in the desktop viewer on that PC. Approve the request here.";
      return;
    }
    const peer = s.Name ? s.Name + " · " + s.IP : s.IP;
    const position = s.Arranged ? "Arranged" : {right:"Right",left:"Left",above:"Above",below:"Below",shortcut:"Shortcut only"}[s.Side];
    if (s.Pending) {
      status.textContent = "Share with " + peer + "? · " + position;
      details.textContent = s.Remember ?
        "Compare this number on the PC. This viewer will reconnect automatically until either side unpairs. It receives your clicks and keystrokes when you switch." :
        "Check this number on the PC. When you switch, your clicks and keystrokes will go to that computer.";
    } else if (s.Offline) {
      status.textContent = "Paired with " + peer + " · " + position;
      details.textContent = s.Error || "Waiting for the paired PC. It can reconnect without another code.";
    } else {
      status.textContent = (s.Ready ? (s.Remote ? "Controlling the PC" : active ? "Controlling " + (active.Name || active.IP) : "Controlling the Mac") : "Waiting for permissions") +
        " · " + peer + " · " + position;
      details.textContent = s.Error || (s.Ready ?
        "Press Ctrl + Option + Space on the Mac to switch." + (s.Relative ? " Use this shortcut to return from the PC." : "") :
        "Allow remote interaction on the PC and Accessibility on the Mac if prompted.");
    }
  }
  // Boxes use the Mac's desktop coordinates. The host decides where a dropped
  // PC settles, so the page never has to agree with it on the geometry.
  const desk = $("#desk"), tiles = new Map();
  let area, held = 0;
  function draw({node, box}) {
    node.style.left = (box.X - area.X) / area.Width * 100 + "%";
    node.style.top = (box.Y - area.Y) / area.Height * 100 + "%";
    node.style.width = box.Width / area.Width * 100 + "%";
    node.style.height = box.Height / area.Height * 100 + "%";
  }
  function move(tile, box) {
    tile.box = box;
    draw(tile);
  }
  async function drop(tile, id) {
    const {X, Y, Width} = tile.box;
    await control("placeInput", id, {X: Math.round(X), Y: Math.round(Y), Width: Math.round(Width)});
  }
  function movable(tile, id) {
    const node = tile.node, corner = document.createElement("i");
    node.append(corner);
    node.classList.add("movable");
    node.tabIndex = 0;
    node.setAttribute("role", "button");
    node.onpointerdown = e => {
      if (e.button || node.onpointermove) return;
      const from = tile.box, resize = e.target === corner;
      const scale = area.Width / desk.clientWidth;
      held++;
      node.setPointerCapture(e.pointerId);
      node.classList.add("held");
      let moved = false;
      node.onpointermove = now => {
        const x = (now.clientX - e.clientX) * scale, y = (now.clientY - e.clientY) * scale;
        moved ||= !!(x || y);
        const Width = Math.max(from.Width / 8, 64, from.Width + x);
        move(tile, resize ? {...from, Width, Height: from.Height * Width / from.Width} :
          {...from, X: from.X + x, Y: from.Y + y});
      };
      node.onpointerup = node.onpointercancel = async end => {
        node.onpointermove = node.onpointerup = node.onpointercancel = null;
        node.classList.remove("held");
        if (end.type === "pointercancel") move(tile, from);
        else if (moved) await drop(tile, id);
        held--;
        await refresh();
      };
    };
    node.onkeydown = async e => {
      const by = e.shiftKey ? 100 : 10;
      const step = {ArrowLeft: [-by, 0], ArrowRight: [by, 0], ArrowUp: [0, -by], ArrowDown: [0, by]}[e.key];
      if (!step || node.onpointermove) return;
      e.preventDefault();
      held++;
      move(tile, {...tile.box, X: tile.box.X + step[0], Y: tile.box.Y + step[1]});
      await drop(tile, id);
      held--;
      await refresh();
    };
  }
  function renderDesk(data) {
    const pcs = data.Inputs.filter(s => s.Place && s.Place.Max.X > s.Place.Min.X);
    $("#layout").hidden = !pcs.length;
    if (held || !pcs.length) return;
    const box = ({Min, Max}) => ({X: Min.X, Y: Min.Y, Width: Max.X - Min.X, Height: Max.Y - Min.Y});
    const screens = new Map(data.Screens.map((b, i) => ["mac" + i, {name: "Mac", box: box(b)}]));
    // An unpaired PC has nowhere to save a place, so it gets a fixed tile.
    for (const s of pcs) screens.set((s.Paired ? "pc" : "guest") + s.ID, {name: s.Name || s.IP, box: box(s.Place), pc: s});
    // Leave room to drop a PC on any side.
    const all = [...screens.values()].map(s => s.box);
    const room = Math.max(...pcs.map(s => Math.max(box(s.Place).Width, box(s.Place).Height))) / 2;
    const X = Math.min(...all.map(b => b.X)) - room, Y = Math.min(...all.map(b => b.Y)) - room;
    area = {X, Y, Width: Math.max(...all.map(b => b.X + b.Width)) + room - X, Height: Math.max(...all.map(b => b.Y + b.Height)) + room - Y};
    desk.style.aspectRatio = area.Width / area.Height;
    desk.style.width = 380 * area.Width / area.Height + "px";
    for (const [key, tile] of tiles) {
      if (screens.has(key)) continue;
      tile.node.remove();
      tiles.delete(key);
    }
    for (const [key, {name, box, pc}] of screens) {
      let tile = tiles.get(key);
      if (!tile) {
        tile = {node: document.createElement("div"), label: document.createElement("span")};
        tile.node.className = pc ? "screen pc" : "screen";
        tile.node.append(tile.label);
        if (pc?.Paired) movable(tile, pc.ID);
        tiles.set(key, tile);
        desk.append(tile.node);
      }
      tile.label.textContent = name;
      tile.node.title = pc ? name + (pc.Offline ? " (offline)" : "") : name;
      if (pc?.Paired) tile.node.setAttribute("aria-label", "Move " + name + ". Drag it or use the arrow keys.");
      tile.node.classList.toggle("offline", !!pc?.Offline);
      move(tile, box);
    }
  }
  let previous, previousInputs, revision = 0;
  function render(data) {
    $("#online").textContent = "Host online";
    $("#online").classList.remove("off");
    code = data.Code;
    $("#code").value = data.Code.slice(0, 4) + " " + data.Code.slice(4);
    $("#inputSharing").hidden = !data.InputSharing;
    $("#rotate").title = data.Inputs.some(s => !s.Paired) ? "Generate a new code and stop input sharing" : "Generate a new code";
    // Rebuild only on a change, so polling never replaces a button mid-click.
    const inputs = JSON.stringify([data.Inputs, data.InputError]);
    if (previousInputs !== inputs) {
      previousInputs = inputs;
      $("#inputs").replaceChildren();
      const active = data.Inputs.find(s => s.Remote);
      for (const s of data.Inputs) renderInput(s, active);
      if (!data.Inputs.length || data.InputError) renderInput({Error: data.InputError});
    }
    renderDesk(data);
    const current = JSON.stringify(data.Displays);
    if (previous === current) return;
    previous = current;
    $("#count").textContent = data.Displays.length;
    $("#empty").hidden = !!data.Displays.length;
    $("#displays").replaceChildren();
    for (const display of data.Displays) {
      const row = $("#row").content.firstElementChild.cloneNode(true);
      row.querySelector("strong").textContent = "Display " + display.Slot + (display.Name ? " · " + display.Name : "");
      const size = display.Live ? display.Width + " × " + display.Height : "Starting…";
      row.querySelector("p").textContent = display.IP + " · " + size +
        (display.Live ? " · " + display.Encoder + " · " + (display.TargetKbps/1000).toFixed(1) + " Mbps target" : "");
      row.querySelector("button").onclick = () => control("disconnect", display.ID);
      $("#displays").append(row);
    }
  }
  function offline() {
    $("#inputSharing").hidden = true;
    $("#online").textContent = "Host offline";
    $("#online").classList.add("off");
    $("#code").value = "—";
    previous = previousInputs = undefined;
    $("#displays").replaceChildren();
    $("#count").textContent = "0";
    $("#empty").hidden = true;
  }
  async function refresh() {
    const ticket = ++revision;
    try {
      const data = await state();
      if (revision === ticket) render(data);
    } catch { if (revision === ticket) offline(); }
  }
  async function control(Action, ID, Place) {
    try {
      const response = await fetch("/control", {
        method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify({Action, ID, Place})
      });
      if (Action === "rotate") {
        $("#rotationError").hidden = response.status !== 500;
        if (response.status === 500) return;
      }
      if (Place) {
        notice(response.status === 500 ? "Couldn’t save the arrangement. Check file permissions and try again." : "");
        return;
      }
      if (!response.ok && response.status !== 409) throw new Error();
      await refresh();
    } catch { offline(); }
  }
  render(info);
  // The app's Arrange screens button opens this page.
  if (!$("#layout").hidden) $("#inputSharing").scrollIntoView();
  async function poll() {
    await refresh();
    setTimeout(poll, 1400);
  }
  setTimeout(poll, 1400);
}

function viewer(info) {
  $("#viewer").hidden = false;
  if (info.InputSharing && ["linux", "windows"].includes(desktopPlatform(navigator))) $("#pcInput").hidden = false;
  const pin = $("#pin"), size = $("#size"), connect = $("#connect");
  const live = $("#live"), video = $("video"), pointer = $("#pointer");
  let socket, peer, hideTimer, wake, connectionTimer, statsTimer;
  const playback = $("#playback"), detail = $("#detail");
  const regions = new RegionLayer($("#regions"));
  const supportsRegions = !!regions.ctx && typeof createImageBitmap === "function";
  let policy = new PlaybackPolicy();
  try {
    const pref = localStorage.getItem("playback");
    if (["video", "desktop", "auto"].includes(pref)) playback.value = pref;
  } catch {}
  function diagnostics(show) {
    $("#diagnostics").hidden = !show;
    $("#showStats").setAttribute("aria-expanded", String(show));
    $("#showStats").blur();
    controls();
  }
  $("#showStats").onclick = () => diagnostics($("#diagnostics").hidden);
  $("#hideStats").onclick = () => diagnostics(false);
  function metrics(r, sample, rtt, receiveDelay) {
    const ms = n => Number.isFinite(n) && n >= 0 ? Math.round(n) + " ms" : "—";
    $("#modeValue").textContent = (playback.value === "auto" ? "Auto · " : "") + (useVideo() ? "Video" : "Desktop");
    $("#resValue").textContent = video.videoWidth + " × " + video.videoHeight;
    $("#fpsValue").textContent = sample.fps + " fps";
    $("#rateValue").textContent = sample.rate.toFixed(2) + " Mbps";
    $("#rttValue").textContent = ms(rtt);
    $("#jitterValue").textContent = ms(r.jitter*1000);
    $("#bufferValue").textContent = ms(sample.buffer);
    $("#delayValue").textContent = ms(receiveDelay);
    $("#lossValue").textContent = Number.isFinite(sample.loss) ? sample.loss.toFixed(2) + "%" : "—";
    $("#dropsValue").textContent = r.framesDropped ?? "—";
    $("#tilesValue").textContent = regions.total ? regions.visible.size + " / " + regions.total : "—";
  }
  let detailVersion = 0, lastDetailFrame;
  function clearDetail() {
    detailVersion++;
    lastDetailFrame = undefined;
    detail.hidden = true;
    detail.removeAttribute("src");
  }
  function receiveDetail(pc, channel) {
    channel.binaryType = "arraybuffer";
    let remaining = 0, chunks = [], tiled = false;
    channel.onmessage = async ({data}) => {
      if (peer !== pc) return;
      if (typeof data === "string" && data.startsWith("tile ")) tiled = true;
      if (tiled) {
        if (typeof data === "string") regions.header(data);
        else await regions.chunk(data);
        return;
      }
      if (typeof data === "string") {
        clearDetail();
        chunks = [];
        const size = Number(data);
        remaining = Number.isInteger(size) && size > 0 && size <= 4194304 ? size : 0;
        return;
      }
      if (!remaining || !data.byteLength || data.byteLength > remaining) return;
      chunks.push(data);
      remaining -= data.byteLength;
      if (remaining) return;
      const version = detailVersion;
      const url = URL.createObjectURL(new Blob(chunks, {type:"image/png"}));
      chunks = [];
      detail.src = url;
      try {
        await detail.decode();
        if (peer === pc && version === detailVersion) detail.hidden = false;
      } catch { /* Motion can cancel an in-progress decode. */ }
      finally { URL.revokeObjectURL(url); }
    };
    channel.onclose = () => { if (peer === pc) { clearDetail(); regions.clear(); } };
  }
  function useVideo() {
    return playback.value === "video" || (playback.value === "auto" && policy.video);
  }
  function tune(receiver) {
    const ms = useVideo() ? 75 : 30;
    try {
      if ("jitterBufferTarget" in receiver) receiver.jitterBufferTarget = ms;
      else if ("playoutDelayHint" in receiver) receiver.playoutDelayHint = ms/1000;
    } catch { /* Browser also receives the negotiated RTP delay hint. */ }
  }
  function applyPlayback() {
    if (socket?.readyState === WebSocket.OPEN && peer?.localDescription) socket.send(useVideo() ? "video" : "desktop");
    peer?.getReceivers().forEach(tune);
  }
  playback.onchange = () => {
    try { localStorage.setItem("playback",playback.value); } catch {}
    applyPlayback();
    playback.blur();
    controls();
  };
  $("#resolution").hidden = info.Platform === "windows" && !info.Demo;
  const match = screen.width + " × " + screen.height;
  if (Array.from(size.options).some(o => o.value === match)) size.value = match;
  const physical = Math.round(screen.width * devicePixelRatio) + " × " + Math.round(screen.height * devicePixelRatio);
  if (info.Platform === "darwin" && !info.Demo && devicePixelRatio >= 2 &&
      screen.width >= 1280 && Array.from(size.options).some(o => o.value === physical)) {
    size.value = physical;
    $("#retina").checked = true;
  }
  size.onchange = () => {
    const width = Number(size.value.split(" × ")[0]);
    $("#retinaRow").hidden = info.Platform !== "darwin" || info.Demo || width < 2560;
  };
  size.onchange();
  pin.oninput = () => {
    const digits = pin.value.replace(/\D/g, "").slice(0, 8);
    pin.value = digits.replace(/^(\d{4})(\d)/, "$1 $2");
  };
  // Each viewer origin has its own code. A fresh pairing link takes priority.
  const forget = $("#forget");
  let savedCode = "";
  try { savedCode = localStorage.getItem("pairingCode") || ""; } catch {}
  if (!/^\d{8}$/.test(savedCode)) savedCode = "";
  const linkedCode = location.hash.slice(1);
  pin.value = /^\d{8}$/.test(linkedCode) ? linkedCode : savedCode;
  pin.oninput();
  forget.hidden = !savedCode;
  function remember(code) {
    savedCode = code;
    forget.hidden = !code;
    try {
      if (code) localStorage.setItem("pairingCode", code);
      else localStorage.removeItem("pairingCode");
    } catch { /* The current tab still retains the code without storage. */ }
    if (location.hash) history.replaceState(null, "", location.pathname + location.search);
  }
  forget.onclick = () => {
    remember("");
    pin.value = "";
    $("#feedback").hidden = true;
    pin.focus();
  };
  (pin.value ? connect : pin).focus();

  async function stayAwake() {
    if (live.hidden || document.hidden || wake || !navigator.wakeLock) return;
    try {
      const lock = await navigator.wakeLock.request("screen");
      if (live.hidden) return lock.release();
      wake = lock;
      lock.onrelease = () => { if (wake === lock) wake = null; };
    } catch { /* Screen wake lock is optional. */ }
  }
  document.addEventListener("visibilitychange", stayAwake);
  function controls() {
    live.classList.remove("quiet");
    clearTimeout(hideTimer);
    hideTimer = setTimeout(() => live.classList.add("quiet"), 2500);
  }
  live.onpointermove = live.onpointerdown = controls;
  function end(message) {
    const old = socket;
    socket = null;
    old?.close();
    clearTimeout(connectionTimer);
    clearTimeout(hideTimer);
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    wake?.release();
    wake = null;
    live.hidden = true;
    clearDetail();
    regions.clear();
    policy = new PlaybackPolicy();
    $("#diagnostics").hidden = true;
    $("#showStats").setAttribute("aria-expanded","false");
    for (const row of document.querySelectorAll("#diagnostics dd")) row.textContent = "—";
    clearInterval(statsTimer);
    window.onresize = null;
    peer?.close();
    peer = null;
    video.onplaying = null;
    video.srcObject = null;
    pointer.setAttribute("hidden", "");
    connect.disabled = pin.disabled = size.disabled = forget.disabled = false;
    connect.innerHTML = 'Connect display <span aria-hidden="true">→</span>';
    $("#feedback").hidden = !message;
    $("#feedback").textContent = message;
    if (pin.value.replace(" ", "") === savedCode) connect.focus();
    else {
      pin.focus();
      pin.select();
    }
  }

  async function fullscreen() {
    try {
      if (document.fullscreenElement) await document.exitFullscreen();
      else await live.requestFullscreen();
      $("#fullscreen").blur();
      controls();
    } catch { $("#stats").textContent = "Use browser full screen"; }
  }
  $("#fullscreen").onclick = fullscreen;
  document.onfullscreenchange = () => {
    $("#fullscreen span").textContent = document.fullscreenElement ? "Exit full screen" : "Full screen";
  };
  document.onkeydown = e => {
    if (live.hidden || e.repeat || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key.toLowerCase() === "f") fullscreen();
    if (e.key.toLowerCase() === "d") diagnostics($("#diagnostics").hidden);
  };
  $("#leave").onclick = () => end("");
  window.addEventListener("pagehide", () => { if (socket) end(""); });

  $("form").onsubmit = event => {
    event.preventDefault();
    if (socket) return;
    const [Width, Height] = size.value.split(" × ").map(Number);
    const Code = pin.value.replace(" ", "");
    $("#feedback").hidden = true;
    connect.disabled = pin.disabled = size.disabled = forget.disabled = true;
    connect.textContent = "Connecting…";
    const ws = new WebSocket((location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/stream");
    socket = ws;
    connectionTimer = setTimeout(() => end("Connection timed out. Check the host."), 35000);
    const Retina = !$("#retinaRow").hidden && $("#retina").checked;
    // Pages cannot read the hostname, so the host lists the kind of browser.
    const Name = ({darwin: "Mac", windows: "Windows", linux: "Linux"}[desktopPlatform(navigator)] || "Mobile") + "-browser";
    ws.onopen = () => ws.send(JSON.stringify({Code, Width, Height, Retina, Regions:supportsRegions, Name}));
    ws.onclose = () => { if (socket === ws) end("Connection closed. Check the host and try again."); };
    if (!window.RTCPeerConnection) return end("This browser does not support WebRTC.");
    ws.onmessage = async ({data}) => {
      if (socket !== ws) return;
      const offer = JSON.parse(data);
      if (offer.error) {
        if (offer.invalidCode && Code === savedCode) remember("");
        return end(offer.error);
      }
      if (offer.type !== "offer" || peer) return;
      // The host only sends an offer after accepting the pairing code.
      remember(Code);
      try {
        const pc = new RTCPeerConnection({iceServers:[]});
        peer = pc;
        pc.onconnectionstatechange = () => {
          if (peer === pc && pc.connectionState === "failed") end("WebRTC failed. Allow UDP ports 8485–8500 on the host.");
        };
        let lastSerial, x = -1, y = -1;
        function position() {
          if (peer !== pc || !video.videoWidth || live.hidden) return;
          const hidden = x < 0 || y < 0 || x >= video.videoWidth || y >= video.videoHeight;
          pointer.toggleAttribute("hidden", hidden);
          if (hidden) return;
          const w = video.clientWidth, h = video.clientHeight;
          const scale = Math.min(w/video.videoWidth, h/video.videoHeight);
          const left = (w - video.videoWidth*scale)/2 + x*scale;
          const top = (h - video.videoHeight*scale)/2 + y*scale;
          pointer.style.transform = `translate3d(${left}px,${top}px,0)`;
        }
        window.onresize = position;
        pc.ondatachannel = ({channel}) => {
          if (channel.label === "detail") return receiveDetail(pc, channel);
          if (channel.label !== "pointer") return;
          channel.binaryType = "arraybuffer";
          channel.onmessage = event => {
            if (peer !== pc || event.data.byteLength !== 8) return;
            const buf = new DataView(event.data), serial = buf.getUint32(0);
            if (lastSerial !== undefined && ((serial - lastSerial)|0) <= 0) return;
            lastSerial = serial;
            x = buf.getInt16(4);
            y = buf.getInt16(6);
            position();
          };
        };
        pc.ontrack = ({track, receiver}) => {
          if (peer !== pc || track.kind !== "video") return;
          tune(receiver);
          video.onplaying = () => {
            if (peer !== pc || !live.hidden) return;
            clearTimeout(connectionTimer);
            const dimensions = video.videoWidth + " × " + video.videoHeight;
            $("#stats").textContent = dimensions;
            live.hidden = false;
            position();
            stayAwake();
            controls();
            if (supportsRegions) regions.size(video.videoWidth, video.videoHeight);
            let prev, presented, lastCount, receiveDelay, lastFrame, polling = false;
            const frame = (now, meta) => {
              if (peer !== pc) return;
              presented = meta.presentedFrames;
              lastFrame = now;
              receiveDelay = meta.expectedDisplayTime - meta.receiveTime;
              // The ordered detail channel clears on motion. If it stalls,
              // fall back to live video on consecutive frames, while allowing
              // isolated decoder refreshes to leave the still in place.
              if (detail.hasAttribute("src")) {
                if (now - lastDetailFrame < 500) clearDetail();
                else lastDetailFrame = now;
              }
              video.requestVideoFrameCallback(frame);
            };
            video.requestVideoFrameCallback?.(frame);
            statsTimer = setInterval(async () => {
              if (peer !== pc || polling) return;
              polling = true;
              const stats = await pc.getStats().catch(() => null);
              polling = false;
              if (peer !== pc || !stats) return;
              const {inbound:r, rtt} = videoStats(stats);
              if (!r) return;
              const count = presented ?? r.framesDecoded;
              if (prev && r.timestamp > prev.timestamp) {
                const sample = intervalStats(r, prev, count, lastCount);
                const before = useVideo();
                policy.sample(sample.dt, sample.frames, sample.bytes);
                if (before !== useVideo()) applyPlayback();
                const lossless = !detail.hidden || (regions.total && regions.total === regions.visible.size);
                $("#stats").textContent = dimensions + (lossless ? " · Lossless still" :
                  " · " + sample.fps + " fps · " + sample.rate.toFixed(1) + " Mbps");
                metrics(r, sample, rtt, performance.now()-lastFrame < 1000 ? receiveDelay : NaN);
              }
              prev = r;
              lastCount = count;
            }, 500);
          };
          video.srcObject = new MediaStream([track]);
          video.play().catch(() => {if (peer === pc) end("Allow video playback in your browser.");});
        };
        await pc.setRemoteDescription(offer);
        const answer = await pc.createAnswer();
        await pc.setLocalDescription(answer);
        // The host is ICE Lite. This browser checks the host candidates
        // directly. No external STUN or TURN service is needed.
        if (socket === ws) {
          ws.send(JSON.stringify(answer));
          if (useVideo()) ws.send("video");
        }
      } catch (err) {
        console.error(err);
        if (socket === ws) end("Negotiation failed. Use a browser with WebRTC and H.264 support.");
      }
    };
  };
}
start().catch(() => notice("Cannot reach the host. Check the address and reload."));
