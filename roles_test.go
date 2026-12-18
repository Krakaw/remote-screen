package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/viewer"
)

func TestRoleChangeReleasesHost(t *testing.T) {
	isolateConfig(t)
	h, err := startHost(hostOptions{addr: "127.0.0.1:0", demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Stop()
	info := h.Info()
	addr := strings.TrimPrefix(info.Addresses[0], "https://")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	e, err := viewer.Probe(ctx, addr)
	if err != nil || e.Fingerprint != info.Fingerprint || !viewer.ValidCode(info.Code) {
		t.Fatal("invalid host details", err)
	}
	dialer := websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, HandshakeTimeout: time.Second}
	join := func() *websocket.Conn {
		c, _, err := dialer.Dial("wss://"+addr+"/stream", http.Header{"Origin": info.Addresses})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	// Leave one socket waiting for a code and the other waiting for SDP.
	idle := join()
	peer := join()
	if err := peer.WriteJSON(request{Code: info.Code, Mode: modes[0]}); err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(4 * time.Second))
	if _, _, err := peer.ReadMessage(); err != nil || h.Info().Connected != 1 {
		t.Fatal("no offer", err)
	}
	start := time.Now()
	h.Stop()
	if time.Since(start) > 2*time.Second || h.Info().Connected != 0 {
		t.Fatal("pending negotiation prevented role change")
	}
	idle.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := idle.ReadMessage(); err == nil || netTimeout(err) {
		t.Fatal("pending pairing remained open")
	}
	for _, endpoint := range []string{addr, strings.Trim(strings.TrimPrefix(info.Dashboard, "http://"), "/")} {
		conn, err := net.DialTimeout("tcp4", endpoint, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatal("host still listening", endpoint)
		}
	}
	next, err := startHost(hostOptions{addr: addr, demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Stop()
	if next.Info().Code != info.Code {
		t.Fatal("role change lost the pairing code")
	}
	if next.Info().Fingerprint == info.Fingerprint {
		t.Fatal("reused session certificate")
	}
}
func netTimeout(err error) bool { e, ok := err.(net.Error); return ok && e.Timeout() }

func TestRoleArguments(t *testing.T) {
	for _, args := range [][]string{{"bogus"}, {"viewer", "-size", "bad"}, {"host", "-cert", "missing"}, {"host", "extra"}, {"-test-pattern", "-listen", "not-a-socket"}} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := runApp(ctx, args); err == nil {
			t.Fatal("accepted invalid role or option", args)
		}
	}
}
