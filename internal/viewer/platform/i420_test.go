package platform

import "testing"

func TestI420(t *testing.T) {
	for _, tc := range []struct{ w, h, y, uv, size int }{
		{1920, 1080, 1920, 960, 3110400},
		{2736, 1824, 2736, 1368, 7485696},
		{1366, 768, 1368, 684, 1575936},
		{1364, 768, 1364, 684, 1572864},
	} {
		if y, uv, size := i420(tc.w, tc.h); y != tc.y || uv != tc.uv || size != tc.size {
			t.Errorf("%dx%d: got %d, %d, %d", tc.w, tc.h, y, uv, size)
		}
	}
}
