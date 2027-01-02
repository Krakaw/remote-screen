package input

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestWindowsInputSize(t *testing.T) {
	if unsafe.Sizeof(mouseInput{}) != 40 || unsafe.Sizeof(keyInput{}) != 40 || unsafe.Offsetof(keyInput{}.extra) != 24 {
		t.Fatal("INPUT layout does not match the Windows ABI")
	}
}

// Generates real input. Run in a signed-in desktop session.
func TestSendInputOnDesktop(t *testing.T) {
	if os.Getenv("REMOTE_SCREEN_TEST_DESKTOP") == "" {
		t.Skip("set REMOTE_SCREEN_TEST_DESKTOP=1 to move the pointer and press modifiers")
	}
	d, err := Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	t.Log("screen", d.Screen())
	if err := d.Check(); err != nil {
		t.Fatal(err)
	}
	cursorPos, keyState := user32.NewProc("GetCursorPos"), user32.NewProc("GetAsyncKeyState")
	cursor := func() (int, int) {
		var p struct{ x, y int32 }
		cursorPos.Call(uintptr(unsafe.Pointer(&p)))
		return int(p.x) - metric(76), int(p.y) - metric(77)
	}
	send := func(e Event) {
		t.Helper()
		if err := d.Send(e); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	x, y := cursor()
	next := x + 1
	if next >= d.Screen().Width {
		next = x - 1
	}
	send(Event{Type: Move, X: next, Y: y})
	if gotX, gotY := cursor(); gotX != next || gotY != y {
		t.Errorf("pointer at %d,%d, want %d,%d", gotX, gotY, next, y)
	}
	send(Event{Type: Move, X: x, Y: y})
	for code, vk := range map[int]uintptr{54: 0xa1, 97: 0xa3} {
		for _, down := range []bool{true, false} {
			send(Event{Type: Key, Code: code, Down: down})
			if state, _, _ := keyState.Call(vk); (state&0x8000 != 0) != down {
				t.Errorf("key %d down=%v, state %#x", code, down, state)
			}
		}
	}
}
