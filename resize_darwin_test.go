package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
	"remote-screen/internal/viewer/platform"
)

// macCapture launches the current executable as an isolated display helper.
func TestMain(m *testing.M) {
	if !captureChild() {
		os.Exit(m.Run())
	}
}

// Exercise the real capture pipe, WebRTC and VideoToolbox without capturing
// a desktop. Opt in because it needs an encoder, a decoder and a GUI session.
func TestFullscreenVideo(t *testing.T) {
	if os.Getenv("TEST_RESIZE") != "1" {
		t.Skip("set TEST_RESIZE=1 for the Mac video loopback test")
	}
	isolateConfig(t)
	h, err := startHost(hostOptions{addr: "127.0.0.1:0", demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	info := h.Info()
	addr, _, err := viewer.ParseAddress(info.Addresses[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, err := viewer.Probe(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := platform.NewDecoder(false)
	if err != nil {
		t.Fatal(err)
	}
	hw, ok := dec.(interface{ SupportsHEVC() bool })
	hevc := h.cfg.HEVC && ok && hw.SupportsHEVC()
	d := viewer.NewDisplay(protocol.Desktop)
	req := request{Code: info.Code, Mode: modes[5], Regions: true}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- viewer.Run(ctx, e, info.Fingerprint, req, dec, d)
	}()
	defer func() { cancel(); <-done; d.Close() }()
	var id int
	wait := func(want mode) {
		t.Helper()
		for {
			select {
			case err := <-done:
				t.Fatalf("stream ended waiting for %v: %v", want, err)
			case <-ctx.Done():
				t.Fatalf("waiting for %v, got %v", want, d.Stats().Size)
			case now := <-time.After(5 * time.Millisecond):
				u := d.Poll(now)
				if u.Frame == nil {
					continue
				}
				got := u.Frame.Size
				u.Frame.Close()
				if got != macVideoMode(want, hevc) {
					continue
				}
				active := h.status().Displays
				if len(active) != 1 || active[0].mode != want || id != 0 && active[0].ID != id {
					t.Fatal("lost display identity or size")
				}
				if strings.HasPrefix(active[0].Encoder, "HEVC") != hevc || strings.HasPrefix(d.Stats().Decoder, "HEVC") != hevc {
					t.Fatalf("codec mismatch: %s, %s", active[0].Encoder, d.Stats().Decoder)
				}
				id = active[0].ID
				t.Log("decoded", got, d.Stats().Decoder)
				return
			}
		}
	}
	wait(req.Mode)
	full := protocol.Screen{Mode: mode{Width: 4112, Height: 2580}, Retina: true}
	d.SetFullscreen(full)
	wait(full.Mode)
	d.SetFullscreen(protocol.Screen{})
	wait(req.Mode)
}

func TestMacVideoMode(t *testing.T) {
	for _, tc := range []struct{ desktop, video mode }{
		{mode{Width: 3840, Height: 2160}, mode{Width: 3840, Height: 2160}},
		{mode{Width: 4112, Height: 2580}, mode{Width: 4096, Height: 2570}},
		{mode{Width: 2580, Height: 4112}, mode{Width: 2570, Height: 4096}},
		{mode{Width: 5120, Height: 2880}, mode{Width: 4096, Height: 2304}},
	} {
		if got := macVideoMode(tc.desktop, true); got != tc.desktop {
			t.Fatalf("HEVC scaled %v to %v", tc.desktop, got)
		}
		got := macVideoMode(tc.desktop, false)
		if got != tc.video {
			t.Fatalf("desktop %v got %v, want %v", tc.desktop, got, tc.video)
		}
		if r := platform.Fit(tc.desktop.Width, tc.desktop.Height, got, false); r.Dx() != tc.desktop.Width || r.Dy() != tc.desktop.Height {
			t.Errorf("video leaves margins on %v: %v", tc.desktop, r)
		}
	}
}
