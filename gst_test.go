//go:build gsttest || windows || linux

package main

import (
	"bytes"
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestGStreamer(t *testing.T) {
	if os.Getenv("TEST_GST") == "" {
		t.Skip("set TEST_GST=1 to run with GStreamer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	count := 0
	out := &streamOutput{info: func(m mode, name string) { t.Log(name) }, cursor: func(x, y int) {}}
	var received atomic.Bool
	out.tile = func(i int, png []byte) {
		if bytes.HasPrefix(png, []byte("\x89PNG")) {
			received.Store(true)
		}
	}
	out.kbps.Store(4000)
	out.video = func(frame []byte, _ time.Duration) error {
		if !bytes.HasPrefix(frame, []byte{0, 0, 0, 1}) && !bytes.HasPrefix(frame, []byte{0, 0, 1}) {
			t.Fatal("expected Annex B")
		}
		count++
		if count == 10 {
			out.kbps.Store(3000)
			out.key.Store(true)
		}
		if count == 45 {
			cancel()
		}
		return nil
	}
	source := gstSource{pipeline: "videotestsrc is-live=true pattern=ball ! video/x-raw,width=1280,height=720,framerate=60/1 ! tee name=t t. ! appsink name=pointer max-buffers=1 drop=true sync=false async=false t.", metadata: true, encoders: platformEncoders()}
	err := gstStream(ctx, modes[0], out, source)
	if !received.Load() {
		t.Errorf("no lossless tile received")
	}
	if count != 45 {
		t.Fatalf("received %d frames: %v", count, err)
	}
}
