# Remote Screen

Use up to four other computers as independent monitors on a trusted local network. **One app contains both Host and Viewer.** Open Remote Screen on each computer and choose a role. The host’s mouse and keyboard control the extended desktop. You can also use a current browser with WebRTC and H.264 on any extra computer.

## Install

Extract the ZIP for each computer’s OS. The same package works for either role.

| System | Package | Open |
| --- | --- | --- |
| macOS 13+ on Apple silicon or Intel | `remote-screen-macos.zip` | `Remote Screen.app` |
| Windows x64 | `remote-screen-windows-x64.zip` | `remote-screen-windows-x64.exe` |
| Linux x64 | `remote-screen-linux-x64.zip` | `./remote-screen-linux-x64` |

The desktop interface on Windows and Linux requires SDL2. Streaming requires GStreamer. See the [viewer runtime instructions](VIEWER.md#install) for installation steps. To host, also follow the [host setup](#host-setup) for your OS. The native viewer is a preview. The browser remains available while [platform and Wi-Fi testing](docs/native-viewer-validation.md) continues.

## Download from a running host

On another computer, open the **Viewer address** in a browser. Verify the host certificate fingerprint if prompted. Click **Download desktop app** for the suggested OS, or click the OS name beside it to choose macOS, Windows or Linux. The same controls appear on the host dashboard. Downloads come directly from the host and require no pairing code. Anyone who can reach the viewer address can download the app. Pairing is still required to see the desktop.

Extract the entire ZIP. On Windows and Linux keep the **Downloads** folder beside the executable. On macOS keep the app bundle intact. These files allow a newly installed computer to offer downloads for all three systems when it becomes the host. Each ZIP contains only distribution files. The host’s pairing code, certificates and settings stay on the host.

## Start here

1. On the computer whose desktop you want to extend, choose **Host**. Keep the host running. Remote Screen starts listening only when you choose Host. If several addresses are available, choose **Next** to find the LAN address the other computer can reach.
2. On each extra computer choose **Viewer**. Enter the host’s **Viewer address** and eight-digit **Pairing code**, choose a resolution and click **Connect display**. You can also paste the link from **Open dashboard**. The 127.0.0.1 address only works on the host itself.
3. Compare every digit of the SHA-256 fingerprint with the one on the host before approving the connection. A new host session generates a new certificate. For the browser option, open the viewer address in a browser, verify the certificate if prompted, then enter the code.
4. Arrange the monitors in the host’s display settings. Use the host’s mouse to move windows between them. Press **F** in the viewer for full screen. See [viewer controls and diagnostics](VIEWER.md#viewing-controls).

**Switch roles** by choosing **Stop hosting** on the host, or **Disconnect** and then **Switch role** in the viewer. Stopping the host disconnects all its viewers. The host dashboard lets you rotate the code and disconnect individual displays. Closing just the dashboard leaves the host running.

After a disconnect the native viewer keeps the pairing code until you change hosts, switch roles or quit. The browser remembers the last accepted code for that address across reloads when storage is available. Choose **Forget code** to clear it on a shared computer.

## Streaming

- The host targets **60 fps** and uses WebRTC over UDP for desktop video. A separate, unordered WebRTC data channel carries cursor positions. The viewer draws an arrow over the video and ignores outdated positions. It does not reproduce app-specific cursor shapes.
- Mac desktop apps automatically use **HEVC (H.265)** when the host can encode and the viewer can decode it in hardware. VideoToolbox runs in real time with frame reordering off. If HEVC hardware fails, the viewer retries once with H.264. Browsers, older apps, Windows, Linux and software decoding use H.264. Windows and Linux use GStreamer. Check **Connected displays** to see the selected encoder and current bitrate target.
- Each display starts at 4–14 Mbps depending on the requested resolution. Feedback from the viewer reduces the video bitrate when packets go missing or round-trip delay rises. The target recovers gradually on a healthy connection. Idle desktops can use much less bandwidth. The target is an average, so a large screen change can cause a temporary spike.
- The sender spreads larger video frames across small packet groups. It adjusts the spacing to the current bitrate, playback mode and recent congestion feedback. Small updates go immediately. A frame's pacing budget is capped at 8 ms.
- Move the viewer's mouse to reveal the playback menu. **Auto** starts in Desktop mode, requests Smooth video after about 1.5 seconds of sustained activity, then returns to Desktop after about 3 seconds of lower activity. It uses decoded frame rate and video bytes per frame. Fast scrolling can trigger it too. **Desktop** requests a 30 ms browser buffer for interactive work. **Smooth video** requests 75 ms to absorb uneven Wi-Fi delivery and adds some delay to the picture. The browser remembers manual choices for this host address. You can change modes while connected.
- Stable regions become sharp independently. The host splits the original screen into 256 × 256 pixel tiles and sends lossless PNGs for tiles that stay unchanged for 360 ms. A changed tile reveals the underlying live video immediately on receipt of its clear message. A playing video or blinking cursor can keep its tiles in motion while text elsewhere remains sharp. PNG transfer time depends on image complexity and the connection. Use full screen and match the display resolution to avoid scaling blur.
- On macOS, the host checks captured frames for changes. Windows and Linux sample the latest raw GStreamer frame up to 24 times per second. If a usable raw buffer or browser tile decoder is unavailable, the viewer continues showing video. Older Mac viewers that do not request regions can still receive full-screen PNGs.
- Press **D** or click **Stats** to toggle stream diagnostics. The panel stays open when the toolbar hides. Statistics refresh every half second. Frame rate counts frames submitted for presentation, falling back to decoded frames on older browsers. Video Mbps excludes the PNG and pointer channels. The tile count shows how much of the screen uses lossless updates. A static desktop can report zero fps while the pointer keeps moving.
- **Round trip** measures connectivity checks between computers. **Network jitter** reports variability in packet arrival timing. **Playout buffer** is the average time spent in the receiver's jitter buffer during the last interval. **Receive to display** measures the interval from receipt of a frame's last packet to its expected display time. These measurements do not include the full capture-to-monitor delay. Packet loss covers the last interval. Dropped frames accumulate during the session. A dash means a measurement is unavailable.
- When upgrading, stop any previous host, launch the new executable and reload the viewer page. The old JPEG client is incompatible with WebRTC.

## Host setup

### macOS 13 or later

Open **Remote Screen.app** and choose **Host**. The universal build includes Apple silicon and Intel. It is locally signed and hasn't been notarized. You can also build from source below.

While hosting, use the menu bar display icon to reopen the host window, open the dashboard, copy the pairing code, open Display Settings, or quit. Closing the host window leaves the host running. To start in host mode directly, run `open "dist/Remote Screen.app" --args host`. Add `-no-open` to keep the dashboard closed.

When macOS asks, grant Screen Recording permission to the launching app or terminal under **System Settings → Privacy & Security**. Restart the host if requested. Allow local network access if prompted. Each viewer gets a temporary display. Choose a resolution on the viewer before connecting. Use **System Settings → Displays → Arrange** to place it. Turn mirroring off.

With an updated desktop viewer, entering full screen resizes the same virtual display to the viewer’s usable area and matches its 1× or 2× backing scale. Leaving full screen restores the size and scale chosen at pairing. The desktop can be up to 5120 pixels per edge and 16 megapixels in total. HEVC carries the full backing resolution, including lossless tiles. With H.264, the host reduces the video size proportionally above 4096 pixels on either edge while keeping the full desktop resolution. Unsupported sizes keep the pairing settings.

For windowed or browser viewing at 2560 × 1440 or 2560 × 1600, choose **Larger Mac text and controls (2×)** before connecting for Retina rendering. For example, 2560 × 1600 becomes a 1280 × 800 workspace while the stream still carries 2560 × 1600 pixels. The viewer preselects this option when it detects a matching 2× screen.

The host uses the undocumented CoreGraphics virtual display interface and ScreenCaptureKit. OS updates may change compatibility. [Chromium's virtual display implementation](https://chromium.googlesource.com/chromium/src/+/HEAD/ui/display/mac/test/virtual_display_util_mac.mm) documents the underlying interface.

### Windows 10 or 11, x64

1. Install the signed [Virtual Display Driver from VirtualDrivers](https://github.com/VirtualDrivers/Virtual-Display-Driver#quick-start) on the host. Driver installation requires administrator access. Remote Screen doesn't install it.
2. Install the complete [GStreamer MSVC x86-64 runtime](https://gstreamer.freedesktop.org/download/) version 1.22 or later. Add its `bin` folder to PATH or set `GSTREAMER_1_0_ROOT_MSVC_X86_64` to the installation directory. Restart the terminal after installing it. The host needs `d3d11screencapturesrc` with Windows Graphics Capture, `h264parse` and a compatible encoder. It tries NVIDIA NVENC, Intel Quick Sync, Windows Media Foundation, then x264.
3. In Virtual Driver Control, create one virtual display per viewer. In **Settings → System → Display**, keep a physical monitor primary and extend the desktop onto each virtual display. Set their resolutions there.
4. Run `remote-screen-windows-x64.exe` as your regular user and choose **Host**. Use Windows 10 version 2004 or later for cursor-free capture.
5. Viewers use the first free virtual display in Windows enumeration order. Keep these displays reserved for Remote Screen. A new viewer can see anything already open there. Avoid changing the driver configuration while streaming. Reconnect after changing resolution.

Disconnecting releases the viewer slot. **The driver keeps the displays active** until you disable or remove them in Windows or Virtual Driver Control.

### Linux, GNOME on Wayland

Use a logged-in GNOME Wayland session with PipeWire and a Mutter version exposing [ScreenCast.RecordVirtual](https://github.com/GNOME/mutter/blob/main/data/dbus-interfaces/org.gnome.Mutter.ScreenCast.xml). The host uses GStreamer for video. On Debian or Ubuntu, install the tools and plugins with

```sh
sudo apt install gstreamer1.0-tools gstreamer1.0-pipewire gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly
```

Run `./dist/remote-screen-linux-x64` or `./remote-screen-linux-x64` from an extracted package as your desktop user and choose **Host**. Pick a resolution on each viewer. Mutter creates a temporary display as PipeWire negotiates the stream. X11, KDE and other compositors are currently viewer-only.

The host tries NVIDIA NVENC, VA-API and then the x264 software encoder. Check `gst-inspect-1.0 h264parse` and `gst-inspect-1.0 x264enc` if capture fails. Hardware options depend on your GPU, drivers and installed plugins. Cursor separation requires a PipeWire plugin that exports cursor metadata. If the pointer is missing, start the host with `REMOTE_SCREEN_EMBED_CURSOR=1 ./remote-screen-linux-x64` to use the compositor's built-in cursor instead.

## Command line

Running the executable without arguments opens the role picker. On macOS the executable inside the app is `Remote Screen.app/Contents/MacOS/remote-screen`. From a local build you can also launch a role directly.

```sh
./dist/remote-screen host
./dist/remote-screen viewer
./dist/remote-screen viewer -host 192.168.1.20:8484 -stats -fullscreen
```

In a standalone command-line build, `host` runs without a native window or SDL2 and opens the local dashboard by default. Use Ctrl+C to stop it. Existing host flags still work without the `host` subcommand. Run `host -help` or `viewer -help` to list role-specific options.

## Networking and troubleshooting

- The host uses TCP **8484** for pairing and signaling by default. Allow inbound UDP **8485–8500** on the host from the trusted network for WebRTC media and cursor data. Each viewer uses one host UDP port. There is no external relay. If pairing works but video times out, check UDP connectivity. Use a private network. Don't forward the port to the internet. If no viewer can reach it, check the host firewall and Wi-Fi client isolation. Use `-listen 192.168.1.20:8484` with the host's actual LAN IP to restrict the listener.
- The dashboard listens separately on a random loopback port. Local users who can access it can manage displays. The host reuses its pairing code across restarts and role changes. Click the refresh icon to generate and save a new code without interrupting current streams. The default HTTPS certificate still changes at restart. To revoke a viewer's access, refresh the code and disconnect that viewer. Ten incorrect attempts trigger a temporary lockout.
- The host stores its eight-digit code in `Remote Screen/pairing-code` under your user configuration directory (`~/Library/Application Support` on macOS, `%AppData%` on Windows, or `$XDG_CONFIG_HOME` with a default of `~/.config` on Linux). Keep this file private. Test-pattern and HTTP hosts use separate codes. Removing the file while the host is stopped generates a fresh code at the next start.
- Use `-cert host.pem -key host-key.pem` for a certificate your browsers trust. Open the matching hostname or IP. The optional `-http` flag exposes the pairing code and signaling in clear text. WebRTC still encrypts the media, but an attacker could tamper with the connection setup. Use it only for tests on an isolated trusted network.
- Try `-test-pattern` to check pairing, video and full screen without creating or capturing displays. Look for animated video and an independently moving arrow. On Windows and Linux, this test still requires GStreamer. If this works but desktop video fails, check the OS setup and host terminal messages.
- For a slow connection try 1280 × 720 or wired Ethernet. This is intended for desktop work. There is no audio, input relay or automatic reconnection.
- Use `-no-open` to print links without opening a browser, or `-help` to list all flags.

## Build and test

Use Go 1.25 or newer. On macOS install the Xcode command line tools and enable cgo. The web client is embedded in the executable. Windows and Linux load GStreamer libraries at runtime. No Node.js runtime is needed.

```sh
make local
go test ./...
go vet ./...
```

Use `go test -race ./...` where supported. Run `./dist/remote-screen` on macOS or Linux and `.\dist\remote-screen.exe` on Windows. For a local-only smoke test, add `-listen 127.0.0.1:8484 -test-pattern`.

`make` defaults to `make local`, which builds the local binary in `dist/`. On macOS with the Xcode command-line tools installed, run `make dist` to build the universal macOS app, Windows x64 and Linux x64 binaries, and their ZIP packages in `dist/`. Run `make all` to build both the local binary and the distribution packages.

Standalone builds look for the three release ZIPs beside the executable or in its `dist/` subdirectory. Run `make dist` to refresh the release archives before starting a local host. With no packages available the browser still supports pairing. To exercise both roles of the same local binary with a loopback test pattern, run `python3 scripts/test-viewer.py ./dist/remote-screen`.

The automated tests cover pairing boundaries, actual WebRTC transport, independent cursor messages, tile boundaries, stale image cancellation, packet pacing, keyframe requests, bitrate backoff and recovery, slot reuse and shutdown. With Node.js installed, run `node --test tests/*.test.js` to exercise pairing code retention, adaptive playback, diagnostics and the browser tile compositor. On Windows and Linux set `TEST_GST=1` to include a GStreamer encoding smoke test. On macOS with GStreamer.framework installed, run `TEST_GST=1 go test -tags gsttest ./...` to also exercise that pipeline.

Verification used a Mac with Chrome viewers on the same machine, including a 2560 × 1600 virtual monitor, independent live windows, full screen and disconnects. Windows and Linux binaries were cross-compiled. Native Windows and Linux capture, their hardware encoder paths and a multi-computer network session still need on-device validation.
