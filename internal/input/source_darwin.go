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

func macScreens() []image.Rectangle {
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

var errPermission = errors.New("Allow Remote Screen in Mac Privacy & Security → Accessibility, then reconnect.")

// Capture owns its own run loop. The main thread can be running AppKit, the
// shared role picker, or a command-line host with no AppKit loop at all.
func Capture(ctx context.Context, side string, screen Screen, send func(Event) bool) error {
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
	r := &router{side: side, screen: screen, displays: macScreens(), send: send}
	if len(r.displays) == 0 {
		return errors.New("No active Mac display.")
	}
	h := cgo.NewHandle(r)
	defer h.Delete()
	tap := C.rsOpenTap(C.uintptr_t(h))
	if tap == nil {
		return errors.New("Check Accessibility and Input Monitoring on the Mac. Reopen Remote Screen.")
	}
	defer C.rsCloseTap(tap)
	r.emit(Event{Type: Ready})
	last := time.Now().UnixMilli()
	for ctx.Err() == nil && !r.failed {
		if C.rsRunTap(tap) == 0 {
			return errors.New("macOS stopped input sharing. Check input permissions and reconnect.")
		}
		now := time.Now().UnixMilli()
		if now-last >= 200 || now < last {
			if now-last >= 1000 || now < last || C.rsSessionAvailable() == 0 {
				return errors.New("Mac suspended, locked or using secure input. Reconnect to share again.")
			}
			if !slices.Equal(r.displays, macScreens()) {
				return errors.New("Mac display layout changed. Reconnect to share again.")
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
