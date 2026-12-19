package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"remote-screen/internal/protocol"
)

func peer(loopback bool) (*webrtc.PeerConnection, error) {
	var m webrtc.MediaEngine
	if err := m.RegisterDefaultCodecs(); err != nil {
		return nil, err
	}
	if err := m.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: protocol.DelayURI}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	reg := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(&m, reg); err != nil {
		return nil, err
	}
	var s webrtc.SettingEngine
	s.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	s.SetIncludeLoopbackCandidate(loopback)
	return webrtc.NewAPI(webrtc.WithSettingEngine(s), webrtc.WithMediaEngine(&m), webrtc.WithInterceptorRegistry(reg)).NewPeerConnection(webrtc.Configuration{})
}

// Only native hardware decoders opt into HEVC. Other viewers keep the
// original H.264 offer and may still use the software decoder.
type hevcDecoder interface {
	SupportsHEVC() bool
	SetHEVC(bool)
}

var errRetryH264 = errors.New("HEVC unavailable, retrying with H.264")
var errDisconnected = errors.New("Display disconnected")

type session struct {
	ctx      context.Context
	pc       *webrtc.PeerConnection
	d        *Display
	buffer   atomic.Int64
	frames   chan accessUnit
	problems chan error
	ssrc     atomic.Uint32
	lastPLI  atomic.Int64
	reset    atomic.Bool
}

func (s *session) fail(err error) {
	select {
	case s.problems <- err:
	default:
	}
}

func hostMessage(data []byte) error {
	var status struct {
		Error     string
		RetryH264 bool
	}
	if json.Unmarshal(data, &status) == nil && status.Error != "" && len(status.Error) < 512 {
		if status.RetryH264 {
			return errRetryH264
		}
		return errors.New(status.Error)
	}
	return errDisconnected
}

// Run owns networking and decoding for one connection. Poll the display on
// the UI thread, cancel to disconnect, then release its retained surfaces.
func Run(parent context.Context, e Endpoint, pin string, req protocol.Request, decoder Decoder, d *Display) error {
	defer decoder.Close()
	hw, ok := decoder.(hevcDecoder)
	req.HEVC = ok && hw.SupportsHEVC()
	err := runSession(parent, e, pin, req, decoder, d)
	if !req.HEVC || !errors.Is(err, errRetryH264) || parent.Err() != nil {
		return err
	}
	// Only retry a codec failure, once, against the same verified host.
	// The new peer restarts pointer serials and may use a different tile grid.
	d.resetStream()
	req.HEVC = false
	return runSession(parent, e, pin, req, decoder, d)
}

func runSession(parent context.Context, e Endpoint, pin string, req protocol.Request, decoder Decoder, d *Display) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ws, err := e.pair(ctx, pin, req)
	if err != nil {
		return err
	}
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	ws.SetReadDeadline(time.Now().Add(12 * time.Second))
	_, raw, err := ws.ReadMessage()
	if err != nil {
		return errDisconnected
	}
	var offer webrtc.SessionDescription
	if json.Unmarshal(raw, &offer) != nil || offer.Type != webrtc.SDPTypeOffer {
		return hostMessage(raw)
	}
	ip, _, _ := net.SplitHostPort(ws.RemoteAddr().String())
	pc, err := peer(net.ParseIP(ip).IsLoopback())
	if err != nil {
		return err
	}
	s := session{ctx: ctx, pc: pc, d: d, frames: make(chan accessUnit, 5), problems: make(chan error, 1)}
	s.buffer.Store(int64(30 * time.Millisecond))
	overlay := newOverlays(d)
	var workers sync.WaitGroup
	workers.Go(func() { overlay.run(ctx) })

	// The select loop starts the only track reader. Pion callbacks never add
	// workers during shutdown or access a renderer after it has been released.
	tracks := make(chan *webrtc.TrackRemote, 1)
	defer func() { cancel(); ws.Close(); pc.Close(); overlay.close(); workers.Wait() }()
	pc.OnDataChannel(func(ch *webrtc.DataChannel) {
		switch ch.Label() {
		case "pointer":
			ch.OnMessage(func(m webrtc.DataChannelMessage) {
				if ctx.Err() == nil && !m.IsString {
					d.point(m.Data)
				}
			})
		case "detail":
			ch.OnMessage(func(m webrtc.DataChannelMessage) { overlay.message(m.IsString, m.Data) })
			ch.OnClose(overlay.close)
		}
	})
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		select {
		case tracks <- t:
		default:
		}
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.fail(errDisconnected)
		}
	})
	if err = pc.SetRemoteDescription(offer); err != nil {
		return errors.New("Invalid WebRTC offer")
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	if err = pc.SetLocalDescription(answer); err != nil {
		return err
	}
	ws.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if err = ws.WriteJSON(answer); err != nil {
		return errDisconnected
	}
	ws.SetReadLimit(4096)
	extend := func() { ws.SetReadDeadline(time.Now().Add(17 * time.Second)) }
	extend()
	ws.SetPingHandler(func(data string) error {
		extend()
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(3*time.Second))
	})
	workers.Go(func() {
		_, data, err := ws.ReadMessage()
		if err != nil {
			s.fail(errDisconnected)
		} else {
			s.fail(hostMessage(data))
		}
	})
	previous := time.Now()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(30 * time.Second)
	defer timeout.Stop()
	var policy policy
	var previousLoss int32
	current := ws.initial
	active := ""
	update := func() error {
		mode := policy.effective(d.Stats().Preference)
		if active == mode {
			return nil
		}
		delay := 30 * time.Millisecond
		if mode == protocol.Video {
			delay = 75 * time.Millisecond
		}
		s.buffer.Store(int64(delay))
		d.mu.Lock()
		d.stats.Mode = mode
		d.stats.Buffer = delay
		d.mu.Unlock()
		active = mode
		ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
		return ws.WriteMessage(websocket.TextMessage, []byte(mode))
	}
	if err = update(); err != nil {
		return errDisconnected
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-s.problems:
			return err
		case t := <-tracks:
			hevc := strings.EqualFold(t.Codec().MimeType, webrtc.MimeTypeH265)
			avc := strings.EqualFold(t.Codec().MimeType, webrtc.MimeTypeH264)
			if s.ssrc.Load() != 0 || (!avc && !(hevc && req.HEVC && ws.info.HEVC)) {
				return errors.New("Unexpected video track")
			}
			if hw, ok := decoder.(hevcDecoder); ok {
				hw.SetHEVC(hevc)
			}
			workers.Go(func() { s.decode(decoder, hevc) })
			s.ssrc.Store(uint32(t.SSRC()))
			workers.Go(func() { s.receive(t, hevc) })
		case <-timeout.C:
			if d.Stats().Size.Width == 0 {
				return errors.New("No decoded frame. Check host capture and UDP ports 8485–8500")
			}
		case now := <-ticker.C:
			if ws.info.LiveResize {
				next := d.target(ws.initial)
				if ws.info.Demo {
					next.Retina = false
				}
				if next != current {
					ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
					if ws.WriteJSON(protocol.Resize{Resize: next}) != nil {
						return errDisconnected
					}
					current = next
				}
			}
			dt := now.Sub(previous)
			previous = now
			pair, ok := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePairStats()
			// RTP packet loss and skipped frames are separate quantities.
			// The receiver reports account for reordering and late repairs.
			loss := -1
			for _, stat := range pc.GetStats() {
				if in, valid := stat.(webrtc.InboundRTPStreamStats); valid && uint32(in.SSRC) == s.ssrc.Load() && in.PacketsReceived > 0 {
					loss = max(0, int(in.PacketsLost-previousLoss))
					previousLoss = in.PacketsLost
					break
				}
			}
			d.mu.Lock()
			if loss >= 0 {
				d.lost = loss
			}
			policy.sample(dt, d.decoded, d.bytes)
			m := &d.stats
			if ok && pair.ResponsesReceived > 0 {
				m.RTT = time.Duration(pair.CurrentRoundTripTime * 1e9)
			}
			m.Mbps = float64(d.bytes) * 8 / dt.Seconds() / 1e6
			m.FPS = int(float64(d.submitted)/dt.Seconds() + 0.5)
			m.Decoded += d.decoded
			m.Packets += d.packets
			m.Bytes += d.bytes
			m.Lost += d.lost
			m.Loss = -1
			if d.packets+d.lost > 0 {
				m.Loss = float64(d.lost) * 100 / float64(d.packets+d.lost)
			}
			d.submitted, d.decoded, d.packets, d.bytes, d.lost = 0, 0, 0, 0, 0
			d.mu.Unlock()
			if err = update(); err != nil {
				return errDisconnected
			}
		}
	}
}

func (s *session) requestKey() {
	now := time.Now().UnixMilli()
	prev := s.lastPLI.Load()
	if now-prev < 300 || !s.lastPLI.CompareAndSwap(prev, now) {
		return
	}
	_ = s.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: s.ssrc.Load()}})
}

func (s *session) receive(t *webrtc.TrackRemote, hevc bool) {
	a := assembler{hevc: hevc}
	var playout clock
	var previous time.Time
	var stamp uint32
	var jitter time.Duration
	needKey := true
	readerDone := make(chan struct{})
	type arrival struct {
		packet   *rtp.Packet
		received time.Time
	}
	incoming := make(chan arrival, 128)
	go func() {
		defer close(readerDone)
		for {
			pkt, _, err := t.ReadRTP()
			if err != nil {
				s.fail(errDisconnected)
				return
			}
			select {
			case <-s.ctx.Done():
				return
			case incoming <- arrival{pkt, time.Now()}:
			}
		}
	}()
	defer func() { <-readerDone }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var index uint8
	for _, rx := range s.pc.GetReceivers() {
		for _, ext := range rx.GetParameters().HeaderExtensions {
			if ext.URI == protocol.DelayURI {
				index = uint8(ext.ID)
			}
		}
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-tick.C:
			if a.expired(now, time.Duration(s.buffer.Load())) {
				s.d.mu.Lock()
				s.d.lost++
				s.d.stats.Dropped++
				s.d.mu.Unlock()
				needKey = true
			}
			if s.reset.Swap(false) {
				needKey = true
			}
			if needKey {
				s.requestKey()
			}
		case packet := <-incoming:
			pkt, now := packet.packet, packet.received
			if !previous.IsZero() {
				delta := now.Sub(previous) - time.Duration(int32(pkt.Timestamp-stamp))*time.Second/90000
				jitter += (delta.Abs() - jitter) / 16
			}
			previous, stamp = now, pkt.Timestamp
			units, lost := a.push(pkt, now)
			s.d.mu.Lock()
			s.d.bytes += len(pkt.Payload)
			s.d.packets++
			s.d.lost += lost
			s.d.stats.Jitter = jitter
			if lost > 0 {
				s.d.stats.Dropped++
			}
			s.d.mu.Unlock()
			if s.reset.Swap(false) || lost > 0 {
				needKey = true
				s.requestKey()
			}
			for _, u := range units {
				if needKey && !u.key {
					continue
				}
				needKey = false
				delay := time.Duration(s.buffer.Load())
				if index != 0 {
					var hint rtp.PlayoutDelayExtension
					if hint.Unmarshal(pkt.GetExtension(index)) == nil && hint.MaxDelay >= hint.MinDelay && hint.MaxDelay > 0 && hint.MaxDelay <= 20 {
						delay = min(max(delay, time.Duration(hint.MinDelay)*10*time.Millisecond), time.Duration(hint.MaxDelay)*10*time.Millisecond)
					}
				}
				u.due = playout.deadline(u.stamp, u.received, delay)
				select {
				case s.frames <- u:
				default:
					needKey = true
					s.d.mu.Lock()
					s.d.stats.Dropped++
					s.d.mu.Unlock()
					s.requestKey()
				}
			}
		}
	}
}

func (s *session) decode(dec Decoder, hevc bool) {
	waiting := false
	failures := 0
	for {
		select {
		case <-s.ctx.Done():
			return
		case unit := <-s.frames:
			if waiting && !unit.key {
				continue
			}
			start := time.Now()
			f, err := dec.Decode(unit.data)
			if err != nil {
				failures++
				waiting = true
				s.reset.Store(true)
				s.requestKey()
				if failures >= 7 || errors.Is(err, io.ErrClosedPipe) {
					if hevc {
						s.fail(errRetryH264)
					} else {
						s.fail(fmt.Errorf("H.264 decoder stopped: %w", err))
					}
					return
				}
				continue
			}
			waiting = false
			if f == nil {
				continue
			}
			failures = 0
			f.due, f.received = unit.due, unit.received
			s.d.enqueue(f, dec.Name(), time.Since(start))
		}
	}
}
