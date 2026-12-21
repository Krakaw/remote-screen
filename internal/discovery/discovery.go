// Package discovery advertises HTTPS endpoints on the local IPv4 link.
// Announcements are untrusted address hints, never credentials or TLS pins.
package discovery

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
)

const (
	prefix   = "remote-screen/1 "
	interval = 2 * time.Second
	Lifetime = 4 * interval
)

var group = &net.UDPAddr{IP: net.IPv4(239, 255, 84, 84), Port: 48484}

type Host struct{ Address, Name string }

func label(s string) string {
	if len(s) > 63 {
		return ""
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}

func parse(msg string, src net.IP) (Host, bool) {
	tail, ok := strings.CutPrefix(msg, prefix)
	port, name, sep := strings.Cut(tail, " ")
	n, err := strconv.ParseUint(port, 10, 16)
	if !ok || !sep || err != nil || n == 0 || len(port) > 5 || src.To4() == nil || !src.IsGlobalUnicast() || label(name) != name {
		return Host{}, false
	}
	return Host{net.JoinHostPort(src.String(), strconv.Itoa(int(n))), name}, true
}

type link struct {
	iface   net.Interface
	network *net.IPNet
}

func links() []link {
	var result []link
	interfaces, _ := net.Interfaces()
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				result = append(result, link{i, n})
			}
		}
	}
	return result
}

func Advertise(ctx context.Context, endpoint *net.TCPAddr) {
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	msg := []byte(prefix + strconv.Itoa(endpoint.Port) + " " + label(name))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, l := range links() {
			if !endpoint.IP.IsUnspecified() && !endpoint.IP.Equal(l.network.IP) {
				continue
			}
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: l.network.IP})
			if err != nil {
				continue
			}
			p := ipv4.NewPacketConn(conn)
			if p.SetMulticastTTL(1) == nil && p.SetMulticastInterface(&l.iface) == nil {
				conn.WriteToUDP(msg, group)
			}
			conn.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Browse refreshes memberships periodically to follow Wi-Fi changes.
func Browse(ctx context.Context, out chan<- Host) {
	for ctx.Err() == nil {
		var wg sync.WaitGroup
		round, cancel := context.WithTimeout(ctx, 15*time.Second)
		for _, l := range links() {
			conn, err := net.ListenMulticastUDP("udp4", &l.iface, group)
			if err != nil {
				continue
			}
			wg.Go(func() {
				defer conn.Close()
				stop := context.AfterFunc(round, func() { conn.Close() })
				defer stop()
				var buf [128]byte
				for {
					n, from, err := conn.ReadFromUDP(buf[:])
					if err != nil {
						return
					}
					if !l.network.Contains(from.IP) {
						continue
					}
					if h, ok := parse(string(buf[:n]), from.IP); ok {
						select {
						case out <- h:
						default:
						}
					}
				}
			})
		}
		<-round.Done()
		cancel()
		wg.Wait()
	}
}
