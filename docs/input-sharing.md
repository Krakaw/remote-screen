# Share a Mac’s mouse and keyboard with Windows or Linux

This design was written for Linux. Windows uses the same connection, pairing and routing, and injects input with `SendInput` ([device](../internal/input/device_windows.go)). Windows does not repeat injected keys, so the viewer repeats them using the system’s delay and rate. On a Windows PC over Remote Desktop, `SendInput` moved the pointer to the exact pixel and pressed and released modifiers. A full Mac to Windows session still needs checking. To repeat the injection check, run `go test -run TestSendInputOnDesktop ./internal/input` in a signed-in desktop session with `REMOTE_SCREEN_TEST_DESKTOP=1`.

The native Linux viewer offers two choices. [Setup and controls](../VIEWER.md#share-mouse-and-keyboard) cover pairing, permissions and the switch shortcut.

| Viewer choice | Where apps run | Settings | Action |
| --- | --- | --- | --- |
| Extra monitor (default) | Host | Resolution and scale | Connect display |
| Share mouse and keyboard | Linux viewer | Position relative to the Mac, optional Command/Control swap | Pair and share |

For example, put the Linux laptop to the right of a Mac. Choose **Share mouse and keyboard → Right** on the laptop and approve on the Mac. Push through the Mac’s right edge, click in a Linux editor and type. Push back through the laptop’s left edge or use **Ctrl + Option + Space** to resume on the Mac. To drag a Mac window to the laptop, pause sharing and choose **Extra monitor**.

## Connection and consent

The HTTPS Mac host advertises `InputSharing` and `InputPairing` through [GET /mode](../main.go). Test-pattern and HTTP hosts leave them off. The browser remains display-only. Several input viewers can pair and connect alongside four display viewers, each at its own place. The Mac considers one new request at a time. With an older app on either end, sharing requires approval for each connection.

1. Choose **Pair and share** on Linux. The viewer verifies the Mac’s [certificate](../internal/viewer/connect.go) and submits the setup code through a separate TLS connection. The Mac enforces its normal attempt limit. Compare the six-digit number and check the requesting address and position on the private host window or loopback dashboard. Choose **Numbers match · Pair** only for a computer you trust to receive your keystrokes and clicks.
2. The [viewer](../internal/viewer/input.go) generates an Ed25519 key for this pairing. After approval, both sides save their records before requesting input permissions. The Mac starts capture only after Linux grants access and reports its desktop dimensions. Approval and device setup each have a 90-second limit.
3. On reconnect, Linux checks the Mac’s TLS public key before sending application data. It can use LAN discovery to find the same Mac at a different address. The [proof](../internal/input/pairing.go) signs TLS exporter data bound to this connection, operation and screen position. A fresh host certificate or a refreshed setup code does not end the pairing.
4. **Pause sharing**, quitting, or stopping the host retains authorization. **Unpair** on either device revokes it. If the Mac is offline, Linux deletes its private key and queues a signed removal notice. That notice can only revoke the old public key. If Linux is offline when the Mac unpairs, it clears its saved record when it next contacts that Mac.

The Mac stores `host-key.der` and `input-viewer.json` in `~/Library/Application Support/Remote Screen/`. A custom TLS certificate uses its own key. Linux stores its private seed, the Mac’s public key fingerprint, address, position, key mapping and any Wayland restore token in `$XDG_CONFIG_HOME/Remote Screen Viewer/input-mac.json` (normally under `~/.config`). Neither pairing record stores the eight-digit setup code or six-digit comparison number. The Mac’s existing setup code for new connections is stored separately. Keep the keys private. Changing the Mac’s TLS key requires a new pairing.

If the Mac asks for Accessibility after an update, open **System Settings → Privacy & Security**. Look for **Accessibility** or **Device Control and Data Access**. If a previous build still appears enabled, remove its entry and add the current Remote Screen app from Applications. Reopen the app if requested. The pairing survives permission changes.

## Native input

The Mac uses an active [Quartz event tap](https://developer.apple.com/documentation/coregraphics/cgevent/tapcreate(tap:place:options:eventsofinterest:callback:userinfo:)) with [Accessibility permission](https://support.apple.com/guide/mac-help/allow-accessibility-apps-to-access-your-mac-mh43185/mac). The callback passes local events through while the Mac has focus. While Linux has focus, it suppresses those events locally and forwards physical keys, buttons, motion and scrolling. Unsupported media and system keys are outside the mapping. Linux supplies the keyboard layout and repeat settings. The application does not log key contents.

During a switch to Linux, the Mac [disconnects mouse movement from the cursor](https://developer.apple.com/library/archive/documentation/GraphicsImaging/Conceptual/QuartzDisplayServicesConceptual/Articles/MouseCursor.html) and parks the hidden cursor inside the display it left. If macOS moves it while the host is in the background, the tap restores that position after forwarding the movement or drag. Returning, stopping sharing or losing the connection restores the Mac pointer and reconnects the mouse.

Each connected PC has its own tap and router. They share a focus lock, so the tap that holds it consumes events and the others pass them on. If a connection ends while its PC has focus, the lock is held until the Mac pointer is restored. The shortcut always returns to the Mac. From the Mac it opens the shortcut-only PC, or the last one used.

Each PC has a rectangle in the Mac’s global desktop coordinates, [arranged](../internal/input/arrange.go) around the displays, including virtual ones. Until the user moves it, a PC fills the longest free display edge on the side chosen in the viewer. The dashboard sends the position and width of a dropped PC. The Mac settles it against the nearest screen without covering another, then saves it in `input-viewer.json`. Viewers are not told, so this works with older ones. Connected PCs are placed before disconnected ones. A saved place that does not fit the current displays is adjusted without being overwritten.

[The router](../internal/input/router.go) crosses where a display touches a PC’s rectangle. Crossing requires an outward push for 100 ms. The first and last 24 points of an edge are protected. The router avoids crossing while dragging or holding a key, and maps the position through the rectangle’s scale. Where two PCs touch, the first one gives up focus and restores the Mac pointer. The second takes over on the next movement at least 20 ms later. If no movement follows within a second, control stays on the Mac. The fixed shortcut also works when edge switching is disabled. Returning by shortcut releases held input on Linux without waiting for a network acknowledgment on the Mac.

- **Wayland** uses the [Remote Desktop portal](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.RemoteDesktop.html) for pointer and keyboard permission only. When available, [libei](https://libinput.pages.freedesktop.org/libei/) supplies logical regions over the portal’s EIS connection. For paired devices, version 2 portals can return a single-use restore token. The viewer stores the replacement after each grant. No screencast is requested. GNOME can replace its virtual keyboard when loading a keymap. Only held modifiers are restored on the replacement device.
- **Relative Wayland sessions** use relative movement when the compositor supplies no absolute regions, or the portal’s input notification methods when EIS is unavailable. Use the shortcut to return because the Mac cannot locate the Linux pointer.
- **X11** uses [XTEST](https://www.x.org/releases/current/doc/libXtst/xtestlib.html) and the root-window dimensions. Unexpected pointer displacement detected while Linux has focus ends the session. Xwayland is excluded when the desktop identifies itself as Wayland. Physical Linux input is not monitored globally. Choose **Pause sharing** to release input.

## Transport and recovery

The [ordered protocol](../internal/input/input.go) uses the existing HTTPS port and a separate `/input` WebSocket. A bounded queue keeps the Mac callback independent of network writes. The host can coalesce adjacent absolute positions, retaining the position before a click. It preserves relative deltas and key and button transitions. The viewer sends desktop dimensions and heartbeat replies. It validates focus and press/release order before injecting events.

Both peers check heartbeats every 200 ms with a one-second timeout. On leave or exit the viewer releases held buttons and keys in reverse order. The Mac restores its cursor and stops interception when capture ends. A lost connection, a full queue, Mac lock or secure input, a reported Linux screen lock, permission loss or a detected display layout change ends the session. If using extra displays too, connect and arrange them before starting input sharing. Linux lock notification support varies by desktop. Paired devices reconnect automatically with control on the Mac. A denied or revoked Linux permission pauses sharing. Resume from the viewer when ready.

## Validation

| Check | Result |
| --- | --- |
| Go and JavaScript tests | Pairing, rejection, expiry of stale approval IDs, four occupied display slots, timeout, cleanup, focus, switch geometry, modifier mapping, UI controls and dashboard updates passed. |
| Remembered pairing | Tests cover TLS key changes, replay rejection, pausing, automatic recovery after lock, and revocation from either device. An offline removal was delivered after reconnection and could not revoke a later pairing. |
| Local 1.4.0 build on a Mac and Surface Pro | The Apple Development signed host and X11 viewer returned to ready after separate restarts. The Mac generated a fresh certificate. Linux started with only the `viewer` argument. Neither restart needed a code or number comparison. |
| Mac pointer capture | The native callback test checks movement and drag suppression, drift correction, balanced cursor operations and cleanup on cancellation or tap failure. The test uses in-memory events and leaves the desktop cursor alone. |
| Mac → Linux X11 on physical hardware | With the patched Mac host and the 1.3.0 viewer, the Linux pointer changed position 88 times across 126 samples while Linux had control. The Mac pointer stayed at its parked position throughout those samples. Control returned to the Mac and the session stayed connected. |
| Mac → GNOME Wayland | In-memory Quartz events on macOS went through the real callback, secure socket, Linux desktop viewer, portal and libei. A GTK editor in an isolated Mutter session received movement, a shifted character and a click. Edge return, shortcut return and loss of the portal service ended remote control as expected. |
| Wayland device checks | Tested a denied request, a new grant, keyboard replacement, horizontal and vertical scrolling, small trackpad deltas and a relative-only connection without libei in isolated GNOME sessions. |
| X11 | Isolated Debian Xvfb tests checked the pointer location and held key and mouse button state, including release after disconnection. |
| Packaged apps | The Linux x64 ZIP received simulated Mac input on Debian 12 X11 and Debian 13 GNOME Wayland. The production Mac host declined a request from the packaged Linux viewer and retained zero sessions. The universal app signature, DMG and ZIP integrity checks passed. |

Run `go test -race ./...` and `node --test tests/*.test.js` on macOS. For the XTEST integration check, use an **isolated** Linux test environment with Xvfb, xauth and libxtst6 installed. The test generates real input inside that display.

```sh
xvfb-run -a env REMOTE_SCREEN_TEST_XVFB=1 go test -count=1 -run TestXTestOnVirtualDisplay ./internal/input
```

The automated Mac tests use synthetic events, with cursor operations stubbed. A separate Mac check used real cursor operations to verify drift correction during a simulated drag and restoration on return. Before release, verify physical mouse movement with the signed Mac host and a Linux computer. Cross through an edge and switch with the shortcut while another Mac app is active. Confirm that only the Linux pointer moves, including during a drag. Check that the Mac cursor returns when you switch back or stop sharing. Check mixed monitor scales, key repeat and trackpad feel. Interrupt Wi-Fi while holding Shift and a mouse button and confirm both release. Test physical lock and sleep on both machines, plus KDE and other compositor versions.

## Design references

| Product | Useful behavior | Decision for Remote Screen |
| --- | --- | --- |
| [Apple Universal Control](https://support.apple.com/en-us/102459) and [ASUS GlideX](https://www.asus.com/support/faq/1046840/) | Each distinguishes extending a desktop from controlling apps on another device. | Explain where the apps run. Keep the same discovery and pairing flow for both choices. |
| [Logitech Flow](https://www.logitech.com/en-us/discover/a/flow-setup) | The keyboard follows the mouse. Users who trigger switches accidentally can require Ctrl at the edge. | Move both together. Offer a shortcut-only option for people who frequently work at the edge. |
| [PowerToys Mouse Without Borders](https://learn.microsoft.com/en-us/windows/powertoys/mouse-without-borders) | Corner protection, shortcuts to switch computers and an option to suspend edge switching in full-screen apps. | Protect corners and provide a local return shortcut from day one. Add app exclusions if needed. |
| [Synergy](https://symless.com/synergy/features) | Switch delay, lock to screen and modifier remapping. | Start with a short deliberate push. Let Linux users swap Command and Control. |
| [Deskflow](https://github.com/deskflow/deskflow) and [Lan Mouse](https://github.com/feschber/lan-mouse) | Their platform support depends on native input APIs and Linux desktop capabilities. | Check host capture and viewer control separately. Video support alone tells us little about either. |
