# Native viewer validation

This is a preview. The browser remains the recommended default. See [installation and controls](../VIEWER.md) and the [implementation plan](native-viewer-plan.md).

## What runs

| Target | Implementation | Checks performed |
| --- | --- | --- |
| macOS 13 or later | AppKit, VideoToolbox, Metal, Core Animation | Apple silicon live test-pattern window, hardware and software decoding, pointer, diagnostic panel, video and lossless regions. Universal binary includes Intel. |
| Linux x64 | GStreamer and SDL2 | Debian 12 x64 under emulation, software H.264 and SDL dummy display. Connected to a Linux test-pattern host, decoded 1280 × 720 frames and tiles, then reconnected in windowed mode. |
| Windows x64 | GStreamer and SDL2, preferring D3D11 | Cross-built and statically checked. No Windows runtime test. |

Windows and Linux use the shared GStreamer alternative described in the plan. System-memory BGRA upload costs more bandwidth than direct GPU texture sharing. The shared renderer and decoder were also exercised together in a visible macOS test window using the `sdlviewer gstviewer` build tags.

## Stability

An earlier headless build ran the Mac host’s 1280 × 720 test pattern for 30 minutes with hardware decoding. It decoded 104,380 frames, counted 1,367 drops and released the display at shutdown. Across 1,800 one-second samples, the median submission rate was 60 fps. The decoded queue held two frames at the median and four at the largest sample, with a hard limit of eight. The median sampled decode time was 1.4 ms and the 95th percentile was 6.4 ms. Sampled receive-to-submit times were 32.8 ms and 36.2 ms respectively. Spot checks of resident memory were around 20–33 MB. This was a synthetic pattern with moving and static tiles. It does not establish long-term performance of the window or a real desktop.

The packaged Mac app also completed the shorter loopback test below in both playback modes with hardware and software VideoToolbox decoding. The host released the slot on each disconnect.

## Local playback trials

Three 60-second samples for each mode and size used a repeating four-second, 60 fps H.264 clip on a Mac. A test host relayed loopback UDP through a deterministic queue with 5–35 ms of requested forward delay, a 50 Mbps serialization limit and 8 ms reverse delay. The two resolutions used approximately 10 and 14 Mbps. Each trial ran headless Chrome and the native headless receiver concurrently, with a three-second warmup.

Each entry is the median of the three runs for that metric. Gaps count intervals above the indicated threshold. Delay columns give the median and 95th percentile in milliseconds from receipt of the final packet. Chrome used video frame callbacks and expected display times. Native used frame selection at approximately 3 ms polling intervals, **without rendering**. These endpoints differ. Neither includes capture, encoding or network transit.

| Size | Mode | Chrome callbacks | >25 ms | >45 ms | Chrome delay p50 / p95 | Native selections | >25 ms | >45 ms | Native delay p50 / p95 |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1920 × 1080 | Auto | 3139 | 443 | 15 | 71 / 95 | 3531 | 193 | 21 | 52.9 / 78.6 |
| 1920 × 1080 | Desktop | 3030 | 549 | 14 | 29 / 59 | 3563 | 196 | 11 | 19.2 / 34.0 |
| 1920 × 1080 | Smooth video | 2690 | 718 | 116 | 73 / 119 | 3346 | 361 | 77 | 11.6 / 77.9 |
| 2560 × 1600 | Auto | 2913 | 589 | 59 | 56 / 99 | 3480 | 366 | 49 | 12.3 / 79.6 |
| 2560 × 1600 | Desktop | 2842 | 558 | 36 | 71 / 198 | 3437 | 417 | 67 | 7.4 / 32.5 |
| 2560 × 1600 | Smooth video | 2877 | 659 | 47 | 45 / 93 | 3509 | 285 | 40 | 31.3 / 77.1 |

The results varied substantially with load. Builds and a separate endurance test shared this machine, especially during the third run. Late frames can have very little buffer time left. A low receive-to-submit value on a busy machine can therefore coincide with many gaps. These measurements cannot establish a visible improvement over Chrome or predict a particular Wi-Fi connection.

A separate check of the packaged Mac binary used the 1080p clip and simulated jitter in Smooth video mode. The headless receiver selected 3,499 frames in 60 seconds after warmup, with 279 gaps over 25 ms and 35 over 45 ms. Receive-to-submit was 26.1 ms at the median and 77.4 ms at the 95th percentile. No Chrome peer ran in that check.

## Repeatable checks

```sh
go test -race ./...
go vet ./...
GOOS=linux GOARCH=amd64 go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
node --test tests/stream.test.js
go test ./internal/viewer -run '^$' -fuzz '^FuzzRTP$' -fuzztime 5s
go test ./internal/viewer -run '^$' -fuzz '^FuzzDetail$' -fuzztime 5s
```

The Go tests use a TLS host with browser-style peers and the native transport, including rejected pairing, certificate substitution, disconnect, rotation and five successive native connections. Shared fixtures cover display geometry, pointer serials, playback thresholds and wire messages. Receiver tests check reordered and missing fragments, last-frame delivery, wrap, queue release, clear during transfer, resolution changes and exact PNG pixels.

To test both roles of a single binary, run this example on macOS or substitute the executable path on Windows or Linux. Python 3 starts a temporary loopback test host, connects in Desktop and Smooth video modes, and checks that each slot is released. Add `--software` to exercise the fallback decoder.

```sh
python3 scripts/test-viewer.py 'dist/Remote Screen.app/Contents/MacOS/remote-screen'
```

For a manual check, start a host with `-test-pattern` and run the viewer with `viewer -stats`. Look for the moving line and arrow, watch the lossless count, then disconnect. Verify that the entry disappears from the host dashboard. Repeat with `-software`. The [headless example](../VIEWER.md#troubleshooting) produces receive-to-submit percentiles and gap counts.

## Remaining release checks

- Repeat trials on separate computers over wired LAN and real Wi-Fi, controlling load and comparing CPU, GPU and memory. Film a common time marker on both displays to measure end-to-end latency.
- Exercise real text beside video for 30 minutes, compare 1:1 pixels, verify full screen and test mixed-scale displays, sleep, GPU resets and host restarts.
- Check Windows hardware decoding, Linux X11 and Wayland, Intel Macs and clean-machine installation. Distribution signing and Apple notarization remain outstanding.
