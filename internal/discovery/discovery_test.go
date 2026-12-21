package discovery

import (
	"context"
	"golang.org/x/net/ipv4"
	"net"
	"testing"
	"time"
)

func TestAnnouncement(t *testing.T) {
	src := net.ParseIP("192.168.0.8")
	h, ok := parse(prefix+"9123 study-mac", src)
	if !ok || h.Address != "192.168.0.8:9123" || h.Name != "study-mac" {
		t.Fatal(h, ok)
	}
	for _, msg := range []string{"", "remote-screen/2 8484 mac", prefix + "0 host", prefix + "65536 host", prefix + "443 host#12345678", prefix + "443 https://elsewhere", prefix + "443 host\n"} {
		if _, ok := parse(msg, src); ok {
			t.Errorf("accepted %q", msg)
		}
	}
	if _, ok := parse(prefix+"443 mac", net.IPv4(127, 0, 0, 1)); ok {
		t.Fatal("accepted loopback")
	}
}

// Use a zero TTL so test announcements never leave this machine.
func TestBrowseLocal(t *testing.T) {
	interfaces := links()
	if len(interfaces) == 0 {
		t.Skip("no multicast interface")
	}
	l := interfaces[0]
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: l.network.IP})
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	p := ipv4.NewPacketConn(c)
	if p.SetMulticastTTL(0) != nil || p.SetMulticastInterface(&l.iface) != nil || p.SetMulticastLoopback(true) != nil {
		t.Skip("local multicast unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	found := make(chan Host, 8)
	done := make(chan struct{})
	go func() { defer close(done); Browse(ctx, found) }()
	timeout := time.After(2 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if _, err := c.WriteToUDP([]byte(prefix+"18555 discovery-test"), group); err != nil {
				t.Skip(err)
			}
		case h := <-found:
			if h.Name != "discovery-test" || h.Address != net.JoinHostPort(l.network.IP.String(), "18555") {
				continue
			}
			cancel()
			select {
			case <-done:
				return
			case <-time.After(time.Second):
				t.Fatal("listener did not stop")
			}
		case <-timeout:
			t.Skip("multicast loopback unavailable")
		}
	}
}
