package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"remote-screen/internal/protocol"
	"sync"
	"time"
)

const tileSize = protocol.TileSize
const maxTileBytes = protocol.MaxTileBytes
const settleTime = 360 * time.Millisecond

type region struct {
	rect  image.Rectangle
	since time.Time
	sent  bool
}

// The capture reader owns the raw BGRA input. Keep one comparison frame,
// and copy just one stable tile at a time to the background PNG encoder.
type regionTracker struct {
	mu     sync.Mutex
	width  int
	pixels []byte
	tiles  []region
	emit   func(int, []byte)
	next   int
}

func newRegions(m mode, emit func(int, []byte)) *regionTracker {
	r := &regionTracker{width: m.Width, pixels: make([]byte, m.Width*m.Height*4), emit: emit}
	for y := 0; y < m.Height; y += tileSize {
		for x := 0; x < m.Width; x += tileSize {
			r.tiles = append(r.tiles, region{rect: image.Rect(x, y, min(x+tileSize, m.Width), min(y+tileSize, m.Height))})
		}
	}
	return r
}

// A nil input invalidates the overlay if the raw capture format changes.
func (r *regionTracker) scan(frame []byte, stride int, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	valid := stride >= r.width*4 && len(frame) >= stride*(len(r.pixels)/(r.width*4))
	for i := range r.tiles {
		t := &r.tiles[i]
		changed := !valid || t.since.IsZero()
		if valid {
			size := t.rect.Dx() * 4
			for y := t.rect.Min.Y; y < t.rect.Max.Y; y++ {
				src := y*stride + t.rect.Min.X*4
				dst := (y*r.width + t.rect.Min.X) * 4
				row := frame[src : src+size]
				if changed || !bytes.Equal(r.pixels[dst:dst+size], row) {
					changed = true
					copy(r.pixels[dst:dst+size], row)
				}
			}
		}
		if !changed {
			continue
		}
		if t.sent {
			r.emit(i, nil)
		}
		t.sent = false
		t.since = now
		if !valid {
			t.since = time.Time{}
		}
	}
}

func (r *regionTracker) snapshot(now time.Time, scratch []byte) (int, time.Time, *image.RGBA) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for n := range r.tiles {
		i := (r.next + n) % len(r.tiles)
		t := r.tiles[i]
		if t.sent || t.since.IsZero() || now.Sub(t.since) < settleTime {
			continue
		}
		r.next = (i + 1) % len(r.tiles)
		w, h := t.rect.Dx(), t.rect.Dy()
		for y := 0; y < h; y++ {
			offset := ((t.rect.Min.Y+y)*r.width + t.rect.Min.X) * 4
			copy(scratch[y*w*4:(y+1)*w*4], r.pixels[offset:offset+w*4])
		}
		return i, t.since, &image.RGBA{Pix: scratch[:w*h*4], Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	}
	return -1, time.Time{}, nil
}

// Never put stale pixels back over motion that resumed during compression.
func (r *regionTracker) publish(i int, since time.Time, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := &r.tiles[i]; t.since == since && !t.sent {
		r.emit(i, data)
		t.sent = true
	}
}

type pngPool struct{ buffer *png.EncoderBuffer }

func (p *pngPool) Get() *png.EncoderBuffer  { return p.buffer }
func (p *pngPool) Put(b *png.EncoderBuffer) { p.buffer = b }

func (r *regionTracker) run(ctx context.Context) {
	enc := png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &pngPool{}}
	scratch := make([]byte, tileSize*tileSize*4)
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		index, since, img := r.snapshot(time.Now(), scratch)
		if img == nil {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				continue
			}
		}
		// Both sources are opaque BGRA (or BGRx).
		p := img.Pix
		for i := 0; i < len(p); i += 4 {
			p[i], p[i+2], p[i+3] = p[i+2], p[i], 255
		}
		var buf bytes.Buffer
		if err := enc.Encode(&buf, img); err == nil {
			r.publish(index, since, buf.Bytes())
		}
	}
}
