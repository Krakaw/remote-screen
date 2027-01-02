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

// at keeps a PC in one place for a whole test.
func at(b image.Rectangle) func() image.Rectangle { return func() image.Rectangle { return b } }

// onSide is the place a PC gets before the user arranges the screens.
func onSide(side string, screen Screen, displays ...image.Rectangle) func() image.Rectangle {
	return at(Arrange(displays, nil, []Seat{{Side: side, Screen: screen}})[0])
}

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
			mac := image.Rect(0, 0, 1000, 800)
			r := router{focus: &focus{}, place: onSide(tc.side, d.Screen(), mac), displays: []image.Rectangle{mac}, screen: d.Screen(), send: func(e Event) bool {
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

// push holds the pointer against an edge for long enough to cross it.
func push(r *router, now *time.Time, pos, delta image.Point) {
	for range 3 {
		*now = now.Add(120 * time.Millisecond)
		was := r.remote
		if r.motion(pos, delta, true, *now); r.remote != was {
			return
		}
	}
}

// A 1000x500 PC shown at half size sits beside the lower part of the right
// display, with a gap to the left display above it.
func TestCrossesOnlyWhereScreensTouch(t *testing.T) {
	displays := []image.Rectangle{image.Rect(0, 0, 1000, 800), image.Rect(1000, 0, 2000, 800)}
	place := image.Rect(2000, 500, 2500, 750)
	now := time.Now()
	pc := func() *router {
		return &router{focus: &focus{}, place: at(place), displays: displays, screen: Screen{1000, 500}, send: func(Event) bool { return true }}
	}
	for _, tc := range []struct {
		name       string
		pos, delta image.Point
		want       bool
	}{
		{"beside the PC", image.Pt(1999, 600), image.Pt(9, 0), true},
		{"above the PC", image.Pt(1999, 499), image.Pt(9, 0), false},
		{"below the PC", image.Pt(1999, 750), image.Pt(9, 0), false},
		{"between two Mac displays", image.Pt(999, 600), image.Pt(9, 0), false},
		{"an edge facing away", image.Pt(0, 600), image.Pt(-9, 0), false},
		{"along the edge", image.Pt(1999, 600), image.Pt(0, 9), false},
	} {
		r := pc()
		if push(r, &now, tc.pos, tc.delta); r.remote != tc.want {
			t.Errorf("%s: crossed = %v", tc.name, r.remote)
		}
	}
	r := pc()
	push(r, &now, image.Pt(1999, 600), image.Pt(9, 0))
	if want := image.Pt(13, 201); r.cursor != want {
		t.Fatal("entered at", r.cursor, "instead of", want)
	}
	r.cursor = image.Pt(0, 400)
	push(r, &now, image.Point{}, image.Pt(-9, 0))
	if want := image.Pt(1984, 700); r.remote || r.home != want {
		t.Fatal("returned at", r.home, "instead of", want)
	}
	// The PC's other edges lead nowhere.
	for _, delta := range []image.Point{{9, 0}, {0, 9}, {0, -9}} {
		r := pc()
		push(r, &now, image.Pt(1999, 600), image.Pt(9, 0))
		r.cursor = image.Pt(500+delta.X*500, 250+delta.Y*250)
		if push(r, &now, image.Point{}, delta); !r.remote {
			t.Error("left the PC by an edge with no screen beside it", delta)
		}
	}
}

// The screens stand in a row: Mac, near, far.
func TestCrossesFromOnePCToAnother(t *testing.T) {
	var f focus
	pc := func(place image.Rectangle) *router {
		r := &router{focus: &f, place: at(place), displays: []image.Rectangle{image.Rect(0, 0, 1000, 800)},
			screen: Screen{1000, 800}, send: func(Event) bool { return true }}
		f.add(r)
		return r
	}
	near, far := pc(image.Rect(1000, 0, 2000, 800)), pc(image.Rect(2000, 100, 3000, 900))
	now := time.Now()
	push(near, &now, image.Pt(999, 400), image.Pt(9, 0))
	near.cursor = image.Pt(999, 400)
	push(near, &now, image.Point{}, image.Pt(9, 0))
	if near.remote || near.home != image.Pt(984, 400) {
		t.Fatal("did not leave the near PC", near.home)
	}
	far.motion(near.home, image.Pt(9, 0), true, now.Add(time.Millisecond))
	if far.remote {
		t.Fatal("entered before the Mac pointer was restored")
	}
	near.motion(near.home, image.Pt(9, 0), true, now.Add(30*time.Millisecond))
	far.motion(near.home, image.Pt(9, 0), true, now.Add(30*time.Millisecond))
	if near.remote || !far.remote || far.cursor != image.Pt(12, 300) || far.home != near.home {
		t.Fatal("did not reach the far PC", far.cursor, far.home)
	}
	now = now.Add(time.Second)
	far.cursor = image.Pt(0, 300)
	push(far, &now, image.Point{}, image.Pt(-9, 0))
	now = now.Add(30 * time.Millisecond)
	near.motion(far.home, image.Pt(-9, 0), true, now)
	if far.remote || !near.remote || near.cursor != image.Pt(987, 400) {
		t.Fatal("did not come back to the near PC", near.cursor)
	}
	// A pointer that stops between the two stays on the Mac.
	near.cursor = image.Pt(999, 400)
	push(near, &now, image.Point{}, image.Pt(9, 0))
	far.motion(near.home, image.Pt(9, 0), true, now.Add(2*time.Second))
	if near.remote || far.remote {
		t.Fatal("a stale crossing took the pointer")
	}
}

func TestShortcutReleasesAndRelativeMotion(t *testing.T) {
	d := &recorder{}
	sink := Receiver{Device: d}
	r := router{focus: &focus{}, place: at(image.Rectangle{}), send: func(e Event) bool {
		if err := sink.Apply(e); err != nil {
			t.Fatal(err)
		}
		return true
	}}
	r.focus.add(&r)
	start := image.Pt(10, 80)
	r.motion(start, image.Pt(2, 4), true, time.Now())
	r.press(30, true)
	if len(d.events) != 0 {
		t.Fatal("forwarded before entering")
	}
	r.toggle(start)
	r.motion(start, image.Pt(-13, 42), true, time.Now())
	r.press(42, true)
	r.press(42, true)
	r.press(272, true)
	r.toggle(image.Point{})
	r.press(42, false)
	if r.remote || r.home != start {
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
		mac, screen := image.Rect(0, 0, 1000, 800), Screen{1200, 600}
		r := &router{focus: &f, place: onSide(side, screen, mac), displays: []image.Rectangle{mac},
			screen: screen, send: func(Event) bool { return true }}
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
				t.Fatal(step, "gave the wrong computer focus:", r.place(), r.remote)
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
