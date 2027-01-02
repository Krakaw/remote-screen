package input

import (
	"image"
	"slices"
	"sync"
	"time"
)

// Physical Carbon key positions -> Linux evdev. Let the Linux layout and
// repeat settings produce characters. Unmapped media/system keys stay out
// of the stream. Command is Super, Option is Alt, Control remains Ctrl.
var macKeys = [128]int{
	// A S D F H G Z X C V ISO B Q W E R
	30, 31, 32, 33, 35, 34, 44, 45, 46, 47, 86, 48, 16, 17, 18, 19,
	// Y T 1 2 3 4 6 5 = 9 7 - 8 0 ] O
	21, 20, 2, 3, 4, 5, 7, 6, 13, 10, 8, 12, 9, 11, 27, 24,
	// U [ I P Return L J ' K ; backslash , / N M .
	22, 26, 23, 25, 28, 38, 36, 40, 37, 39, 43, 51, 53, 49, 50, 52,
	// Tab Space Grave Backspace - Esc and left/right modifiers
	15, 57, 41, 14, 0, 1, 126, 125, 42, 58, 56, 29, 54, 100, 97, 0,
	// Numeric keypad and JIS keys
	0, 83, 0, 55, 0, 78, 0, 69, 0, 0, 0, 98, 96, 0, 74, 0,
	0, 117, 82, 79, 80, 81, 75, 76, 77, 71, 0, 72, 73, 124, 89, 121,
	// Function and navigation keys
	63, 64, 65, 61, 66, 67, 94, 87, 93, 0, 0, 0, 0, 68, 0, 88,
	0, 0, 110, 102, 104, 111, 62, 107, 60, 109, 59, 105, 106, 108, 103, 0,
}

// Every connected PC has its own event tap and thread, and each tap sees the
// same events. Focus lets only one of them take the Mac's input at a time.
type focus struct {
	mu      sync.Mutex
	owner   *router
	routers []*router // most recently used first
}

func (f *focus) add(r *router) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routers = append(f.routers, r)
}

func (f *focus) drop(r *router) {
	f.release(r)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routers = slices.DeleteFunc(f.routers, func(other *router) bool { return other == r })
}

func (f *focus) claim(r *router) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner != nil {
		return false
	}
	f.owner = r
	if i := slices.Index(f.routers, r); i > 0 {
		f.routers = slices.Insert(slices.Delete(f.routers, i, i+1), 0, r)
	}
	return true
}

func (f *focus) release(r *router) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner == r {
		f.owner = nil
	}
}

func (f *focus) free() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owner == nil
}

// The shortcut always returns to the Mac first. From the Mac it opens the
// PC that no edge can reach, or else the last one used.
func (f *focus) shortcut(r *router) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owner != nil {
		return f.owner == r
	}
	for _, other := range f.routers {
		if other.side == Shortcut {
			return other == r
		}
	}
	return len(f.routers) > 0 && f.routers[0] == r
}

// The event-tap thread owns all cursor and switch state. A remote peer
// can specify its workspace dimensions, never the position of the Mac cursor.
type router struct {
	focus          *focus
	side           string
	displays       []image.Rectangle
	screen         Screen
	send           func(Event) bool
	remote, failed bool
	held           map[int]bool
	cursor, home   image.Point
	from           image.Rectangle
	push           time.Time
}

func (r *router) emit(e Event) {
	if !r.failed && !r.send(e) {
		r.failed = true
	}
}

func (r *router) press(code int, down bool) {
	if !r.remote || code == 0 || r.held[code] == down {
		return
	}
	if down {
		r.held[code] = true
	} else {
		delete(r.held, code)
	}
	kind := Key
	if code >= 272 {
		kind = Button
	}
	r.emit(Event{Type: kind, Code: code, Down: down})
}

func (r *router) enter() {
	if !r.focus.claim(r) {
		return
	}
	r.remote, r.held, r.push = true, make(map[int]bool), time.Time{}
	r.emit(Event{Type: Enter})
	if r.screen.Width != 0 {
		r.emit(Event{Type: Move, X: r.cursor.X, Y: r.cursor.Y})
	}
}

func (r *router) leave() {
	r.remote, r.held, r.push = false, nil, time.Time{}
	r.emit(Event{Type: Leave})
	r.focus.release(r)
}

func (r *router) toggle(at image.Point) {
	if !r.focus.shortcut(r) {
		return
	}
	if r.remote {
		r.leave()
		return
	}
	r.home, r.from = at, image.Rectangle{}
	r.cursor = image.Pt(r.screen.Width/2, r.screen.Height/2)
	r.enter()
}

func (r *router) pushing(now time.Time, hit bool) bool {
	if !hit {
		r.push = time.Time{}
		return false
	}
	elapsed := now.Sub(r.push)
	if elapsed > 600*time.Millisecond {
		r.push = now
		return false
	}
	return elapsed >= 100*time.Millisecond
}

// Work in coordinates with the seam at the maximum X of the Mac display
// and minimum X of the Linux desktop. Y runs along the seam.
func (r *router) axes(p image.Point) image.Point {
	switch r.side {
	case Left:
		return image.Pt(-p.X, p.Y)
	case Above:
		return image.Pt(-p.Y, p.X)
	case Below:
		return image.Pt(p.Y, p.X)
	default:
		return p
	}
}

func (r *router) unaxes(p image.Point) image.Point {
	if r.side == Above {
		return image.Pt(p.Y, -p.X)
	}
	return r.axes(p)
}

func (r *router) bounds(b image.Rectangle) image.Rectangle {
	a, z := r.axes(b.Min), r.axes(b.Max.Sub(image.Pt(1, 1)))
	box := image.Rectangle{Min: a, Max: z}.Canon()
	box.Max = box.Max.Add(image.Pt(1, 1))
	return box
}

func (r *router) edge(pos image.Point) image.Rectangle {
	var candidate image.Rectangle
	for _, display := range r.displays {
		b := r.bounds(display)
		if pos.Y >= b.Min.Y && pos.Y < b.Max.Y && (candidate.Empty() || b.Max.X > candidate.Max.X) {
			candidate = b
		}
	}
	if pos.X < candidate.Max.X-2 || pos.X >= candidate.Max.X ||
		pos.Y < candidate.Min.Y+24 || pos.Y >= candidate.Max.Y-24 {
		return image.Rectangle{}
	}
	return candidate
}

func (r *router) motion(pos, delta image.Point, free bool, now time.Time) {
	if !r.remote && r.side == Shortcut {
		return
	}
	p, dx := r.axes(pos), r.axes(delta).X
	size := r.screen
	var target image.Rectangle
	if size.Width != 0 {
		target = r.bounds(image.Rect(0, 0, size.Width, size.Height))
	}
	if !r.remote {
		b := r.edge(p)
		if !r.pushing(now, free && dx > 0 && !b.Empty() && r.focus.free()) {
			return
		}
		r.from = b
		r.home = r.unaxes(image.Pt(b.Max.X-16, p.Y))
		if !target.Empty() {
			r.cursor = r.unaxes(image.Pt(target.Min.X+12, (p.Y-b.Min.Y)*target.Dy()/b.Dy()))
		}
		r.enter()
		return
	}
	if target.Empty() {
		r.emit(Event{Type: Move, X: delta.X, Y: delta.Y})
		return
	}
	next := r.cursor.Add(delta)
	r.cursor = image.Pt(max(0, min(next.X, size.Width-1)), max(0, min(next.Y, size.Height-1)))
	p = r.axes(r.cursor)
	back := r.side != Shortcut && len(r.held) == 0 && dx < 0 && p.X == target.Min.X &&
		p.Y >= 24 && p.Y < target.Max.Y-24
	if r.pushing(now, back) {
		if !r.from.Empty() {
			r.home = r.unaxes(image.Pt(r.from.Max.X-16, r.from.Min.Y+p.Y*r.from.Dy()/target.Dy()))
		}
		r.leave()
		return
	}
	r.emit(Event{Type: Move, X: r.cursor.X, Y: r.cursor.Y})
}
