# Remote Screen · Viewer

Open Remote Screen on both computers. Choose **Host** on the primary computer and **Viewer** on the extra one. Both roles are included in the same executable. See the [host setup](README.md#host-setup) to prepare a computer for hosting. Use a trusted local network. **Extra monitor** displays the host desktop. On Windows and Linux, [Share mouse and keyboard](#share-mouse-and-keyboard) lets you control that computer’s apps from a Mac. Audio is unsupported.

## Install

Get the [latest release](https://github.com/Krakaw/remote-screen/releases/latest) or open the host’s viewer address in a browser and select **Download desktop app** if available. Click the OS name for other systems. On macOS, open the DMG and drag Remote Screen to Applications. For ZIP downloads, extract the entire archive and keep the accompanying files together. Viewer mode does not need a virtual display driver or screen recording permission.

- **macOS 13+, Apple silicon or Intel** — Open **Remote Screen.app**. Allow local network access when prompted. The bundle includes the viewer and uses system VideoToolbox and Metal. The default build is ad hoc signed and has no Apple notarization.
- **Windows x64** — The [installer](README.md#install) includes SDL2. For an extra monitor or the ZIP, install the complete [GStreamer MSVC x86-64 runtime](https://gstreamer.freedesktop.org/download/) version 1.22 or newer. Add its `bin` folder to PATH or set `GSTREAMER_1_0_ROOT_MSVC_X86_64` to the installation directory. Place the 64-bit `SDL2.dll` from the [SDL2 Windows runtime](https://github.com/libsdl-org/SDL/releases?q=SDL2) beside `remote-screen-windows-x64.exe`. Start the executable and choose **Viewer**. Use a fresh terminal to see startup errors.
- **Linux x64** — Both modes require SDL2. For an extra monitor, also install GStreamer 1.22 or newer with the H.264 parser and decoder plugins. On Debian or Ubuntu, run the commands below as a regular desktop user. X11 and Wayland use the same viewer binary.

```sh
sudo apt install libsdl2-2.0-0 gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-libav
chmod +x remote-screen-linux-x64
./remote-screen-linux-x64
```

On Intel graphics, also install `intel-media-va-driver-non-free` for hardware decoding. Ubuntu's default `intel-media-va-driver` lacks the video processor the viewer needs, so it uses software decoding instead. Press **D** while connected to check **Decoder**.

The Windows and Linux builds use a shared GStreamer decoder and SDL2 renderer. They attempt hardware decoding before software fallback. Each decoded frame passes through system memory for texture upload. The Linux build has passed a Debian software decoding test with a virtual display. On a Windows PC with GStreamer 1.28, the headless viewer decoded a 1080p test pattern in hardware. Physical Linux desktops and Windows rendering still need verification.

## Pair

1. Choose **Viewer** and wait a few seconds for nearby hosts to appear below **Connect display**. Use the arrow to cycle through multiple hosts. Click **Use** with the address shown on your host, then type its pairing code. For older hosts or networks that block multicast, paste the **Viewer address** with Cmd+V or Ctrl+V. A link containing a pairing code fills both fields. Otherwise enter the eight digits manually. A bare IPv4 address uses port 8484. Use the host's LAN address, since 127.0.0.1 refers to the viewing computer.
2. Check the resolution. The viewer selects a supported size based on the monitor at launch. Use the arrows to change it. On a Mac host, choose **Larger Mac text and controls (2×)** at 2560 × 1440 or 2560 × 1600 for a larger workspace scale. A Windows host uses the resolution provisioned in its display settings.
3. Click **Connect display**. For the host's generated certificate, compare **all** SHA-256 digits with **Verify the host certificate** on the host dashboard. Click **Fingerprint matches** only if identical. Approval lasts for this connection. The host generates a fresh certificate at restart. A system-trusted certificate matching the host needs no manual approval. The viewer requires HTTPS.
4. Arrange the new screen in the host's display settings. Move a window onto it using the host mouse. Close the viewer or click **Disconnect** to release its slot. Use **Switch role** on the pairing screen to return to the role picker. After disconnecting, the code stays in the viewer until you change hosts, switch roles or quit. Click **Connect display** to reconnect.

## Share mouse and keyboard

This mode needs the desktop app on both computers. The browser remains a display viewer. Use the Windows or Linux app in a logged-in desktop session as your regular user. Windows needs `SDL2.dll` beside the executable. On Debian or Ubuntu, install `libsdl2-2.0-0`. Input sharing skips GStreamer.

| Session | Input support |
| --- | --- |
| Windows | Built in, with no permission prompt. Windows blocks input to apps running as administrator unless Remote Screen also runs as administrator. UAC prompts need the PC’s own keyboard and pause sharing until dismissed. So does the lock screen, unless you [install the unlock service](#unlock-a-windows-pc-from-the-mac). Windows may hide the pointer if no mouse is attached. |
| X11 | Install `libxtst6`. The X server needs the XTEST extension. |
| Wayland | Use a desktop with the Remote Desktop portal, such as GNOME with `xdg-desktop-portal-gnome`. Install `libei1` where available for precise pointer placement and edge return. Older portals may offer only relative movement. Minimal systems also need the desktop’s graphics drivers, typically `libegl1` and `libgl1`. |

1. On the Mac, choose **Host** and keep its window or dashboard open. Use the normal HTTPS host. Sharing is unavailable in test-pattern and plain HTTP modes.
2. On the PC, choose **Viewer → Share mouse and keyboard**. Pick which side of the Mac its screen is on. You can [set the exact position](#arrange-screens) on the Mac later. Choose **Shortcut only** to disable automatic switching at the edges.
3. Select the Mac or paste its viewer address. Enter the eight-digit code and click **Pair and share**. If asked, compare the full SHA-256 fingerprint with the Mac before sending your code.
4. Compare the new six-digit number on both screens. On the Mac, check the requesting address and position, then choose **Numbers match · Pair** only if you recognize the request. This authorizes that viewer for future connections.
5. On Wayland, enable remote interaction and allow both keyboard and pointer. On the Mac, grant **Accessibility** or **Device Control and Data Access** to Remote Screen or the launching terminal in **System Settings → Privacy & Security** if prompted. Reopen the app if requested. Operating system permissions are separate from the saved pairing.

To resume at sign-in, open **Settings…** on both computers and enable **Start Remote Screen at login** on each. On the PC, select **Start minimized** to keep the viewer in the taskbar. The Mac can keep a paired host in the menu bar. [Start at login](README.md#start-at-login) explains each option.

The Mac has control first. Minimize the viewer and keep your other apps open. Press **Ctrl + Option + Space** on the Mac to switch either way. You can also push briefly through the edge where the screens touch, away from corners, with no keys or buttons held. To return, push back across the same boundary. If the viewer says to use the shortcut, its desktop supplies relative motion only.

Both windows indicate which computer receives input. The Mac menu bar also shows **Mac** or **PC** while sharing. The PC uses its own keyboard layout. Command maps to Super or the Windows key, Option to Alt and Control to Ctrl. Choose **Swap Command and Control on this PC** before pairing to use Command+C for Ctrl+C and Control for Super or the Windows key.

With both apps updated, the computers remember each other. Open the apps again after quitting, or let them reconnect after network interruptions, sleep or a screen lock. Each connection starts with control on the Mac. No new setup code, certificate comparison or six-digit check is needed for that pairing. Older versions can share for one session and require approval again.

- **Pause sharing** on the PC releases input while keeping the pairing. Adjust the position or key mapping, then choose **Resume sharing**. To use the PC as a display, choose **Extra monitor**. On the Mac, **Stop hosting** ends the current session and keeps the pairing.
- To add another PC, choose **Pair another** on the Mac for the code and pair from that PC. Two PCs on the same side get separate places, which you can [rearrange](#arrange-screens). Only one connected PC can use **Shortcut only**.
- **Unpair** on the PC or **Unpair PC** on the Mac removes authorization. Pair again to share with that computer. If a device is offline, the other end learns about the removal on the next contact.
- If Linux revokes desktop access, choose **Resume sharing** and approve the system prompt. Some Wayland desktops may ask for permission each session. If the Mac’s identity changes, verify why before unpairing and pairing again.

To preselect the position, run `./remote-screen-linux-x64 viewer -input right`. Other values are `left`, `above`, `below` and `shortcut`. A plain `viewer` launch resumes a saved pairing. For an extra monitor, use `viewer -host ADDRESS` or choose **Extra monitor** after pausing. Headless input sharing is unavailable. Windows, files and clipboard contents stay on their original computer.

### Arrange screens

On the Mac, click **Arrange screens** in the host window, or open the dashboard. It shows your Mac displays and each paired PC.

1. Drag a PC to where it sits on your desk. When you let go, it settles against the nearest screen. The change applies immediately and is saved on the Mac.
2. Drag the PC’s bottom-right corner to match its real size next to your displays. The pointer then crosses at the same height on both screens.

- The pointer crosses only where two screens touch. It can also go straight from one PC to another.
- To fine-tune a PC, select it and use the arrow keys. Each press moves it 10 points, or 100 with **Shift**.
- If you unplug a Mac display or a neighboring PC disconnects, the PC moves next to a remaining screen. It returns to its saved place when the other screen comes back.
- Choosing a different side on the PC clears the saved place.
- A PC with several monitors appears as one rectangle around all of them.

### Unlock a Windows PC from the Mac

Windows only accepts lock screen input from a system service. The Windows installer adds it if you select **Unlock this PC from a Mac**. For the ZIP, open a terminal with **Run as administrator** in the app’s folder and run:

```
.\remote-screen-windows-x64.exe unlock install
```

Pair the PC with the Mac and leave Remote Screen running. After the PC locks, control returns to the Mac and sharing reconnects within a few seconds. Switch to the PC and type your PIN or password. Sharing continues through the unlock.

- While the PC is locked, anyone using the paired Mac, and any program running in your Windows account, can type on its lock screen. They still need your PIN or password.
- The service refuses input once the PC is unlocked, so UAC prompts still need the PC’s own keyboard.
- It cannot sign in after a restart or sign-out, because Remote Screen is not running yet. It does not send Ctrl+Alt+Del or wake a sleeping PC.
- App updates do not replace the service. Run the installer or the install command again to update it, or `unlock uninstall` to remove it. Errors appear in Event Viewer under **Windows Logs → Application**, source **RemoteScreenUnlock**.

## Viewing controls

When you enter full screen in the desktop app, an updated Mac host matches the available viewing area and chooses 1× or 2× Retina scaling. This works with **F** and the Mac window’s green button. Leaving full screen restores your pairing screen settings without disconnecting. Older hosts keep the selected mode.

Move the viewing computer's mouse to reveal controls. The host pointer appears separately.

| Key | Action |
| --- | --- |
| F | Toggle full screen. With an updated Mac host the desktop matches the viewing area automatically. |
| N | Toggle aspect fit and 1:1 pixels. A larger source is cropped in 1:1 mode. |
| M | Cycle Auto, Desktop and Smooth video. The viewer remembers this preference locally. |
| D | Toggle diagnostics. |
| Esc | Disconnect or cancel pairing. |

Use **Smooth video** for sustained playback on uneven Wi-Fi. It targets 75 ms of buffering. **Desktop** targets 30 ms for quicker interaction. **Auto** switches based on sustained motion. Stable 256-pixel tiles sharpen independently as lossless updates arrive. A still desktop can show zero fps.

On a Mac, press **D** and check **Decoder** and **Video size**. With compatible Mac hardware, the desktop apps select HEVC automatically and send the full Retina pixel dimensions. The viewer can reconnect once with H.264 if HEVC fails. This can briefly remove the virtual display. The `-software` option always uses H.264.

Diagnostics show submissions to the renderer, video bitrate, queue depth, decoder, decode time, loss and tile coverage. Receive-to-submit measures time from the last packet of a frame until the viewer selects it for rendering. On macOS, receive-to-display uses Metal’s presentation timestamp and includes the wait for display. These figures exclude capture, encoding and network transit. A dash means a sample is unavailable.

## Troubleshooting

- If pairing works but no image appears, check that the host accepts TCP 8484 and UDP 8485–8500 from the local network. Check Wi-Fi client isolation. Test with a host started using `-test-pattern` to separate capture issues from connection issues.
- If hardware decoding fails, launch the viewer with `viewer -software`. On Windows and Linux check for the GStreamer `h264parse` and `avdec_h264` plugins. If the viewer falls behind, try 1920 × 1080 or a wired connection.
- To start with diagnostics and full screen, pass `viewer -stats -fullscreen`. On macOS the executable is `Remote Screen.app/Contents/MacOS/remote-screen`. Use `viewer -help` for all viewer flags.
- For a receiver-only test, run the following with the real host address and verified fingerprint. Enter the eight digits on standard input. When running this interactively the terminal may echo the code. Keep the code out of command arguments. The report skips a three-second warmup and measures frame selection without drawing a window.

```sh
./remote-screen-linux-x64 viewer -headless -host 192.168.1.20:8484 -fingerprint VERIFIED_SHA256 -size 1920x1080 -playback video -duration 65s
```
