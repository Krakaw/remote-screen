package viewer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/identity"
	"remote-screen/internal/protocol"
)

var errAddress = errors.New("Enter the host's HTTPS viewer address")
var ErrCertificate = errors.New("Host certificate changed. Verify the new fingerprint before pairing")

// ParseAddress never includes a potentially secret paste in an error.
func ParseAddress(s string) (host, code string, err error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Path != "" && u.Path != "/" || strings.Contains(u.Hostname(), ":") {
		return "", "", errAddress
	}
	port := u.Port()
	if port == "" {
		port = "8484"
	}
	if p, e := strconv.Atoi(port); e != nil || p <= 0 || p > 65535 {
		return "", "", errAddress
	}
	if u.Fragment != "" && !ValidCode(u.Fragment) {
		return "", "", errors.New("Invalid pairing code in viewer link")
	}
	return net.JoinHostPort(u.Hostname(), port), u.Fragment, nil
}
func ValidCode(s string) bool {
	if len(s) != 8 {
		return false
	}
	for _, b := range []byte(s) {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

type Endpoint struct {
	Host, Fingerprint, HostKey string
	Trusted                    bool
}

// Probe completes only a TLS handshake. No application data (especially
// the pairing code) is sent until trust or a user-verified pin is available.
func Probe(ctx context.Context, host string) (Endpoint, error) {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		return Endpoint{}, errAddress
	}
	ctx, stop := context.WithTimeout(ctx, 7*time.Second)
	defer stop()
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: name, InsecureSkipVerify: true}}
	conn, err := d.DialContext(ctx, "tcp4", host)
	if err != nil {
		return Endpoint{}, errors.New("Cannot reach the HTTPS host. Check its address and network")
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return Endpoint{}, ErrCertificate
	}
	chain := x509.NewCertPool()
	for _, c := range certs[1:] {
		chain.AddCert(c)
	}
	_, err = certs[0].Verify(x509.VerifyOptions{DNSName: name, Intermediates: chain})
	sum := sha256.Sum256(certs[0].Raw)
	key := sha256.Sum256(certs[0].RawSubjectPublicKeyInfo)
	return Endpoint{Host: host, Fingerprint: strings.ToUpper(hex.EncodeToString(sum[:])), HostKey: hex.EncodeToString(key[:]), Trusted: err == nil}, nil
}

func (e Endpoint) tlsConfig(approved string) (*tls.Config, error) {
	pin := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(approved), ":", ""))
	if (!e.Trusted || pin != "") && pin != e.Fingerprint || len(e.Fingerprint) != 64 {
		return nil, ErrCertificate
	}
	name, _, err := net.SplitHostPort(e.Host)
	if err != nil {
		return nil, errAddress
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, ServerName: name, InsecureSkipVerify: !e.Trusted,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) < 1 {
				return ErrCertificate
			}
			sum := sha256.Sum256(s.PeerCertificates[0].Raw)
			if strings.ToUpper(hex.EncodeToString(sum[:])) != e.Fingerprint {
				return ErrCertificate
			}
			return nil
		}}, nil
}

type HostInfo struct {
	Name         string
	Platform     string
	Demo         bool
	LiveResize   bool
	HEVC         bool
	InputSharing bool
	InputPairing bool
}

func (e Endpoint) info(ctx context.Context, cfg *tls.Config) (HostInfo, error) {
	client := http.Client{Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}, Timeout: 6 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+e.Host+"/mode", nil)
	if err != nil {
		return HostInfo{}, errAddress
	}
	resp, err := client.Do(req)
	if err != nil {
		return HostInfo{}, err
	}
	defer resp.Body.Close()
	var info HostInfo
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&info) != nil || info.Platform == "" {
		return HostInfo{}, errors.New("This is not a Remote Screen viewer address")
	}
	info.Name = identity.Valid(info.Name)
	return info, nil
}

type pairing struct {
	*websocket.Conn
	info    HostInfo
	initial protocol.Screen
}

func (e Endpoint) pair(ctx context.Context, pin string, request protocol.Request) (*pairing, error) {
	if !ValidCode(request.Code) {
		return nil, errors.New("Enter all eight digits of the pairing code")
	}
	cfg, err := e.tlsConfig(pin)
	if err != nil {
		return nil, err
	}
	info, err := e.info(ctx, cfg)
	if err != nil {
		return nil, err
	}
	request.Name = identity.Name()
	request.HEVC = request.HEVC && info.HEVC && info.Platform == "darwin"
	if info.Platform != "darwin" || info.Demo || request.Width < 2560 {
		request.Retina = false
	}
	ws, err := e.socket(ctx, cfg, "/stream")
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(128 << 10)
	ws.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if err = ws.WriteJSON(request); err != nil {
		ws.Close()
		return nil, err
	}
	return &pairing{ws, info, protocol.Screen{Mode: request.Mode, Retina: request.Retina}}, nil
}

func (e Endpoint) socket(ctx context.Context, cfg *tls.Config, path string) (*websocket.Conn, error) {
	d := websocket.Dialer{TLSClientConfig: cfg, HandshakeTimeout: 6 * time.Second}
	ws, resp, err := d.DialContext(ctx, "wss://"+e.Host+path, http.Header{"Origin": {"https://" + e.Host}})
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		if errors.Is(err, ErrCertificate) {
			return nil, ErrCertificate
		}
		return nil, errors.New("Could not open the secure pairing connection")
	}
	return ws, nil
}
