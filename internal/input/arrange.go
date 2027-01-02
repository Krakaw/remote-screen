package input

import (
	"image"
	"math"
	"slices"
)

// Place is where the user put a PC, in the Mac's desktop coordinates. Its
// height follows the shape of the PC's desktop.
type Place struct{ X, Y, Width int }

func (p Place) Valid() bool {
	const far = 1 << 20
	return p.Width >= 64 && p.Width <= 32768 && max(p.X, -p.X) <= far && max(p.Y, -p.Y) <= far
}

// Seat is what the Mac knows about one PC when it arranges the desktop.
type Seat struct {
	Side   string
	Screen Screen
	Place  *Place // nil until the user moves it
}

func (s Seat) shape() (w, h int) {
	if s.Screen.Width == 0 {
		return 16, 9 // not connected yet, or the desktop hides its size
	}
	return s.Screen.Width, s.Screen.Height
}

func (s Seat) at(p Place) image.Rectangle {
	w, h := s.shape()
	return image.Rect(p.X, p.Y, p.X+p.Width, p.Y+max(1, p.Width*h/w))
}

// beside fills the longest free display edge on the side chosen on the PC.
func (s Seat) beside(displays, solid []image.Rectangle) image.Rectangle {
	w, h := s.shape()
	var best image.Rectangle
	length, free := 0, false
	for _, d := range displays {
		var b image.Rectangle
		seam := d.Dy()
		switch s.Side {
		case Above, Below:
			seam = d.Dx()
			b = image.Rect(0, 0, seam, max(1, seam*h/w)).Add(image.Pt(d.Min.X, d.Max.Y))
			if s.Side == Above {
				b = b.Sub(image.Pt(0, d.Dy()+b.Dy()))
			}
		default:
			b = image.Rect(0, 0, max(1, seam*w/h), seam).Add(image.Pt(d.Max.X, d.Min.Y))
			if s.Side == Left {
				b = b.Sub(image.Pt(d.Dx()+b.Dx(), 0))
			}
		}
		ok := !slices.ContainsFunc(solid, b.Overlaps)
		if ok && !free || ok == free && seam > length {
			best, length, free = b, seam, ok
		}
	}
	return best
}

// Settle moves want the shortest distance that leaves it touching another
// screen and covering none.
func settle(want image.Rectangle, solid []image.Rectangle) image.Rectangle {
	best, least := want, math.MaxInt
	w, h := want.Dx(), want.Dy()
	try := func(x, y int) {
		b := image.Rect(x, y, x+w, y+h)
		d := b.Min.Sub(want.Min)
		if far := d.X*d.X + d.Y*d.Y; far < least && !slices.ContainsFunc(solid, b.Overlaps) {
			best, least = b, far
		}
	}
	xs, ys := []int{want.Min.X}, []int{want.Min.Y}
	for _, s := range solid {
		xs = append(xs, s.Min.X-w, s.Max.X)
		ys = append(ys, s.Min.Y-h, s.Max.Y)
	}
	for _, s := range solid {
		// Share enough of the edge to cross it clear of the protected corners.
		share := image.Pt(min(96, w, s.Dx()), min(96, h, s.Dy()))
		for _, y := range ys {
			y = max(s.Min.Y-h+share.Y, min(y, s.Max.Y-share.Y))
			try(s.Min.X-w, y)
			try(s.Max.X, y)
		}
		for _, x := range xs {
			x = max(s.Min.X-w+share.X, min(x, s.Max.X-share.X))
			try(x, s.Min.Y-h)
			try(x, s.Max.Y)
		}
	}
	return best
}

// Drop is the place a PC takes when the user lets go of it. Close a gap to a
// second screen if it is too small to see, since the pointer cannot cross it.
func (s Seat) Drop(p Place, solid []image.Rectangle) Place {
	const snap = 40
	b := settle(s.at(p), solid)
	for _, o := range solid {
		for _, by := range []image.Point{{X: o.Min.X - b.Max.X}, {X: o.Max.X - b.Min.X}, {Y: o.Min.Y - b.Max.Y}, {Y: o.Max.Y - b.Min.Y}} {
			next := b.Add(by)
			if max(by.X, -by.X, by.Y, -by.Y) <= snap && next.Inset(-1).Overlaps(o) && settle(next, solid) == next {
				b = next
				break
			}
		}
	}
	return Place{b.Min.X, b.Min.Y, p.Width}
}

// Arrange puts every PC on the Mac's desktop, touching a display or another
// PC. Shortcut-only PCs get an empty rectangle. A saved place that no longer
// fits, such as beside an unplugged monitor, moves without being forgotten.
func Arrange(displays, taken []image.Rectangle, seats []Seat) []image.Rectangle {
	places := make([]image.Rectangle, len(seats))
	solid := slices.Concat(displays, taken)
	var rest []int
	for i, s := range seats {
		if s.Side != Shortcut && len(displays) != 0 {
			rest = append(rest, i)
		}
	}
	for len(rest) != 0 {
		// Honor each saved place that fits before moving anything. A PC can
		// hang off another one, which has to be in place first.
		n := max(0, slices.IndexFunc(rest, func(i int) bool {
			s := seats[i]
			return s.Place != nil && settle(s.at(*s.Place), solid) == s.at(*s.Place)
		}))
		i := rest[n]
		rest = slices.Delete(rest, n, n+1)
		want := image.Rectangle{}
		if s := seats[i]; s.Place != nil {
			want = s.at(*s.Place)
		} else {
			want = s.beside(displays, solid)
		}
		places[i] = settle(want, solid)
		solid = append(solid, places[i])
	}
	return places
}
