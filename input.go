package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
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
	revoked  bool // guarded by h.mu
}

// The only callers are the loopback dashboard and the in-process host UI.
// A stale approval must never authorize a subsequent request.
func (h *host) controlInput(id int, approve bool) bool {
	if !approve && h.inputPeer != nil && h.peerID == id {
		return h.forgetInput() == nil
	}
	s := h.sharing
	if s == nil || s.ID != id {
		return false
	}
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
func (h *host) forgetInput() error {
	if err := input.ForgetHostPair(); err != nil {
		h.inputBlocked = true
		h.inputError = "Could not remove the saved pairing. Check file permissions and try again."
		if h.sharing != nil {
			h.sharing.stop()
		}
		return errors.New(h.inputError)
	}
	h.inputPeer, h.peerID, h.inputError, h.inputBlocked = nil, 0, "", false
	if s := h.sharing; s != nil {
		s.revoked = true
		s.stop()
	}
	return nil
}

func (h *host) rememberInput(ctx context.Context, s *inputSession) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.closed || h.sharing != s || h.inputPeer != nil {
		return input.ErrProtocol
	}
	p := &input.HostPair{PublicKey: s.key, IP: s.IP, Side: s.Side, Name: s.Name}
	if err := p.Save(); err != nil {
		h.inputError = "Could not save the input pairing on the Mac."
		return errors.New(h.inputError)
	}
	// Give a saved pair its own stable ID. A late decline for the pending
	// request cannot revoke it, and a reconnect cannot invalidate Unpair.
	h.next++
	h.inputPeer, h.peerID, s.ID, s.Paired = p, h.next, h.next, true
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
	if resume || req.Action == input.Unpair {
		if req.Code != "" || h.inputPeer == nil || !bytes.Equal(req.PublicKey, h.inputPeer.PublicKey) {
			return nil, errUnpaired
		}
		if req.Action == input.Unpair {
			return nil, h.forgetInput()
		}
		if h.inputBlocked {
			return nil, errors.New(h.inputError)
		}
	} else {
		if err := h.checkCode(req.Code); err != nil {
			return nil, err
		}
		if h.inputPeer != nil {
			return nil, errors.New("This Mac is paired. Unpair the previous viewer on the Mac first.")
		}
	}
	if h.sharing != nil {
		return nil, errors.New("Another computer is already sharing or waiting for input.")
	}
	id, name := h.peerID, identity.Valid(req.Name)
	if !resume {
		h.next++
		id = h.next
	}
	s := &inputSession{
		Status:   input.Status{ID: id, Name: name, IP: ip, Side: req.Side, Pending: !resume, Remember: req.Action == input.Pair, Paired: resume},
		decision: make(chan bool, 1), stop: stop, key: req.PublicKey,
	}
	if resume {
		if name != "" {
			h.inputPeer.Name = name
		}
		s.Name = h.inputPeer.Name
		h.inputPeer.IP, h.inputPeer.Side = ip, req.Side
	} else {
		s.Check = freshCode()[:6]
	}
	h.sharing, h.inputError = s, ""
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
			h.sharing = nil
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

	// The tap must never wait for the network. If we cannot preserve the
	// event sequence, return control locally and end the whole session.
	out := make(chan input.Event, 64)
	done := make(chan struct{})
	var sourceErr error
	go func() {
		defer close(done)
		sourceErr = h.captureInput(ctx, s.Side, screen, func(e input.Event) bool {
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
				h.inputError = sourceErr.Error()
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
