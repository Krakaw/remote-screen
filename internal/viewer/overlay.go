package viewer

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/png"
	"sync"
	"time"

	"remote-screen/internal/protocol"
)

type transfer struct {
	id, length   int
	version, gen uint64
	data         []byte
}

// A single decode worker bounds memory use. Keep only the most recent
// completed transfer for each tile, and invalidate it on a later clear.
type overlays struct {
	mu      sync.Mutex
	d       *Display
	part    *transfer
	pending map[int]*transfer
	version map[int]uint64
	wake    chan struct{}
	closed  bool
}

func newOverlays(d *Display) *overlays {
	return &overlays{d: d, pending: map[int]*transfer{}, version: map[int]uint64{}, wake: make(chan struct{}, 1)}
}
func (o *overlays) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	o.part = nil
	clear(o.pending)
	o.d.clearOverlay()
}
func (o *overlays) invalidate() {
	o.part = nil
	clear(o.pending)
	o.d.clearOverlay()
}

func (o *overlays) message(text bool, b []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return
	}
	if text {
		if string(b) == protocol.ResetTiles {
			o.invalidate()
			return
		}
		id, n, ok := protocol.Header(string(b))
		size, gen := o.d.geometry()
		if !ok || size.Width != 0 && size.Rect(id).Empty() {
			o.invalidate()
			return
		}
		o.version[id]++
		delete(o.pending, id)
		// A replacement can arrive without an intervening clear. Show
		// live video immediately while the new image is in flight.
		o.d.patch(id, nil, gen)
		if n == 0 {
			if o.part != nil && o.part.id == id {
				o.part = nil
			}
			return
		}
		o.part = &transfer{id: id, length: n, version: o.version[id], gen: gen}
		return
	}
	p := o.part
	if p == nil {
		// Ignore chunks from a cancelled transfer. They do not affect
		// completed tiles elsewhere on screen.
		return
	}
	if len(b) == 0 || len(b) > protocol.MaxChunk || len(p.data)+len(b) > p.length {
		o.invalidate()
		return
	}
	p.data = append(p.data, b...)
	if len(p.data) < p.length {
		return
	}
	o.part = nil
	// Before the first decoded frame we cannot derive a grid bound.
	// Limit early updates independently of the untrusted tile indices.
	if len(o.pending) >= 128 {
		if size, _ := o.d.geometry(); size.Width == 0 {
			return
		}
	}
	o.pending[p.id] = p
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *overlays) run(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		}
		for ctx.Err() == nil {
			size, gen := o.d.geometry()
			if size.Width == 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(12 * time.Millisecond):
				}
				continue
			}
			var p *transfer
			o.mu.Lock()
			for id, item := range o.pending {
				p = item
				delete(o.pending, id)
				break
			}
			o.mu.Unlock()
			if p == nil {
				break
			}
			if p.gen != 0 && gen != p.gen {
				continue
			}
			bounds := size.Rect(p.id)
			if bounds.Empty() {
				continue
			}
			img := decodePNG(p.data, bounds.Size())
			o.mu.Lock()
			if !o.closed && p.version == o.version[p.id] {
				o.d.patch(p.id, img, gen)
			}
			o.mu.Unlock()
		}
	}
}

func decodePNG(data []byte, size image.Point) *image.RGBA {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != size.X || cfg.Height != size.Y || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width*cfg.Height > 16777216 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, image.Point{}, draw.Src)
	return out
}
