package platform

import (
	"image"
	"remote-screen/internal/protocol"
	"testing"
)

func TestFit(t *testing.T) {
	m := protocol.Mode{Width: 2560, Height: 1600}
	for _, tc := range []struct {
		w, h   int
		native bool
		want   image.Rectangle
	}{
		{2560, 1600, false, image.Rect(0, 0, 2560, 1600)},
		{1920, 1080, false, image.Rect(96, 0, 1824, 1080)},
		{1280, 880, false, image.Rect(0, 40, 1280, 840)},
		{1920, 1080, true, image.Rect(-320, -260, 2240, 1340)},
	} {
		if got := Fit(tc.w, tc.h, m, tc.native); got != tc.want {
			t.Errorf("fit %v, want %v", got, tc.want)
		}
	}
}
