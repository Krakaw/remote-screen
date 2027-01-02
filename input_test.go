package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/input"
	"remote-screen/internal/viewer"
)

type inputSink struct {
	events chan input.Event
	closed atomic.Bool
}

func (d *inputSink) Screen() input.Screen     { return input.Screen{Width: 1440, Height: 900} }
func (d *inputSink) Send(e input.Event) error { d.events <- e; return nil }
func (d *inputSink) Check() error             { return nil }
func (d *inputSink) Close()                   { d.closed.Store(true) }

func testScreens() []image.Rectangle { return []image.Rectangle{image.Rect(0, 0, 1440, 900)} }

func inputServer(t *testing.T, source input.Source) (*host, viewer.Endpoint) {
	t.Helper()
	h := newHost(settings{Platform: "darwin", InputSharing: true}, nil)
	h.captureInput = source
	h.screens = testScreens
	server := httptest.NewTLSServer(h.viewer())
	t.Cleanup(func() { h.shutdown(); server.Close() })
	endpoint, err := viewer.Probe(t.Context(), strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	return h, endpoint
}

func inputAction(h *host, id int, action, origin string) int {
	const addr = "127.0.0.1:40000"
	body, _ := json.Marshal(map[string]any{"ID": id, "Action": action})
	req := httptest.NewRequest("POST", "http://"+addr+"/control", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	rec := httptest.NewRecorder()
	h.dashboard(addr).ServeHTTP(rec, req)
	return rec.Code
}

func nextInput[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for input session")
		var zero T
		return zero
	}
}

// inputState is the only PC's state, or the last error without one.
func inputState(h *host) input.Status {
	s := h.status()
	if len(s.Inputs) == 0 {
		return input.Status{Error: s.InputError}
	}
	return s.Inputs[0]
}

func waitInputClosed(t *testing.T, h *host) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if inputState(h).ID == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("input session leaked")
}

const localDashboard = "http://127.0.0.1:40000"

func TestInputLifecycle(t *testing.T) {
	events := make(chan input.Event, 8)
	var tapped atomic.Bool
	h, endpoint := inputServer(t, func(ctx context.Context, place func() image.Rectangle, screen input.Screen, emit func(input.Event) bool) error {
		if place() != image.Rect(1440, 0, 2880, 900) || screen != (input.Screen{Width: 1440, Height: 900}) {
			return errors.New("wrong session settings")
		}
		tapped.Store(true)
		emit(input.Event{Type: input.Ready})
		for {
			select {
			case <-ctx.Done():
				return nil
			case e := <-events:
				if !emit(e) {
					return errors.New("backlog")
				}
			}
		}
	})
	// Keep all display slots occupied throughout the input session.
	for range maxDisplays {
		if _, err := h.join(request{Code: h.code, Mode: modes[0]}, "host", func() {}); err != nil {
			t.Fatal(err)
		}
		h.wg.Done()
	}

	updates := make(chan input.Status, 12)
	sink := &inputSink{events: make(chan input.Event, 20)}
	done := make(chan error, 1)
	var opened atomic.Bool
	open := func(context.Context) (input.Device, error) { opened.Store(true); return sink, nil }
	request := input.Request{Side: input.Right, Code: h.code}
	update := func(s input.Status) { updates <- s }
	start := func() {
		go func() { done <- viewer.ShareInput(t.Context(), endpoint, endpoint.Fingerprint, request, open, update) }()
	}
	start()
	state := nextInput(t, updates)
	pending := inputState(h)
	if !pending.Pending || pending.IP != "127.0.0.1" || len(pending.Check) != 6 || state.Check != pending.Check {
		t.Fatal("missing matching local approval")
	}
	status := httptest.NewRecorder()
	h.viewer().ServeHTTP(status, httptest.NewRequest("GET", "https://host/mode", nil))
	var public map[string]any
	if json.Unmarshal(status.Body.Bytes(), &public) != nil || public["InputSharing"] != true || public["Inputs"] != nil || public["Code"] != nil {
		t.Fatal("unsafe public status")
	}
	if inputAction(h, pending.ID, "approveInput", "https://example.org") != 403 ||
		inputAction(h, pending.ID+1, "approveInput", localDashboard) != 409 {
		t.Fatal("invalid approval accepted")
	}
	err := viewer.ShareInput(t.Context(), endpoint, endpoint.Fingerprint, request, open, update)
	if err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatal("second viewer not rejected", err)
	}
	if inputAction(h, pending.ID, "stopInput", localDashboard) != 204 {
		t.Fatal("cannot decline")
	}
	if err := nextInput(t, done); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatal("unexpected denial", err)
	}
	waitInputClosed(t, h)
	if opened.Load() || tapped.Load() {
		t.Fatal("devices opened without approval")
	}

	start()
	nextInput(t, updates)
	id := inputState(h).ID
	if id == pending.ID || inputAction(h, pending.ID, "approveInput", localDashboard) != 409 || inputAction(h, id, "approveInput", localDashboard) != 204 {
		t.Fatal("stale or failed approval")
	}
	if s := nextInput(t, updates); s.Pending || s.Ready {
		t.Fatal("bad permission state")
	}
	if s := nextInput(t, updates); !s.Ready || s.Remote {
		t.Fatal("input must start on the Mac")
	}
	if !opened.Load() || !tapped.Load() || len(h.status().Displays) != maxDisplays {
		t.Fatal("sharing affected display capacity")
	}
	// Idle connections must survive multiple heartbeat periods.
	time.Sleep(input.Timeout + input.Heartbeat)
	for _, e := range []input.Event{
		{Type: input.Enter}, {Type: input.Move, X: 32, Y: 515}, {Type: input.Scroll, Y: 120},
		{Type: input.Key, Code: 42, Down: true}, {Type: input.Button, Code: 272, Down: true},
	} {
		events <- e
		if got := nextInput(t, sink.events); got != e {
			t.Fatal("event ordering or delivery")
		}
	}
	if s := nextInput(t, updates); !s.Remote || !inputState(h).Remote {
		t.Fatal("focus not visible")
	}
	if inputAction(h, id, "stopInput", localDashboard) != 204 {
		t.Fatal("stop failed")
	}
	nextInput(t, done)
	for _, want := range []input.Event{{Type: input.Button, Code: 272}, {Type: input.Key, Code: 42}, {Type: input.Leave}} {
		if e := nextInput(t, sink.events); e != want {
			t.Fatal("failed to release held input on disconnect")
		}
	}
	waitInputClosed(t, h)
	if !sink.closed.Load() || len(h.status().Displays) != maxDisplays {
		t.Fatal("incomplete cleanup")
	}
}

func TestInputPermissionAndPairing(t *testing.T) {
	for _, scenario := range []string{"pin", "wrong-code", "unsupported", "denied", "permission", "rotate", "cancel", "shutdown", "blocked"} {
		t.Run(scenario, func(t *testing.T) {
			var tapped atomic.Bool
			h, e := inputServer(t, func(context.Context, func() image.Rectangle, input.Screen, func(input.Event) bool) error {
				tapped.Store(true)
				return errors.New("Mac permission denied")
			})
			req := input.Request{Side: input.Above, Code: h.code}
			pin := e.Fingerprint
			switch scenario {
			case "pin":
				pin = ""
			case "wrong-code":
				req.Code = "00000000"
				if req.Code == h.code {
					req.Code = "11111111"
				}
			case "unsupported":
				h.cfg.InputSharing = false
			case "blocked":
				for range 10 {
					h.join(request{Code: "bad"}, "", nil)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			state := make(chan input.Status, 4)
			opened := false
			sink := &inputSink{}
			go func() {
				done <- viewer.ShareInput(ctx, e, pin, req, func(context.Context) (input.Device, error) {
					opened = true
					if scenario == "denied" {
						return nil, errors.New("Linux declined")
					}
					return sink, nil
				}, func(s input.Status) { state <- s })
			}()
			switch scenario {
			case "denied", "permission", "rotate", "cancel", "shutdown":
				nextInput(t, state)
				s := inputState(h)
				switch scenario {
				case "rotate":
					inputAction(h, 0, "rotate", localDashboard)
				case "cancel":
					cancel()
				case "shutdown":
					h.shutdown()
				default:
					inputAction(h, s.ID, "approveInput", localDashboard)
				}
			}
			err := nextInput(t, done)
			if err == nil {
				t.Fatal("unexpected success")
			}
			if scenario == "pin" && !errors.Is(err, viewer.ErrCertificate) {
				t.Fatal("unverified certificate")
			}
			if opened != (scenario == "permission" || scenario == "denied") || tapped.Load() != (scenario == "permission") {
				t.Fatal("device access without consent", err)
			}
			if scenario == "permission" && (!sink.closed.Load() || !strings.Contains(err.Error(), "permission denied")) {
				t.Fatal("Mac denial lost", err)
			}
			waitInputClosed(t, h)
			if len(h.status().Displays) != 0 {
				t.Fatal("fell back to a display")
			}
		})
	}
}

func TestInputRejectsUntrustedTransport(t *testing.T) {
	for _, cfg := range []settings{{Platform: "darwin", InputSharing: true}, {Platform: "darwin", InputSharing: true, Demo: true}, {Platform: "linux"}, {Platform: "windows"}} {
		h := newHost(cfg, nil)
		req := httptest.NewRequest("GET", "http://host/input", nil)
		w := httptest.NewRecorder()
		h.viewer().ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatal("untrusted endpoint exposed", cfg.Platform)
		}
	}
}

func TestInputIgnoresViewerCommandsAndTimesOut(t *testing.T) {
	for _, test := range []string{"malformed", "no-heartbeat"} {
		t.Run(test, func(t *testing.T) {
			stopped := make(chan struct{})
			h, e := inputServer(t, func(ctx context.Context, _ func() image.Rectangle, _ input.Screen, emit func(input.Event) bool) error {
				defer close(stopped)
				emit(input.Event{Type: input.Ready})
				<-ctx.Done()
				return nil
			})
			c := dialInputTest(t, e)
			c.SetReadDeadline(time.Now().Add(4 * time.Second))
			c.WriteJSON(input.Request{Code: h.code, Side: input.Shortcut})
			var msg input.Event
			if c.ReadJSON(&msg) != nil || msg.Type != input.Verify {
				t.Fatal("no approval")
			}
			inputAction(h, inputState(h).ID, "approveInput", localDashboard)
			if c.ReadJSON(&msg) != nil || msg.Type != input.Approved {
				t.Fatal("approval failed")
			}
			c.WriteJSON(input.Event{Type: input.ScreenSize})
			if c.ReadJSON(&msg) != nil || msg.Type != input.Ready {
				t.Fatal("not ready")
			}
			if test == "malformed" {
				c.WriteJSON(input.Event{Type: input.Key, Code: 1, Down: true})
			}
			nextInput(t, stopped)
			waitInputClosed(t, h)
		})
	}
}

func dialInputTest(t *testing.T, e viewer.Endpoint) *websocket.Conn {
	t.Helper()
	d := websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	c, _, err := d.Dial("wss://"+e.Host+"/input", http.Header{"Origin": {"https://" + e.Host}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// The viewer needs its own watchdog. A stalled host cannot tell it to
// release a modifier or mouse button, and the TCP socket can stay open.
func TestInputViewerWatchdog(t *testing.T) {
	m := http.NewServeMux()
	m.HandleFunc("GET /mode", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(settings{Platform: "darwin", InputSharing: true})
	})
	hostClosed := make(chan struct{})
	m.HandleFunc("GET /input", func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrade.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer close(hostClosed)
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(4 * time.Second))
		var req input.Request
		if c.ReadJSON(&req) != nil ||
			input.Write(c, input.Event{Type: input.Verify, Text: "123456"}) != nil ||
			input.Write(c, input.Event{Type: input.Approved}) != nil {
			return
		}
		var screen input.Event
		if c.ReadJSON(&screen) != nil || screen.Type != input.ScreenSize {
			return
		}
		for _, msg := range []input.Event{
			{Type: input.Ready}, {Type: input.Enter},
			{Type: input.Key, Code: 42, Down: true}, {Type: input.Button, Code: 272, Down: true},
		} {
			if input.Write(c, msg) != nil {
				return
			}
		}
		c.ReadMessage() // deliberately never ping the Linux viewer
	})
	server := httptest.NewTLSServer(m)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	e, err := viewer.Probe(ctx, strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	sink := &inputSink{events: make(chan input.Event, 8)}
	start := time.Now()
	err = viewer.ShareInput(ctx, e, e.Fingerprint, input.Request{Code: "12345678", Side: input.Left},
		func(context.Context) (input.Device, error) { return sink, nil }, func(input.Status) {})
	if err == nil || ctx.Err() != nil || time.Since(start) < input.Timeout || !sink.closed.Load() {
		t.Fatal("viewer did not independently time out and release the device", err)
	}
	nextInput(t, hostClosed)
	for _, want := range []input.Event{
		{Type: input.Enter}, {Type: input.Key, Code: 42, Down: true}, {Type: input.Button, Code: 272, Down: true},
		{Type: input.Button, Code: 272}, {Type: input.Key, Code: 42}, {Type: input.Leave},
	} {
		if got := nextInput(t, sink.events); got != want {
			t.Fatalf("on host failure got %+v, wanted %+v", got, want)
		}
	}
}
