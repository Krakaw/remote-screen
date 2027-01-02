package viewer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"remote-screen/internal/input"
)

func temporaryPair(t *testing.T) InputPair {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(k, dir)
	}
	e := Endpoint{Host: "127.0.0.1:8484", HostKey: strings.Repeat("ab", 32)}
	return *newInputPair(e, input.Request{Side: input.Right})
}

func TestPairedViewerRejectsChangedIdentity(t *testing.T) {
	p := temporaryPair(t)
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	p.Address = strings.TrimPrefix(server.URL, "https://")
	if err := p.save(true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.probe(t.Context(), p.Address); !errors.Is(err, errChangedHost) {
		t.Fatal("accepted a different TLS public key", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- MaintainInput(ctx, Endpoint{}, "", input.Request{}, &p, nil, func(s input.Status) {
			if s.Pending || !s.Paired || s.Ready || !s.Offline {
				t.Error("unexpected contact with a different Mac")
			}
		})
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled reconnect succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not stop reconnect")
	}
	if requests.Load() != 0 {
		t.Fatal("application data sent to an unverified machine")
	}
	if _, err := p.current(); err != nil {
		t.Fatal("temporary loss of Mac invalidated the pairing", err)
	}
}

func TestSavedPairUpdateAndRemoval(t *testing.T) {
	p := temporaryPair(t)
	if err := p.save(true); err != nil {
		t.Fatal(err)
	}
	q := newInputPair(Endpoint{Host: p.Address, HostKey: p.HostKey}, input.Request{Side: input.Left})
	if q.save(true) == nil || !errors.Is(q.save(false), ErrUnpaired) || !errors.Is(q.remove(), ErrUnpaired) {
		t.Fatal("another session replaced or removed an active pairing")
	}
	p.PortalToken, p.Side, p.SwapCommand, p.Address = "portal-grant", input.Left, true, "127.0.0.2:8484"
	if err := p.save(false); err != nil {
		t.Fatal(err)
	}
	got, err := p.current()
	if err != nil || got.PortalToken != p.PortalToken || got.Side != p.Side || got.SwapCommand != p.SwapCommand || got.Address != p.Address {
		t.Fatal("viewer lost changed position, mapping, portal grant or address")
	}
	if err := p.remove(); err != nil {
		t.Fatal(err)
	}
	if err := q.save(true); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.remove(), ErrUnpaired) || !errors.Is(p.save(false), ErrUnpaired) {
		t.Fatal("a late update affected a newer pairing")
	}
	if _, err := q.current(); err != nil {
		t.Fatal(err)
	}
	path, _ := pairPath()
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if pair, err := LoadInputPair(); pair != nil || !errors.Is(err, errSavedPair) {
		t.Fatal("malformed record accepted")
	}
}
