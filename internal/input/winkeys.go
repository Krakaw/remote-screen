package input

import (
	"sync"
	"time"
)

// Windows scan codes match evdev up to F12 (88), including the ISO key.
// The rest differ. 0xe000 marks the extended keys.
var winScan = map[int]uint16{
	89: 0x73, 92: 0x79, 93: 0x70, 94: 0x7b, 117: 0x59, 121: 0x7e, 124: 0x7d,
	96: 0xe01c, 97: 0xe01d, 98: 0xe035, 99: 0xe037, 100: 0xe038,
	102: 0xe047, 103: 0xe048, 104: 0xe049, 105: 0xe04b, 106: 0xe04d,
	107: 0xe04f, 108: 0xe050, 109: 0xe051, 110: 0xe052, 111: 0xe053,
	125: 0xe05b, 126: 0xe05c, 127: 0xe05d,
}

func scanCode(code int) uint16 {
	if code <= 88 {
		return uint16(code)
	}
	return winScan[code]
}

// Windows truncates n*size/65536 to a pixel. Round up so it lands on v.
func absolute(v, size int) int32 { return int32((v*65536 + size - 1) / size) }

// Windows leaves key repeat to the keyboard, so injected keys need their own.
// Like hardware, only the last key pressed repeats.
type repeater struct {
	send            func(Event) error
	delay, interval time.Duration

	mu        sync.Mutex
	timer     *time.Timer
	code, gen int
}

func (r *repeater) key(e Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e.Down || e.Code == r.code {
		r.cancel()
	}
	err := r.send(e)
	if e.Down && err == nil {
		gen := r.gen
		r.code = e.Code
		r.timer = time.AfterFunc(r.delay, func() { r.again(gen, e) })
	}
	return err
}

// A timer that already fired may be waiting for the lock while the key is
// released. Its stale generation keeps it from pressing the key again.
func (r *repeater) again(gen int, e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if gen == r.gen && r.send(e) == nil {
		r.timer.Reset(r.interval)
	}
}

func (r *repeater) cancel() {
	r.gen++
	r.code = 0
	if r.timer != nil {
		r.timer.Stop()
	}
}

func (r *repeater) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancel()
}
