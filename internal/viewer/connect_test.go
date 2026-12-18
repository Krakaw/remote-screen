package viewer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"remote-screen/internal/protocol"
)

func TestParseAddress(t *testing.T) {
	for _, s := range []string{"https://127.0.0.1:8484/#00001111", "127.0.0.1#00001111"} {
		host, code, err := ParseAddress(s)
		if err != nil || host != "127.0.0.1:8484" || code != "00001111" {
			t.Fatal(host, code, err)
		}
	}
	for _, s := range []string{"http://127.0.0.1", "file:///tmp/viewer", "https://host/stream", "https://user:00001111@host", "host:65536", "host?code=00001111", "https://host/#123", "host:0", "host/#００００１２３４", "https://"} {
		_, _, err := ParseAddress(s)
		if err == nil || strings.Contains(err.Error(), "00001111") {
			t.Fatal("invalid address accepted or code exposed")
		}
	}
}

func TestNoCredentialsBeforeTrust(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	var modes, streams atomic.Int32
	var redirect atomic.Bool
	var change, serverSwap atomic.Bool
	// Use a second leaf for the websocket handshake only.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(42), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	alt := tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mode" {
			streams.Add(1)
			return
		}
		modes.Add(1)
		if redirect.Load() {
			http.Redirect(w, r, "/stream", http.StatusFound)
			return
		}
		if change.Load() {
			change.Store(false)
			serverSwap.Store(true)
		}
		io.WriteString(w, `{"Platform":"darwin"}`)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if serverSwap.Load() {
			return &tls.Config{Certificates: []tls.Certificate{alt}}, nil
		}
		return nil, nil
	}}
	server.StartTLS()
	defer server.Close()

	host := strings.TrimPrefix(server.URL, "https://")
	e, err := Probe(ctx, host)
	if err != nil || e.Trusted {
		t.Fatal(e, err)
	}
	request := protocol.Request{Code: "00001111", Mode: protocol.Modes[0]}
	for _, pin := range []string{"", strings.Repeat("0", 64)} {
		if _, err := e.pair(ctx, pin, request); !errors.Is(err, ErrCertificate) {
			t.Fatal("bad fingerprint accepted")
		}
	}
	if modes.Load() != 0 || streams.Load() != 0 {
		t.Fatal("HTTP before trust")
	}
	redirect.Store(true)
	if _, err := e.pair(ctx, e.Fingerprint, request); err == nil || streams.Load() != 0 || modes.Load() != 1 {
		t.Fatal("redirect accepted")
	}
	redirect.Store(false)
	change.Store(true)
	if _, err := e.pair(ctx, e.Fingerprint, request); !errors.Is(err, ErrCertificate) || streams.Load() != 0 {
		t.Fatal("wrong WebSocket certificate accepted", err)
	}
}
