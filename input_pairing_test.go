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
	"image"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/identity"
	"remote-screen/internal/input"
	"remote-screen/internal/privatefile"
	"remote-screen/internal/viewer"
)

// Run the real host and viewer protocols with per-test identities, no
// global event taps and no input injected into the desktop.
func pairedHost(t *testing.T) (*host, viewer.Endpoint, func()) {
	t.Helper()
	h := newHost(settings{Platform: "darwin", InputSharing: true, InputPairing: true}, nil)
	h.captureInput = func(ctx context.Context, _ func() image.Rectangle, _ input.Screen, emit func(input.Event) bool) error {
		emit(input.Event{Type: input.Ready})
		<-ctx.Done()
		return nil
	}
	h.screens = testScreens
	if err := h.loadInputPeers(); err != nil {
		t.Fatal(err)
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
		s := inputState(h)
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
				if p, _ := viewer.LoadInputPair(); name == "" || s.Name != name || p == nil || p.Name != name || inputState(h).Name != name {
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
		if s := inputState(h); s.Paired && s.Offline && !s.Ready && !s.Pending {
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
	if rotateFromDashboard(h) != 204 || !inputState(h).Ready {
		t.Fatal("display code rotation unpaired input")
	}
	h.mu.Lock()
	h.sharing[0].stop()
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
	id := inputState(h2).ID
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
	if peers, err := input.LoadHostPairs(); err != nil || peers != nil {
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
	if saved, err := input.LoadHostPairs(); err != nil || saved != nil {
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
	for _, tc := range []string{"replay", "action", "side", "other", "omit"} {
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
			}
			c.SetReadDeadline(time.Now().Add(time.Second))
			if err := c.WriteJSON(req); err != nil {
				t.Fatal(err)
			}
			var msg input.Event
			if c.ReadJSON(&msg) != nil || msg.Type != input.Failure && msg.Type != input.Unpaired {
				t.Fatal("invalid request reached the Mac approval or capture path")
			}
			if got := inputState(h); got.ID != s.ID || !got.Offline || got.Pending {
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
	if !inputState(h).Offline {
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
	if c.WriteJSON(n.Request) != nil || c.ReadJSON(&msg) != nil || msg.Type != input.Unpaired || !inputState(h).Ready {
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
	first := inputState(h).ID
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
	if !offline || inputState(h).ID != old.ID {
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

// A second PC speaks the protocol directly. The real viewer keeps its one
// Mac in a per-user file that this process already uses.
func TestSeveralPairedPCs(t *testing.T) {
	isolateConfig(t)
	h, e, closeHost := pairedHost(t)
	_, done, _ := enroll(t, h, e)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	request := func(e viewer.Endpoint, action, side, code string) (*websocket.Conn, input.Event) {
		t.Helper()
		c := dialInputTest(t, e)
		req := input.Request{Action: action, Side: side, Code: code, Name: "second"}
		state := c.NetConn().(*tls.Conn).ConnectionState()
		if err := req.Sign(&state, key); err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(4 * time.Second))
		var msg input.Event
		if c.WriteJSON(req) != nil || c.ReadJSON(&msg) != nil {
			t.Fatal("no reply")
		}
		return c, msg
	}
	expect := func(c *websocket.Conn, want string) {
		t.Helper()
		var msg input.Event
		for msg.Type == "" || msg.Type == input.Ping {
			msg = input.Event{}
			if err := c.ReadJSON(&msg); err != nil {
				t.Fatal(err)
			}
			if msg.Type == input.Ping {
				input.Write(c, input.Event{Type: input.Pong})
			}
		}
		if msg.Type != want {
			t.Fatal("wanted", want, "got", msg)
		}
	}
	c, msg := request(e, input.Pair, input.Left, h.code)
	if msg.Type != input.Verify {
		t.Fatal("paired Mac refused another PC", msg)
	}
	list := h.status().Inputs
	if len(list) != 2 || !list[0].Ready || !list[1].Pending || list[1].Check != msg.Text {
		t.Fatal("request disturbed the first PC", list)
	}
	if _, msg := request(e, input.Pair, input.Above, h.code); msg.Type != input.Failure {
		t.Fatal("accepted two requests at once", msg)
	}
	if inputAction(h, list[1].ID, "approveInput", localDashboard) != 204 {
		t.Fatal("cannot approve")
	}
	expect(c, input.Approved)
	input.Write(c, input.Event{Type: input.Saved})
	expect(c, input.Paired)
	input.Write(c, input.Event{Type: input.ScreenSize, X: 1440, Y: 900})
	expect(c, input.Ready)
	if list = h.status().Inputs; len(list) != 2 || !list[0].Ready || !list[1].Ready || !list[1].Paired || list[1].Name != "second" {
		t.Fatal("PCs are not connected together", list)
	}

	closeHost()
	h2, e2, _ := pairedHost(t)
	if list = h2.status().Inputs; len(list) != 2 || !list[0].Offline || !list[1].Offline || list[1].Side != input.Left {
		t.Fatal("restart lost a PC", list)
	}
	if c, msg = request(e2, input.Resume, input.Left, ""); msg.Type != input.Paired {
		t.Fatal("second PC cannot reconnect", msg)
	}
	if inputAction(h2, list[0].ID, "stopInput", localDashboard) != 204 {
		t.Fatal("cannot unpair the first PC")
	}
	saved, err := input.LoadHostPairs()
	if err != nil || len(saved) != 1 || !bytes.Equal(saved[0].PublicKey, key.Public().(ed25519.PublicKey)) {
		t.Fatal("unpairing one PC changed the other", saved, err)
	}
	if left := h2.status().Inputs; len(left) != 1 || left[0].ID != list[1].ID || left[0].Offline {
		t.Fatal("unpairing one PC disconnected the other", left)
	}
	select {
	case err := <-done:
		t.Fatal("first viewer stopped retrying", err)
	default:
	}
}

func TestArrangeScreens(t *testing.T) {
	isolateConfig(t)
	h, e, _ := pairedHost(t)
	places := make(chan func() image.Rectangle, 4)
	h.captureInput = func(ctx context.Context, place func() image.Rectangle, _ input.Screen, emit func(input.Event) bool) error {
		places <- place
		emit(input.Event{Type: input.Ready})
		<-ctx.Done()
		return nil
	}
	cancel, done, _ := enroll(t, h, e)
	place := nextInput(t, places)
	if got := place(); got != image.Rect(1440, 0, 2880, 900) {
		t.Fatal("wrong default place", got)
	}
	drop := func(id int, p input.Place) int {
		body, _ := json.Marshal(map[string]any{"ID": id, "Action": "placeInput", "Place": p})
		req := httptest.NewRequest("POST", localDashboard+"/control", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", localDashboard)
		rec := httptest.NewRecorder()
		h.dashboard("127.0.0.1:40000").ServeHTTP(rec, req)
		return rec.Code
	}
	id := inputState(h).ID
	if drop(id+1, input.Place{Width: 720}) != 409 || drop(id, input.Place{Width: 1}) != 409 || drop(id, input.Place{X: 1 << 40, Width: 720}) != 409 {
		t.Fatal("accepted an invalid place")
	}
	if drop(id, input.Place{X: -700, Y: 300, Width: 720}) != 204 {
		t.Fatal("cannot move the PC")
	}
	want := image.Rect(-720, 300, 0, 750)
	if s := inputState(h); place() != want || s.Place != want || !s.Arranged || !s.Ready {
		t.Fatal("the running session did not move", place(), s)
	}
	cancel()
	nextInput(t, done)
	waitPeerOffline(t, h)
	h2, e2, _ := pairedHost(t)
	if s := inputState(h2); s.Place != want || !s.Arranged {
		t.Fatal("restart lost the arrangement", s)
	}

	// Choosing another side on the PC starts over from there.
	p, err := viewer.LoadInputPair()
	if err != nil || p == nil {
		t.Fatal("pair not saved", err)
	}
	p.Address, p.Side = e2.Host, input.Above
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ready := make(chan input.Status, 8)
	go p.ResumeInput(ctx, testDevice, func(s input.Status) { ready <- s })
	for !nextInput(t, ready).Ready {
	}
	if s := inputState(h2); s.Arranged || s.Place != image.Rect(0, -900, 1440, 0) {
		t.Fatal("kept a place from the previous side", s)
	}
	if pairs, err := input.LoadHostPairs(); err != nil || len(pairs) != 1 || pairs[0].Place != nil || pairs[0].Side != input.Above {
		t.Fatal("saved the previous side", pairs, err)
	}
}

func TestPositionsOfSeveralPCs(t *testing.T) {
	h := newHost(settings{Platform: "darwin", InputSharing: true}, nil)
	h.screens = testScreens
	join := func(side string) error {
		s, err := h.requestInput(input.Request{Side: side, Code: h.code}, "192.168.1.2", func() {})
		if err == nil {
			s.Pending = false
			h.wg.Done()
		}
		return err
	}
	for _, side := range []string{input.Right, input.Right, input.Shortcut} {
		if err := join(side); err != nil {
			t.Fatal(err)
		}
	}
	list := h.status().Inputs
	if list[0].Place.Empty() || list[1].Place.Empty() || list[0].Place.Overlaps(list[1].Place) || !list[2].Place.Empty() {
		t.Fatal("PCs cover each other", list)
	}
	if err := join(input.Shortcut); err == nil || !strings.Contains(err.Error(), "position") {
		t.Fatal("two PCs share the shortcut", err)
	}
}

func TestSinglePairFileFromOlderVersion(t *testing.T) {
	isolateConfig(t)
	key, _, _ := ed25519.GenerateKey(rand.Reader)
	old, _ := json.Marshal(input.HostPair{PublicKey: key, IP: "192.168.1.9", Side: input.Above, Name: "desk"})
	dir, _ := os.UserConfigDir()
	if err := privatefile.Create(filepath.Join(dir, "Remote Screen", "input-viewer.json"), old); err != nil {
		t.Fatal(err)
	}
	pairs, err := input.LoadHostPairs()
	if err != nil || len(pairs) != 1 || !bytes.Equal(pairs[0].PublicKey, key) || pairs[0].Name != "desk" {
		t.Fatal("update lost the existing pairing", pairs, err)
	}
}
