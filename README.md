# Remote Screen

Use up to four other computers as independent monitors on a trusted local network. Run the host on the computer that owns the desktop. Open the viewer in a current desktop browser with WebRTC and H.264 support on each extra computer. The host's keyboard and mouse work across the extended desktop. Viewers receive H.264 video and cursor positions. Input stays on the host.

## Streaming

- The host targets **60 fps** and uses WebRTC over UDP for desktop video. A separate, unordered WebRTC data channel carries cursor positions. The viewer draws an arrow over the video and ignores outdated positions. It does not reproduce app-specific cursor shapes.
- macOS uses [VideoToolbox low-latency encoding](https://developer.apple.com/videos/play/wwdc2021/10158/) directly. Windows and Linux use GStreamer. The host tries hardware encoding first and allows software fallback. Check **Connected displays** to see the selected encoder and current bitrate target.
- Each display starts at 4–14 Mbps depending on the requested resolution. Feedback from the viewer reduces the video bitrate when packets go missing or round-trip delay rises. The target recovers gradually on a healthy connection. Idle desktops can use much less bandwidth. The target is an average, so a large screen change can cause a temporary spike.
- Move the viewer's mouse to reveal the playback menu. **Desktop** keeps the delay short for interactive work. **Smooth video** requests a larger buffer to absorb uneven Wi-Fi delivery. This adds some delay to the picture. Change modes without reconnecting. The browser remembers the choice for this host address.
- The viewer shows resolution, frames submitted for presentation per second (decoded frames on older browsers) and received video Mbps. These are measured over roughly one second. Actual fps depends on capture, screen activity, encoder, connection and browser. A static desktop can report zero fps while the cursor keeps moving.
- On a Mac host, after scrolling stops, the encoder sends two more frames to refine text. Once the screen has been still for about 360 ms, the host also prepares a full-resolution PNG from the original screen pixels. **Lossless still** appears when this arrives. New video clears the image. The host skips PNGs over 4 MiB and limits attempts to once every 1.25 seconds. Animations can keep the display in video mode. Windows and Linux hosts use H.264 throughout.
- When upgrading, stop any previous host, launch the new executable and reload the viewer page. The old JPEG client is incompatible with WebRTC.

## Start here

1. Follow the setup for your **primary computer** below. No driver or app is needed on any viewer.
2. Open **Remote Screen.app** on macOS. The dashboard opens in its own window. With the command-line host on any platform, leave the terminal open and use the **Host controls** URL to reopen the dashboard in your browser.
3. On the other computer, open the dashboard's **Viewer address**. Pick the host's Wi-Fi or Ethernet IP if several addresses appear. The 127.0.0.1 address only works on the host itself.
4. The default HTTPS certificate is generated locally each launch. If the browser warns about it, inspect the certificate and compare its SHA-256 fingerprint with **Verify the host certificate** on the primary computer before proceeding. If your browser doesn't allow an exception, use a trusted certificate with the flags below.
5. Enter the eight-digit pairing code and connect. Repeat on each additional computer. Press **F** in the viewer for full screen. Move the viewer's pointer to show the controls.
6. In the host's display settings, arrange the monitors to match your desk. Drag windows over the corresponding edge with the **host's mouse**.

Use **Disconnect** at either end to stop a stream. Closing a viewer tab also releases its slot. The viewer remembers the last accepted code in browser storage for that host address. Choose **Connect display** to reconnect, or **Forget code** to clear it on a shared computer. If browser storage is blocked, the code stays in the current tab only. Restarting the host or generating a new code invalidates the previous one.

Closing the dashboard leaves the host running. To shut down all streams, choose **Quit Remote Screen** from the Mac menu bar or press **Ctrl+C** in the host terminal.

## Host setup

### macOS 13 or later

Build with `./macos/build.sh` or use a packaged **Remote Screen.app**. Stop any existing command-line host first. Open the app from `dist` or drag it to Applications. The universal build includes Apple silicon and Intel. It is locally signed by default and hasn't been notarized.

Click the display icon in the menu bar to see the number of connected displays, reopen the dashboard, copy the current pairing code, open Display Settings, or quit. The app runs without a Dock icon or terminal.

When macOS asks, grant Screen Recording permission to the launching app or terminal under **System Settings → Privacy & Security**. Restart the host if requested. Allow local network access if prompted. Each viewer gets a temporary display. Choose a resolution on the viewer before connecting. Use **System Settings → Displays → Arrange** to place it. Turn mirroring off.

For crisp text, match the viewer's physical resolution and use full screen. At 2560 × 1440 or 2560 × 1600, choose **Larger Mac text and controls (2×)** before connecting for Retina rendering. For example, 2560 × 1600 becomes a 1280 × 800 workspace while the stream still carries 2560 × 1600 pixels. The viewer preselects this option when it detects a matching 2× screen.

The host uses the undocumented CoreGraphics virtual display interface and ScreenCaptureKit. OS updates may change compatibility. [Chromium's virtual display implementation](https://chromium.googlesource.com/chromium/src/+/HEAD/ui/display/mac/test/virtual_display_util_mac.mm) documents the underlying interface.

### Windows 10 or 11, x64

1. Install the signed [Virtual Display Driver from VirtualDrivers](https://github.com/VirtualDrivers/Virtual-Display-Driver#quick-start) on the host. Driver installation requires administrator access. Remote Screen doesn't install it.
2. Install the complete [GStreamer MSVC x86-64 runtime](https://gstreamer.freedesktop.org/download/) version 1.22 or later. Add its `bin` folder to PATH or set `GSTREAMER_1_0_ROOT_MSVC_X86_64` to the installation directory. Restart the terminal after installing it. The host needs `d3d11screencapturesrc` with Windows Graphics Capture, `h264parse` and a compatible encoder. It tries NVIDIA NVENC, Intel Quick Sync, Windows Media Foundation, then x264.
3. In Virtual Driver Control, create one virtual display per viewer. In **Settings → System → Display**, keep a physical monitor primary and extend the desktop onto each virtual display. Set their resolutions there.
4. Run `remote-screen-windows-x64.exe` as your regular user. Use Windows 10 version 2004 or later for cursor-free capture.
5. Viewers use the first free virtual display in Windows enumeration order. Keep these displays reserved for Remote Screen. A new viewer can see anything already open there. Avoid changing the driver configuration while streaming. Reconnect after changing resolution.

Disconnecting releases the viewer slot. **The driver keeps the displays active** until you disable or remove them in Windows or Virtual Driver Control.

### Linux, GNOME on Wayland

Use a logged-in GNOME Wayland session with PipeWire and a Mutter version exposing [ScreenCast.RecordVirtual](https://github.com/GNOME/mutter/blob/main/data/dbus-interfaces/org.gnome.Mutter.ScreenCast.xml). The host uses GStreamer for video. On Debian or Ubuntu, install the tools and plugins with

```sh
sudo apt install gstreamer1.0-tools gstreamer1.0-pipewire gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly
```

Run `./dist/remote-screen-linux-x64` or `./remote-screen-linux-x64` from an extracted package as your desktop user. Pick a resolution on each viewer. Mutter creates a temporary display as PipeWire negotiates the stream. X11, KDE and other compositors are currently viewer-only.

The host tries NVIDIA NVENC, VA-API and then the x264 software encoder. Check `gst-inspect-1.0 h264parse` and `gst-inspect-1.0 x264enc` if capture fails. Hardware options depend on your GPU, drivers and installed plugins. Cursor separation requires a PipeWire plugin that exports cursor metadata. If the pointer is missing, start the host with `REMOTE_SCREEN_EMBED_CURSOR=1 ./remote-screen-linux-x64` to use the compositor's built-in cursor instead.

## Networking and troubleshooting

- The host uses TCP **8484** for pairing and signaling by default. Allow inbound UDP **8485–8500** on the host from the trusted network for WebRTC media and cursor data. Each viewer uses one host UDP port. There is no external relay. If pairing works but video times out, check UDP connectivity. Use a private network. Don't forward the port to the internet. If no viewer can reach it, check the host firewall and Wi-Fi client isolation. Use `-listen 192.168.1.20:8484` with the host's actual LAN IP to restrict the listener.
- The dashboard listens separately on a random loopback port. Local users who can access it can manage displays. The shared pairing code changes on restart or when you click the refresh icon. Refreshing preserves current streams. To revoke a viewer's access, refresh the code and disconnect that viewer. Ten incorrect attempts trigger a temporary lockout.
- Use `-cert host.pem -key host-key.pem` for a certificate your browsers trust. Open the matching hostname or IP. The optional `-http` flag exposes the pairing code and signaling in clear text. WebRTC still encrypts the media, but an attacker could tamper with the connection setup. Use it only for tests on an isolated trusted network.
- Try `-test-pattern` to check pairing, video and full screen without creating or capturing displays. Look for animated video and an independently moving arrow. On Windows and Linux, this test still requires GStreamer. If this works but desktop video fails, check the OS setup and host terminal messages.
- For a slow connection try 1280 × 720 or wired Ethernet. This is intended for desktop work. There is no audio, input relay or automatic reconnection.
- Use `-no-open` to print links without opening a browser, or `-help` to list all flags.

## Build and test

Use Go 1.25 or newer. On macOS install the Xcode command line tools and enable cgo. The web client is embedded in the executable. Windows and Linux load GStreamer libraries at runtime. No Node.js runtime is needed.

```sh
go build .
go test ./...
go vet ./...
```

On macOS, build and open the menu bar app with

```sh
./macos/build.sh
open "dist/Remote Screen.app"
```

For a local-only test of the app, quit it and run `open "dist/Remote Screen.app" --args -listen 127.0.0.1:8484 -test-pattern`. Add `-no-open` to start with only the menu bar icon.

Use `go test -race ./...` where supported. Run the command-line build with `./remote-screen` on macOS or Linux and `.\remote-screen.exe` on Windows. For a local-only smoke test, add `-listen 127.0.0.1:8484 -test-pattern`.

Run `node --test test/viewer.test.js` with Node.js 18 or later to check viewer pairing, reconnecting, and forgetting a code. The Go tests cover pairing boundaries, actual WebRTC transport, independent cursor messages, still image replacement and cancellation, keyframe requests, bitrate backoff and recovery, slot reuse, and shutdown. On Windows and Linux set `TEST_GST=1` to include a GStreamer encoding smoke test. On macOS with GStreamer.framework installed, run `TEST_GST=1 go test -tags gsttest ./...` to also exercise that pipeline.

Verification used a Mac with Chrome viewers on the same machine, including a 2560 × 1600 virtual monitor, independent live windows, full screen and disconnects. Windows and Linux binaries were cross-compiled. Native Windows and Linux capture, their hardware encoder paths and a multi-computer network session still need on-device validation.
