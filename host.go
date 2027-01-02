package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/identity"
	"remote-screen/internal/input"
	"remote-screen/internal/protocol"
)

const maxDisplays = 4

var errInvalidCode = errors.New("Incorrect code. Check the eight digits on the host.")

type mode = protocol.Mode
type request = protocol.Request

var modes = protocol.Modes

type display struct {
	ID, Slot int
	Name, IP string
	mode
	Live, Retina bool
	Encoder      string
	TargetKbps   int
}
type session struct {
	display
	regions, hevc bool
	stop          context.CancelFunc
}
type captureFunc func(context.Context, int, mode, *streamOutput) error
type host struct {
	downloads    catalog
	cfg          settings
	capture      captureFunc
	mu           sync.Mutex
	wg           sync.WaitGroup
	closed       bool
	code         string
	codePath     string
	failures     int
	reset        time.Time
	next         int
	sessions     map[int]*session
	sharing      *inputSession
	inputPeer    *input.HostPair
	inputBlocked bool
	peerID       int
	inputError   string
	captureInput input.Source
}

func newHost(cfg settings, source captureFunc) *host {
	return &host{captureInput: input.Capture, downloads: localDownloads(), cfg: cfg, capture: source, code: freshCode(), sessions: make(map[int]*session)}
}

type status struct {
	settings
	Code     string
	Displays []display
	Input    input.Status
}

func (h *host) status() status {
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg := h.cfg
	cfg.Name = identity.Name()
	data := status{settings: cfg, Code: h.code, Displays: []display{}, Input: input.Status{Error: h.inputError}}
	if p := h.inputPeer; p != nil {
		data.Input = input.Status{ID: h.peerID, Name: p.Name, IP: p.IP, Side: p.Side, Paired: true, Offline: true, Error: h.inputError}
	}
	if h.sharing != nil {
		data.Input = h.sharing.Status
		data.Input.Error = h.inputError
		if !data.Input.Pending {
			data.Input.Check = ""
		}
	}
	for slot := 1; slot <= maxDisplays; slot++ {
		for _, s := range h.sessions {
			if s.Slot == slot {
				data.Displays = append(data.Displays, s.display)
			}
		}
	}
	return data
}

// Display and input requests share the same attempt budget. Caller holds h.mu.
func (h *host) checkCode(code string) error {
	if h.closed {
		return errors.New("Host is shutting down.")
	}
	if time.Now().After(h.reset) {
		h.failures = 0
		h.reset = time.Now().Add(time.Minute)
	}
	if h.failures >= 10 {
		return errors.New("Too many attempts. Try again in a minute or refresh the host code.")
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(h.code)) != 1 {
		h.failures++
		return errInvalidCode
	}
	return nil
}

func (h *host) join(req request, ip string,
	stop context.CancelFunc) (*session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.checkCode(req.Code); err != nil {
		return nil, err
	}
	valid := false
	for _, m := range modes {
		if req.Mode == m {
			valid = true
		}
	}
	if !valid {
		return nil, errors.New("Unsupported display resolution.")
	}
	var taken [maxDisplays + 1]bool
	for _, s := range h.sessions {
		taken[s.Slot] = true
	}
	for i := 1; i <= maxDisplays; i++ {
		if taken[i] {
			continue
		}
		h.next++
		s := &session{display: display{ID: h.next, Slot: i, Name: identity.Valid(req.Name), IP: ip, mode: req.Mode, Retina: req.Retina && req.Width >= 2560}, regions: req.Regions, hevc: req.HEVC && h.cfg.HEVC, stop: stop}
		h.sessions[s.ID] = s
		h.wg.Add(1)
		return s, nil
	}
	return nil, errors.New("All four displays are in use. Disconnect one on the host first.")
}

func (h *host) shutdown() {
	h.mu.Lock()
	h.closed = true
	if h.sharing != nil {
		h.sharing.stop()
	}
	for _, s := range h.sessions {
		s.stop()
	}
	h.mu.Unlock()
	h.wg.Wait()
}

var upgrade = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		return r.Header.Get("Origin") == scheme+r.Host
	},
	HandshakeTimeout: 5 * time.Second,
}

func (h *host) stream(w http.ResponseWriter, r *http.Request) {
	c, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	// HTTP server shutdown does not close upgraded connections. Cancel
	// unfinished pairing and negotiation when the desktop changes roles.
	stopClose := context.AfterFunc(r.Context(), func() { c.Close() })
	defer stopClose()
	c.SetReadLimit(512)
	c.SetReadDeadline(time.Now().Add(8 * time.Second))
	var req request
	if c.ReadJSON(&req) != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	s, err := h.join(req, ip, cancel)
	if err == nil {
		defer func() {
			h.mu.Lock()
			delete(h.sessions, s.ID)
			h.mu.Unlock()
			h.wg.Done()
		}()
		log.Printf("Display %d connected from %s", s.Slot, identity.Label(s.Name, ip))
		err = h.run(ctx, cancel, c, s, r.Context().Value(http.LocalAddrContextKey).(net.Addr).(*net.TCPAddr).IP)
		log.Printf("Display %d disconnected", s.Slot)
	}
	if err != nil {
		c.SetWriteDeadline(time.Now().Add(time.Second))
		message := map[string]any{"error": err.Error()}
		if errors.Is(err, errInvalidCode) {
			message["invalidCode"] = true
		}
		c.WriteJSON(message)
	}
}
