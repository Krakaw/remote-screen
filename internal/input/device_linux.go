package input

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portal     = "org.freedesktop.portal.Desktop"
	desktop    = "org.freedesktop.portal.RemoteDesktop"
	sessionAPI = "org.freedesktop.portal.Session"
	requestAPI = "org.freedesktop.portal.Request"
)

var (
	errPortal  = errors.New("Wayland needs a Remote Desktop portal. Check the GNOME or KDE portal installation.")
	errRevoked = errors.New("Linux ended input access. Unlock the desktop and reconnect.")
)

type linuxDevice struct {
	Device
	bus     *dbus.Conn
	signals chan *dbus.Signal
	session dbus.ObjectPath
}

// Never use XTEST on Xwayland. Its X server cannot control native Wayland
// windows and the compositor must be allowed to decide whether to grant access.
func Open(ctx context.Context) (Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wayland := os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
	d := &linuxDevice{}
	var err error
	if wayland || os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		d.bus, err = dbus.ConnectSessionBus()
		if err != nil && wayland {
			return nil, errPortal
		}
	}
	if d.bus != nil {
		d.signals = make(chan *dbus.Signal, 16)
		d.bus.Signal(d.signals)
		for _, iface := range []string{"org.freedesktop.ScreenSaver", "org.gnome.ScreenSaver"} {
			if err := d.bus.AddMatchSignalContext(ctx, dbus.WithMatchInterface(iface), dbus.WithMatchMember("ActiveChanged")); err != nil {
				d.Close()
				return nil, errRevoked
			}
		}
	}
	if wayland {
		d.Device, err = d.openPortal(ctx)
	} else {
		d.Device, err = openX()
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *linuxDevice) Close() {
	if d.Device != nil {
		d.Device.Close()
	}
	if d.bus != nil {
		if d.session != "" {
			d.bus.Object(portal, d.session).Go(sessionAPI+".Close", dbus.FlagNoReplyExpected, nil)
		}
		d.bus.RemoveSignal(d.signals)
		d.bus.Close()
	}
}

func (d *linuxDevice) revoked(signal *dbus.Signal) bool {
	if signal == nil {
		return true
	}
	switch signal.Name {
	case sessionAPI + ".Closed":
		return signal.Path == d.session
	case "org.freedesktop.ScreenSaver.ActiveChanged", "org.gnome.ScreenSaver.ActiveChanged":
		return len(signal.Body) == 1 && signal.Body[0] == true
	case "org.freedesktop.DBus.NameOwnerChanged":
		return len(signal.Body) == 3 && signal.Body[0] == portal && signal.Body[1] != ""
	}
	return false
}

func (d *linuxDevice) Check() error {
	for {
		select {
		case sig := <-d.signals:
			if d.revoked(sig) {
				return errRevoked
			}
		default:
			if d.bus != nil && d.bus.Context().Err() != nil {
				return errRevoked
			}
			return d.Device.Check()
		}
	}
}

type options = map[string]dbus.Variant

func token() string {
	var b [12]byte
	rand.Read(b[:])
	return "rs" + hex.EncodeToString(b[:])
}

// The portal replies asynchronously. Listen before making any calls so a
// fast response cannot arrive between the method return and registration.
func (d *linuxDevice) request(ctx context.Context, obj dbus.BusObject, method string, opts options, args ...any) (options, error) {
	opts["handle_token"] = dbus.MakeVariant(token())
	var handle dbus.ObjectPath
	if err := obj.CallWithContext(ctx, desktop+"."+method, 0, append(args, opts)...).Store(&handle); err != nil {
		return nil, errPortal
	}
	for {
		select {
		case <-ctx.Done():
			d.bus.Object(portal, handle).Go(requestAPI+".Close", dbus.FlagNoReplyExpected, nil)
			return nil, errors.New("Linux input permission cancelled or expired.")
		case sig := <-d.signals:
			if d.revoked(sig) {
				return nil, errRevoked
			}
			if sig.Path != handle || sig.Name != requestAPI+".Response" || len(sig.Body) != 2 {
				continue
			}
			results, ok := sig.Body[1].(options)
			if !ok || sig.Body[0] != uint32(0) {
				return nil, errors.New("Linux declined input access. Allow both keyboard and pointer to share.")
			}
			return results, nil
		}
	}
}

func (d *linuxDevice) openPortal(ctx context.Context) (Device, error) {
	for _, iface := range []string{requestAPI, sessionAPI} {
		if d.bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(portal), dbus.WithMatchInterface(iface)) != nil {
			return nil, errPortal
		}
	}
	if d.bus.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, portal)) != nil {
		return nil, errPortal
	}
	obj := d.bus.Object(portal, "/org/freedesktop/portal/desktop")
	res, err := d.request(ctx, obj, "CreateSession", options{"session_handle_token": dbus.MakeVariant(token())})
	if err != nil {
		return nil, err
	}
	// Historical portal versions return the session object path as a string.
	switch v := res["session_handle"].Value().(type) {
	case string:
		d.session = dbus.ObjectPath(v)
	case dbus.ObjectPath:
		d.session = v
	}
	if !d.session.IsValid() {
		return nil, errPortal
	}
	const keyboardAndPointer uint32 = 3
	_, err = d.request(ctx, obj, "SelectDevices", options{"types": dbus.MakeVariant(keyboardAndPointer)}, d.session)
	if err != nil {
		return nil, err
	}
	res, err = d.request(ctx, obj, "Start", options{}, d.session, "")
	if err != nil {
		return nil, err
	}
	devices, _ := res["devices"].Value().(uint32)
	if devices&keyboardAndPointer != keyboardAndPointer {
		return nil, errors.New("Allow both keyboard and pointer in the Linux sharing dialog.")
	}
	// EIS supplies logical monitor regions without requesting screen content.
	// Once the portal hands out an EIS fd it forbids mixing Notify* calls.
	if api, err := loadEI(); err == nil {
		var fd dbus.UnixFD
		if obj.CallWithContext(ctx, desktop+".ConnectToEIS", 0, d.session, options{}).Store(&fd) == nil {
			return api.connect(ctx, int(fd))
		}
	}
	return &relativeDevice{obj: obj, session: d.session}, nil
}

// Version 1 portals support relative pointer motion without a ScreenCast.
type relativeDevice struct {
	obj     dbus.BusObject
	session dbus.ObjectPath
	failed  bool
}

func (*relativeDevice) Screen() Screen { return Screen{} }
func (*relativeDevice) Check() error   { return nil }
func (*relativeDevice) Close()         {}

func (d *relativeDevice) Send(e Event) error {
	if d.failed {
		return errRevoked
	}
	var method string
	var args []any
	opts := options{}
	state := uint32(0)
	if e.Down {
		state = 1
	}
	switch e.Type {
	case Move:
		method, args = "PointerMotion", []any{float64(e.X), float64(e.Y)}
	case Key:
		method, args = "KeyboardKeycode", []any{int32(e.Code), state}
	case Button:
		method, args = "PointerButton", []any{int32(e.Code), state}
	case Scroll:
		// The portal distinguishes wheel steps from pixel-precise
		// touchpad motion. A zero delta ends a continuous gesture.
		switch {
		case e.X == 0 && e.Y != 0 && e.Y%120 == 0:
			method, args = "PointerAxisDiscrete", []any{uint32(0), int32(e.Y / 120)}
		case e.Y == 0 && e.X != 0 && e.X%120 == 0:
			method, args = "PointerAxisDiscrete", []any{uint32(1), int32(e.X / 120)}
		default:
			method, args = "PointerAxis", []any{float64(e.X) / 3, float64(e.Y) / 3}
			if e.X == 0 && e.Y == 0 {
				opts["finish"] = dbus.MakeVariant(true)
			}
		}
	default:
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := d.obj.CallWithContext(ctx, desktop+".Notify"+method, 0, append([]any{d.session, opts}, args...)...).Err; err != nil {
		// Close the session promptly. Repeating a stalled D-Bus call for
		// every held key during cleanup can otherwise take many seconds.
		d.failed = true
		return errRevoked
	}
	return nil
}
