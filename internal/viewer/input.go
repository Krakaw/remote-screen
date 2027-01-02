package viewer

import (
	"context"
	"errors"
	"time"

	"remote-screen/internal/identity"
	"remote-screen/internal/input"
)

var errInputEnded = errors.New("The input connection closed.")

// ShareInput reuses the verified HTTPS endpoint but never opens /stream,
// negotiates media, or tries to fall back to a display.
func ShareInput(parent context.Context, e Endpoint, pin string, req input.Request, open input.OpenDevice, update func(input.Status)) error {
	if !ValidCode(req.Code) || !input.ValidSide(req.Side) || req.Action != "" {
		return errors.New("Check the pairing code and computer position.")
	}
	return shareInput(parent, e, pin, req, nil, open, update)
}

// ResumeInput never sends the pairing code or falls back to enrollment.
func (p InputPair) ResumeInput(ctx context.Context, open input.OpenDevice, update func(input.Status)) error {
	current, err := p.current()
	if err != nil {
		return err
	}
	p.PortalToken = current.PortalToken
	e, err := p.resolve(ctx)
	if err != nil {
		return err
	}
	req := input.Request{Side: p.Side, SwapCommand: p.SwapCommand, Action: input.Resume}
	return shareInput(ctx, e, e.Fingerprint, req, &p, open, update)
}

type permissionError struct{ error }

func shareInput(parent context.Context, e Endpoint, pin string, req input.Request, p *InputPair, open input.OpenDevice, update func(input.Status)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cfg, err := e.tlsConfig(pin)
	if err != nil {
		return err
	}
	info, err := e.info(ctx, cfg)
	if err != nil {
		return err
	}
	if !info.InputSharing || info.Platform != "darwin" || info.Demo {
		return errors.New("Input sharing needs an updated Mac host using HTTPS, with test mode off.")
	}
	if p != nil && (!info.InputPairing || p.HostKey != e.HostKey) {
		return errors.New("Waiting for the paired Mac to support reconnection.")
	}
	if p == nil && info.InputPairing {
		p = newInputPair(e, req)
		req.Action = input.Pair
	}
	if p != nil && info.Name != "" {
		p.Name = info.Name
	}
	req.Name = identity.Name()
	c, err := e.socket(ctx, cfg, "/input")
	if err != nil {
		return err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if p != nil {
		if err := p.sign(c, &req); err != nil {
			return err
		}
	}
	c.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if c.WriteJSON(req) != nil {
		return errInputEnded
	}
	in := input.Read(ctx, cancel, c)
	state := input.Status{Name: info.Name, Side: req.Side, IP: e.Host, Remember: req.Action == input.Pair}
	steps := []string{input.Verify, input.Approved}
	if p != nil {
		if req.Action == input.Resume {
			steps = nil
		}
		steps = append(steps, input.Paired)
	}
	for _, expected := range steps {
		timeout := input.ApprovalTimeout + time.Second
		if expected == input.Paired {
			timeout = 10 * time.Second
		}
		select {
		case <-ctx.Done():
			return errInputEnded
		case <-time.After(timeout):
			return errors.New("Mac approval timed out. Try again.")
		case msg := <-in:
			if msg.Type == input.Unpaired && p != nil {
				if err := p.remove(); err != nil {
					return err
				}
				return ErrUnpaired
			}
			if msg.Type == input.Failure {
				return errors.New(msg.Text)
			}
			if msg.Type != expected {
				return input.ErrProtocol
			}
			switch expected {
			case input.Verify:
				if len(msg.Text) != 6 || !ValidCode("00"+msg.Text) {
					return input.ErrProtocol
				}
				state.Pending, state.Check = true, msg.Text
			case input.Approved:
				state.Pending, state.Check = false, ""
				if p != nil {
					if err := p.save(true); err != nil {
						return err
					}
					if input.Write(c, input.Event{Type: input.Saved}) != nil {
						return errInputEnded
					}
					continue
				}
			case input.Paired:
				p.Address = e.Host
				if err := p.save(false); err != nil {
					return err
				}
				state.Paired = true
			}
			update(state)
		}
	}

	permission, stop := context.WithTimeout(ctx, input.ApprovalTimeout)
	if p != nil {
		permission = input.WithPortalRestore(permission, p.PortalToken, func(token string) error {
			p.PortalToken = token
			return p.save(false)
		})
	}
	dev, err := open(permission)
	stop()
	if err != nil {
		if ctx.Err() != nil {
			return errInputEnded
		}
		if errors.Is(err, input.ErrLocked) {
			return err
		}
		return permissionError{err}
	}
	defer dev.Close()
	screen := dev.Screen()
	if !screen.Valid() {
		return errors.New("Unsupported desktop dimensions.")
	}
	state.Relative = screen.Width == 0
	if input.Write(c, input.Event{Type: input.ScreenSize, X: screen.Width, Y: screen.Height}) != nil {
		return errInputEnded
	}

	receiver := input.Receiver{Device: dev, SwapCommand: req.SwapCommand}
	defer receiver.Release()
	tick := time.NewTicker(input.Heartbeat)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return errInputEnded
		case now := <-tick.C:
			if now.Sub(last) >= input.Timeout {
				return errInputEnded
			}
			if err := dev.Check(); err != nil {
				return err
			}
		case msg := <-in:
			// A terminal error can be followed immediately by EOF. Preserve
			// the reason, but never apply input after cancellation.
			if msg.Type == input.Unpaired && p != nil {
				if err := p.remove(); err != nil {
					return err
				}
				return ErrUnpaired
			}
			if msg.Type == input.Failure {
				return errors.New(msg.Text)
			}
			if ctx.Err() != nil || time.Since(last) >= input.Timeout {
				return errInputEnded
			}
			switch msg.Type {
			case input.Ping:
				last = time.Now()
				if input.Write(c, input.Event{Type: input.Pong}) != nil {
					return errInputEnded
				}
			case input.Ready:
				if state.Ready {
					return input.ErrProtocol
				}
				state.Ready = true
				update(state)
			default:
				if !state.Ready {
					return input.ErrProtocol
				}
				if err := receiver.Apply(msg); err != nil {
					return err
				}
				if msg.Type == input.Enter || msg.Type == input.Leave {
					state.Remote = msg.Type == input.Enter
					update(state)
				}
			}
		}
	}
}

// MaintainInput owns a desktop sharing session. It waits only for paired
// peers, and never retries an initial code or a denied permission dialog.
func MaintainInput(ctx context.Context, e Endpoint, pin string, req input.Request, saved *InputPair, open input.OpenDevice, update func(input.Status)) error {
	delay := time.Second
	for ctx.Err() == nil {
		paired := saved != nil
		report := func(s input.Status) {
			paired = paired || s.Paired
			if s.Ready {
				delay = time.Second
			}
			update(s)
		}
		var err error
		if saved == nil {
			err = ShareInput(ctx, e, pin, req, open, report)
		} else {
			err = saved.ResumeInput(ctx, open, report)
		}
		var denied permissionError
		if !paired || ctx.Err() != nil || errors.Is(err, ErrUnpaired) || errors.Is(err, errSavePair) ||
			errors.Is(err, errSavedPair) || errors.Is(err, input.ErrAccessEnded) ||
			errors.Is(err, input.ErrProtocol) || errors.As(err, &denied) {
			return err
		}
		if saved == nil {
			p, loadErr := LoadInputPair()
			if loadErr != nil {
				return loadErr
			}
			if p == nil || p.HostKey != e.HostKey {
				return ErrUnpaired
			}
			saved = p
		} else {
			p, loadErr := saved.current()
			if loadErr != nil {
				return loadErr
			}
			p.Side, p.SwapCommand = saved.Side, saved.SwapCommand
			saved = p
		}
		update(input.Status{Name: saved.Name, IP: saved.Address, Paired: true, Offline: true, Side: saved.Side, Error: err.Error()})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 8*time.Second)
	}
	return ctx.Err()
}
