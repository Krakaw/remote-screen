<div align="center">

# Remote Screen

**Turn a spare laptop into a second monitor over Wi-Fi or Ethernet.**

<a href="https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-macos.dmg"><img src="https://raw.githubusercontent.com/Krakaw/remote-screen/main/docs/assets/download-mac.svg" alt="Download macOS for Apple silicon &amp; Intel (DMG)"></a>
<a href="https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-windows-x64.zip"><img src="https://raw.githubusercontent.com/Krakaw/remote-screen/main/docs/assets/download-windows.svg" alt="Download Windows for x64 (ZIP)"></a>
<a href="https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-linux-x64.zip"><img src="https://raw.githubusercontent.com/Krakaw/remote-screen/main/docs/assets/download-linux.svg" alt="Download Linux for x64 (ZIP)"></a>

[Release notes](https://github.com/Krakaw/remote-screen/releases/latest) · [SHA-256 checksums](https://github.com/Krakaw/remote-screen/releases/latest/download/SHA256SUMS.txt) · [Installation](#install)

[Website](https://krakaw.github.io/remote-screen/) · [Quick start](#quick-start) · [Host setup](#host-setup) · [Viewer guide](VIEWER.md) · [Troubleshooting](#networking-and-troubleshooting)

<a href="https://krakaw.github.io/remote-screen/"><img src="https://raw.githubusercontent.com/Krakaw/remote-screen/main/docs/assets/desktop.svg" width="680" alt="A desktop monitor and a laptop share a sunset panorama, with a pointer moving across both screens."></a>

</div>

Keep your editor on the main screen and drag the documentation onto the laptop beside it. Remote Screen adds **up to four independent displays** to one desktop. Each can show different windows. You control all of them with the main computer’s mouse and keyboard.

- **For an extra monitor, only the host needs the app.** Open the viewer address in a browser with WebRTC and H.264 support, or choose **Viewer** in the same desktop app.
- **Use your Mac’s mouse and keyboard in Windows or Linux apps.** Choose [Share mouse and keyboard](#share-mouse-and-keyboard) in the desktop viewer to keep using that computer’s own desktop.
- **The connection stays on your local network.** The host serves the viewer page and sends video directly over WebRTC. No account or relay server is required.
- **Text sharpens as you work.** Live video handles motion. Lossless tiles restore fine detail in still areas, even while a video plays beside them.

Use Remote Screen on a trusted local network. Viewers cannot control the host. Only paired mouse and keyboard sessions reconnect automatically. Audio is unsupported.

## Quick start

### 1. Prepare the host

[Download the app](#install) for the computer whose desktop you want to extend. Install the app, follow the [host setup](#host-setup) for your OS, then open Remote Screen and choose **Host**. You can also [build from source](#build-and-test).

Choose **Open dashboard** to see the **Viewer address**, eight-digit **Pairing code** and host certificate fingerprint. If several addresses appear, choose the one on the network shared by both computers. The dashboard’s `127.0.0.1` link only works on the host.

### 2. Pair the spare computer

1. Join the same trusted network. Open the **Viewer address** in a current browser on the spare computer. The [public website](https://krakaw.github.io/remote-screen/) is a setup guide. Pair only on your own host.
2. If the browser asks about the certificate, compare **every digit** of its SHA-256 fingerprint with **Verify the host certificate** on the dashboard. Stop if they differ. The default certificate changes each time the host starts.
3. Enter the **Pairing code**, choose a resolution and click **Connect display**. Windows hosts use the resolution configured in Windows.

Prefer a native window? Choose **Viewer** in the app. Nearby HTTPS hosts appear automatically. Select **Use** beside the matching address and follow the [desktop pairing guide](VIEWER.md#pair). The native viewer is a preview. Start with the browser for the simplest setup.

### 3. Move a window across

In the host’s display settings, arrange the new display where the spare computer sits on your desk. Extend the desktop and turn off mirroring. Press **F** in the viewer for full screen, then drag a window across the matching edge with the host’s mouse. Repeat for up to four viewers.

Press **D** for stream statistics. Move the viewer’s mouse to show playback controls. **Auto** switches between **Desktop** for interactive work and **Smooth video** for sustained motion. See [viewer shortcuts](VIEWER.md#viewing-controls).

To end a display session, disconnect the viewer or remove it from **Connected displays**. Closing the dashboard leaves the host running. Use **Stop hosting** in the app or **Ctrl+C** in the terminal to disconnect everyone.

## Computer names

Each computer shows others a name, which defaults to its hostname. Change it under **Settings…**, or clear it to use the hostname again. Names can contain letters, digits, dots, dashes and underscores. They appear beside the address in nearby hosts, pairing requests and **Connected displays**. Browsers cannot read the hostname, so they appear as, for example, **Windows-browser**. Anyone can choose any name, so keep comparing the numbers and fingerprints when you pair.

## Share mouse and keyboard

Use an updated **Mac host** and **Windows or Linux desktop viewer**. Each computer keeps its own desktop. For example, you can type into a terminal on the PC with your Mac keyboard. To drag a Mac window onto the PC’s screen, choose **Extra monitor** instead.

1. On the Mac, choose **Host**. On the PC, choose **Viewer → Share mouse and keyboard**. Select the PC screen’s position relative to the Mac, or choose **Shortcut only**.
2. Select the Mac, enter its eight-digit pairing code and click **Pair and share**. Verify the Mac’s certificate fingerprint if prompted. Compare the six-digit number on both computers before clicking **Numbers match · Pair** on the Mac.
3. On Wayland, allow remote interaction with both keyboard and pointer. On the Mac, allow **Accessibility** or **Device Control and Data Access** under **System Settings → Privacy & Security** if prompted. Input starts on the Mac.
4. On the Mac, click **Arrange screens** and drag the PC to where it sits beside your displays. The pointer crosses only where the screens touch.
5. Push through that edge or press **Ctrl + Option + Space** to switch computers. The shortcut works in both directions, including on Wayland desktops that only support relative motion.

**Pair once.** Reopening the apps or restoring the network reconnects the same computers without another code or number comparison. Choose **Pause sharing** on the PC to change settings or use **Extra monitor**. Choose **Unpair** on the PC or **Unpair PC** on the Mac to revoke access, even when the other computer is offline.

**Use several PCs.** Pair each Windows or Linux computer the same way. On the Mac, choose **Pair another** to see the pairing code again. Use **Arrange screens** to place them around your displays or beside each other. Only one receives input at a time. You can push straight from one PC to the next where they touch. Only one connected PC can use **Shortcut only**. From the Mac, **Ctrl + Option + Space** opens the **Shortcut only** PC if one is connected, or the last PC you used.

Input sharing works alongside four extra displays. Each connection uses an encrypted WebSocket and sends no video, clipboard or files. It requires neither a virtual display nor Screen Recording access. See the [setup and controls](VIEWER.md#share-mouse-and-keyboard) for dependencies and key mapping.

## Host setup

| Host | How it adds a display | Requirements |
| --- | --- | --- |
| [macOS 13+](#macos-13-or-later) | Creates a temporary display per viewer | Screen Recording permission |
| [Windows 10 or 11 x64](#windows-10-or-11-x64) | Uses a virtual display you create in advance | Virtual Display Driver and GStreamer |
| [Linux x64](#linux-gnome-on-wayland) | Creates a temporary display through Mutter | GNOME on Wayland, PipeWire and GStreamer |

These requirements apply to hosting extra displays. A browser viewer needs no virtual display driver. The desktop interface on Windows and Linux also needs [SDL2](VIEWER.md#install).

**Testing status.** Live Mac capture has been tested with local Chrome viewers. Native Windows and Linux capture, hardware encoding on those systems and multi-computer network sessions still need on-device validation. See [viewer test results and limitations](https://github.com/Krakaw/remote-screen/blob/main/docs/native-viewer-validation.md).

### macOS 13 or later

The command-line host uses the system capture and video frameworks. If you have **Remote Screen.app**, open it and choose **Host**. The universal package supports Apple silicon and Intel. It is locally signed and has no Apple notarization.

In the packaged Mac app, use the menu bar display icon to reopen the host window, open the dashboard, copy the pairing code, open Display Settings, or quit. Closing the host window leaves the host running. To start in host mode directly, run `open "dist/Remote Screen.app" --args host`. Add `-no-open` to keep the dashboard closed.

When macOS asks, grant Screen Recording permission to the launching app or terminal under **System Settings → Privacy & Security**. Restart the host if requested. Allow local network access if prompted. Each viewer gets a temporary display. Choose a resolution on the viewer before connecting. Use **System Settings → Displays → Arrange** to place it. Turn mirroring off.

With an updated desktop viewer, entering full screen resizes the same virtual display to the viewer’s usable area and matches its 1× or 2× backing scale. Leaving full screen restores the size and scale chosen at pairing. The desktop can be up to 5120 pixels per edge and 16 megapixels in total. HEVC carries the full backing resolution, including lossless tiles. With H.264, the host reduces the video size proportionally above 4096 pixels on either edge while keeping the full desktop resolution. Unsupported sizes keep the pairing settings.

For windowed or browser viewing at 2560 × 1440 or 2560 × 1600, choose **Larger Mac text and controls (2×)** before connecting for Retina rendering. For example, 2560 × 1600 becomes a 1280 × 800 workspace while the stream still carries 2560 × 1600 pixels. The viewer preselects this option when it detects a matching 2× screen.

The host uses the undocumented CoreGraphics virtual display interface and ScreenCaptureKit. OS updates may change compatibility. [Chromium's virtual display implementation](https://chromium.googlesource.com/chromium/src/+/HEAD/ui/display/mac/test/virtual_display_util_mac.mm) documents the underlying interface.

### Windows 10 or 11, x64

1. Install the signed [Virtual Display Driver from VirtualDrivers](https://github.com/VirtualDrivers/Virtual-Display-Driver#quick-start) on the host. Driver installation requires administrator access. Remote Screen doesn't install it.
2. Install the complete [GStreamer MSVC x86-64 runtime](https://gstreamer.freedesktop.org/download/) version 1.22 or later. Add its `bin` folder to PATH or set `GSTREAMER_1_0_ROOT_MSVC_X86_64` to the installation directory. Restart the terminal after installing it. The host needs `d3d11screencapturesrc` with Windows Graphics Capture, `h264parse` and a compatible encoder. It tries NVIDIA NVENC, Intel Quick Sync, Windows Media Foundation, then x264.
3. In Virtual Driver Control, create one virtual display per viewer. In **Settings → System → Display**, keep a physical monitor primary and extend the desktop onto each virtual display. Set their resolutions there.
4. Run the [command-line host](#quick-start) as your regular user, or open `remote-screen-windows-x64.exe` from a package and choose **Host**. Use Windows 10 version 2004 or later for cursor-free capture.
5. Viewers use the first free virtual display in Windows enumeration order. Keep these displays reserved for Remote Screen. A new viewer can see anything already open there. Avoid changing the driver configuration while streaming. Reconnect after changing resolution.

Disconnecting releases the viewer slot. **The driver keeps the displays active** until you disable or remove them in Windows or Virtual Driver Control.

### Linux, GNOME on Wayland

Use a logged-in GNOME Wayland session with PipeWire and a Mutter version exposing [ScreenCast.RecordVirtual](https://github.com/GNOME/mutter/blob/main/data/dbus-interfaces/org.gnome.Mutter.ScreenCast.xml). The host uses GStreamer for video. On Debian or Ubuntu, install the tools and plugins with

```sh
sudo apt install gstreamer1.0-tools gstreamer1.0-pipewire gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly
```

Start the [command-line host](#quick-start) as your desktop user, or open `./remote-screen-linux-x64` from a package and choose **Host**. Pick a resolution on each viewer. Mutter creates a temporary display as PipeWire negotiates the stream. X11, KDE and other compositors are currently viewer-only.

The host tries NVIDIA NVENC, VA-API and then the x264 software encoder. Check `gst-inspect-1.0 h264parse` and `gst-inspect-1.0 x264enc` if capture fails. Hardware options depend on your GPU, drivers and installed plugins. Cursor separation requires a PipeWire plugin that exports cursor metadata. If the pointer is missing, start the host with `REMOTE_SCREEN_EMBED_CURSOR=1 ./remote-screen-linux-x64` to use the compositor's built-in cursor instead.

## Install

**macOS** — Open the DMG, drag **Remote Screen.app** onto **Applications**, then eject the disk image. Open Remote Screen from Applications. If you downloaded the [Mac ZIP](https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-macos.zip) from a host or GitHub, extract it and move the app to Applications.

**Windows** — Run `remote-screen-windows-x64-setup.exe`. It installs the app and SDL2 for your account and adds a Start menu shortcut. Select **Unlock this PC from a Mac** to add the [unlock service](VIEWER.md#unlock-a-windows-pc-from-the-mac). The installer is unsigned, so Windows may ask you to confirm it. Remove the app in **Settings → Apps**.

**Windows ZIP and Linux** — Extract the entire ZIP and keep the **Downloads** folder beside the executable. All packages include **Host** and **Viewer**.

| System | Package | Open |
| --- | --- | --- |
| macOS 13+ on Apple silicon or Intel | [`remote-screen-macos.dmg`](https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-macos.dmg) | `Remote Screen.app` |
| Windows x64 | [`remote-screen-windows-x64-setup.exe`](https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-windows-x64-setup.exe) or [ZIP](https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-windows-x64.zip) | **Remote Screen** in the Start menu, or `remote-screen-windows-x64.exe` |
| Linux x64 | [`remote-screen-linux-x64.zip`](https://github.com/Krakaw/remote-screen/releases/latest/download/remote-screen-linux-x64.zip) | `./remote-screen-linux-x64` |

By default the Mac build is ad hoc signed and has no Apple notarization. Set `CODESIGN_IDENTITY` to a local signing identity when running `make dist` to sign the app with that identity. The Windows executable is unsigned. On Windows and Linux, [install SDL2 and the dependencies for your chosen mode](VIEWER.md#install). Hosting also requires [platform-specific setup](#host-setup).

The [latest release](https://github.com/Krakaw/remote-screen/releases/latest) includes [SHA-256 checksums](https://github.com/Krakaw/remote-screen/releases/latest/download/SHA256SUMS.txt) for the DMG, the Windows installer and all three ZIPs. Compare your file with the matching entry using `shasum -a 256` on macOS, `Get-FileHash` in PowerShell or `sha256sum` on Linux.

### Start at login

Open **Settings…** from the role picker, host, viewer setup or sharing window. Use **⌘,** on a Mac or **Ctrl+,** on Linux and Windows. Enable **Start Remote Screen at login** separately on each computer you want to start at sign-in. You can turn it off in the same place. Changing this setting keeps your current session and saved pairing intact.

- **Mac** — Open the installed app from Applications. Settings is also in the Remote Screen menu bar menu. If approval is required, choose **Open Login Items…**. Select **Keep a paired host in the menu bar at login** to resume hosting without opening the main window. Choose **Open Remote Screen** from the menu bar to bring it back.
- **Linux** — Choose **Start minimized** to open in the taskbar. A paired Linux viewer reconnects automatically when the Mac becomes available. The app manages its own startup entry at `$XDG_CONFIG_HOME/autostart/com.krakaw.RemoteScreen.desktop` (normally under `~/.config`).
- **Windows** — Choose **Start minimized** to minimize the desktop window at sign-in. The app registers its own entry for the current user. If Windows has disabled that entry, check **Settings → Apps → Startup**. A paired viewer reconnects automatically when the Mac becomes available.

Without a saved input pairing, the app opens the role picker. Sign-in does not authorize a new computer or start a display stream. On Linux and Windows, keep the executable in a permanent folder. If you move it, turn start at login off before moving it and on again from the new location.

### App updates

When you launch a packaged release at **Choose a role**, it checks GitHub once for a newer stable version. Choose **Install update** to download the ZIP and verify its SHA-256 digest against GitHub’s release metadata. The app replaces itself and its bundled LAN downloads. Quit and reopen Remote Screen to use the new version.

The app works offline. Set `REMOTE_SCREEN_NO_UPDATE=1` before launch to skip the check. Source builds and direct `host` or `viewer` launches skip it automatically. If the installation folder is read-only or the update fails, extract the [latest ZIP](https://github.com/Krakaw/remote-screen/releases/latest) into a writable folder.

### Download from a running host

If the host has distribution packages available, open the **Viewer address** in a browser. Verify the host certificate fingerprint if prompted. Click **Download desktop app** for the suggested OS, or click the OS name beside it to choose macOS, Windows or Linux. The same controls appear on the host dashboard. Downloads come directly from the host and require no pairing code. Anyone who can reach the viewer address can download the app. Pairing is still required to see the desktop.

A computer with the complete package can serve downloads for all three systems when it becomes the host. The host’s pairing code, certificates and settings stay on the host.

After disconnecting, the native viewer keeps the code until you change hosts, switch roles or quit. Browsers can save the last accepted code for each address across reloads. Choose **Forget code** on shared computers. To change roles, choose **Stop hosting** or **Disconnect** and then **Switch role**.

## Command line

Running the executable without arguments restores a saved input pairing or opens the role picker. On macOS the executable inside the app is `Remote Screen.app/Contents/MacOS/remote-screen`. After a [source build](#build-and-test), you can launch either role directly. Substitute your host’s address for the example below.

```sh
./remote-screen host
./remote-screen viewer
./remote-screen viewer -host 192.168.1.20:8484 -stats -fullscreen
```

In a standalone command-line build, `host` runs without a native window or SDL2 and opens the local dashboard by default. Use Ctrl+C to stop it. Existing host flags still work without the `host` subcommand. Run `host -help` or `viewer -help` to list role-specific options.

## How streaming works

The host captures each virtual display separately. WebRTC carries the live picture, pointer positions and lossless updates. A viewer can show the latest video while it waits for the sharper tiles.

<details>
<summary>Video, pointer and bandwidth</summary>

- The host targets **60 fps** and uses WebRTC over UDP for desktop video. A separate, unordered WebRTC data channel carries cursor positions. The viewer draws an arrow over the video and ignores outdated positions. It does not reproduce app-specific cursor shapes.
- Mac desktop apps automatically use **HEVC (H.265)** when the host can encode and the viewer can decode it in hardware. VideoToolbox runs in real time with frame reordering off. If HEVC hardware fails, the viewer retries once with H.264. Browsers, older apps, Windows, Linux and software decoding use H.264. Windows and Linux use GStreamer. Check **Connected displays** to see the selected encoder and current bitrate target.
- Each display starts at 4–14 Mbps depending on the requested resolution. Feedback from the viewer reduces the video bitrate when packets go missing or round-trip delay rises. The target recovers gradually on a healthy connection. Idle desktops can use much less bandwidth. The target is an average, so a large screen change can cause a temporary spike.
- The sender spreads larger video frames across small packet groups. It adjusts the spacing to the current bitrate, playback mode and recent congestion feedback. Small updates go immediately. A frame's pacing budget is capped at 8 ms.

</details>

<details>
<summary>Playback and lossless detail</summary>

- Move the viewer's mouse to reveal the playback menu. **Auto** starts in Desktop mode, requests Smooth video after about 1.5 seconds of sustained activity, then returns to Desktop after about 3 seconds of lower activity. It uses decoded frame rate and video bytes per frame. Fast scrolling can trigger it too. **Desktop** requests a 30 ms browser buffer for interactive work. **Smooth video** requests 75 ms to absorb uneven Wi-Fi delivery and adds some delay to the picture. The browser remembers manual choices for this host address. You can change modes while connected.
- Stable regions become sharp independently. The host splits the original screen into 256 × 256 pixel tiles and sends lossless PNGs for tiles that stay unchanged for 360 ms. A changed tile reveals the underlying live video immediately on receipt of its clear message. A playing video or blinking cursor can keep its tiles in motion while text elsewhere remains sharp. PNG transfer time depends on image complexity and the connection. Use full screen and match the display resolution to avoid scaling blur.
- On macOS, the host checks captured frames for changes. Windows and Linux sample the latest raw GStreamer frame up to 24 times per second. If a usable raw buffer or browser tile decoder is unavailable, the viewer continues showing video. Older Mac viewers that do not request regions can still receive full-screen PNGs.

</details>

<details>
<summary>Reading the statistics panel</summary>

- Press **D** or click **Stats** to toggle stream diagnostics. The panel stays open when the toolbar hides. Statistics refresh every half second. Frame rate counts frames submitted for presentation, falling back to decoded frames on older browsers. Video Mbps excludes the PNG and pointer channels. The tile count shows how much of the screen uses lossless updates. A static desktop can report zero fps while the pointer keeps moving.
- **Round trip** measures connectivity checks between computers. **Network jitter** reports variability in packet arrival timing. **Playout buffer** is the average time spent in the receiver's jitter buffer during the last interval. **Receive to display** measures the interval from receipt of a frame's last packet to its expected display time. These measurements do not include the full capture-to-monitor delay. Packet loss covers the last interval. Dropped frames accumulate during the session. A dash means a measurement is unavailable.

</details>

## Networking and troubleshooting

### Connectivity

Allow inbound traffic on the host from your trusted network only. **Never forward these ports to the internet.**

| Default port | Purpose | If it fails |
| --- | --- | --- |
| TCP 8484 | Viewer page, pairing, signaling and input sharing | Check the address, firewall and Wi-Fi client isolation. |
| UDP 48484 | Desktop host discovery via IPv4 multicast to 239.255.84.84 | If multicast is blocked, paste the viewer address manually. |
| UDP 8485–8500 | WebRTC media and cursor data, one port per viewer | If pairing succeeds but the stream times out, check UDP connectivity. |

HTTPS hosts announce their short computer name and viewer port every two seconds on connected multicast-capable IPv4 LANs. Pairing codes and fingerprints stay out of announcements. Loopback-only and plain HTTP hosts skip discovery.

To bind the viewer page to one interface, pass `-listen 192.168.1.20:8484` with the host’s actual LAN address.

### Pairing and access

- The dashboard listens separately on a random loopback port. Local users who can access it can manage displays and approve or stop input sharing. The host reuses its pairing code across restarts and role changes. Refreshing the code cancels pending requests and legacy input sessions. Paired computers and current display streams stay connected. To revoke a display viewer's access, refresh the code and disconnect that viewer. The default HTTPS certificate changes at restart. Ten incorrect attempts trigger a temporary lockout.
- To revoke a paired input viewer, use **Unpair PC** on the Mac or **Unpair** on the PC. The Mac keeps its TLS key and the approved viewer’s public key. The PC stores its own key and the Mac’s public key fingerprint. Keep these files private. See [saved pairing and recovery](docs/input-sharing.md#connection-and-consent).
- The host stores its eight-digit code in `Remote Screen/pairing-code` under your user configuration directory (`~/Library/Application Support` on macOS, `%AppData%` on Windows, or `$XDG_CONFIG_HOME` with a default of `~/.config` on Linux). Keep this file private. Test-pattern and HTTP hosts use separate codes. Removing the file while the host is stopped generates a fresh code at the next start.
- Use `-cert host.pem -key host-key.pem` for a certificate your browsers trust. Open the matching hostname or IP. The optional `-http` flag exposes the pairing code and signaling in clear text. WebRTC still encrypts the media, but an attacker could tamper with the connection setup. Use it only for tests on an isolated trusted network.

### Video issues

- Try `-test-pattern` to check pairing, video and full screen without creating or capturing displays. Look for animated video and an independently moving arrow. On Windows and Linux, this test still requires GStreamer. If this works but desktop video fails, check the OS setup and host terminal messages.
- For a slow connection try 1280 × 720 or wired Ethernet.
- Use `-no-open` to print links without opening a browser, or `-help` to list all flags.

## Build and test

Install Git and **Go 1.25+**. On macOS, install the Xcode Command Line Tools and enable cgo. The executable embeds the browser client. Node.js is only needed for the browser tests.

```sh
git clone https://github.com/Krakaw/remote-screen.git
cd remote-screen
go build -o remote-screen .
./remote-screen host
```

On Windows, use the same clone and directory commands, then run these in PowerShell.

```powershell
go build -o remote-screen.exe .
.\remote-screen.exe host
```

Leave the terminal running while you [pair your viewer](#quick-start).

> **Just exploring?** Run `./remote-screen host -test-pattern -listen 127.0.0.1:8484` and open the viewer in a second browser window on the same computer. This streams an animated pattern without creating or capturing a display. Windows and Linux still need GStreamer.

### Build targets

| Command | Result |
| --- | --- |
| `make` or `make local` | Local executable in `dist/` |
| `make dist` | Universal macOS app and drag-to-install DMG, Windows x64 and Linux x64 binaries and three ZIPs. The Windows installer needs `brew install makensis`. Requires macOS and Xcode Command Line Tools. |
| `make all` | Both local and distribution builds |

Standalone hosts look for the three ZIPs beside the executable or in its `dist/` subdirectory. Run `make dist` to refresh them. Browser pairing works without the ZIPs.

### Run the checks

```sh
make local
go test ./...
go vet ./...
node --test tests/*.test.js
python3 scripts/test-viewer.py ./dist/remote-screen
```

The Python check runs both roles over loopback in Desktop and Smooth video modes, then checks that each slot is released. On Windows use `.\dist\remote-screen.exe`. The Go and browser suites cover pairing, WebRTC transport, cursor updates, adaptive playback, diagnostics and lossless tiles.

Use `go test -race ./...` where supported. To include the GStreamer encoding smoke test, set `TEST_GST=1` on Windows or Linux. On macOS with GStreamer.framework installed, run `TEST_GST=1 go test -tags gsttest ./...`.

### Publish a release

Push a new version tag on the commit you want to ship. For example, to release version 1.0.1 from the current commit, run

```sh
git tag -a v1.0.1 -m "Remote Screen 1.0.1"
git push origin v1.0.1
```

The [Release workflow](https://github.com/Krakaw/remote-screen/actions/workflows/release.yml) runs the Go and browser tests, builds the DMG and all three ZIPs with `make dist` and publishes them with `SHA256SUMS.txt` and generated release notes. The Mac app uses the numeric part of the tag for its bundle version. The signing and [installation requirements](#install) still apply.

Use a tag such as `v1.1.0-rc.1` for a prerelease. The website and README download buttons keep pointing to the latest stable release. To test packaging without publishing, choose **Actions → Release → Run workflow**. Manual runs produce a `release-assets` artifact with a test bundle version of `0.0.0`.
