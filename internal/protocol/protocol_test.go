package protocol

import "testing"

func TestScreenBounds(t *testing.T) {
	for _, m := range Modes {
		if !(Screen{Mode: m}).Valid() {
			t.Errorf("invalid preset %v", m)
		}
	}
	for _, s := range []Screen{
		{Mode{2561, 1440}, true}, {Mode{2560, 1441}, true},
		{Mode{5120, 4096}, true}, {Mode{5122, 1440}, false},
		{Mode{1280, 720}, true}, {Mode{0, 960}, false}, {Mode{960, -480}, false},
	} {
		if s.Valid() {
			t.Errorf("accepted %+v", s)
		}
	}
}
