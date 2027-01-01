package input

import (
	"errors"
	"image"
	"sync"

	"github.com/ebitengine/purego"
)

// Use private Xlib connections, separate from SDL's window. XTEST is loaded
// only for an explicitly approved session on a native X11 desktop.
type xAPI struct {
	open         func(uintptr) uintptr
	close, flush func(uintptr) int32
	screen       func(uintptr) int32
	root         func(uintptr, int32) uintptr
	geometry     func(uintptr, uintptr, *uintptr, *int32, *int32, *uint32, *uint32, *uint32, *uint32) int32
	query        func(uintptr, *int32, *int32, *int32, *int32) int32
	key, button  func(uintptr, uint32, int32, uintptr) int32
	move         func(uintptr, int32, int32, int32, uintptr) int32
	position     func(uintptr, uintptr, *uintptr, *uintptr, *int32, *int32, *int32, *int32, *uint32) int32
}

var errXTest = errors.New("Install libxtst6 and enable XTEST in the Linux X11 session.")

var loadX = sync.OnceValues(func() (api *xAPI, err error) {
	defer func() {
		if recover() != nil {
			api, err = nil, errXTest
		}
	}()
	// libXtst depends on libX11, so dlsym on its handle finds both.
	lib, err := purego.Dlopen("libXtst.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, errXTest
	}
	a := &xAPI{}
	for name, f := range map[string]any{
		"XOpenDisplay": &a.open, "XCloseDisplay": &a.close, "XFlush": &a.flush,
		"XDefaultScreen": &a.screen, "XRootWindow": &a.root, "XGetGeometry": &a.geometry,
		"XTestQueryExtension": &a.query, "XTestFakeMotionEvent": &a.move,
		"XTestFakeButtonEvent": &a.button, "XTestFakeKeyEvent": &a.key, "XQueryPointer": &a.position,
	} {
		purego.RegisterLibFunc(f, lib, name)
	}
	return a, nil
})

type xDevice struct {
	*xAPI
	display, window uintptr
	index           int32
	size            Screen
	cursor          image.Point
	tracking        bool
	remainder       image.Point
}

func openX() (Device, error) {
	a, err := loadX()
	if err != nil {
		return nil, err
	}
	d := a.open(0)
	if d == 0 {
		return nil, errors.New("Open the viewer inside the Linux X11 desktop.")
	}
	x := &xDevice{xAPI: a, display: d, index: a.screen(d)}
	x.window = a.root(d, x.index)
	x.size = x.dimensions()
	var event, code, major, minor int32
	if a.query(d, &event, &code, &major, &minor) == 0 || x.size.Width == 0 {
		x.Close()
		return nil, errXTest
	}
	return x, nil
}

func (x *xDevice) dimensions() Screen {
	var root uintptr
	var left, top int32
	var w, h, border, depth uint32
	if x.geometry(x.display, x.window, &root, &left, &top, &w, &h, &border, &depth) == 0 {
		return Screen{}
	}
	return Screen{int(w), int(h)}
}

func (x *xDevice) Screen() Screen { return x.size }
func (x *xDevice) Close()         { x.close(x.display) }

func (x *xDevice) Check() error {
	if x.dimensions() != x.size {
		return errors.New("Linux display layout changed. Reconnect to share again.")
	}
	if x.tracking {
		var root, child uintptr
		var rx, ry, wx, wy int32
		var mask uint32
		if x.position(x.display, x.window, &root, &child, &rx, &ry, &wx, &wy, &mask) == 0 ||
			image.Pt(int(rx), int(ry)) != x.cursor {
			return errors.New("Linux pointer moved independently. Reconnect to share again.")
		}
	}
	return nil
}

func (x *xDevice) Send(e Event) error {
	d := x.display
	down := int32(0)
	if e.Down {
		down = 1
	}
	switch e.Type {
	case Enter, Leave:
		x.tracking = false
		x.remainder = image.Point{}
	case Move:
		x.tracking = true
		x.cursor = image.Pt(e.X, e.Y)
		if x.move(d, x.index, int32(e.X), int32(e.Y), 0) == 0 {
			return errXTest
		}
	case Button:
		button := [...]uint32{1, 3, 2, 8, 9}[e.Code-272]
		if x.button(d, button, down, 0) == 0 {
			return errXTest
		}
	case Key:
		// Xorg's evdev keymap reserves the first eight keycodes.
		if x.key(d, uint32(e.Code+8), down, 0) == 0 {
			return errXTest
		}
	case Scroll:
		x.remainder = x.remainder.Add(image.Pt(e.X, e.Y))
		for axis, total := range []*int{&x.remainder.Y, &x.remainder.X} {
			button := uint32(4 + 2*axis)
			steps := *total / 120
			*total %= 120
			if steps > 0 {
				button++
			} else {
				steps = -steps
			}
			for range steps {
				if x.button(d, button, 1, 0) == 0 || x.button(d, button, 0, 0) == 0 {
					return errXTest
				}
			}
		}
	}
	x.flush(d)
	return nil
}
