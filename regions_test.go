package main

import (
	"bytes"
	"context"
	"image/png"
	"testing"
	"time"
)

func TestRegions(t *testing.T) {
	// Two tiles, one clipped edge, padded stride. Only the second changes.
	const stride = 260 * 4
	frame := make([]byte, stride*2)
	q := newTileQueue()
	r := newRegions(mode{Width: 257, Height: 2}, q.publish)
	now := time.Now()
	r.scan(frame, stride, now)
	scratch := make([]byte, tileSize*tileSize*4)
	if i, _, _ := r.snapshot(now.Add(settleTime-1), scratch); i != -1 {
		t.Fatal("premature tile")
	}
	frame[256*4] = 25
	r.scan(frame, stride, now.Add(300*time.Millisecond))
	i, s, img := r.snapshot(now.Add(settleTime), scratch)
	if i != 0 || img.Rect.Dx() != 256 {
		t.Fatal("motion affected another tile")
	}
	r.publish(i, s, []byte("static"))
	if i, _ := q.take(); i != 0 {
		t.Fatal("static tile never published")
	}
	i, s, img = r.snapshot(now.Add(time.Second), scratch)
	if i != 1 || img.Rect.Dx() != 1 || img.Pix[0] != 25 {
		t.Fatal("incorrect edge crop")
	}
	frame[256*4] = 50
	r.scan(frame, stride, now.Add(time.Second))
	r.publish(i, s, []byte("stale"))
	if i, _ := q.take(); i != -1 {
		t.Fatal("stale decode restored")
	}
	frame[stride-1] = 123
	r.scan(frame, stride, now.Add(time.Second+time.Millisecond))
	if i, _ := q.take(); i != -1 {
		t.Fatal("row padding changed tile")
	}
	frame[0] = 15
	r.scan(frame, stride, now.Add(2*time.Second))
	if i, b := q.take(); i != 0 || b != nil {
		t.Fatal("missing immediate clear")
	}
}

func TestRegionPNG(t *testing.T) {
	done := make(chan []byte, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := newRegions(mode{Width: 1, Height: 1}, func(id int, b []byte) { done <- b })
	r.scan([]byte{5, 10, 25, 0}, 4, time.Now().Add(-time.Second))
	go r.run(ctx)
	select {
	case b := <-done:
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		red, green, blue, alpha := img.At(0, 0).RGBA()
		if red != 25*257 || green != 10*257 || blue != 5*257 || alpha != 65535 {
			t.Fatal("wrong BGRA conversion")
		}
	case <-time.After(time.Second):
		t.Fatal("PNG timeout")
	}
	r.scan(nil, 0, time.Now())
	if b := <-done; b != nil {
		t.Fatal("stale tile on capture failure")
	}
}

func TestTileQueue(t *testing.T) {
	q := newTileQueue()
	q.publish(0, []byte("large photo"))
	q.publish(1, []byte("text"))
	id, _ := q.take()
	if id != 1 {
		t.Fatal("small regions should go first")
	}
	q.publish(2, nil)
	if cancel, clear := q.preempt(id); cancel || clear != 2 {
		t.Fatal("lost partial update on unrelated clear")
	}
	q.publish(1, nil)
	if cancel, _ := q.preempt(id); !cancel {
		t.Fatal("continued stale update")
	}
	if i, b := q.take(); i != 1 || b != nil {
		t.Fatal("clear should precede other pixels")
	}
}

func TestPacing(t *testing.T) {
	if pacingWindow(1024, 1000, true, true) != 0 {
		t.Fatal("small updates delayed")
	}
	a := pacingWindow(12000, 20000, false, false)
	b := pacingWindow(12000, 8000, false, false)
	c := pacingWindow(12000, 8000, true, true)
	if a <= 0 || a >= b || b >= c || pacingWindow(4000000, 900, true, true) > 8*time.Millisecond {
		t.Fatal(a, b, c)
	}
	if packetDeadline(c, 0, 16) != 0 || packetDeadline(c, 1, 16) != 0 || packetDeadline(c, 8, 16) != c/2 {
		t.Fatal("bad send deadlines")
	}
}

func TestResizeCancelsTiles(t *testing.T) {
	q := newTileQueue()
	q.publish(1, []byte("in flight"))
	id, _ := q.take()
	q.publish(2, []byte("stale"))
	q.reset()
	q.publish(3, []byte("new"))
	if cancel, _ := q.preempt(id); !cancel {
		t.Fatal("old transfer survived resize")
	}
	for _, want := range []int{resetTiles, 3, -1} {
		if got, _ := q.take(); got != want {
			t.Fatalf("tile %d, want %d", got, want)
		}
	}
}
