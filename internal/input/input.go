// Package input implements a single, explicitly approved, host-to-viewer
// keyboard and mouse session. It does not depend on a video display or codec.
package input

import (
	"context"
	"errors"
	"image"
	"runtime"
	"time"

	"github.com/gorilla/websocket"
)

const (
	Right           = "right"
	Left            = "left"
	Above           = "above"
	Below           = "below"
	Shortcut        = "shortcut"
	Heartbeat       = 200 * time.Millisecond
	Timeout         = time.Second
	ApprovalTimeout = 90 * time.Second
)

type Request struct {
	Code        string `json:",omitempty"`
	Side        string
	Name        string `json:",omitempty"`
	Action      string `json:",omitempty"`
	PublicKey   []byte `json:",omitempty"`
	Proof       []byte `json:",omitempty"`
	SwapCommand bool   `json:"-"` // local viewer preference, never supplied by the host
}

// CanReceive reports whether this system has an input Device.
const CanReceive = runtime.GOOS == "linux" || runtime.GOOS == "windows"

func ValidSide(side string) bool {
	switch side {
	case Right, Left, Above, Below, Shortcut:
		return true
	}
	return false
}

// A zero size means that the compositor only permits relative motion.
// In that case the shortcut returns control without guessing cursor position.
type Screen struct{ Width, Height int }

func (s Screen) Valid() bool {
	return s == (Screen{}) || s.Width >= 64 && s.Width <= 32768 && s.Height >= 64 && s.Height <= 32768
}

const (
	Verify     = "verify"
	Approved   = "approved"
	ScreenSize = "screen"
	Ready      = "ready"
	Enter      = "enter"
	Leave      = "leave"
	Move       = "move"
	Scroll     = "scroll"
	Button     = "button"
	Key        = "key"
	Ping       = "ping"
	Pong       = "pong"
	Failure    = "error"
)

// All transitions use one ordered socket. Codes are Linux evdev key or
// button numbers, never translated text. Scroll units are 120 per notch.
type Event struct {
	Type string
	X    int    `json:",omitempty"`
	Y    int    `json:",omitempty"`
	Code int    `json:",omitempty"`
	Down bool   `json:",omitempty"`
	Text string `json:",omitempty"`
}

// Status is local UI state. The public capability endpoint exposes none of it.
type Status struct {
	ID                               int
	Name, IP, Side, Check, Error     string
	Pending, Ready, Remote, Relative bool
	Remember, Paired, Offline        bool
	Arranged                         bool            // placed by hand, so Side no longer applies
	Place                            image.Rectangle // on the Mac's desktop, known only to the host
}

func Write(c *websocket.Conn, e Event) error {
	c.SetWriteDeadline(time.Now().Add(Timeout / 2))
	return c.WriteJSON(e)
}

// Read continuously, including while a user is considering an approval or a
// system permission dialog. A peer leaving also cancels that operation.
func Read(ctx context.Context, cancel context.CancelFunc, c *websocket.Conn) <-chan Event {
	ch := make(chan Event)
	c.SetReadLimit(512)
	go func() {
		defer cancel()
		for {
			var e Event
			if c.ReadJSON(&e) != nil {
				return
			}
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}

var ErrLocked = errors.New("Unlock this PC or answer its security prompt to resume sharing.")
var ErrAccessEnded = errors.New("This PC ended input access. Resume sharing to request access again.")

var ErrProtocol = errors.New("Unexpected input message. Update both desktop apps and reconnect.")

// A Device is confined to the receiver goroutine. Check polls for revoked
// permissions or device removal even when the remote pointer is idle.
type Device interface {
	Screen() Screen
	Send(Event) error
	Check() error
	Close()
}

type OpenDevice func(context.Context) (Device, error)

// WithPortalRestore lets the Linux portal renew a grant for this pairing.
// The token never travels over the sharing connection.
type portalRestore struct {
	token string
	save  func(string) error
}
type portalRestoreKey struct{}

func WithPortalRestore(ctx context.Context, token string, save func(string) error) context.Context {
	return context.WithValue(ctx, portalRestoreKey{}, portalRestore{token, save})
}

// Receiver validates the focus and press/release sequence before delivering
// anything to the desktop. Only keys pressed by this session are released.
type Receiver struct {
	Device      Device
	SwapCommand bool
	active      bool
	held        []Event
}

func (r *Receiver) Release() error {
	if !r.active {
		return nil
	}
	r.active = false
	var err error
	for i := len(r.held) - 1; i >= 0; i-- {
		e := r.held[i]
		e.Down = false
		err = errors.Join(err, r.Device.Send(e))
	}
	r.held = nil
	return errors.Join(err, r.Device.Send(Event{Type: Leave}))
}

func (r *Receiver) Apply(e Event) error {
	if e.Type == Enter && !r.active {
		r.active = true
		return r.Device.Send(e)
	}
	if !r.active {
		return ErrProtocol
	}
	switch e.Type {
	case Leave:
		return r.Release()
	case Move:
		s := r.Device.Screen()
		if s.Width == 0 {
			if e.X < -32768 || e.X > 32768 || e.Y < -32768 || e.Y > 32768 {
				return ErrProtocol
			}
		} else if e.X < 0 || e.Y < 0 || e.X >= s.Width || e.Y >= s.Height {
			return ErrProtocol
		}
	case Scroll:
		if e.X < -120*32 || e.X > 120*32 || e.Y < -120*32 || e.Y > 120*32 {
			return ErrProtocol
		}
	case Key, Button:
		if e.Type == Key && r.SwapCommand {
			// Swap both pairs so Super or the Windows key stays available.
			switch e.Code {
			case 29:
				e.Code = 125
			case 125:
				e.Code = 29
			case 97:
				e.Code = 126
			case 126:
				e.Code = 97
			}
		}
		if e.Type == Key && (e.Code < 1 || e.Code > 127 || e.Code == 116) ||
			e.Type == Button && (e.Code < 272 || e.Code > 276) {
			return ErrProtocol
		}
		for i, pressed := range r.held {
			if pressed.Code == e.Code {
				if e.Down {
					return ErrProtocol
				}
				if err := r.Device.Send(e); err != nil {
					return err
				}
				r.held = append(r.held[:i], r.held[i+1:]...)
				return nil
			}
		}
		if !e.Down {
			return ErrProtocol
		}
		r.held = append(r.held, e)
	default:
		return ErrProtocol
	}
	return r.Device.Send(e)
}

// Source runs on the host until cancellation, emitting Ready only after the
// platform can both intercept and suppress local input. The PC's place can
// change while it runs.
type Source func(context.Context, func() image.Rectangle, Screen, func(Event) bool) error
