package platform

import (
	"image"
	"math"
	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
)

type Event struct {
	Kind, Text string
	X, Y       int // Physical window pixels, from the top left.
}

type Draw struct {
	Update                   viewer.Update
	UI                       *image.RGBA
	UIChanged, Native, Clear bool
}

func Fit(w, h int, m protocol.Mode, native bool) image.Rectangle {
	if m.Width == 0 || m.Height == 0 {
		return image.Rectangle{}
	}
	scale := 1.0
	if !native {
		scale = math.Min(float64(w)/float64(m.Width), float64(h)/float64(m.Height))
	}
	width, height := int(math.Round(float64(m.Width)*scale)), int(math.Round(float64(m.Height)*scale))
	x, y := (w-width)/2, (h-height)/2
	return image.Rect(x, y, x+width, y+height)
}
