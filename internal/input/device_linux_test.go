package input

import (
	"errors"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestLinuxRevocation(t *testing.T) {
	for _, sig := range []*dbus.Signal{
		{Name: sessionAPI + ".Closed", Path: "/ours"},
		{Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{portal, ":1.42", ""}},
		nil,
	} {
		d := linuxDevice{Device: &recorder{}, signals: make(chan *dbus.Signal, 2), session: "/ours"}
		d.signals <- &dbus.Signal{Name: sessionAPI + ".Closed", Path: "/unrelated"}
		d.signals <- &dbus.Signal{Name: "org.gnome.ScreenSaver.ActiveChanged", Body: []any{false}}
		if err := d.Check(); err != nil {
			t.Fatal("unrelated session stopped sharing")
		}
		d.signals <- sig
		if !errors.Is(d.Check(), errRevoked) {
			t.Fatal("missed revocation", sig)
		}
	}
}

func TestLinuxLock(t *testing.T) {
	for _, props := range []options{
		{"Active": dbus.MakeVariant(false)},
		{"LockedHint": dbus.MakeVariant(true)},
	} {
		if !errors.Is(checkLogin(props), ErrLocked) {
			t.Fatal("accepted an already locked or inactive desktop")
		}
		d := linuxDevice{Device: &recorder{}, loginSignals: make(chan *dbus.Signal, 1)}
		d.loginSignals <- &dbus.Signal{Name: sessionProps + ".PropertiesChanged", Body: []any{loginAPI + ".Session", props, []string{}}}
		if err := d.Send(Event{Type: Enter}); !errors.Is(err, ErrLocked) {
			t.Fatal("missed session change while sharing", err)
		}
	}
	if err := checkLogin(options{"Active": dbus.MakeVariant(true), "LockedHint": dbus.MakeVariant(false)}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"org.gnome.ScreenSaver", "org.freedesktop.ScreenSaver", "org.xfce.ScreenSaver"} {
		d := linuxDevice{Device: &recorder{}, signals: make(chan *dbus.Signal, 1)}
		d.signals <- &dbus.Signal{Name: name + ".ActiveChanged", Body: []any{true}}
		if !errors.Is(d.Check(), ErrLocked) {
			t.Fatal("missed lock", name)
		}
	}
}

func TestKeyboardReplacement(t *testing.T) {
	// Mutter replaces the keyboard while loading its keymap. Modifiers
	// still held on the Mac must work on the new keyboard without retyping.
	type change struct {
		device uintptr
		code   uint32
		down   bool
	}
	var keys []change
	var pending []uintptr
	var released, started uintptr
	api := &eiAPI{
		dispatch: func(uintptr) {},
		event: func(uintptr) uintptr {
			if len(pending) == 0 {
				return 0
			}
			e := pending[0]
			pending = pending[1:]
			return e
		},
		eventType: func(e uintptr) uint32 {
			if e == 1 {
				return eiDeviceRemoved
			}
			return eiDeviceResumed
		},
		device:    func(e uintptr) uintptr { return e },
		ref:       func(d uintptr) uintptr { return d },
		freeEvent: func(uintptr) uintptr { return 0 },
		freeDevice: func(d uintptr) uintptr {
			released = d
			return 0
		},
		has:   func(_ uintptr, cap uint32) bool { return cap == eiKeyboard },
		start: func(d uintptr, _ uint32) { started = d },
		key:   func(d uintptr, code uint32, down bool) { keys = append(keys, change{d, code, down}) },
		frame: func(uintptr, uint64) {},
		now:   func(uintptr) uint64 { return 1 },
	}
	d := &eiDevice{eiAPI: api, keyboard: 1, devices: []uintptr{1}, ready: true}
	if err := d.Send(Event{Type: Enter}); err != nil {
		t.Fatal(err)
	}
	for _, down := range []bool{true, false} {
		for _, code := range []int{42, 30} {
			if err := d.Send(Event{Type: Key, Code: code, Down: down}); err != nil {
				t.Fatal(err)
			}
		}
		pending = []uintptr{1, 2}
	}
	want := []change{{1, 42, true}, {1, 30, true}, {2, 42, true}, {2, 42, false}}
	if released != 1 || started != 2 || !reflect.DeepEqual(d.devices, []uintptr{2}) || !reflect.DeepEqual(keys, want) {
		t.Fatal("unbalanced replacement", released, started, d.devices, keys)
	}
	pending = []uintptr{3}
	if !errors.Is(d.Check(), errRevoked) {
		t.Fatal("accepted an unrelated new keyboard")
	}
}

func TestWaylandScrollPrecision(t *testing.T) {
	var deltas [][2]float64
	d := &eiDevice{eiAPI: &eiAPI{
		scroll: func(_ uintptr, x, y float64) { deltas = append(deltas, [2]float64{x, y}) },
		frame:  func(uintptr, uint64) {},
		now:    func(uintptr) uint64 { return 1 },
	}}
	for _, e := range []Event{{Type: Scroll, Y: 120}, {Type: Scroll, X: -3, Y: 6}, {Type: Scroll}} {
		if err := d.Send(e); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(deltas, [][2]float64{{0, 10}, {-.25, .5}}) {
		t.Fatal("lost fractional movement", deltas)
	}
}
