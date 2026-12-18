# Native viewer implementation plan

The [viewer preview](../VIEWER.md) now ships in the same executable as the host, superseding the original separate-package proposal. It implements this plan using the shared GStreamer option on Windows and Linux. See [validation results and remaining checks](native-viewer-validation.md).

Build a receive-only desktop app that pairs with the existing Remote Screen host. Keep Chrome available as the installation-free viewer and the performance baseline. The first native release should make text easy to read next to playing video, keep the pointer responsive, and provide evidence of where frames wait on Wi-Fi.

## Architecture

Use a shared Go receiver with Pion WebRTC and Gorilla WebSocket, both already in [go.mod](../go.mod). Give each operating system a small adapter that owns the window, hardware decoder, GPU surfaces and compositor. Build a macOS prototype first so the current Mac test setup can measure it. Start Windows and Linux bring-up with the same sample stream before committing to the adapter interface.

| Proposed component | Responsibility |
| --- | --- |
| `internal/desktop` | App startup, server address, pairing, display selection, full screen, playback controls, diagnostics and disconnect. One connection per window. |
| `internal/protocol` | Extract the display modes, pairing structure, playback commands and overlay messages from the root `main` package. Keep the existing JSON names. Store example messages as test fixtures for Go and JavaScript. |
| `internal/viewer` | Session lifecycle, WebRTC negotiation, RTCP feedback, H.264 assembly, presentation deadlines, pointer state, overlay versions and metrics. Support a headless test receiver. |
| `internal/viewer/platform` | Per-OS implementations behind Go build tags. Accept encoded access units, presentation times, texture updates and pointer coordinates. Report decoder selection, completion and presentation events. |

Keep native surface handles on the platform side. Copy compressed input into a bounded native buffer when an asynchronous decoder needs to retain it. Release buffers on completion or cancellation. Keep callbacks off the UI thread and route window operations through the platform event loop. Tag callbacks with a session ID so a disconnected viewer cannot draw into a new session.

| Platform | First implementation to validate | Fallback and risk |
| --- | --- | --- |
| macOS | AppKit, VideoToolbox H.264 decoding and Metal. Convert Annex B units to length-prefixed samples and recreate the format description on SPS/PPS changes. Import decoded pixel buffers into Metal. | Allow software decoding when supported. Check Retina scale, color range and display changes on Intel and Apple silicon. |
| Windows | Win32, Media Foundation H.264 decoding and a D3D11 swap chain. Try decoder and renderer on the same GPU. | Test software decode with texture upload. Recreate resources after device loss or a GPU switch. |
| Linux | GTK with GStreamer feeding a GL compositor. Feed complete timestamped H.264 access units through `appsrc`. Try hardware decode and GPU texture sharing. | Use software decoding and an explicitly measured upload path where GPU sharing fails. Test Wayland and X11 viewers independently of host support. |

The main cost is maintaining three video adapters. A common GStreamer decoder across all platforms is the first alternative if platform work dominates the prototype. Compare runtime size, packaging, frame copies and overlay alignment on the same machines. A native libwebrtc client is a second option if Pion plus a custom playout queue cannot match Chrome's loss recovery. It adds a separate WebRTC build and integration path. Keep the transport decision reversible by testing both receiver and renderer with prerecorded input.

## Pairing and compatibility

1. Accept the dashboard's viewer URL or a manually entered host address. Parse an optional eight-digit fragment locally, preserving leading zeros. Keep the code in memory only. Avoid logging URLs with fragments, SDP, desktop images or credentials.
2. Validate HTTPS with the system trust store. For the generated certificate, show the SHA-256 leaf fingerprint for explicit comparison with the host dashboard before transmitting the code. Bind that approval to the host, port and exact certificate for the session, including the WebSocket connection. The default certificate changes at host restart. Require fresh approval on change. Reject redirects to other hosts and plaintext pairing in release builds.
3. Fetch the public `/mode` for platform and demo state. Reuse the supported resolutions and Mac 2× option from [web/app.js](../web/app.js). Windows chooses its own provisioned display size. Use the decoded frame dimensions when scaling all layers.
4. Open `wss://<host>/stream` with the exact matching HTTPS `Origin`. Send `Code`, `Width`, `Height` and `Retina` as JSON. Include `Regions` set to `true` once the tile compositor is ready. Follow [host.go](../host.go) and [rtc.go](../rtc.go) for limits and timeout handling. Surface pairing, slot and firewall errors with a retry button. Never loop on a rejected code.
5. Answer the host's SDP offer with a full ICE peer using IPv4 UDP, H.264 reception and data channels. The host uses ICE Lite and sends gathered candidates. Return one answer within its ten-second deadline. Preserve WebRTC fingerprint verification. Keep reading the WebSocket to handle ping and disconnect while media is flowing.
6. On window close, host disconnect, failure or sleep, cancel workers, close the peer and socket, clear all layers and release native resources. Confirm that the host slot is freed. Make reconnection explicit for the first release.

## Smooth video and sharp text

**One playout clock.** Unwrap the 90 kHz RTP timestamps onto a local monotonic clock. Group packets by timestamp, reorder by sequence number and use the marker bit to finish each complete access unit. Test that a final frame appears even if the next frame never comes. Bound reassembly by bytes, packet count and deadline. Handle fragmented and aggregated H.264 packets with Pion codecs. Use negotiated loss feedback and receiver reports so the host can pace packets and adapt bitrate. After unrecoverable loss, discard damaged dependencies, request a rate-limited keyframe and recover at a complete IDR.

**One latency budget.** Include reordering, decode and display scheduling in the same budget. Derive the effective desktop or video target from the browser's playback policy and negotiated playout delay. Prevent additional buffering in the platform pipeline. Decode references in order, then present the newest eligible surface at display refresh. Drop superseded decoded surfaces. On sustained overload, reset at a keyframe instead of letting queues grow. Rebase after sleep and long idle gaps.

**Playback modes.** Reuse the browser's Auto, Desktop and Smooth video behavior, including its thresholds and hold times. Test against the same timestamped activity traces. Keep manual choices sticky. Resolve Auto locally and send the effective `desktop` or `video` command after SDP negotiation and on changes. Older hosts close the socket on unknown commands. Let the host handle packet pacing.

**Compositing.** Apply one aspect-fit transform in physical pixels to the video, lossless regions and pointer. Support native pixel size and full screen. Composite the pointer last, independently of video deadlines. Decode the unordered `pointer` channel's eight-byte big-endian messages as an unsigned 32-bit serial and two signed 16-bit coordinates. Handle serial wrap, discard old positions and hide out-of-bounds coordinates.

**Lossless updates.** Start with the existing reliable `detail` channel from [detail.go](../detail.go). A decimal size starts a PNG, binary chunks supply its bytes, and zero clears the image. A new header cancels unfinished work. Enforce the 4 MiB full-image limit and inspect dimensions before allocating pixels. Decode away from video processing. Keep H.264 decoding active while the image is visible.

For region support, use the same ordered channel and save representative browser messages as fixtures.

- Parse the ASCII header `tile <index> <byteCount>` followed by binary PNG chunks of up to 12 KiB. A positive count starts a new transfer and cancels any incomplete one. A zero count clears only the indexed tile, including a pending decode. A clear for another tile can arrive between chunks without interrupting the current transfer. Limit each tile to 300 KiB. Preserve completed tiles elsewhere.
- Map the zero-based index to a row-major grid of 256 × 256 physical pixels. With `columns = ceil(width / 256)`, the origin is `(index % columns × 256, floor(index / columns) × 256)`. Clip the last row and column. Reject invalid indices, oversized transfers, excess bytes and images whose dimensions differ from the expected rectangle.
- Track decode versions by tile and session, invalidate changed areas immediately and discard stale completions. Preserve unrelated sharp text during motion and decoder refreshes. Clear overlays on resolution change, transport failure or invalid state. Bound decoded texture memory and pending jobs. Fall back to the underlying video when a tile is unavailable.
- At 2560 × 1600, tile 69 occupies the final 256 × 64 pixels at (2304, 1536). Test that `tile 69 0` cancels a late PNG there and leaves tile 68 visible. Test legacy hosts with full stills and hosts with video alone.

## Diagnostics and release criteria

Read local WebRTC statistics and presentation counters using the same units and sampling windows as the browser overlay for effective playback mode, received bitrate, jitter, packet loss, round-trip time, presented fps and dropped frames. Add decoder name, hardware status, queue depth, decode time, time from packet arrival to presentation and overlay coverage. Distinguish display submissions from measured presentation times. Show unavailable measurements explicitly. Validate end-to-end latency by filming a synchronized host marker and viewer display together. A round-trip measurement alone cannot establish capture-to-display delay.

| Milestone | Evidence required before proceeding |
| --- | --- |
| 1. Protocol and baseline | Extend [TestStreamLifecycle](../host_test.go) with native and browser peers sharing the same host. Check wrong fingerprints, invalid codes, rotation, host disconnect, slot reuse and shutdown. Capture Chrome baseline results before performance tuning. |
| 2. Headless receiver | Pair against `-test-pattern` and a recorded H.264 stream. Exercise missing, reordered and duplicate packets, sequence and timestamp wrap, lost IDRs, idle frames and cancellation. Run race tests and fuzz malformed packet and overlay inputs. |
| 3. Mac prototype | Verify full screen, crisp 2× text, accurate cursor alignment, hardware and fallback reporting, automatic and manual playback, and live diagnostics. Test scrolling text alongside a moving video and a region change while a PNG is decoding. |
| 4. Windows and Linux | Run the same fixtures on physical hardware and a software decode path for each OS. Test window resizing, mixed display scales, wake, GPU resets, OS-specific dependencies and reconnecting after a host restart. |
| 5. Release decision | Run a 30-minute mixed workload and repeated connect/disconnect cycles. Require bounded memory and queues, no stuck patches and no leaked display slots. Package per OS, review dependency licenses, sign where applicable and verify clean-machine installation. Ship the native viewer separately from the host. |

For performance comparisons, replay the same 60 fps clip at 1920 × 1080 and 2560 × 1600 through Chrome and the native viewer on the same hardware. Run at least three 60-second trials per mode over wired LAN, repeatable simulated jitter and real Wi-Fi. Count presentation gaps over 25 ms and 45 ms during continuous motion. Compare median and 95th percentile latency, CPU, GPU and memory. Verify static text against a known pixel fixture at 1× scale and check that moving regions reveal live video on invalidation. Keep the browser as the recommended default until the native viewer demonstrates a repeatable advantage in latency or smoothness without sacrificing readability or stability.
