package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/protocol"
)

const maxDisplays = 4

var errInvalidCode = errors.New("Incorrect code. Check the eight digits on the host.")

type mode = protocol.Mode
type request = protocol.Request

var modes = protocol.Modes

type display struct {
	ID, Slot int
	IP       string
	mode
	Live       bool
	Encoder    string
	TargetKbps int
}
type session struct {
	display
	retina  bool
	regions bool
	stop    context.CancelFunc
}
type captureFunc func(context.Context, int, mode, *streamOutput) error
type host struct {
	downloads catalog
	cfg       settings
	capture   captureFunc
	mu        sync.Mutex
	wg        sync.WaitGroup
	closed    bool
	code      string
	failures  int
	reset     time.Time
	next      int
	sessions  map[int]*session
}

func newHost(cfg settings, source captureFunc) *host {
	h := &host{downloads: localDownloads(), cfg: cfg, capture: source, sessions: make(map[int]*session)}
	h.rotate()
	return h
}
func (h *host) rotate() {
	n, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		panic(err)
	}
	h.code = fmt.Sprintf("%08d", n)
	h.failures = 0
}

type status struct {
	settings
	Code     string
	Displays []display
}

func (h *host) status() status {
	h.mu.Lock()
	defer h.mu.Unlock()
	data := status{h.cfg, h.code, []display{}}
	for slot := 1; slot <= maxDisplays; slot++ {
		for _, s := range h.sessions {
			if s.Slot == slot {
				data.Displays = append(data.Displays, s.display)
			}
		}
	}
	return data
}

func (h *host) join(req request, ip string,
	stop context.CancelFunc) (*session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errors.New("Host is shutting down.")
	}
	if time.Now().After(h.reset) {
		h.failures = 0
		h.reset = time.Now().Add(time.Minute)
	}
	if h.failures >= 10 {
		return nil, errors.New("Too many attempts. Try again in a minute or refresh the host code.")
	}
	if subtle.ConstantTimeCompare([]byte(req.Code), []byte(h.code)) != 1 {
		h.failures++
		return nil, errInvalidCode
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
		s := &session{display: display{ID: h.next, Slot: i, IP: ip, mode: req.Mode}, regions: req.Regions, retina: req.Retina && req.Width >= 2560, stop: stop}
		h.sessions[s.ID] = s
		h.wg.Add(1)
		return s, nil
	}
	return nil, errors.New("All four displays are in use. Disconnect one on the host first.")
}

func (h *host) shutdown() {
	h.mu.Lock()
	h.closed = true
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
		log.Printf("Display %d connected from %s", s.Slot, ip)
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
