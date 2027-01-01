package input

import (
	"os"
	"testing"

	"github.com/ebitengine/purego"
)

// Opt in only on an isolated X server, e.g. Xvfb in a test container.
func TestXTestOnVirtualDisplay(t *testing.T) {
	if os.Getenv("REMOTE_SCREEN_TEST_XVFB") != "1" {
		t.Skip("requires an isolated Xvfb display")
	}
	dev, err := openX()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	x := dev.(*xDevice)
	lib, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var queryKeys func(uintptr, *[32]byte) int32
	purego.RegisterLibFunc(&queryKeys, lib, "XQueryKeymap")
	receiver := Receiver{Device: x}
	defer receiver.Release()
	check := func(pressed bool) {
		t.Helper()
		var bits [32]byte
		queryKeys(x.display, &bits)
		var root, child uintptr
		var rx, ry, wx, wy int32
		var mask uint32
		if x.position(x.display, x.window, &root, &child, &rx, &ry, &wx, &wy, &mask) == 0 ||
			rx != 321 || ry != 123 || (mask&256 != 0) != pressed || (bits[50/8]&(1<<(50%8)) != 0) != pressed {
			t.Fatal("Unexpected X11 input state", rx, ry, mask, pressed)
		}
	}
	for _, e := range []Event{{Type: Enter}, {Type: Move, X: 321, Y: 123}, {Type: Scroll, Y: -120, X: 120}, {Type: Key, Code: 42, Down: true}, {Type: Button, Code: 272, Down: true}} {
		if err := receiver.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	check(true)
	if err := x.Check(); err != nil {
		t.Fatal(err)
	}
	if err := receiver.Release(); err != nil {
		t.Fatal(err)
	}
	check(false)
}
