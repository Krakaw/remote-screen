package input

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ApplicationServices -framework Carbon -framework Foundation
#include <CoreGraphics/CoreGraphics.h>
#include "source_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"image"
	"runtime"
	"runtime/cgo"
	"slices"
	"time"
)

// Screens lists the Mac's active displays in global desktop coordinates.
func Screens() []image.Rectangle {
	var ids [64]C.CGDirectDisplayID
	var n C.uint32_t
	if C.CGGetActiveDisplayList(C.uint32_t(len(ids)), &ids[0], &n) != 0 {
		return nil
	}
	screens := make([]image.Rectangle, 0, n)
	for _, id := range ids[:n] {
		b := C.CGDisplayBounds(id)
		x, y := int(b.origin.x), int(b.origin.y)
		screens = append(screens, image.Rect(x, y, x+int(b.size.width), y+int(b.size.height)))
	}
	return screens
}

var errPermission = errors.New("Allow Remote Screen in Mac Privacy & Security → Accessibility or Device Control and Data Access.")

// Keep the hidden pointer clear of the Dock, menu bar and hot corners. Stay
// on the display we left, and avoid a large warp when switching by shortcut.
func parkPoint(home image.Point, displays []image.Rectangle) image.Point {
	for _, b := range displays {
		if home.In(b) {
			b = b.Inset(min(160, (min(b.Dx(), b.Dy())-1)/2))
			return image.Pt(max(b.Min.X, min(home.X, b.Max.X-1)), max(b.Min.Y, min(home.Y, b.Max.Y-1)))
		}
	}
	return home
}

var macFocus focus

// Capture owns its own run loop. The main thread can be running AppKit, the
// shared role picker, or a command-line host with no AppKit loop at all.
func Capture(ctx context.Context, place func() image.Rectangle, screen Screen, send func(Event) bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if C.rsInputPermission() == 0 {
		return errPermission
	}
	if C.rsSessionAvailable() == 0 {
		return errors.New("Unlock the Mac and leave any secure text field before sharing.")
	}
	r := &router{focus: &macFocus, place: place, screen: screen, displays: Screens(), send: send}
	if len(r.displays) == 0 {
		return errors.New("No active Mac display.")
	}
	h := cgo.NewHandle(r)
	defer h.Delete()
	// Runs after rsCloseTap. Another PC must not take the cursor until this
	// one has restored it.
	defer macFocus.drop(r)
	tap := C.rsOpenTap(C.uintptr_t(h))
	if tap == nil {
		return errors.New("Check Accessibility and Input Monitoring on the Mac. Reopen Remote Screen.")
	}
	defer C.rsCloseTap(tap)
	macFocus.add(r)
	r.emit(Event{Type: Ready})
	last := time.Now().UnixMilli()
	for ctx.Err() == nil && !r.failed {
		switch C.rsRunTap(tap) {
		case C.RSCursorError:
			return errors.New("macOS couldn't hold the Mac pointer in place. Reconnect to share again.")
		case C.RSTapStopped:
			return errors.New("macOS stopped input sharing. Check input permissions and reconnect.")
		}
		now := time.Now().UnixMilli()
		if now-last >= 200 || now < last {
			if now-last >= 1000 || now < last || C.rsSessionAvailable() == 0 {
				return errors.New("Mac suspended, locked or using secure input.")
			}
			if !slices.Equal(r.displays, Screens()) {
				return errors.New("Mac display layout changed.")
			}
			last = now
		}
	}
	if r.failed {
		return errors.New("Input connection fell behind. Reconnect to share again.")
	}
	return nil
}

//export routeMacInput
func routeMacInput(handle C.uintptr_t, m *C.RSMotion) C.int {
	r := cgo.Handle(handle).Value().(*router)
	wasRemote := r.remote
	at := image.Pt(int(m.x), int(m.y))
	switch m.kind {
	case C.RSToggle:
		r.toggle(at)
	case C.RSMove:
		r.motion(at, image.Pt(int(m.dx), int(m.dy)), m.down == 0, time.Now())
	case C.RSButton:
		if m.code >= 0 && m.code <= 4 {
			r.press(272+int(m.code), m.down != 0)
		}
	case C.RSKey:
		if m.code >= 0 && int(m.code) < len(macKeys) {
			r.press(macKeys[m.code], m.down != 0)
		}
	case C.RSCapsLock:
		r.press(58, true)
		r.press(58, false)
	case C.RSScroll:
		r.emit(Event{Type: Scroll, X: int(m.dx), Y: int(m.dy)})
	}
	switch {
	case r.failed:
		return C.RSFail
	case !wasRemote && r.remote:
		park := parkPoint(r.home, r.displays)
		m.x, m.y = C.int(park.X), C.int(park.Y)
		return C.RSEnter
	case wasRemote && !r.remote:
		m.x, m.y = C.int(r.home.X), C.int(r.home.Y)
		return C.RSLeave
	case r.remote:
		return C.RSConsume
	default:
		return C.RSPass
	}
}
