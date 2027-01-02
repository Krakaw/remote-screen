package input

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestWindowsKeys(t *testing.T) {
	seen := map[uint16]int{}
	for _, code := range macKeys {
		if code == 0 {
			continue
		}
		scan := scanCode(code)
		if scan == 0 || seen[scan] != 0 {
			t.Errorf("evdev %d: scan code %#x, already used by %d", code, scan, seen[scan])
		}
		seen[scan] = code
	}
}

func TestWindowsPointer(t *testing.T) {
	for _, size := range []int{64, 1080, 1366, 1920, 2560, 3840, 7680, 32768} {
		for v := range size {
			n := int(absolute(v, size))
			if n > 65535 || n*size/65536 != v {
				t.Fatalf("pixel %d of %d became %d", v, size, n)
			}
		}
	}
}

func TestWindowsRepeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []Event
		r := &repeater{delay: 500 * time.Millisecond, interval: 30 * time.Millisecond,
			send: func(e Event) error { sent = append(sent, e); return nil }}
		expect := func(wait time.Duration, code, n int) {
			t.Helper()
			time.Sleep(wait)
			synctest.Wait()
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(sent) != n || n > 0 && (sent[n-1].Code != code || !sent[n-1].Down) {
				t.Fatalf("got %v, want %d of key %d", sent, n, code)
			}
			sent = nil
		}
		a, b := Event{Type: Key, Code: 30, Down: true}, Event{Type: Key, Code: 48, Down: true}
		r.key(a)
		expect(499*time.Millisecond, 30, 1)
		expect(62*time.Millisecond, 30, 3)
		r.key(b)
		expect(501*time.Millisecond, 48, 2)
		release := func(code int) {
			r.key(Event{Type: Key, Code: code})
			r.mu.Lock()
			defer r.mu.Unlock()
			sent = nil
		}
		release(30)
		expect(30*time.Millisecond, 48, 1)
		release(48)
		expect(time.Second, 0, 0)
		r.key(a)
		r.stop()
		expect(time.Second, 30, 1)
	})
}
