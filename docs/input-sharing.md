# Share a Mac’s mouse and keyboard with Linux

The native Linux viewer offers two choices. [Setup and controls](../VIEWER.md#share-mouse-and-keyboard) cover pairing, permissions and the switch shortcut.

| Viewer choice | Where apps run | Settings | Action |
| --- | --- | --- | --- |
| Extra monitor (default) | Host | Resolution and scale | Connect display |
| Share mouse and keyboard | Linux viewer | Position relative to the Mac, optional Command/Control swap | Request sharing |

For example, put the Linux laptop to the right of a Mac. Choose **Share mouse and keyboard → Right** on the laptop and approve on the Mac. Push through the Mac’s right edge, click in a Linux editor and type. Push back through the laptop’s left edge or use **Ctrl + Option + Space** to resume on the Mac. To drag a Mac window to the laptop, stop sharing and choose **Extra monitor**.

## Connection and consent

- The HTTPS Mac host advertises `InputSharing` through [GET /mode](../main.go). Test-pattern and HTTP hosts leave it off. The browser remains display-only. Other platforms and older hosts cannot silently start video in response to an input request.
- The viewer reuses [discovery](../internal/desktop/nearby.go) and [certificate verification](../internal/viewer/connect.go). The verified certificate is pinned for the connection. Only an explicit click on **Request sharing** can initiate this mode. The host and viewer compare a new six-digit number before each approval. The private host window and loopback dashboard show the requesting IP address and position.
- [The host](../input.go) accepts one pending or active input viewer in addition to its four display slots. It checks the same pairing code and attempt budget as display sessions. The viewer cannot approve or control the Mac. Approval and stop actions identify the particular request. Refreshing the code cancels sharing.
- [The viewer](../internal/viewer/input.go) opens the Linux device only after Mac approval. The host starts capture after Linux grants access and reports its desktop dimensions. Approval and device setup each have a 90-second limit. The Mac retains focus until the user switches. No virtual display, video stream, clipboard, file transfer or decoder is involved.

## Native input

The Mac uses an active [Quartz event tap](https://developer.apple.com/documentation/coregraphics/cgevent/tapcreate(tap:place:options:eventsofinterest:callback:userinfo:)) with [Accessibility permission](https://support.apple.com/guide/mac-help/allow-accessibility-apps-to-access-your-mac-mh43185/mac). The callback passes local events through while the Mac has focus. While Linux has focus, it suppresses those events locally and forwards physical keys, buttons, motion and scrolling. Unsupported media and system keys are outside the mapping. Linux supplies the keyboard layout and repeat settings. The application does not log key contents.

[The router](../internal/input/router.go) uses the outermost screen at the pointer’s height or width, including virtual displays. Crossing requires an outward push for 100 ms. The first and last 24 points of an edge are protected. The router avoids crossing while dragging or holding a key, and maps the position along the edge proportionally. The fixed shortcut also works when edge switching is disabled. Returning by shortcut releases held input on Linux without waiting for a network acknowledgment on the Mac.

- **Wayland** uses the [Remote Desktop portal](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.RemoteDesktop.html) for pointer and keyboard permission only. When available, [libei](https://libinput.pages.freedesktop.org/libei/) supplies logical regions over the portal’s EIS connection. No screencast is requested. GNOME can replace its virtual keyboard when loading a keymap. Only held modifiers are restored on the replacement device.
- **Relative Wayland sessions** use relative movement when the compositor supplies no absolute regions, or the portal’s input notification methods when EIS is unavailable. Use the shortcut to return because the Mac cannot locate the Linux pointer.
- **X11** uses [XTEST](https://www.x.org/releases/current/doc/libXtst/xtestlib.html) and the root-window dimensions. Unexpected pointer displacement detected while Linux has focus ends the session. Xwayland is excluded when the desktop identifies itself as Wayland. Physical Linux input is not monitored globally. Use **Stop sharing** or revoke portal access to disconnect.

## Transport and recovery

The [ordered protocol](../internal/input/input.go) uses the existing HTTPS port and a separate `/input` WebSocket. A bounded queue keeps the Mac callback independent of network writes. The host can coalesce adjacent absolute positions, retaining the position before a click. It preserves relative deltas and key and button transitions. The viewer sends desktop dimensions and heartbeat replies. It validates focus and press/release order before injecting events.

Both peers check heartbeats every 200 ms with a one-second timeout. On leave or exit the viewer releases held buttons and keys in reverse order. The Mac restores its cursor and stops interception when capture ends. A lost connection, a full queue, Mac lock or secure input, a reported Linux screen lock, permission loss or a detected display layout change ends the session. If using extra displays too, connect and arrange them before starting input sharing. Linux lock notification support varies by desktop. Reconnecting always needs approval.

## Validation

| Check | Result |
| --- | --- |
| Go and JavaScript tests | Pairing, rejection, expiry of stale approval IDs, four occupied display slots, timeout, cleanup, focus, switch geometry, modifier mapping, UI controls and dashboard updates passed. |
| Mac → GNOME Wayland | In-memory Quartz events on macOS went through the real callback, secure socket, Linux desktop viewer, portal and libei. A GTK editor in an isolated Mutter session received movement, a shifted character and a click. Edge return, shortcut return and loss of the portal service ended remote control as expected. |
| Wayland device checks | Tested a denied request, a new grant, keyboard replacement, horizontal and vertical scrolling, small trackpad deltas and a relative-only connection without libei in isolated GNOME sessions. |
| X11 | Isolated Debian Xvfb tests checked the pointer location and held key and mouse button state, including release after disconnection. |
| Packaged apps | The Linux x64 ZIP received simulated Mac input on Debian 12 X11 and Debian 13 GNOME Wayland. The production Mac host declined a request from the packaged Linux viewer and retained zero sessions. The universal app signature, DMG and ZIP integrity checks passed. |

Run `go test -race ./...` and `node --test tests/*.test.js` on macOS. For the XTEST integration check, use an **isolated** Linux test environment with Xvfb, xauth and libxtst6 installed. The test generates real input inside that display.

```sh
xvfb-run -a env REMOTE_SCREEN_TEST_XVFB=1 go test -count=1 -run TestXTestOnVirtualDisplay ./internal/input
```

The Mac tests used synthetic events, with cursor hiding and warping stubbed. Before release, verify the signed app’s Accessibility prompt, local suppression and cursor restoration using a physical Mac and a second Linux computer. Check mixed monitor scales, key repeat, dragging and trackpad feel. Interrupt Wi-Fi while holding Shift and a mouse button and confirm both release. Test physical lock and sleep on both machines, plus KDE and other compositor versions.

## Design references

| Product | Useful behavior | Decision for Remote Screen |
| --- | --- | --- |
| [Apple Universal Control](https://support.apple.com/en-us/102459) and [ASUS GlideX](https://www.asus.com/support/faq/1046840/) | Each distinguishes extending a desktop from controlling apps on another device. | Explain where the apps run. Keep the same discovery and pairing flow for both choices. |
| [Logitech Flow](https://www.logitech.com/en-us/discover/a/flow-setup) | The keyboard follows the mouse. Users who trigger switches accidentally can require Ctrl at the edge. | Move both together. Offer a shortcut-only option for people who frequently work at the edge. |
| [PowerToys Mouse Without Borders](https://learn.microsoft.com/en-us/windows/powertoys/mouse-without-borders) | Corner protection, shortcuts to switch computers and an option to suspend edge switching in full-screen apps. | Protect corners and provide a local return shortcut from day one. Add app exclusions if needed. |
| [Synergy](https://symless.com/synergy/features) | Switch delay, lock to screen and modifier remapping. | Start with a short deliberate push. Let Linux users swap Command and Control. |
| [Deskflow](https://github.com/deskflow/deskflow) and [Lan Mouse](https://github.com/feschber/lan-mouse) | Their platform support depends on native input APIs and Linux desktop capabilities. | Check host capture and viewer control separately. Video support alone tells us little about either. |
