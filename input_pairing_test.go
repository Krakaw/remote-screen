package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-screen/internal/identity"
	"remote-screen/internal/input"
	"remote-screen/internal/viewer"
)

// Run the real host and viewer protocols with per-test identities, no
// global event taps and no input injected into the desktop.
func pairedHost(t *testing.T) (*host, viewer.Endpoint, func()) {
	t.Helper()
	h := newHost(settings{Platform: "darwin", InputSharing: true, InputPairing: true}, nil)
	h.captureInput = func(ctx context.Context, _ string, _ input.Screen, emit func(input.Event) bool) error {
		emit(input.Event{Type: input.Ready})
		<-ctx.Done()
		return nil
	}
	peer, err := input.LoadHostPair()
	if err != nil {
		t.Fatal(err)
	}
	if peer != nil {
		h.next++
		h.inputPeer, h.peerID = peer, h.next
	}
	cert, err := certificate("", "", []net.IP{net.IPv4(127, 0, 0, 1)}, true)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(h.viewer())
	s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	s.StartTLS()
	closeHost := func() { h.shutdown(); s.Close() }
	t.Cleanup(closeHost)
	e, err := viewer.Probe(t.Context(), strings.TrimPrefix(s.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	return h, e, closeHost
}

func testDevice(context.Context) (input.Device, error) {
	return &inputSink{events: make(chan input.Event, 8)}, nil
}
func enroll(t *testing.T, h *host, e viewer.Endpoint) (context.CancelFunc, <-chan error, <-chan input.Status) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	states := make(chan input.Status, 16)
	req := input.Request{Code: h.code, Side: input.Right, SwapCommand: true}
	go func() {
		done <- viewer.MaintainInput(ctx, e, e.Fingerprint, req, nil, testDevice, func(s input.Status) { states <- s })
	}()
	select {
	case pending := <-states:
		s := h.status().Input
		if !pending.Pending || !s.Pending || !pending.Remember || pending.Check != s.Check || len(s.Check) != 6 {
			t.Fatal("missing one-time verification")
		}
		if p, err := viewer.LoadInputPair(); err != nil || p != nil {
			t.Fatal("saved before approval")
		}
		if inputAction(h, s.ID, "approveInput", localDashboard) != 204 {
			t.Fatal("cannot pair")
		}
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first approval")
	}
	for {
		select {
		case s := <-states:
			if s.Ready {
				if !s.Paired || s.Remote || s.Check != "" {
					t.Fatal("bad newly paired state")
				}
				name := identity.Name()
				if p, _ := viewer.LoadInputPair(); name == "" || s.Name != name || p == nil || p.Name != name || h.status().Input.Name != name {
					t.Fatal("pairing did not exchange names")
				}
				return cancel, done, states
			}
		case err := <-done:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("no ready event")
		}
	}
}

func waitPeerOffline(t *testing.T, h *host) input.Status {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if s := h.status().Input; s.Paired && s.Offline && !s.Ready && !s.Pending {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("pair did not survive disconnect")
	return input.Status{}
}

func TestPersistentInputPair(t *testing.T) {
	isolateConfig(t)
	h, e, closeHost := pairedHost(t)
	cancel, done, states := enroll(t, h, e)
	p, err := viewer.LoadInputPair()
	if err != nil || p == nil || !p.SwapCommand || p.Side != input.Right || p.HostKey != e.HostKey {
		t.Fatal("missing saved viewer")
	}
	dir, _ := os.UserConfigDir()
	for _, name := range []string{"Remote Screen/host-key.der", "Remote Screen/input-viewer.json", "Remote Screen Viewer/input-mac.json"} {
		file := filepath.Join(dir, name)
		st, err := os.Stat(file)
		if err != nil || st.Mode().Perm()&0077 != 0 {
			t.Fatal("unprotected pairing file", name)
		}
		data, err := os.ReadFile(file)
		if err != nil || bytes.Contains(data, []byte(h.code)) {
			t.Fatal("setup code in saved pairing")
		}
	}
	if rotateFromDashboard(h) != 204 || !h.status().Input.Ready {
		t.Fatal("display code rotation unpaired input")
	}
	h.mu.Lock()
	h.sharing.stop()
	h.mu.Unlock()
	if s := nextInput(t, states); !s.Offline || !s.Paired || s.Remote {
		t.Fatal("missing reconnect state")
	}
	for {
		s := nextInput(t, states)
		if s.Pending || s.Check != "" || !s.Paired {
			t.Fatal("unexpected repeated approval")
		}
		if s.Ready {
			break
		}
	}
	cancel()
	nextInput(t, done)
	waitPeerOffline(t, h)
	closeHost()
	h2, e2, _ := pairedHost(t)
	if e.Fingerprint == e2.Fingerprint || e.HostKey != e2.HostKey {
		t.Fatal("unstable key or stale leaf")
	}
	p.Address = e2.Host
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	result := make(chan error, 1)
	updates := make(chan input.Status, 8)
	go func() { result <- p.ResumeInput(ctx, testDevice, func(s input.Status) { updates <- s }) }()
	for {
		s := nextInput(t, updates)
		if s.Pending || s.Check != "" || !s.Paired || s.Remote {
			t.Fatal("unexpected approval or focus")
		}
		if s.Ready {
			break
		}
	}
	id := h2.status().Input.ID
	if inputAction(h2, id+1, "stopInput", localDashboard) != 409 {
		t.Fatal("stale action unpaired device")
	}
	if inputAction(h2, id, "stopInput", localDashboard) != 204 {
		t.Fatal("could not unpair")
	}
	if err := nextInput(t, result); !errors.Is(err, viewer.ErrUnpaired) {
		t.Fatal(err)
	}
	waitInputClosed(t, h2)
	if peer, err := input.LoadHostPair(); err != nil || peer != nil {
		t.Fatal("host retained pairing")
	}
	if peer, err := viewer.LoadInputPair(); err != nil || peer != nil {
		t.Fatal("viewer retained pairing")
	}
	if err := p.ResumeInput(t.Context(), testDevice, func(input.Status) { t.Fatal("revoked key resumed") }); !errors.Is(err, viewer.ErrUnpaired) {
		t.Fatal(err)
	}
}

func TestViewerUnpair(t *testing.T) {
	isolateConfig(t)
	h, e, _ := pairedHost(t)
	cancel, done, _ := enroll(t, h, e)
	p, err := viewer.LoadInputPair()
	if err != nil || p == nil {
		t.Fatal("pair not saved")
	}
	cancel()
	nextInput(t, done)
	waitPeerOffline(t, h)
	if err := p.Unpair(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitInputClosed(t, h)
	if saved, err := viewer.LoadInputPair(); err != nil || saved != nil {
		t.Fatal("viewer key remained after unpair")
	}
	if saved, err := input.LoadHostPair(); err != nil || saved != nil {
		t.Fatal("Mac did not revoke viewer")
	}
}

func TestInputProofBoundToConnectionAndAction(t *testing.T) {
	isolateConfig(t)
	h, e, _ := pairedHost(t)
	cancel, done, _ := enroll(t, h, e)
	cancel()
	nextInput(t, done)
	s := waitPeerOffline(t, h)
	p, _ := viewer.LoadInputPair()
	key := ed25519.NewKeyFromSeed(p.Seed)
	for _, tc := range []string{"replay", "action", "side", "other", "omit", "legacy"} {
		t.Run(tc, func(t *testing.T) {
			c := dialInputTest(t, e)
			req := input.Request{Side: p.Side, Action: input.Resume}
			state := c.NetConn().(*tls.Conn).ConnectionState()
			if tc == "other" {
				_, key, _ := ed25519.GenerateKey(rand.Reader)
				if err := req.Sign(&state, key); err != nil {
					t.Fatal(err)
				}
			} else if err := req.Sign(&state, key); err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "replay":
				c.Close()
				c = dialInputTest(t, e)
			case "action":
				req.Action = input.Unpair
			case "side":
				req.Side = input.Left
			case "omit":
				req.Proof = nil
			case "legacy":
				req = input.Request{Side: p.Side, Code: h.code}
			}
			c.SetReadDeadline(time.Now().Add(time.Second))
			if err := c.WriteJSON(req); err != nil {
				t.Fatal(err)
			}
			var msg input.Event
			if c.ReadJSON(&msg) != nil || msg.Type != input.Failure && msg.Type != input.Unpaired {
				t.Fatal("invalid request reached the Mac approval or capture path")
			}
			if got := h.status().Input; got.ID != s.ID || !got.Offline || got.Pending {
				t.Fatal("existing pairing changed")
			}
		})
	}
}

func TestOfflineViewerUnpair(t *testing.T) {
	isolateConfig(t)
	h, e, _ := pairedHost(t)
	cancel, done, _ := enroll(t, h, e)
	cancel()
	nextInput(t, done)
	waitPeerOffline(t, h)
	p, err := viewer.LoadInputPair()
	if err != nil || p == nil {
		t.Fatal("no saved Mac")
	}
	// The network is unavailable, even though the viewer is still running.
	offline, stop := context.WithCancel(t.Context())
	stop()
	if err := p.Unpair(offline); err != nil {
		t.Fatal(err)
	}
	if local, err := viewer.LoadInputPair(); err != nil || local != nil {
		t.Fatal("unpair retained Linux credential")
	}
	if !h.status().Input.Offline {
		t.Fatal("sent revocation with no connection")
	}
	dir, _ := os.UserConfigDir()
	queue := filepath.Join(dir, "Remote Screen Viewer", "unpair")
	files, err := os.ReadDir(queue)
	if err != nil || len(files) != 1 {
		t.Fatal("revocation notice was not queued")
	}
	path := filepath.Join(queue, files[0].Name())
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(p.Seed))) {
		t.Fatal("saved a private key instead of a revocation")
	}
	var n struct{ Request input.Request }
	if json.Unmarshal(data, &n) != nil || n.Request.Action != input.Unpair || !n.Request.Authentic(nil) {
		t.Fatal("invalid revocation notice")
	}
	n.Request.Action = input.Resume
	c := dialInputTest(t, e)
	state := c.NetConn().(*tls.Conn).ConnectionState()
	if n.Request.Authentic(&state) {
		t.Fatal("revocation notice can be used to resume")
	}
	c.Close()
	ctx, closeWorker := context.WithCancel(t.Context())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		viewer.DeliverUnpairs(ctx, nil)
	}()
	defer func() { closeWorker(); nextInput(t, finished) }()
	waitInputClosed(t, h)
	for limit := time.Now().Add(time.Second); time.Now().Before(limit); {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("notice not cleared after the Mac acknowledged revocation")
	}
	// Delayed delivery must not remove the next pairing.
	cancel2, done2, _ := enroll(t, h, e)
	n.Request.Action = input.Unpair
	c = dialInputTest(t, e)
	var msg input.Event
	c.SetReadDeadline(time.Now().Add(time.Second))
	if c.WriteJSON(n.Request) != nil || c.ReadJSON(&msg) != nil || msg.Type != input.Unpaired || !h.status().Input.Ready {
		t.Fatal("old revocation affected a different key")
	}
	c.Close()
	cancel2()
	nextInput(t, done2)
}

func TestInputPairAfterPermissionChange(t *testing.T) {
	isolateConfig(t)
	h, e, _ := pairedHost(t)
	denied := errors.New("permission denied")
	updates := make(chan input.Status, 12)
	done := make(chan error, 1)
	open := func(context.Context) (input.Device, error) { return nil, denied }
	report := func(s input.Status) { updates <- s }
	req := input.Request{Code: h.code, Side: input.Left}
	go func() { done <- viewer.MaintainInput(t.Context(), e, e.Fingerprint, req, nil, open, report) }()
	if s := nextInput(t, updates); !s.Pending || !s.Remember {
		t.Fatal("expected a first-time pairing")
	}
	first := h.status().Input.ID
	if inputAction(h, first, "approveInput", localDashboard) != 204 {
		t.Fatal("approval failed")
	}
	if s := nextInput(t, updates); !s.Paired || s.Pending || s.Check != "" {
		t.Fatal("pairing was not saved before device setup")
	}
	if err := nextInput(t, done); err == nil || err.Error() != denied.Error() {
		t.Fatal("permission denial should pause without a retry", err)
	}
	old := waitPeerOffline(t, h)
	if old.ID == first || inputAction(h, first, "stopInput", localDashboard) != 409 {
		t.Fatal("stale decline could unpair")
	}
	p, err := viewer.LoadInputPair()
	if err != nil || p == nil {
		t.Fatal("permission denial discarded pairing")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	locked := true
	open = func(ctx context.Context) (input.Device, error) {
		if locked {
			locked = false
			return nil, input.ErrLocked
		}
		return testDevice(ctx)
	}
	go func() { done <- viewer.MaintainInput(ctx, viewer.Endpoint{}, "", input.Request{}, p, open, report) }()
	offline := false
	for {
		s := nextInput(t, updates)
		if s.Pending || s.Check != "" || !s.Paired {
			t.Fatal("required reapproval")
		}
		offline = offline || s.Offline
		if s.Ready {
			break
		}
	}
	if !offline || h.status().Input.ID != old.ID {
		t.Fatal("did not keep original pairing over a screen lock")
	}
	cancel()
	nextInput(t, done)
	waitPeerOffline(t, h)
	if inputAction(h, old.ID, "stopInput", localDashboard) != 204 {
		t.Fatal("could not revoke offline viewer")
	}
	if err := p.ResumeInput(t.Context(), testDevice, report); !errors.Is(err, viewer.ErrUnpaired) {
		t.Fatal("offline Mac revocation failed", err)
	}
	if p, err := viewer.LoadInputPair(); err != nil || p != nil {
		t.Fatal("offline revocation did not clear viewer")
	}
}
