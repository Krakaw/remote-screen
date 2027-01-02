package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"log"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/identity"
	"remote-screen/internal/input"
)

type inputSession struct {
	input.Status
	decision chan bool
	stop     context.CancelFunc
	key      []byte
	peer     *inputPeer // nil unless paired
	revoked  bool       // guarded by h.mu
	screen   input.Screen
	// Read by the event tap, which must never wait for h.mu.
	place atomic.Pointer[image.Rectangle]
}

// inputPeer is a saved PC, connected or not. Guarded by h.mu.
type inputPeer struct {
	input.HostPair
	id      int
	err     string
	blocked bool
}

func (h *host) loadInputPeers() error {
	pairs, err := input.LoadHostPairs()
	for _, p := range pairs {
		h.next++
		h.inputPeers = append(h.inputPeers, &inputPeer{HostPair: p, id: h.next})
	}
	return err
}

func (p *inputPeer) seat() input.Seat {
	return input.Seat{Side: p.Side, Screen: p.Screen, Place: p.Place}
}

// arrangeInputs reports the place of each PC by ID and moves the live ones
// there. Connected PCs take precedence, so one that is switched off never
// stands between another PC and the Mac. Caller holds h.mu.
func (h *host) arrangeInputs() (displays []image.Rectangle, places map[int]image.Rectangle) {
	displays, places = h.screens(), map[int]image.Rectangle{}
	var live []*inputSession
	var seats []input.Seat
	for _, s := range h.sharing {
		if s.Pending {
			continue
		}
		live = append(live, s)
		if s.peer != nil {
			seats = append(seats, s.peer.seat())
		} else {
			seats = append(seats, input.Seat{Side: s.Side, Screen: s.screen})
		}
	}
	taken := input.Arrange(displays, nil, seats)
	for i, s := range live {
		s.place.Store(&taken[i])
		places[s.ID] = taken[i]
	}
	var offline []*inputPeer
	seats = nil
	for _, p := range h.inputPeers {
		if _, ok := places[p.id]; !ok {
			offline = append(offline, p)
			seats = append(seats, p.seat())
		}
	}
	for i, b := range input.Arrange(displays, taken, seats) {
		places[offline[i].id] = b
	}
	return displays, places
}

// placeInput moves one paired PC. Everything else stays where the user last
// saw it, including PCs that had only a default place. Caller holds h.mu.
func (h *host) placeInput(id int, place input.Place) (found bool, err error) {
	i := slices.IndexFunc(h.inputPeers, func(p *inputPeer) bool { return p.id == id })
	if i < 0 || !place.Valid() || h.inputPeers[i].Side == input.Shortcut {
		return false, nil
	}
	solid, places := h.arrangeInputs()
	solid = slices.Clone(solid)
	before := make([]*input.Place, len(h.inputPeers))
	for n, p := range h.inputPeers {
		before[n] = p.Place
		b := places[p.id]
		if n == i || b.Empty() {
			continue
		}
		solid = append(solid, b)
		if p.Place == nil {
			p.Place = &input.Place{X: b.Min.X, Y: b.Min.Y, Width: b.Dx()}
		}
	}
	dropped := h.inputPeers[i].seat().Drop(place, solid)
	h.inputPeers[i].Place = &dropped
	if err := saveInputPeers(h.inputPeers); err != nil {
		for n, p := range h.inputPeers {
			p.Place = before[n]
		}
		return true, err
	}
	h.arrangeInputs()
	return true, nil
}

func saveInputPeers(peers []*inputPeer) error {
	pairs := make([]input.HostPair, len(peers))
	for i, p := range peers {
		pairs[i] = p.HostPair
	}
	return input.SaveHostPairs(pairs)
}

// Caller holds h.mu. Saved PCs keep their place, so a new request appears
// last and never moves another PC's controls.
func (h *host) inputStatus() ([]image.Rectangle, []input.Status) {
	displays, places := h.arrangeInputs()
	list := []input.Status{}
	for _, p := range h.inputPeers {
		s := input.Status{ID: p.id, Name: p.Name, IP: p.IP, Side: p.Side, Paired: true, Offline: true}
		for _, live := range h.sharing {
			if live.peer == p {
				s = live.Status
			}
		}
		s.Error, s.Arranged, s.Place = p.err, p.Place != nil, places[p.id]
		list = append(list, s)
	}
	for _, live := range h.sharing {
		if live.peer == nil {
			s := live.Status
			if !s.Pending {
				s.Check = ""
			}
			s.Place = places[s.ID]
			list = append(list, s)
		}
	}
	return displays, list
}

// Caller holds h.mu.
func (h *host) peerWithKey(key []byte) *inputPeer {
	for _, p := range h.inputPeers {
		if bytes.Equal(p.PublicKey, key) {
			return p
		}
	}
	return nil
}

// The only callers are the loopback dashboard and the in-process host UI.
// A stale approval must never authorize a subsequent request.
func (h *host) controlInput(id int, approve bool) bool {
	if !approve {
		for _, p := range h.inputPeers {
			if p.id == id {
				return h.forgetInput(p) == nil
			}
		}
	}
	i := slices.IndexFunc(h.sharing, func(s *inputSession) bool { return s.ID == id })
	if i < 0 {
		return false
	}
	s := h.sharing[i]
	if s.Pending {
		s.Pending = false
		s.decision <- approve
	} else if !approve {
		s.stop()
	} else {
		return false
	}
	return true
}

func (h *runningHost) ControlInput(id int, approve bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.controlInput(id, approve)
}

var errUnpaired = errors.New("This input pairing has ended.")

// Caller holds h.mu. Fail closed on a storage error and keep the control
// available so the user can retry revocation.
func (h *host) forgetInput(p *inputPeer) error {
	rest := slices.DeleteFunc(slices.Clone(h.inputPeers), func(other *inputPeer) bool { return other == p })
	err := saveInputPeers(rest)
	if err != nil {
		p.blocked = true
		p.err = "Could not remove the saved pairing. Check file permissions and try again."
		err = errors.New(p.err)
	} else {
		h.inputPeers = rest
	}
	for _, s := range h.sharing {
		if s.peer == p {
			s.revoked = err == nil
			s.stop()
		}
	}
	return err
}

func (h *host) rememberInput(ctx context.Context, s *inputSession) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.closed || !slices.Contains(h.sharing, s) || h.peerWithKey(s.key) != nil {
		return input.ErrProtocol
	}
	p := &inputPeer{HostPair: input.HostPair{PublicKey: s.key, IP: s.IP, Side: s.Side, Name: s.Name}, id: h.next + 1}
	peers := append(slices.Clone(h.inputPeers), p)
	if err := saveInputPeers(peers); err != nil {
		h.inputError = "Could not save the input pairing on the Mac."
		return errors.New(h.inputError)
	}
	// Give a saved pair its own stable ID. A late decline for the pending
	// request cannot revoke it, and a reconnect cannot invalidate Unpair.
	h.next++
	h.inputPeers, s.peer, s.ID, s.Paired = peers, p, p.id, true
	s.Check, s.Remember = "", false
	return nil
}

func (h *host) requestInput(req input.Request, ip string, stop context.CancelFunc) (*inputSession, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !input.ValidSide(req.Side) {
		return nil, input.ErrProtocol
	}
	resume := req.Action == input.Resume
	var peer *inputPeer
	if resume || req.Action == input.Unpair {
		peer = h.peerWithKey(req.PublicKey)
		if req.Code != "" || peer == nil {
			return nil, errUnpaired
		}
		if req.Action == input.Unpair {
			return nil, h.forgetInput(peer)
		}
		if peer.blocked {
			return nil, errors.New(peer.err)
		}
	} else if err := h.checkCode(req.Code); err != nil {
		return nil, err
	}
	for _, s := range h.sharing {
		switch {
		case resume && s.peer == peer:
			return nil, errors.New("This PC’s previous connection is still closing.")
		case s.Side == input.Shortcut && req.Side == input.Shortcut:
			return nil, errors.New("Another PC is already using this position. Choose a different one.")
		case s.Pending && !resume:
			return nil, errors.New("Another PC is already waiting for approval on the Mac.")
		}
	}
	name := identity.Valid(req.Name)
	s := &inputSession{
		Status:   input.Status{Name: name, IP: ip, Side: req.Side, Pending: !resume, Remember: req.Action == input.Pair, Paired: resume},
		decision: make(chan bool, 1), stop: stop, key: req.PublicKey, peer: peer,
	}
	if resume {
		if name != "" {
			peer.Name = name
		}
		if peer.Side != req.Side {
			peer.Place = nil
		}
		peer.IP, peer.Side, peer.err = ip, req.Side, ""
		s.ID, s.Name = peer.id, peer.Name
	} else {
		h.next++
		s.ID, s.Check = h.next, freshCode()[:6]
		h.inputError = ""
	}
	h.sharing = append(h.sharing, s)
	h.wg.Add(1)
	return s, nil
}

func (h *host) shareInput(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || !h.cfg.InputSharing || h.cfg.Demo || h.cfg.Platform != "darwin" {
		http.NotFound(w, r)
		return
	}
	c, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	defer context.AfterFunc(r.Context(), func() { c.Close() })()
	c.SetReadLimit(512)
	c.SetReadDeadline(time.Now().Add(8 * time.Second))
	var req input.Request
	if c.ReadJSON(&req) != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	if req.Action != "" {
		if !h.cfg.InputPairing || !req.Authentic(r.TLS) {
			input.Write(c, input.Event{Type: input.Failure, Text: input.ErrProtocol.Error()})
			return
		}
	} else if len(req.PublicKey) != 0 || len(req.Proof) != 0 {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	s, err := h.requestInput(req, ip, cancel)
	if errors.Is(err, errUnpaired) || (err == nil && req.Action == input.Unpair) {
		input.Write(c, input.Event{Type: input.Unpaired})
		return
	}
	if err == nil {
		defer func() {
			h.mu.Lock()
			h.sharing = slices.DeleteFunc(h.sharing, func(other *inputSession) bool { return other == s })
			h.arrangeInputs()
			h.mu.Unlock()
			h.wg.Done()
		}()
		err = h.runInput(ctx, cancel, c, s)
		h.mu.Lock()
		revoked := s.revoked
		h.mu.Unlock()
		if revoked {
			input.Write(c, input.Event{Type: input.Unpaired})
			return
		}
	}
	if err != nil && ctx.Err() == nil {
		input.Write(c, input.Event{Type: input.Failure, Text: err.Error()})
	}
}

func (h *host) runInput(ctx context.Context, cancel context.CancelFunc, c *websocket.Conn, s *inputSession) error {
	in := input.Read(ctx, cancel, c)
	if !s.Paired {
		if input.Write(c, input.Event{Type: input.Verify, Text: s.Check}) != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(input.ApprovalTimeout):
			return errors.New("Sharing request expired. Try again.")
		case <-in:
			return input.ErrProtocol
		case approved := <-s.decision:
			if !approved {
				return errors.New("The Mac declined input sharing.")
			}
		}
		if ctx.Err() != nil || input.Write(c, input.Event{Type: input.Approved}) != nil {
			return nil
		}
		if s.Remember {
			// Do not leave the Mac paired to a key the viewer could not save.
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(8 * time.Second):
				return errors.New("Timed out saving the pairing.")
			case e := <-in:
				if e.Type != input.Saved {
					return input.ErrProtocol
				}
			}
			if err := h.rememberInput(ctx, s); err != nil {
				return err
			}
		}
	}
	if s.Paired && (ctx.Err() != nil || input.Write(c, input.Event{Type: input.Paired}) != nil) {
		return nil
	}
	// Wait for the viewer's system permission dialog before touching the Mac.
	var screen input.Screen
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(input.ApprovalTimeout):
		return errors.New("The PC’s input permission timed out.")
	case e := <-in:
		screen = input.Screen{Width: e.X, Height: e.Y}
		if e.Type != input.ScreenSize || !screen.Valid() {
			return input.ErrProtocol
		}
	}
	h.mu.Lock()
	s.screen = screen
	if s.peer != nil {
		s.peer.Screen = screen
		if err := saveInputPeers(h.inputPeers); err != nil {
			log.Printf("Cannot save the PC's screen size: %v", err)
		}
	}
	h.arrangeInputs()
	h.mu.Unlock()

	// The tap must never wait for the network. If we cannot preserve the
	// event sequence, return control locally and end the whole session.
	out := make(chan input.Event, 64)
	done := make(chan struct{})
	var sourceErr error
	go func() {
		defer close(done)
		sourceErr = h.captureInput(ctx, func() image.Rectangle { return *s.place.Load() }, screen, func(e input.Event) bool {
			if ctx.Err() != nil {
				return false
			}
			select {
			case out <- e:
				return true
			default:
				return false
			}
		})
	}()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(input.Heartbeat)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			if sourceErr != nil && ctx.Err() == nil {
				h.mu.Lock()
				if s.peer != nil {
					s.peer.err = sourceErr.Error()
				} else {
					h.inputError = sourceErr.Error()
				}
				h.mu.Unlock()
				input.Write(c, input.Event{Type: input.Failure, Text: sourceErr.Error()})
			}
			return nil
		case e := <-in:
			if e.Type != input.Pong {
				return input.ErrProtocol
			}
			last = time.Now()
		case now := <-tick.C:
			if now.Sub(last) >= input.Timeout || input.Write(c, input.Event{Type: input.Ping}) != nil {
				return nil
			}
		case e := <-out:
			if ctx.Err() != nil || time.Since(last) >= input.Timeout {
				return nil
			}
			// A burst of absolute positions can be reduced to the last
			// position before the next click. Never drop relative deltas.
			if e.Type == input.Move && screen.Width != 0 {
				for range len(out) {
					next := <-out
					if next.Type != input.Move {
						if input.Write(c, e) != nil {
							return nil
						}
						e = next
						break
					}
					e = next
				}
			}
			if ctx.Err() != nil {
				return nil
			}
			if e.Type == input.Ready || e.Type == input.Enter || e.Type == input.Leave {
				h.mu.Lock()
				s.Ready, s.Remote, s.Relative = true, e.Type == input.Enter, screen.Width == 0
				h.mu.Unlock()
			}
			if input.Write(c, e) != nil {
				return nil
			}
		}
	}
}
