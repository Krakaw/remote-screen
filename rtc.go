package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"remote-screen/internal/protocol"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// The encoder reads the latest target and consumes keyframe requests.
// Feedback never blocks the RTP writer or the cursor channel.
type streamOutput struct {
	kbps         atomic.Int32
	key          atomic.Bool
	info         func(mode, string)
	video        func([]byte, time.Duration) error
	repair       func([]byte, time.Duration) error
	cursor       func(int, int)
	still        func([]byte)
	retina, hevc bool
	resize       <-chan protocol.Screen
	resized      func(protocol.Screen)
	tile         func(int, []byte)
	lastMotion   atomic.Int64
	backoffUntil atomic.Int64
}

const playoutDelayURI = protocol.DelayURI

var errHEVC = errors.New("HEVC hardware encoder unavailable")

func newPeer(ip net.IP, hevc bool) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticRTP, *webrtc.RTPSender, *webrtc.DataChannel, error) {
	var engine webrtc.MediaEngine
	codec := webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
		SDPFmtpLine:  "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e033",
		RTCPFeedback: []webrtc.RTCPFeedback{{Type: "ccm", Parameter: "fir"}, {Type: "goog-remb"}},
	}
	pt := webrtc.PayloadType(106)
	if hevc {
		codec.MimeType = webrtc.MimeTypeH265
		codec.SDPFmtpLine = ""
		pt = 116
	}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: codec, PayloadType: pt}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := engine.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: playoutDelayURI}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, nil, nil, nil, err
	}
	registry := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(&engine, registry); err != nil {
		return nil, nil, nil, nil, err
	}
	// Restrict each offer to the interface used for authenticated signaling.
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(ip.IsLoopback())
	settings.SetIPFilter(func(candidate net.IP) bool { return candidate.Equal(ip) })
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	settings.SetLite(true)
	if err := settings.SetEphemeralUDPPortRange(8485, 8500); err != nil {
		return nil, nil, nil, nil, err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(&engine), webrtc.WithInterceptorRegistry(registry), webrtc.WithSettingEngine(settings))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	track, err := webrtc.NewTrackLocalStaticRTP(codec, "screen", "desktop")
	if err != nil {
		pc.Close()
		return nil, nil, nil, nil, err
	}
	tx, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		pc.Close()
		return nil, nil, nil, nil, err
	}
	ordered, retries := false, uint16(0)
	dc, err := pc.CreateDataChannel("pointer", &webrtc.DataChannelInit{Ordered: &ordered, MaxRetransmits: &retries})
	if err != nil {
		pc.Close()
		return nil, nil, nil, nil, err
	}
	return pc, track, tx.Sender(), dc, nil
}

func negotiate(ctx context.Context, c *websocket.Conn, pc *webrtc.PeerConnection) error {
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(offer); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("ICE gathering timed out")
	}
	c.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if err = c.WriteJSON(pc.LocalDescription()); err != nil {
		return err
	}
	c.SetReadLimit(64 << 10)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var answer webrtc.SessionDescription
	if err = c.ReadJSON(&answer); err != nil {
		return err
	}
	if answer.Type != webrtc.SDPTypeAnswer {
		return errors.New("expected WebRTC answer")
	}
	return pc.SetRemoteDescription(answer)
}

func (h *host) run(ctx context.Context, cancel context.CancelFunc, c *websocket.Conn, s *session, ip net.IP) error {
	pc, track, sender, dc, err := newPeer(ip, s.hevc)
	if err != nil {
		log.Print(err)
		return errors.New("Could not initialize WebRTC.")
	}
	defer pc.Close()
	details, err := newDetails(pc)
	if err != nil {
		return errors.New("Cannot create desktop detail channel.")
	}
	connected := make(chan struct{}, 1)
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			select {
			case connected <- struct{}{}:
			default:
			}
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			cancel()
		}
	})
	if err = negotiate(ctx, c, pc); err != nil {
		log.Print(err)
		return errors.New("WebRTC negotiation failed. Check video codec support on the viewer.")
	}
	// The pairing socket also accepts a live playback preference.
	extend := func() { c.SetReadDeadline(time.Now().Add(16 * time.Second)) }
	extend()
	c.SetPongHandler(func(string) error { extend(); return nil })
	c.SetReadLimit(128)
	var cinema atomic.Bool
	resize := make(chan protocol.Screen, 1)
	go func() {
		defer cancel()
		for {
			kind, message, err := c.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				return
			}
			switch string(message) {
			case protocol.Video:
				cinema.Store(true)
			case protocol.Desktop:
				cinema.Store(false)
			default:
				var msg protocol.Resize
				if !h.cfg.LiveResize || json.Unmarshal(message, &msg) != nil || !msg.Resize.Valid() {
					return
				}
				// Only the latest settled viewport matters during a transition.
				select {
				case <-resize:
				default:
				}
				resize <- msg.Resize
			}
			extend()
		}
	}()
	select {
	case <-ctx.Done():
		return nil
	case <-connected:
	case <-time.After(10 * time.Second):
		return errors.New("WebRTC connection timed out. Allow UDP ports 8485–8500 on the host.")
	}

	defer cancel()
	out := &streamOutput{still: details.publish, retina: s.Retina, hevc: s.hevc, resize: resize}
	out.kbps.Store(initialRate(s.mode))
	var q *tileQueue
	if s.regions {
		q = newTileQueue()
		out.tile = q.publish
		out.still = nil
		go q.run(ctx, details.channel, out)
	} else {
		go details.run(ctx)
	}
	out.resized = func(next protocol.Screen) {
		if q != nil {
			q.reset()
		}
		h.mu.Lock()
		s.mode, s.Retina = next.Mode, next.Retina
		h.mu.Unlock()
	}
	out.info = func(m mode, encoder string) {
		h.mu.Lock()
		s.mode = m
		s.Encoder = encoder
		h.mu.Unlock()
	}
	// Timestamp the current frame, not the previous interval. Desktop capture
	// may be silent for seconds. Never discard individual predicted frames.
	// Allow a small playout buffer for Wi-Fi jitter and bursty screen updates.
	var delayID uint8
	for _, ext := range sender.GetParameters().HeaderExtensions {
		if ext.URI == playoutDelayURI {
			delayID = uint8(ext.ID)
		}
	}
	desktopDelay, _ := (rtp.PlayoutDelayExtension{MinDelay: 2, MaxDelay: 6}).Marshal()
	videoDelay, _ := (rtp.PlayoutDelayExtension{MinDelay: 6, MaxDelay: 12}).Marshal()
	var packetizer rtp.Payloader = &codecs.H264Payloader{}
	if s.hevc {
		// Send VPS/SPS/PPS separately at each sync frame, including after resize.
		packetizer = &codecs.H265Payloader{SkipAggregation: true}
	}
	seq := rtp.NewRandomSequencer()
	var first sync.Once
	started := make(chan struct{})
	var last uint32
	// A keyframe requested while idle repairs the decoder without changing
	// the desktop. Only a genuine update should clear the lossless image.
	out.video = func(frame []byte, pts time.Duration) error {
		out.lastMotion.Store(time.Now().UnixMilli())
		if !s.regions {
			details.publish(nil)
		}
		return out.repair(frame, pts)
	}
	out.repair = func(frame []byte, pts time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := desktopDelay
		videoMode := cinema.Load()
		if videoMode {
			delay = videoDelay
		}
		stamp := uint32(pts.Microseconds() * 9 / 100)
		if int32(stamp-last) <= 0 && last != 0 {
			stamp = last + 1
		}
		last = stamp
		packets := packetizer.Payload(1160, frame)
		start := time.Now()
		window := pacingWindow(len(frame), out.kbps.Load(), videoMode, start.UnixMilli() < out.backoffUntil.Load())
		for i, payload := range packets {
			if offset := packetDeadline(window, i, len(packets)); offset > 0 {
				if wait := time.Until(start.Add(offset)); wait > 0 {
					time.Sleep(wait)
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
			packet := rtp.Packet{Header: rtp.Header{Version: 2, Marker: i == len(packets)-1, SequenceNumber: seq.NextSequenceNumber(), Timestamp: stamp}, Payload: payload}
			if delayID != 0 {
				if err := packet.SetExtension(delayID, delay); err != nil {
					return err
				}
			}
			if err := track.WriteRTP(&packet); err != nil {
				return err
			}
		}
		if len(packets) > 0 {
			first.Do(func() {
				h.mu.Lock()
				s.Live = true
				s.TargetKbps = int(out.kbps.Load())
				h.mu.Unlock()
				close(started)
			})
		}
		return nil
	}
	var serial atomic.Uint32
	out.cursor = func(x, y int) {
		if dc.ReadyState() != webrtc.DataChannelStateOpen || dc.BufferedAmount() > 128 {
			return
		}
		_ = dc.Send(protocol.Pointer{Serial: serial.Add(1), X: x, Y: y}.Bytes())
	}
	go out.feedback(sender, func(rate int32) { h.mu.Lock(); s.TargetKbps = int(rate); h.mu.Unlock() })
	done := make(chan error, 1)
	requested := s.mode
	go func() {
		defer close(done)
		done <- h.capture(ctx, s.Slot, requested, out)
	}()
	defer func() { cancel(); <-done }()
	ping := time.NewTicker(5 * time.Second)
	defer ping.Stop()
	timeout := time.NewTimer(25 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-started:
			timeout.Stop()
			started = nil
		case <-ctx.Done():
			return errors.New("Display disconnected.")
		case err := <-done:
			if err != nil && ctx.Err() == nil {
				if errors.Is(err, errHEVC) && s.hevc {
					// Signal the codec failure before closing the peer. Other
					// capture errors (including permissions) must not retry.
					c.SetWriteDeadline(time.Now().Add(3 * time.Second))
					c.WriteJSON(map[string]any{"error": err.Error(), "retryH264": true})
					return nil
				}
				log.Printf("Display %d: %v", s.Slot, err)
				return err
			}
			return errors.New("Display disconnected.")
		case <-timeout.C:
			return errors.New("No video received. Check the host's display permissions and video encoder.")
		case <-ping.C:
			if c.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
				return nil
			}
		}
	}
}

// Additive increase and multiplicative decrease, in kbit/s. Bound changes
// per receiver report interval so a burst of RTCP cannot thrash an encoder.
func initialRate(m mode) int32 { return int32(min(14000, max(4000, m.Width*m.Height/260))) }

type controller struct {
	target, limit int32
	changed       time.Time
	floor         time.Duration
}

func (b *controller) report(now time.Time, loss uint8, rtt time.Duration, remb int32) int32 {
	if rtt > 0 && (b.floor == 0 || rtt < b.floor) {
		b.floor = rtt
	}
	if now.Sub(b.changed) < 700*time.Millisecond {
		return b.target
	}
	next := b.target
	switch {
	case remb > 0:
		next = min(b.target, remb)
	case loss >= 6 || (rtt > 0 && rtt > b.floor+45*time.Millisecond):
		next = b.target * 3 / 4
	case loss <= 1 && rtt <= b.floor+20*time.Millisecond:
		next += max(250, b.limit/30)
	}
	next = max(900, min(b.limit, next))
	if next != b.target {
		b.changed = now
		b.target = next
	}
	return b.target
}

func roundTrip(now time.Time, r rtcp.ReceptionReport) time.Duration {
	if r.LastSenderReport == 0 {
		return 0
	}
	ntp := uint32((now.Unix()+2208988800)<<16) + uint32(int64(now.Nanosecond())*65536/1e9)
	elapsed := ntp - r.LastSenderReport - r.Delay
	if elapsed > 10*65536 {
		return 0
	}
	return time.Duration(elapsed) * time.Second / 65536
}

func (out *streamOutput) feedback(sender *webrtc.RTPSender, update func(int32)) {
	rate := out.kbps.Load()
	b := controller{target: rate, limit: rate * 3 / 2}
	var lastKey time.Time
	for {
		packets, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		now := time.Now()
		for _, packet := range packets {
			switch r := packet.(type) {
			case *rtcp.FullIntraRequest, *rtcp.PictureLossIndication:
				if now.Sub(lastKey) > 300*time.Millisecond {
					out.key.Store(true)
					lastKey = now
				}
			case *rtcp.ReceiverReport:
				for _, report := range r.Reports {
					b.report(now, report.FractionLost, roundTrip(now, report), 0)
				}
			case *rtcp.ReceiverEstimatedMaximumBitrate:
				if r.Bitrate > 0 && r.Bitrate < 1e9 {
					b.report(now, 0, 0, int32(r.Bitrate/1000))
				}
			}
		}
		if b.target < rate {
			out.backoffUntil.Store(now.Add(3 * time.Second).UnixMilli())
		}
		if b.target != rate {
			rate = b.target
			out.kbps.Store(rate)
			update(rate)
		}
	}
}
