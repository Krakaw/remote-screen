package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"remote-screen/internal/viewer"
)

func TestDetailChanges(t *testing.T) {
	d := &detailSender{changes: make(chan []byte, 1)}
	d.publish(nil)
	if len(d.changes) != 0 {
		t.Fatal("motion should not generate repeated clear messages")
	}
	d.publish([]byte("first"))
	d.publish([]byte("second"))
	if got := <-d.changes; string(got) != "second" {
		t.Fatal("did not replace stale still")
	}
	d.publish([]byte("pending"))
	d.publish(nil)
	if got := <-d.changes; got != nil {
		t.Fatal("motion should invalidate pending image")
	}
	d.publish(nil)
	if len(d.changes) != 0 {
		t.Fatal("unexpected duplicate clear")
	}
}

func TestDashboardBoundary(t *testing.T) {
	h := newHost(settings{}, pattern)
	const addr = "127.0.0.1:40000"
	local := h.dashboard(addr)
	for _, tc := range []struct {
		handler                    http.Handler
		host, method, path, origin string
		showCode                   bool
		want                       int
	}{
		{local, addr, "GET", "/mode", "", true, 200},
		{local, "foreign.example", "GET", "/mode", "", false, 403},
		{local, addr, "POST", "/control", "https://foreign.example", false, 403},
		{local, addr, "POST", "/control", "http://" + addr, false, 204},
		{h.viewer(), addr, "GET", "/mode", "", false, 200},
		{h.viewer(), addr, "POST", "/control", "http://" + addr, false, 405},
	} {
		req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, strings.NewReader(`{"Action":"rotate"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", tc.origin)
		response := httptest.NewRecorder()
		tc.handler.ServeHTTP(response, req)
		if response.Code != tc.want {
			t.Errorf("%s %s: got %d, wanted %d", tc.method, tc.path, response.Code, tc.want)
		}
		if tc.path == "/mode" && response.Code == 200 {
			var data status
			if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
			if (data.Code != "") != tc.showCode {
				t.Fatal("code available to wrong listener")
			}
		}
	}
}

func TestLimits(t *testing.T) {
	h := newHost(settings{}, pattern)
	bad := request{Code: "wrong", Mode: modes[0]}
	for range 10 {
		if _, err := h.join(bad, "", nil); err == nil {
			t.Fatal("accepted invalid code")
		}
	}
	if _, err := h.join(request{Code: h.code, Mode: modes[0]}, "", nil); err == nil || !strings.Contains(err.Error(), "Too many") {
		t.Fatal("pairing not throttled")
	}
	h.rotate()
	if _, err := h.join(request{Code: h.code, Mode: mode{Width: 30000, Height: 1}}, "", nil); err == nil {
		t.Fatal("accepted invalid dimensions")
	}
	for i := 1; i <= maxDisplays; i++ {
		s, err := h.join(request{Code: h.code, Mode: modes[0]}, "", func() {})
		if err != nil || s.Slot != i {
			t.Fatal("wrong slot", s, err)
		}
		h.wg.Done()
	}
	if _, err := h.join(request{Code: h.code, Mode: modes[0]}, "", nil); err == nil {
		t.Fatal("over capacity")
	}
}

type fakeDecoder struct{}

func (fakeDecoder) Name() string { return "test" }
func (fakeDecoder) Close()       {}
func (fakeDecoder) Decode(b []byte) (*viewer.Frame, error) {
	return &viewer.Frame{Size: modes[0]}, nil
}

func TestStreamLifecycle(t *testing.T) {
	adapted := make(chan struct{}, 1)
	refresh := make(chan []byte, 1)
	tiles := make(chan []byte, 1)
	source := func(ctx context.Context, slot int, m mode, out *streamOutput) error {
		ticker := time.NewTicker(time.Millisecond * 15)
		defer ticker.Stop()
		out.info(m, "test")
		var still bool
		var patches <-chan []byte
		if out.tile != nil {
			patches = tiles
		}
		for i := 0; ; i++ {
			select {
			case <-ctx.Done():
				return nil
			case data := <-patches:
				out.tile(3, data)
			case image := <-refresh:
				still = image != nil
				if still {
					out.still(image)
					// A decoder refresh must not cancel a pending PNG.
					if err := out.repair([]byte{0, 0, 0, 1, 0x65, byte(slot)}, time.Duration(i)*time.Millisecond*15); err != nil {
						return err
					}
				}
			case <-ticker.C:
				out.cursor(slot, 100)
				if still {
					continue
				}
				if out.key.Load() && out.kbps.Load() < initialRate(m) {
					select {
					case adapted <- struct{}{}:
					default:
					}
				}
				sample := []byte{0, 0, 0, 1, 0x65, byte(slot)}
				if slot == 3 {
					sample = append([]byte{0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x33, 0, 0, 0, 1, 0x68, 0x12, 0x34}, sample...)
				}
				if err := out.video(sample, time.Duration(i)*time.Millisecond*15); err != nil {
					return err
				}
			}
		}
	}
	h := newHost(settings{Platform: "darwin", Demo: true}, source)
	srv := httptest.NewServer(h.viewer())
	defer srv.Close()
	defer h.shutdown()
	endpoint := "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream"
	if c, r, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Origin": {"https://foreign.example"}}); err == nil || r.StatusCode != 403 {
		if c != nil {
			c.Close()
		}
		t.Fatal("expected origin rejection")
	}
	type browserPeer struct {
		*websocket.Conn
		frames  chan int
		cursors chan int
		details chan webrtc.DataChannelMessage
	}
	connect := func(regions bool) *browserPeer {
		c, _, err := websocket.DefaultDialer.Dial(endpoint, http.Header{"Origin": {srv.URL}})
		if err != nil {
			t.Fatal(err)
		}
		var settings webrtc.SettingEngine
		settings.SetIncludeLoopbackCandidate(true)
		pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(); pc.Close() })
		v := &browserPeer{c, make(chan int, 1), make(chan int, 1), make(chan webrtc.DataChannelMessage, 512)}
		pc.OnDataChannel(func(channel *webrtc.DataChannel) {
			if channel.Label() == "detail" {
				channel.OnMessage(func(msg webrtc.DataChannelMessage) { v.details <- msg })
				return
			}
			if channel.Label() != "pointer" {
				return
			}
			channel.OnMessage(func(msg webrtc.DataChannelMessage) {
				if len(msg.Data) == 8 {
					select {
					case v.cursors <- int(msg.Data[5]):
					default:
					}
				}
			})
		})
		pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
			ssrc := uint32(track.SSRC())
			_ = pc.WriteRTCP([]rtcp.Packet{
				&rtcp.ReceiverReport{SSRC: 42, Reports: []rtcp.ReceptionReport{{SSRC: ssrc, FractionLost: 12}}},
				&rtcp.PictureLossIndication{SenderSSRC: 42, MediaSSRC: ssrc},
			})
			for {
				packet, _, err := track.ReadRTP()
				if err != nil {
					return
				}
				if len(packet.Payload) == 2 {
					select {
					case v.frames <- int(packet.Payload[1]):
					default:
					}
				}
			}
		})
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if err = c.WriteJSON(request{Code: h.status().Code, Regions: regions, Mode: modes[0]}); err != nil {
			t.Fatal(err)
		}
		var offer webrtc.SessionDescription
		if err = c.ReadJSON(&offer); err != nil {
			t.Fatal(err)
		}
		if err = pc.SetRemoteDescription(offer); err != nil {
			t.Fatal(err)
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = pc.SetLocalDescription(answer); err != nil {
			t.Fatal(err)
		}
		if err = c.WriteJSON(answer); err != nil {
			t.Fatal(err)
		}
		return v
	}
	frame := func(v *browserPeer, slot int) {
		t.Helper()
		for _, ch := range []chan int{v.frames, v.cursors} {
			select {
			case got := <-ch:
				if got != slot {
					t.Fatalf("slot %d, want %d", got, slot)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for media")
			}
		}
	}
	one := connect(false)
	frame(one, 1)
	select {
	case <-adapted:
	case <-time.After(3 * time.Second):
		t.Fatal("loss feedback and keyframe request did not reach capture")
	}
	// Resume video during a large transfer, then verify that the next image
	// is delivered intact even if old chunks were already in flight.
	message := func(v *browserPeer) webrtc.DataChannelMessage {
		t.Helper()
		select {
		case msg := <-v.details:
			return msg
		case <-time.After(5 * time.Second):
			t.Fatal("no detail message")
			return webrtc.DataChannelMessage{}
		}
	}
	refresh <- make([]byte, 4<<20)
	if msg := message(one); !msg.IsString || string(msg.Data) != "4194304" {
		t.Fatal("missing initial image size")
	}
	refresh <- nil
	for {
		if msg := message(one); msg.IsString {
			if string(msg.Data) != "0" {
				t.Fatal("missing clear on motion")
			}
			break
		}
	}
	image := bytes.Repeat([]byte("second image"), 8193)
	refresh <- image
	if msg := message(one); !msg.IsString || string(msg.Data) != strconv.Itoa(len(image)) {
		t.Fatal("wrong replacement image size")
	}
	var received []byte
	for len(received) < len(image) {
		msg := message(one)
		if msg.IsString || len(msg.Data) > 12<<10 {
			t.Fatal("unexpected image chunk")
		}
		received = append(received, msg.Data...)
	}
	if !bytes.Equal(received, image) {
		t.Fatal("corrupt replacement image")
	}
	refresh <- nil
	if msg := message(one); !msg.IsString || string(msg.Data) != "0" {
		t.Fatal("did not clear completed image")
	}
	two := connect(true)
	frame(two, 2)
	tile := bytes.Repeat([]byte("pixel"), 4000)
	tiles <- tile
	if msg := message(two); !msg.IsString || string(msg.Data) != "tile 3 20000" {
		t.Fatal("missing tile header")
	}
	received = nil
	for len(received) < len(tile) {
		msg := message(two)
		if msg.IsString || len(msg.Data) > 12<<10 {
			t.Fatal("live video interrupted tile transfer")
		}
		received = append(received, msg.Data...)
	}
	if !bytes.Equal(received, tile) {
		t.Fatal("corrupt tile")
	}
	tiles <- nil
	if msg := message(two); !msg.IsString || string(msg.Data) != "tile 3 0" {
		t.Fatal("missing tile clear")
	}
	for range 4 {
		frame(one, 1)
		frame(two, 2)
	}
	if len(h.status().Displays) != 2 {
		t.Fatal("expected two active displays")
	}
	// The native receiver should coexist with both browser-style peers.
	secure := httptest.NewTLSServer(h.viewer())
	defer secure.Close()
	nativeContext, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	endpointTLS, err := viewer.Probe(nativeContext, strings.TrimPrefix(secure.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	join := request{Code: h.status().Code, Mode: modes[0], Regions: true}
	bad := join
	bad.Code = "11111111"
	if bad.Code == join.Code {
		bad.Code = "22222222"
	}
	if err := viewer.Run(nativeContext, endpointTLS, endpointTLS.Fingerprint, bad, fakeDecoder{}, viewer.NewDisplay("auto")); err == nil || !strings.Contains(err.Error(), "Incorrect") {
		t.Fatal("pairing error not surfaced", err)
	}
	d := viewer.NewDisplay("auto")
	defer d.Close()
	nativeDone := make(chan error, 1)
	go func() {
		nativeDone <- viewer.Run(nativeContext, endpointTLS, endpointTLS.Fingerprint, join, fakeDecoder{}, d)
	}()
	for {
		select {
		case err := <-nativeDone:
			t.Fatal(err)
		case <-nativeContext.Done():
			t.Fatal("native media timeout")
		case now := <-time.After(10 * time.Millisecond):
			u := d.Poll(now)
			u.Frame.Close()
			if u.Frame == nil || u.Pointer.X != 3 {
				continue
			}
		}
		break
	}
	h.mu.Lock()
	h.rotate()
	for _, s := range h.sessions {
		if s.Slot == 3 {
			s.stop()
		}
	}
	h.mu.Unlock()
	select {
	case <-nativeDone:
	case <-time.After(4 * time.Second):
		t.Fatal("native viewer did not exit on host disconnect")
	}
	frame(two, 2)
	one.Close()
	deadline := time.Now().Add(2 * time.Second)
	for len(h.status().Displays) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("display not released")
		}
		time.Sleep(10 * time.Millisecond)
	}
	frame(two, 2)
	next := connect(false)
	frame(next, 1)
	h.shutdown()
	if len(h.status().Displays) != 0 {
		t.Fatal("sessions remain after shutdown")
	}
}

func TestController(t *testing.T) {
	b := controller{target: 8000, limit: 12000}
	now := time.Now()
	report := func(loss uint8, rtt time.Duration, remb int32) int32 {
		now = now.Add(time.Second)
		return b.report(now, loss, rtt, remb)
	}
	if report(0, 5*time.Millisecond, 0) != 8400 {
		t.Fatal("no recovery")
	}
	if report(8, 10*time.Millisecond, 0) != 6300 {
		t.Fatal("no loss backoff")
	}
	if b.report(now, 8, time.Second, 0) != 6300 {
		t.Fatal("too many adjustments")
	}
	if report(0, 80*time.Millisecond, 0) >= 6300 {
		t.Fatal("no latency backoff")
	}
	if report(0, 0, 2000) != 2000 {
		t.Fatal("ignored REMB")
	}
	for range 100 {
		report(40, 0, 0)
	}
	if b.target != 900 {
		t.Fatal("lower bound")
	}
	for range 100 {
		report(0, 0, 0)
	}
	if b.target != 12000 {
		t.Fatal("upper bound")
	}
	if roundTrip(time.Unix(0, 0), rtcp.ReceptionReport{LastSenderReport: uint32((2208988800<<16 - 8192) & 0xffffffff), Delay: 4096}) != time.Second/16 {
		t.Fatal("RTT calculation")
	}
}

func TestNativeReconnect(t *testing.T) {
	// A real ICE peer and socket are torn down each time. Only capture and
	// decode are stubbed so this also runs without desktop permissions.
	source := func(ctx context.Context, slot int, m mode, out *streamOutput) error {
		out.info(m, "test")
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for i := 1; ; i++ {
			select {
			case <-ctx.Done():
				return nil
			case <-tick.C:
				frame := []byte{0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x33, 0, 0, 0, 1, 0x68, 0x12, 0x34, 0, 0, 0, 1, 0x65, byte(slot)}
				if err := out.video(frame, time.Duration(i)*25*time.Millisecond); err != nil {
					return err
				}
			}
		}
	}
	h := newHost(settings{Platform: "darwin", Demo: true}, source)
	server := httptest.NewTLSServer(h.viewer())
	defer server.Close()
	defer h.shutdown()
	for i := range 5 {
		func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			e, err := viewer.Probe(ctx, strings.TrimPrefix(server.URL, "https://"))
			if err != nil {
				t.Fatal(err)
			}
			d := viewer.NewDisplay("video")
			defer d.Close()
			done := make(chan error, 1)
			req := request{Code: h.status().Code, Mode: modes[0], Regions: true}
			go func() { done <- viewer.Run(ctx, e, e.Fingerprint, req, fakeDecoder{}, d) }()
			for {
				select {
				case err := <-done:
					t.Fatal("early disconnect", err)
				case <-ctx.Done():
					t.Fatal("no first picture", i)
				case now := <-time.After(10 * time.Millisecond):
					u := d.Poll(now)
					if u.Frame == nil {
						continue
					}
					u.Frame.Close()
				}
				break
			}
			peers := h.status().Displays
			if len(peers) != 1 || peers[0].Slot != 1 {
				t.Fatal("slot unavailable", i)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("client disconnect timed out")
			}
			deadline := time.Now().Add(3 * time.Second)
			for len(h.status().Displays) != 0 {
				if time.Now().After(deadline) {
					t.Fatal("slot still occupied after disconnect", i)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
}
