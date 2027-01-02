package input

import (
	"image"
	"math"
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
	next    *handoff
}

// handoff carries the pointer from one PC straight to the PC beside it.
type handoff struct {
	to       *router
	at, dir  image.Point
	home     image.Point
	departed time.Time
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
	f.owner, f.next = r, nil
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

func (f *focus) beside(r *router, at image.Point) *router {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, other := range f.routers {
		if other != r && at.In(other.place()) {
			return other
		}
	}
	return nil
}

func (f *focus) pass(next *handoff) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = next
}

// The PC being left restores the Mac pointer on its own thread just after it
// gives up focus. Let that finish before the next PC hides the pointer again.
func (f *focus) arriving(r *router, now time.Time) *handoff {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil || f.next.to != r || f.owner != nil {
		return nil
	}
	if waited := now.Sub(f.next.departed); waited < 20*time.Millisecond || waited > time.Second {
		return nil
	}
	return f.next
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
		if other.place().Empty() {
			return other == r
		}
	}
	return len(f.routers) > 0 && f.routers[0] == r
}

// The event-tap thread owns all cursor and switch state. A remote peer
// can specify its workspace dimensions, never the position of the Mac cursor.
type router struct {
	focus          *focus
	place          func() image.Rectangle // on the Mac's desktop, empty if no edge reaches it
	displays       []image.Rectangle
	screen         Screen
	send           func(Event) bool
	remote, failed bool
	held           map[int]bool
	cursor, home   image.Point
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
	r.home = at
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

// exit reports the point just outside b that a push from p reaches, and the
// direction of the push. Corners are protected.
func exit(p, delta image.Point, b image.Rectangle) (to, dir image.Point, ok bool) {
	along := b.Inset(24)
	if p.Y >= along.Min.Y && p.Y < along.Max.Y {
		if delta.X > 0 && p.X >= b.Max.X-2 {
			return image.Pt(b.Max.X, p.Y), image.Pt(1, 0), true
		}
		if delta.X < 0 && p.X < b.Min.X+2 {
			return image.Pt(b.Min.X-1, p.Y), image.Pt(-1, 0), true
		}
	}
	if p.X >= along.Min.X && p.X < along.Max.X {
		if delta.Y > 0 && p.Y >= b.Max.Y-2 {
			return image.Pt(p.X, b.Max.Y), image.Pt(0, 1), true
		}
		if delta.Y < 0 && p.Y < b.Min.Y+2 {
			return image.Pt(p.X, b.Min.Y-1), image.Pt(0, -1), true
		}
	}
	return image.Point{}, image.Point{}, false
}

// project maps the center of pixel p from one rectangle to another. A point
// just outside stays outside.
func project(p image.Point, from, to image.Rectangle) image.Point {
	scale := func(n, from, to int) int {
		return int(math.Floor((float64(n) + .5) * float64(to) / float64(from)))
	}
	p = p.Sub(from.Min)
	return to.Min.Add(image.Pt(scale(p.X, from.Dx(), to.Dx()), scale(p.Y, from.Dy(), to.Dy())))
}

func (r *router) moveTo(p image.Point) {
	r.cursor = image.Pt(max(0, min(p.X, r.screen.Width-1)), max(0, min(p.Y, r.screen.Height-1)))
}

func (r *router) arrive(at, dir image.Point) {
	if r.screen.Width != 0 {
		screen := image.Rect(0, 0, r.screen.Width, r.screen.Height)
		r.moveTo(project(at, r.place(), screen).Add(dir.Mul(12)))
	}
	r.enter()
}

func (r *router) motion(pos, delta image.Point, free bool, now time.Time) {
	place := r.place()
	if !r.remote {
		if next := r.focus.arriving(r, now); next != nil && free && next.at.In(place) {
			r.home = next.home
			r.arrive(next.at, next.dir)
			return
		}
		var to, dir image.Point
		hit := false
		for _, display := range r.displays {
			if pos.In(display) {
				to, dir, hit = exit(pos, delta, display)
				break
			}
		}
		if !r.pushing(now, free && hit && to.In(place) && r.focus.free()) {
			return
		}
		r.home = to.Sub(dir.Mul(16))
		r.arrive(to, dir)
		return
	}
	if r.screen.Width == 0 {
		r.emit(Event{Type: Move, X: delta.X, Y: delta.Y})
		return
	}
	r.moveTo(r.cursor.Add(delta))
	screen := image.Rect(0, 0, r.screen.Width, r.screen.Height)
	to, dir, hit := exit(r.cursor, delta, screen)
	var beside *router
	onMac := false
	if hit = hit && len(r.held) == 0 && !place.Empty(); hit {
		to = project(to, screen, place)
		onMac = slices.ContainsFunc(r.displays, func(b image.Rectangle) bool { return to.In(b) })
		if !onMac {
			beside = r.focus.beside(r, to)
		}
	}
	if !r.pushing(now, onMac || beside != nil) {
		r.emit(Event{Type: Move, X: r.cursor.X, Y: r.cursor.Y})
		return
	}
	if onMac {
		r.home = to.Add(dir.Mul(15))
	}
	r.leave()
	if beside != nil {
		r.focus.pass(&handoff{to: beside, at: to, dir: dir, home: r.home, departed: now})
	}
}
