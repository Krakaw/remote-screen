package input

import (
	"errors"
	"image"
	"reflect"
	"testing"
	"time"
)

type recorder struct {
	events     []Event
	ScreenSize Screen
}

func (d *recorder) Screen() Screen     { return d.ScreenSize }
func (d *recorder) Check() error       { return nil }
func (d *recorder) Close()             {}
func (d *recorder) Send(e Event) error { d.events = append(d.events, e); return nil }

func TestCrossing(t *testing.T) {
	for _, tc := range []struct {
		side                    string
		edge, delta, want, home image.Point
	}{
		{Right, image.Pt(999, 200), image.Pt(10, 0), image.Pt(12, 150), image.Pt(984, 200)},
		{Left, image.Pt(0, 200), image.Pt(-10, 0), image.Pt(1187, 150), image.Pt(15, 200)},
		{Above, image.Pt(250, 0), image.Pt(0, -20), image.Pt(300, 587), image.Pt(250, 15)},
		{Below, image.Pt(250, 799), image.Pt(0, 10), image.Pt(300, 12), image.Pt(250, 784)},
	} {
		t.Run(tc.side, func(t *testing.T) {
			d := &recorder{ScreenSize: Screen{1200, 600}}
			sink := Receiver{Device: d}
			r := router{focus: &focus{}, side: tc.side, displays: []image.Rectangle{image.Rect(0, 0, 1000, 800)}, screen: d.Screen(), send: func(e Event) bool {
				if err := sink.Apply(e); err != nil {
					t.Fatal(err)
				}
				return true
			}}
			now := time.Now()
			for _, held := range []bool{true, false} {
				r.motion(tc.edge, tc.delta, !held, now)
				if len(d.events) > 0 {
					t.Fatal("switched during drag or first contact")
				}
				now = now.Add(120 * time.Millisecond)
			}
			r.motion(tc.edge, tc.delta, true, now)
			if !r.remote || r.cursor != tc.want || len(d.events) != 2 || d.events[0].Type != Enter || d.events[1].Type != Move {
				t.Fatal("incorrect entry", r.cursor, d.events)
			}
			r.press(272, true)
			back := tc.delta.Mul(-10)
			for range 3 {
				now = now.Add(120 * time.Millisecond)
				r.motion(tc.edge, back, true, now)
			}
			if !r.remote {
				t.Fatal("switched during drag")
			}
			r.press(272, false)
			for range 2 {
				now = now.Add(120 * time.Millisecond)
				r.motion(tc.edge, back, true, now)
			}
			if r.remote || r.home != tc.home || d.events[len(d.events)-1].Type != Leave {
				t.Fatal("incorrect return", r.home)
			}
		})
	}
}

func TestExposedEdgesOnly(t *testing.T) {
	r := router{side: Left, displays: []image.Rectangle{image.Rect(0, 0, 1920, 1080), image.Rect(-900, 0, 0, 720)}}
	for _, tc := range []struct {
		at   image.Point
		want bool
	}{
		{image.Pt(0, 300), false}, {image.Pt(-900, 300), true}, {image.Pt(0, 850), true},
		{image.Pt(-900, 10), false}, {image.Pt(-900, 710), false}, {image.Pt(0, 1079), false},
	} {
		if ok := !r.edge(r.axes(tc.at)).Empty(); ok != tc.want {
			t.Fatalf("exposed edge at %v = %v", tc.at, ok)
		}
	}
}

func TestShortcutReleasesAndRelativeMotion(t *testing.T) {
	d := &recorder{}
	sink := Receiver{Device: d}
	r := router{focus: &focus{}, side: Shortcut, send: func(e Event) bool {
		if err := sink.Apply(e); err != nil {
			t.Fatal(err)
		}
		return true
	}}
	r.focus.add(&r)
	at := image.Pt(10, 80)
	r.motion(at, image.Pt(2, 4), true, time.Now())
	r.press(30, true)
	if len(d.events) != 0 {
		t.Fatal("forwarded before entering")
	}
	r.toggle(at)
	r.motion(at, image.Pt(-13, 42), true, time.Now())
	r.press(42, true)
	r.press(42, true)
	r.press(272, true)
	r.toggle(image.Point{})
	r.press(42, false)
	if r.remote || r.home != at {
		t.Fatal("failed to restore focus")
	}
	want := []Event{{Type: Enter}, {Type: Move, X: -13, Y: 42}, {Type: Key, Code: 42, Down: true}, {Type: Button, Code: 272, Down: true}, {Type: Button, Code: 272}, {Type: Key, Code: 42}, {Type: Leave}}
	if !reflect.DeepEqual(d.events, want) {
		t.Fatal("incorrect sequence", d.events)
	}
}

// Deliver each event to every PC's router, as the chain of event taps does,
// until one of them consumes it.
func TestOnlyOnePCHasFocus(t *testing.T) {
	var f focus
	pc := func(side string) *router {
		r := &router{focus: &f, side: side, displays: []image.Rectangle{image.Rect(0, 0, 1000, 800)},
			screen: Screen{1200, 600}, send: func(Event) bool { return true }}
		f.add(r)
		return r
	}
	left, right := pc(Left), pc(Right)
	taps := []*router{right, left}
	now := time.Now()
	push := func(at, delta image.Point) {
		for range 3 {
			now = now.Add(120 * time.Millisecond)
			for _, r := range taps {
				was := r.remote
				if r.motion(at, delta, true, now); was || r.remote {
					break
				}
			}
		}
	}
	shortcut := func() {
		for _, r := range taps {
			was := r.remote
			if r.toggle(image.Pt(500, 400)); was != r.remote {
				break
			}
		}
	}
	check := func(step string, want *router) {
		t.Helper()
		for _, r := range taps {
			if r.remote != (r == want) {
				t.Fatal(step, "gave the wrong computer focus:", r.side, r.remote)
			}
		}
	}
	push(image.Pt(999, 400), image.Pt(10, 0))
	check("right edge", right)
	// The left PC's tap is behind the right one here. Put it in front, where
	// it sees everything meant for the right PC.
	taps = []*router{left, right}
	for range 3 {
		now = now.Add(120 * time.Millisecond)
		left.motion(image.Pt(0, 400), image.Pt(-10, 0), true, now)
	}
	check("left edge while away", right)
	shortcut()
	check("shortcut home", nil)
	shortcut()
	check("shortcut to last used", right)
	shortcut()
	push(image.Pt(0, 400), image.Pt(-10, 0))
	check("left edge", left)
	shortcut()
	shortcut()
	check("shortcut to new last used", left)

	// A connection lost while remote must not lock everyone else out.
	f.drop(left)
	taps = []*router{right}
	shortcut()
	check("shortcut after loss", right)
	shortcut()
	only := pc(Shortcut)
	taps = []*router{right, only}
	shortcut()
	check("shortcut-only PC", only)
}

func TestMacKeys(t *testing.T) {
	for code, want := range map[int]int{0: 30, 8: 46, 16: 21, 24: 13, 36: 28, 48: 15, 49: 57, 53: 1, 55: 125, 56: 42, 58: 56, 59: 29, 61: 100, 62: 97, 63: 0, 65: 83, 82: 82, 96: 63, 111: 88, 114: 110, 117: 111, 123: 105, 126: 103} {
		if macKeys[code] != want {
			t.Errorf("Mac key %d = %d, want %d", code, macKeys[code], want)
		}
	}
}

func TestReceiverRejectsInvalidInput(t *testing.T) {
	d := &recorder{ScreenSize: Screen{1280, 720}}
	sink := Receiver{Device: d}
	key := Event{Type: Key, Code: 30, Down: true}
	if sink.Apply(key) == nil {
		t.Fatal("sent key without focus")
	}
	if err := sink.Apply(Event{Type: Enter}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []Event{{Type: Enter}, {Type: Key, Code: 30}, {Type: Move, X: 1280}, {Type: Move, Y: -1},
		{Type: Scroll, Y: 1 << 30}, {Type: Button, Code: 30, Down: true}, {Type: Key, Code: 116, Down: true}, {Type: "clipboard"}} {
		if !errors.Is(sink.Apply(e), ErrProtocol) {
			t.Fatal("accepted invalid event", e)
		}
	}
	if err := sink.Apply(key); err != nil {
		t.Fatal(err)
	}
	if sink.Apply(key) == nil {
		t.Fatal("accepted a duplicate key down")
	}
	sink.Release()
	sink.Release()
	if len(d.events) != 4 || d.events[2].Down || d.events[3].Type != Leave {
		t.Fatal("release was not idempotent", d.events)
	}
}

func TestSwapCommand(t *testing.T) {
	d := &recorder{}
	sink := Receiver{Device: d, SwapCommand: true}
	for _, e := range []Event{{Type: Enter}, {Type: Key, Code: 125, Down: true}, {Type: Key, Code: 97, Down: true}, {Type: Leave}} {
		if err := sink.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []int{29, 126, 126, 29} {
		if got := d.events[i+1]; got.Code != want || got.Down != (i < 2) {
			t.Fatal("unbalanced mapped modifiers")
		}
	}
}
