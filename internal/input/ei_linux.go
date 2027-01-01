package input

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// libei's sender ABI. Use it only on the fd returned by the desktop portal.
// The client has no access to physical input or screen contents.
const (
	eiPointer  = 1
	eiAbsolute = 2
	eiKeyboard = 4
	eiScroll   = 16
	eiButton   = 32

	eiDisconnect    = 2
	eiSeatAdded     = 3
	eiSeatRemoved   = 4
	eiDeviceRemoved = 6
	eiDevicePaused  = 7
	eiDeviceResumed = 8
)

type eiAPI struct {
	newSender, unref                                func(uintptr) uintptr
	name                                            func(uintptr, string)
	setup                                           func(uintptr, int32) int32
	dispatch                                        func(uintptr)
	event, freeEvent, seat, device, ref, freeDevice func(uintptr) uintptr
	eventType                                       func(uintptr) uint32
	bind                                            func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr)
	has                                             func(uintptr, uint32) bool
	region                                          func(uintptr, uintptr) uintptr
	x, y, width, height                             func(uintptr) uint32
	start                                           func(uintptr, uint32)
	stop                                            func(uintptr)
	frame                                           func(uintptr, uint64)
	now                                             func(uintptr) uint64
	key, button                                     func(uintptr, uint32, bool)
	move, absolute, scroll                          func(uintptr, float64, float64)
}

var loadEI = sync.OnceValues(func() (api *eiAPI, err error) {
	defer func() {
		if recover() != nil {
			api, err = nil, errors.New("Incompatible libei")
		}
	}()
	lib, err := purego.Dlopen("libei.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	a := &eiAPI{}
	for name, f := range map[string]any{
		"new_sender": &a.newSender, "unref": &a.unref, "configure_name": &a.name, "setup_backend_fd": &a.setup,
		"dispatch": &a.dispatch, "get_event": &a.event, "event_unref": &a.freeEvent, "event_get_type": &a.eventType,
		"event_get_seat": &a.seat, "seat_bind_capabilities": &a.bind, "event_get_device": &a.device,
		"device_ref": &a.ref, "device_unref": &a.freeDevice, "device_has_capability": &a.has,
		"device_get_region": &a.region, "region_get_x": &a.x, "region_get_y": &a.y,
		"region_get_width": &a.width, "region_get_height": &a.height,
		"device_start_emulating": &a.start, "device_stop_emulating": &a.stop,
		"device_frame": &a.frame, "now": &a.now, "device_keyboard_key": &a.key, "device_button_button": &a.button,
		"device_scroll_delta": &a.scroll, "device_pointer_motion": &a.move, "device_pointer_motion_absolute": &a.absolute,
	} {
		purego.RegisterLibFunc(f, lib, "ei_"+name)
	}
	return a, nil
})

type eiRegion struct {
	device uintptr
	image.Rectangle
}

type eiDevice struct {
	*eiAPI
	client, keyboard, pointer, buttons, wheel uintptr
	devices                                   []uintptr
	regions                                   []eiRegion
	bounds                                    image.Rectangle
	sequence                                  uint32
	ready, revoked, active                    bool
	pressed                                   [128]bool
}

func (api *eiAPI) connect(ctx context.Context, fd int) (Device, error) {
	d := &eiDevice{eiAPI: api, client: api.newSender(0)}
	if d.client == 0 {
		unix.Close(fd)
		return nil, errPortal
	}
	d.name(d.client, "Remote Screen")
	if d.setup(d.client, int32(fd)) != 0 {
		d.Close()
		return nil, errPortal
	}
	// Give the compositor time to supply absolute devices as well as the
	// relative pointer. After negotiation the workspace is fixed per session.
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		if err := d.Check(); err != nil {
			d.Close()
			return nil, err
		}
		if d.keyboard != 0 && d.buttons != 0 && d.wheel != 0 &&
			(len(d.regions) > 0 || (d.pointer != 0 && time.Until(until) < 3*time.Second)) {
			d.ready = true
			return d, nil
		}
		select {
		case <-ctx.Done():
			d.Close()
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	d.Close()
	return nil, errors.New("The Linux compositor did not provide a keyboard and pointer.")
}

func (d *eiDevice) add(dev uintptr) {
	d.devices = append(d.devices, d.ref(dev))
	if d.has(dev, eiKeyboard) {
		d.keyboard = dev
	}
	if d.has(dev, eiButton) {
		d.buttons = dev
	}
	if d.has(dev, eiScroll) {
		d.wheel = dev
	}
	if d.has(dev, eiPointer) {
		d.pointer = dev
	}
	if d.has(dev, eiAbsolute) {
		for i := uintptr(0); ; i++ {
			region := d.region(dev, i)
			if region == 0 {
				break
			}
			x, y := int(d.x(region)), int(d.y(region))
			b := image.Rect(x, y, x+int(d.width(region)), y+int(d.height(region)))
			if !b.Empty() {
				d.regions = append(d.regions, eiRegion{dev, b})
				d.bounds = d.bounds.Union(b)
			}
		}
	}
}

// Mutter may rebuild its virtual keyboard when the desktop first loads
// a keymap. Keep the same portal session and pointer. Reapply modifiers
// still held across that transition, never replay text or shortcuts.
func (d *eiDevice) replaceKeyboard(dev uintptr) {
	if d.keyboard != 0 || !d.has(dev, eiKeyboard) || d.has(dev, eiAbsolute) || d.has(dev, eiPointer) {
		d.revoked = true
		return
	}
	d.add(dev)
	if !d.active {
		return
	}
	d.start(dev, d.sequence)
	for code, down := range d.pressed {
		if !down {
			continue
		}
		switch code {
		case 29, 42, 54, 56, 97, 100, 125, 126:
			d.key(dev, uint32(code), true)
			d.frame(dev, d.now(d.client))
		default:
			d.pressed[code] = false
		}
	}
}

func (d *eiDevice) Check() error {
	if d.revoked {
		return errRevoked
	}
	start := time.Now()

	d.dispatch(d.client)
	for {
		event := d.event(d.client)
		if event == 0 {
			if !d.ready || d.keyboard != 0 {
				return nil
			}
			if time.Since(start) > 100*time.Millisecond {
				d.revoked = true
				return errRevoked
			}
			time.Sleep(time.Millisecond)
			d.dispatch(d.client)
			continue
		}
		switch d.eventType(event) {
		case eiDeviceRemoved:
			dev := d.device(event)
			if dev == d.keyboard && dev != d.buttons && dev != d.wheel && dev != d.pointer {
				d.devices = slices.DeleteFunc(d.devices, func(id uintptr) bool { return id == dev })
				d.freeDevice(dev)
				d.keyboard = 0
			} else {
				d.revoked = true
			}
		case eiDisconnect, eiSeatRemoved, eiDevicePaused:
			d.revoked = true
		case eiSeatAdded:
			d.bind(d.seat(event), eiPointer, eiAbsolute, eiKeyboard, eiScroll, eiButton, 0)
		case eiDeviceResumed:
			if d.ready {
				d.replaceKeyboard(d.device(event))
			} else {
				d.add(d.device(event))
			}
		}
		d.freeEvent(event)
		if d.revoked {
			return errRevoked
		}
	}
}

func (d *eiDevice) Screen() Screen { return Screen{d.bounds.Dx(), d.bounds.Dy()} }

func (d *eiDevice) Close() {
	for _, dev := range d.devices {
		d.freeDevice(dev)
	}
	d.unref(d.client)
}

func (d *eiDevice) Send(e Event) error {
	if d.revoked {
		return errRevoked
	}
	var dev uintptr
	switch e.Type {
	case Enter:
		d.active = true
		d.sequence++
		for _, v := range d.devices {
			d.start(v, d.sequence)
		}
		return nil
	case Leave:
		d.active = false
		for _, v := range d.devices {
			d.stop(v)
		}
		return nil
	case Move:
		if len(d.regions) == 0 {
			dev = d.pointer
			d.move(dev, float64(e.X), float64(e.Y))
		} else {
			p := image.Pt(e.X, e.Y).Add(d.bounds.Min)
			// Stay on the last valid pixel when passing through a gap
			// between monitors of different heights.
			for _, r := range d.regions {
				if p.In(r.Rectangle) {
					dev = r.device
					break
				}
			}
			if dev == 0 {
				return nil
			}
			d.absolute(dev, float64(p.X), float64(p.Y))
		}
	case Key:
		if err := d.Check(); err != nil {
			return err
		}
		if d.pressed[e.Code] == e.Down {
			return nil
		}
		d.pressed[e.Code] = e.Down
		dev = d.keyboard
		d.key(dev, uint32(e.Code), e.Down)
	case Button:
		dev = d.buttons
		d.button(dev, uint32(e.Code), e.Down)
	case Scroll:
		dev = d.wheel
		// Mutter drops fractional discrete notches. Keep small trackpad
		// movements on the continuous axis. One wheel notch (120 wire
		// units) corresponds to ten axis units.
		if e.X == 0 && e.Y == 0 {
			return nil
		}
		d.scroll(dev, float64(e.X)/12, float64(e.Y)/12)
	default:
		return ErrProtocol
	}
	d.frame(dev, d.now(d.client))
	return nil
}
