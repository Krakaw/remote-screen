"use strict";

function desktopPlatform({userAgentData, platform = "", userAgent = "", maxTouchPoints = 0}) {
  const name = userAgentData?.platform || platform || userAgent;
  // Some tablets identify as desktop Macs, and Android often reports Linux.
  if (userAgentData?.mobile || /Android|iPhone|iPad|iPod|CrOS/i.test(userAgent)) return null;
  if (/Mac/i.test(name)) return maxTouchPoints > 1 ? null : "darwin";
  if (/Win/i.test(name)) return "windows";
  if (/Linux/i.test(name) && !/aarch64|arm/i.test(platform)) return "linux";
  return null;
}

async function setupDownloads() {
  const downloads = document.querySelector("#downloads");
  const dialog = document.querySelector("#downloadDialog");
  const direct = document.querySelector("#downloadApp");
  const choose = document.querySelector("#chooseOS");
  const labels = {darwin:"macOS", windows:"Windows", linux:"Linux"};
  const detected = desktopPlatform(navigator);
  choose.onclick = () => dialog.showModal();
  document.querySelector("#closeDownloads").onclick = () => dialog.close();
  const response = await fetch("/downloads/", {signal:AbortSignal.timeout(5000)});
  if (!response.ok) return;
  const builds = await response.json();
  let available = 0;
  for (const link of dialog.querySelectorAll("a[data-os]")) {
    const os = link.dataset.os;
    if (!builds[os]) continue;
    link.href = "/downloads/" + encodeURIComponent(builds[os]);
    link.download = builds[os];
    link.hidden = false;
    available++;
    if (os === detected) {
      direct.href = link.href;
      direct.download = link.download;
      direct.title = "Download Remote Screen for " + labels[os];
      direct.hidden = false;
      document.querySelector("#osLabel").textContent = labels[os];
      choose.setAttribute("aria-label", "Choose another operating system");
      choose.title = "Other operating systems";
    }
  }
  if (available) downloads.hidden = false;
}

if (typeof module !== "undefined") module.exports = {desktopPlatform};
