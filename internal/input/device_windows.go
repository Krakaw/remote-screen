package input

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	wtsapi32         = windows.NewLazySystemDLL("wtsapi32.dll")
	sendInput        = user32.NewProc("SendInput")
	systemMetrics    = user32.NewProc("GetSystemMetrics")
	systemParameters = user32.NewProc("SystemParametersInfoW")
	openInputDesktop = user32.NewProc("OpenInputDesktop")
	closeDesktop     = user32.NewProc("CloseDesktop")
	querySession     = wtsapi32.NewProc("WTSQuerySessionInformationW")
	freeSession      = wtsapi32.NewProc("WTSFreeMemory")
)

// The 64-bit INPUT union, which is sized by its mouse member.
type mouseInput struct {
	kind, _     uint32
	x, y        int32
	data, flags uint32
	time, _     uint32
	extra       uintptr
}
type keyInput struct {
	kind, _     uint32
	key, scan   uint16
	flags, time uint32
	_           uint32
	extra       uintptr
	_           uint64
}

type windowsDevice struct {
	size   Screen
	repeat repeater

	mu sync.Mutex
	// Set while the PC is locked and the unlock service delivers the input.
	helper   *os.File
	lockedAt time.Time
}

// The session reports an unlock before Windows shows the desktop.
const unlockGrace = 2 * time.Second

func Open(ctx context.Context) (Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d := &windowsDevice{size: dimensions()}
	if sessionLocked(currentSession) {
		f, err := dialUnlock(ctx)
		if err != nil {
			return nil, err
		}
		d.helper, d.lockedAt = f, time.Now()
	} else if err := checkSession(); err != nil {
		return nil, err
	}
	var delay, speed uint32 = 1, 31
	systemParameters.Call(0x16, 0, uintptr(unsafe.Pointer(&delay)), 0)
	systemParameters.Call(0x0a, 0, uintptr(unsafe.Pointer(&speed)), 0)
	// Delay 0-3 is 250 ms to 1 s. Speed 0-31 is about 2.5 to 30 per second.
	rate := 2.5 + float64(min(speed, 31))*27.5/31
	d.repeat = repeater{
		send:     d.sendKey,
		delay:    time.Duration(min(delay, 3)+1) * 250 * time.Millisecond,
		interval: time.Duration(float64(time.Second) / rate),
	}
	return d, nil
}

func metric(index uintptr) int {
	n, _, _ := systemMetrics.Call(index)
	return int(int32(n))
}

func dimensions() Screen { return Screen{metric(78), metric(79)} }

// The lock screen and UAC prompts use a desktop that refuses our input.
func checkSession() error {
	desktop, _, _ := openInputDesktop.Call(0, 0, 1)
	if desktop == 0 {
		return ErrLocked
	}
	closeDesktop.Call(desktop)
	if locked, _ := sessionState(currentSession); locked {
		return ErrLocked
	}
	return nil
}

const currentSession = ^uint32(0)

// Only a session on screen counts. Switching users also locks the old one.
func sessionLocked(session uint32) bool {
	locked, active := sessionState(session)
	return locked && active
}

func sessionState(session uint32) (locked, active bool) {
	// WTSINFOEXW up to SessionFlags, where zero means locked.
	var info *struct{ level, _, id, state, flags uint32 }
	var n uint32
	ok, _, _ := querySession.Call(0, uintptr(session), 25, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || info == nil {
		return false, false
	}
	defer freeSession.Call(uintptr(unsafe.Pointer(info)))
	if uintptr(n) < unsafe.Sizeof(*info) || info.level != 1 {
		return false, false
	}
	return info.flags == 0, info.state == 0
}

func (d *windowsDevice) Screen() Screen { return d.size }
func (d *windowsDevice) Close() {
	d.repeat.stop()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hangUp()
}

// Caller holds d.mu.
func (d *windowsDevice) hangUp() {
	if d.helper != nil {
		d.helper.Close()
		d.helper = nil
	}
}

func (d *windowsDevice) Check() error {
	if dimensions() != d.size {
		return errors.New("Windows display layout changed. Reconnect to share again.")
	}
	unlocked, err := d.checkLock()
	if unlocked {
		// Do not repeat the Return that unlocked the PC into an app. This
		// takes the repeater's lock, so d.mu must not be held here.
		d.repeat.stop()
	}
	return err
}

// Follows an unlock without ending the session. Locking still ends it, and
// the reconnect opens the unlock service if it is installed.
func (d *windowsDevice) checkLock() (unlocked bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lockedAt.IsZero() {
		return false, checkSession()
	}
	if sessionLocked(currentSession) {
		if d.helper == nil {
			return false, ErrLocked
		}
		d.lockedAt = time.Now()
		return false, nil
	}
	if err := checkSession(); err != nil {
		if time.Since(d.lockedAt) < unlockGrace {
			return false, nil
		}
		return false, err
	}
	d.hangUp()
	d.lockedAt = time.Time{}
	return true, nil
}

func (d *windowsDevice) inject(in unsafe.Pointer) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.helper != nil {
		if askUnlock(d.helper, in) == nil {
			return nil
		}
		d.hangUp()
	}
	if n, _, _ := sendInput.Call(1, uintptr(in), unsafe.Sizeof(mouseInput{})); n == 1 {
		return nil
	}
	if time.Since(d.lockedAt) < unlockGrace {
		return nil
	}
	if err := checkSession(); err != nil {
		return err
	}
	return errors.New("Windows blocked the input. Reconnect to share again.")
}

func (d *windowsDevice) mouse(in mouseInput) error { return d.inject(unsafe.Pointer(&in)) }

func (d *windowsDevice) sendKey(e Event) error {
	scan := scanCode(e.Code)
	if scan == 0 {
		return nil
	}
	in := keyInput{kind: 1, scan: scan & 0xff, flags: 8}
	if scan > 0xff {
		in.flags |= 1
	}
	if !e.Down {
		in.flags |= 2
	}
	return d.inject(unsafe.Pointer(&in))
}

func (d *windowsDevice) Send(e Event) error {
	switch e.Type {
	case Enter, Leave:
		d.repeat.stop()
	case Key:
		return d.repeat.key(e)
	case Move:
		// Absolute motion over the whole virtual desktop.
		return d.mouse(mouseInput{x: absolute(e.X, d.size.Width), y: absolute(e.Y, d.size.Height), flags: 0xc001})
	case Button:
		in := [...]mouseInput{{flags: 2}, {flags: 8}, {flags: 0x20}, {flags: 0x80, data: 1}, {flags: 0x80, data: 2}}[e.Code-272]
		if !e.Down {
			in.flags <<= 1
		}
		return d.mouse(in)
	case Scroll:
		// Positive Y scrolls down here and up in Windows.
		if e.Y != 0 {
			if err := d.mouse(mouseInput{flags: 0x800, data: uint32(int32(-e.Y))}); err != nil {
				return err
			}
		}
		if e.X != 0 {
			return d.mouse(mouseInput{flags: 0x1000, data: uint32(int32(e.X))})
		}
	}
	return nil
}
