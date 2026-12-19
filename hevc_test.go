package main

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remote-screen/internal/viewer"
)

type testDecoder struct {
	fakeDecoder
	supports, hevc bool
}

func (d *testDecoder) SupportsHEVC() bool { return d.supports }
func (d *testDecoder) SetHEVC(on bool)    { d.hevc = on }
func (d *testDecoder) Decode(b []byte) (*viewer.Frame, error) {
	if d.hevc {
		return nil, io.ErrClosedPipe
	}
	return d.fakeDecoder.Decode(b)
}

// Use real WebRTC signaling and tracks. A failing hardware session should
// retry once, with the same credentials and an H.264-only request.
func TestCodecFallback(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		host, viewer, failEncode bool
		want                     string
	}{
		{"older host", false, true, false, "H"},
		{"older viewer", true, false, false, "H"},
		{"encoder fails", true, true, true, "EH"},
		{"decoder fails", true, true, false, "EH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := make(chan string, 4)
			source := func(ctx context.Context, slot int, m mode, out *streamOutput) error {
				if out.hevc {
					attempts <- "E"
				} else {
					attempts <- "H"
				}
				if out.hevc && tc.failEncode {
					return errHEVC
				}
				var frame []byte
				types := []byte{0x67, 0x68, 0x65}
				if out.hevc {
					types = []byte{64, 66, 68, 38}
				}
				for _, k := range types {
					frame = append(frame, 0, 0, 0, 1, k, 1, 2, 3)
				}
				tick := time.NewTicker(25 * time.Millisecond)
				defer tick.Stop()
				for i := 1; ; i++ {
					select {
					case <-ctx.Done():
						return nil
					case <-tick.C:
						if err := out.video(frame, time.Duration(i)*25*time.Millisecond); err != nil {
							return err
						}
					}
				}
			}
			h := newHost(settings{Platform: "darwin", HEVC: tc.host, Demo: true}, source)
			server := httptest.NewTLSServer(h.viewer())
			defer server.Close()
			defer h.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			e, err := viewer.Probe(ctx, strings.TrimPrefix(server.URL, "https://"))
			if err != nil {
				t.Fatal(err)
			}
			dec := &testDecoder{supports: tc.viewer}
			d := viewer.NewDisplay("desktop")
			done := make(chan error, 1)
			go func() {
				defer close(done)
				done <- viewer.Run(ctx, e, e.Fingerprint, request{Code: h.status().Code, Mode: modes[0]}, dec, d)
			}()
			defer func() { cancel(); <-done; d.Close() }()
			var got string
			for {
				select {
				case err := <-done:
					t.Fatalf("stream ended after %s: %v", got, err)
				case <-ctx.Done():
					t.Fatal("no fallback frame after", got)
				case attempt := <-attempts:
					got += attempt
				case now := <-time.After(10 * time.Millisecond):
					u := d.Poll(now)
					if u.Frame != nil {
						u.Frame.Close()
						if got != tc.want {
							t.Fatalf("attempts %q, want %q", got, tc.want)
						}
						return
					}
				}
			}
		})
	}
}
