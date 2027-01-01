package viewer

import (
	"context"
	"errors"
	"time"

	"remote-screen/internal/input"
)

var errInputEnded = errors.New("Input sharing ended. Reconnect to share again.")

// ShareInput reuses the verified HTTPS endpoint but never opens /stream,
// negotiates media, or tries to fall back to a display.
func ShareInput(parent context.Context, e Endpoint, pin string, req input.Request, open input.OpenDevice, update func(input.Status)) error {
	if !ValidCode(req.Code) || !input.ValidSide(req.Side) {
		return errors.New("Check the pairing code and Linux computer position.")
	}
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
	c, err := e.socket(ctx, cfg, "/input")
	if err != nil {
		return err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	c.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if c.WriteJSON(req) != nil {
		return errInputEnded
	}
	in := input.Read(ctx, cancel, c)
	state := input.Status{Side: req.Side}
	for _, expected := range []string{input.Verify, input.Approved} {
		select {
		case <-ctx.Done():
			return errInputEnded
		case <-time.After(input.ApprovalTimeout + time.Second):
			return errors.New("Mac approval timed out. Try again.")
		case msg := <-in:
			if msg.Type == input.Failure {
				return errors.New(msg.Text)
			}
			if msg.Type != expected {
				return input.ErrProtocol
			}
			if expected == input.Verify {
				if len(msg.Text) != 6 || !ValidCode("00"+msg.Text) {
					return input.ErrProtocol
				}
				state.Pending, state.Check = true, msg.Text
			} else {
				state.Pending, state.Check = false, ""
			}
			update(state)
		}
	}

	permission, stop := context.WithTimeout(ctx, input.ApprovalTimeout)
	dev, err := open(permission)
	stop()
	if err != nil {
		return err
	}
	defer dev.Close()
	screen := dev.Screen()
	if !screen.Valid() {
		return errors.New("Unsupported Linux desktop dimensions.")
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
