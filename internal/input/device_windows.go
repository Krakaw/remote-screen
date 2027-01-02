package input

import (
	"context"
	"errors"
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
}

func Open(ctx context.Context) (Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkSession(); err != nil {
		return nil, err
	}
	var delay, speed uint32 = 1, 31
	systemParameters.Call(0x16, 0, uintptr(unsafe.Pointer(&delay)), 0)
	systemParameters.Call(0x0a, 0, uintptr(unsafe.Pointer(&speed)), 0)
	// Delay 0-3 is 250 ms to 1 s. Speed 0-31 is about 2.5 to 30 per second.
	rate := 2.5 + float64(min(speed, 31))*27.5/31
	return &windowsDevice{size: dimensions(), repeat: repeater{
		send:     sendKey,
		delay:    time.Duration(min(delay, 3)+1) * 250 * time.Millisecond,
		interval: time.Duration(float64(time.Second) / rate),
	}}, nil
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
	// WTSINFOEXW up to SessionFlags, where zero means locked.
	var info *struct{ level, _, id, state, flags uint32 }
	var n uint32
	ok, _, _ := querySession.Call(0, 0xffffffff, 25, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || info == nil {
		return nil
	}
	defer freeSession.Call(uintptr(unsafe.Pointer(info)))
	if uintptr(n) >= unsafe.Sizeof(*info) && info.level == 1 && info.flags == 0 {
		return ErrLocked
	}
	return nil
}

func (d *windowsDevice) Screen() Screen { return d.size }
func (d *windowsDevice) Close()         { d.repeat.stop() }

func (d *windowsDevice) Check() error {
	if dimensions() != d.size {
		return errors.New("Windows display layout changed. Reconnect to share again.")
	}
	return checkSession()
}

func inject(in unsafe.Pointer) error {
	if n, _, _ := sendInput.Call(1, uintptr(in), unsafe.Sizeof(mouseInput{})); n == 1 {
		return nil
	}
	if err := checkSession(); err != nil {
		return err
	}
	return errors.New("Windows blocked the input. Reconnect to share again.")
}

func mouse(in mouseInput) error { return inject(unsafe.Pointer(&in)) }

func sendKey(e Event) error {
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
	return inject(unsafe.Pointer(&in))
}

func (d *windowsDevice) Send(e Event) error {
	switch e.Type {
	case Enter, Leave:
		d.repeat.stop()
	case Key:
		return d.repeat.key(e)
	case Move:
		// Absolute motion over the whole virtual desktop.
		return mouse(mouseInput{x: absolute(e.X, d.size.Width), y: absolute(e.Y, d.size.Height), flags: 0xc001})
	case Button:
		in := [...]mouseInput{{flags: 2}, {flags: 8}, {flags: 0x20}, {flags: 0x80, data: 1}, {flags: 0x80, data: 2}}[e.Code-272]
		if !e.Down {
			in.flags <<= 1
		}
		return mouse(in)
	case Scroll:
		// Positive Y scrolls down here and up in Windows.
		if e.Y != 0 {
			if err := mouse(mouseInput{flags: 0x800, data: uint32(int32(-e.Y))}); err != nil {
				return err
			}
		}
		if e.X != 0 {
			return mouse(mouseInput{flags: 0x1000, data: uint32(int32(e.X))})
		}
	}
	return nil
}
