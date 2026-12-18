"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {desktopPlatform} = require("../web/downloads.js");

test("download selection uses the visitor's OS and allows a manual fallback", () => {
  for (const [client, expected] of [
    [{platform:"Win32"}, "windows"],
    [{platform:"MacIntel"}, "darwin"],
    [{platform:"Linux x86_64"}, "linux"],
    [{userAgentData:{platform:"Windows"},platform:"Linux x86_64"}, "windows"],
    [{userAgent:"Mozilla/5.0 (Macintosh; Intel Mac OS X)"}, "darwin"],
    [{platform:"MacIntel",maxTouchPoints:5}, null],
    [{platform:"Linux aarch64"}, null],
    [{platform:"Linux x86_64",userAgent:"Mozilla/5.0 (X11; CrOS x86_64)"}, null],
    [{userAgent:"Mozilla/5.0 (Linux; Android 13)"}, null],
    [{userAgentData:{platform:"Android",mobile:true}}, null],
    [{}, null],
  ]) assert.equal(desktopPlatform(client), expected);
});
