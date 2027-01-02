package input

import (
	"image"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestParkPoint(t *testing.T) {
	displays := []image.Rectangle{
		image.Rect(0, 0, 5120, 1440),
		image.Rect(5120, -207, 7680, 1233),
		image.Rect(-100, 0, 0, 80),
	}
	for _, tc := range []struct{ home, want image.Point }{
		{image.Pt(7664, 380), image.Pt(7519, 380)},
		{image.Pt(6530, -192), image.Pt(6530, -47)},
		{image.Pt(15, 1424), image.Pt(160, 1279)},
		{image.Pt(6250, 300), image.Pt(6250, 300)},
		{image.Pt(-99, 0), image.Pt(-61, 39)},
	} {
		if got := parkPoint(tc.home, displays); got != tc.want {
			t.Errorf("parkPoint(%v) = %v, want %v", tc.home, got, tc.want)
		}
	}
}

// Exercise the native callback with in-memory Quartz events. The harness
// replaces cursor operations and never installs an event tap on the desktop.
func TestMacCursorCapture(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "cursor")
	cmd := exec.Command("xcrun", "clang", "-fobjc-arc", "-Itestdata", "testdata/cursor.m",
		"-framework", "ApplicationServices", "-framework", "Carbon", "-framework", "Foundation", "-o", exe)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile cursor test: %v\n%s", err, out)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("cursor capture: %v\n%s", err, out)
	}
}
