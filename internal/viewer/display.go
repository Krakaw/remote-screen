package viewer

import (
	"image"
	"sync"
	"time"
	"unsafe"

	"remote-screen/internal/protocol"
)

// Frame owns either a retained native surface or tightly packed BGRA. The
// renderer takes its own reference or copies before the caller releases it.
type Frame struct {
	Size          protocol.Mode
	Surface       unsafe.Pointer
	Pixels        []byte
	Release       func()
	due, received time.Time
}

// Age includes assembly completion, scheduling and decoder time since the
// final packet. A renderer can add its own time to physical presentation.
func (f *Frame) Age() time.Duration { return time.Since(f.received) }

func (f *Frame) Close() {
	if f != nil && f.Release != nil {
		f.Release()
		f.Release = nil
	}
}

type Decoder interface {
	Decode([]byte) (*Frame, error)
	Name() string
	Close()
}

type Patch struct {
	ID    int
	Rect  image.Rectangle
	Image *image.RGBA
}
type Update struct {
	Frame   *Frame
	Patches []Patch
	Pointer protocol.Pointer
	Changed bool
	Reset   bool
}

type Stats struct {
	Size                                                 protocol.Mode
	Decoder, Mode, Preference                            string
	FPS, Decoded, Dropped, Lost, Tiles, Depth, PeakQueue int
	Packets, Bytes                                       int
	Jitter, RTT, Latency, Decode, Buffer                 time.Duration
	Mbps, Loss                                           float64
}

type Display struct {
	mu                                       sync.Mutex
	frames                                   []*Frame
	patches                                  map[int]Patch
	visible                                  map[int]bool
	pointer                                  protocol.Pointer
	havePointer, changed, reset              bool
	generation                               uint64
	resizePending                            bool
	stats                                    Stats
	fullscreen                               protocol.Screen
	submitted, decoded, packets, bytes, lost int
}

func NewDisplay(preference string) *Display {
	return &Display{pointer: protocol.Pointer{X: -1, Y: -1}, stats: Stats{Preference: preference, Mode: protocol.Desktop}, patches: map[int]Patch{}, visible: map[int]bool{}}
}

// SetFullscreen publishes the current viewport for the signaling loop.
// A zero value means restore the original pairing settings.
func (d *Display) SetFullscreen(s protocol.Screen) {
	d.mu.Lock()
	d.fullscreen = s
	d.mu.Unlock()
}

func (d *Display) target(initial protocol.Screen) protocol.Screen {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fullscreen.Valid() {
		return d.fullscreen
	}
	return initial
}

func (d *Display) SetMode(mode string) { d.mu.Lock(); d.stats.Preference = mode; d.mu.Unlock() }
func (d *Display) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.stats
	s.Depth = len(d.frames)
	s.Tiles = len(d.visible)
	return s
}
func (d *Display) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clearFrames()
}

func (d *Display) resetStream() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clearFrames()
	d.havePointer = false
	d.pointer = protocol.Pointer{X: -1, Y: -1}
	d.reset, d.resizePending = true, false
	d.stats = Stats{Preference: d.stats.Preference, Mode: protocol.Desktop}
	d.submitted, d.decoded, d.packets, d.bytes, d.lost = 0, 0, 0, 0, 0
}

func (d *Display) clearFrames() {
	for _, f := range d.frames {
		f.Close()
	}
	d.frames = nil
	clear(d.patches)
	clear(d.visible)
	d.generation++
}
func (d *Display) point(b []byte) {
	p, ok := protocol.ReadPointer(b)
	if !ok {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.havePointer && int32(p.Serial-d.pointer.Serial) <= 0 {
		return
	}
	d.changed = d.changed || p.X != d.pointer.X || p.Y != d.pointer.Y
	d.havePointer = true
	d.pointer = p
}

func (d *Display) geometry() (protocol.Mode, uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats.Size, d.generation
}

func (d *Display) patch(id int, img *image.RGBA, gen uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if gen != d.generation {
		return
	}
	rect := d.stats.Size.Rect(id)
	if rect.Empty() {
		return
	}
	if img == nil {
		delete(d.visible, id)
	} else {
		d.visible[id] = true
	}
	d.patches[id] = Patch{id, rect, img}
}
func (d *Display) clearOverlay() {
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.patches)
	clear(d.visible)
	d.reset = true
	d.generation++
}
func (d *Display) enqueue(f *Frame, decoder string, cost time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f.Size != d.stats.Size {
		for _, old := range d.frames {
			old.Close()
		}
		d.frames = nil
		clear(d.patches)
		clear(d.visible)
		d.reset = true
		d.generation++
		d.stats.Size = f.Size
		d.resizePending = true
	}
	d.decoded++
	d.stats.Decoder = decoder
	d.stats.Decode = cost
	if len(d.frames) == 8 {
		d.frames[0].Close()
		d.frames = d.frames[1:]
		d.stats.Dropped++
	}
	d.frames = append(d.frames, f)
	d.stats.PeakQueue = max(d.stats.PeakQueue, len(d.frames))
}

// Poll is called on the UI thread. Keep the latest due frame and release
// any superseded decoded surfaces, even if a resize stalled the window.
func (d *Display) Poll(now time.Time) Update {
	d.mu.Lock()
	defer d.mu.Unlock()
	u := Update{Pointer: d.pointer, Changed: d.changed || d.reset || len(d.patches) > 0, Reset: d.reset}
	d.changed, d.reset = false, false
	for len(d.frames) > 0 && !d.frames[0].due.After(now) {
		if u.Frame != nil {
			u.Frame.Close()
			d.stats.Dropped++
		}
		u.Frame = d.frames[0]
		d.frames = d.frames[1:]
	}
	if d.resizePending && u.Frame == nil {
		// The old render surface still has the previous geometry. Keep
		// incoming updates until the first frame of the new size is due.
		return u
	}
	if u.Frame != nil {
		d.resizePending = false
		u.Changed = true
		d.submitted++
		d.stats.Latency = now.Sub(u.Frame.received)
	}
	for _, p := range d.patches {
		u.Patches = append(u.Patches, p)
	}
	clear(d.patches)
	return u
}
