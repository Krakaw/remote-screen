package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var assets embed.FS

type settings struct {
	URLs        []string
	Fingerprint string
	Platform    string
	Demo        bool
}

func main() {
	if captureChild() {
		return
	}
	if err := run(); err != nil {
		showStartupError(err)
		log.Fatal(err)
	}
}

func run() error {
	addr := flag.String("listen", "0.0.0.0:8484", "viewer IPv4 address and port")
	plain := flag.Bool("http", false, "use unencrypted HTTP (trusted networks only)")
	cert := flag.String("cert", "", "PEM certificate for HTTPS")
	key := flag.String("key", "", "PEM private key for HTTPS")
	noOpen := flag.Bool("no-open", false, "do not open the host dashboard")
	demo := flag.Bool("test-pattern", false, "test streaming without creating or reading any displays")
	flag.Parse()
	if (*cert == "") != (*key == "") || (*plain && *cert != "") {
		return fmt.Errorf("supply both -cert and -key for HTTPS, or neither")
	}
	public, err := net.Listen("tcp4", *addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("the viewer address %s is already in use. Stop the other host before starting Remote Screen", *addr)
		}
		return fmt.Errorf("cannot start viewer listener: %w", err)
	}
	defer public.Close()
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("cannot start host controls: %w", err)
	}
	defer local.Close()
	cfg := settings{Platform: runtime.GOOS, Demo: *demo}
	source := capture
	if *demo {
		source = pattern
	}
	endpoint := public.Addr().(*net.TCPAddr)
	ips := addresses(endpoint.IP)
	scheme := "http"
	if !*plain {
		scheme = "https"
		pair, err := certificate(*cert, *key, ips)
		if err != nil {
			return fmt.Errorf("cannot set up HTTPS: %w", err)
		}
		fingerprint := sha256.Sum256(pair.Certificate[0])
		cfg.Fingerprint = strings.ToUpper(hex.EncodeToString(fingerprint[:]))
		public = tls.NewListener(public, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	}
	for _, ip := range ips {
		if len(ips) > 1 && ip.IsLoopback() {
			continue
		}
		cfg.URLs = append(cfg.URLs, fmt.Sprintf("%s://%s:%d", scheme, ip, endpoint.Port))
	}
	h := newHost(cfg, source)
	dashboard := "http://" + local.Addr().String() + "/"
	fmt.Printf("Remote Screen\n\nHost controls    %s\nViewer           %s\n", dashboard, strings.Join(cfg.URLs, "\n                 "))
	if cfg.Fingerprint != "" {
		fmt.Println("SHA-256         ", cfg.Fingerprint)
	} else {
		fmt.Println("Warning: pairing and WebRTC signaling are unencrypted.")
	}
	if *demo {
		fmt.Println("Test pattern enabled. No desktops will be created or captured.")
	}
	fmt.Println("Press Ctrl+C to stop.")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	for listener, handler := range map[net.Listener]http.Handler{local: h.dashboard(local.Addr().String()), public: h.viewer()} {
		server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
		go func() {
			if err := server.Serve(listener); err != nil && ctx.Err() == nil {
				log.Print(err)
				stop()
			}
		}()
	}
	runUI(ctx, h, dashboard, !*noOpen)
	stop()
	h.shutdown()
	return nil
}

func runConsole(ctx context.Context, dashboard string, show bool) {
	if show {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", dashboard)
		case "windows":
			cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", dashboard)
		default:
			cmd = exec.Command("xdg-open", dashboard)
		}
		go func() {
			if err := cmd.Run(); err != nil {
				log.Println("Open the host controls link in your browser.")
			}
		}()
	}
	<-ctx.Done()
}

func addresses(bind net.IP) []net.IP {
	if !bind.IsUnspecified() {
		return []net.IP{bind}
	}
	var private, others []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ip, _, err := net.ParseCIDR(a.String())
		if err != nil || ip.To4() == nil || !ip.IsGlobalUnicast() {
			continue
		}
		if ip.IsPrivate() {
			private = append(private, ip)
		} else {
			others = append(others, ip)
		}
	}
	return append(append(private, others...), net.IPv4(127, 0, 0, 1))
}

func certificate(cert, key string, ips []net.IP) (tls.Certificate, error) {
	if cert != "" {
		return tls.LoadX509KeyPair(cert, key)
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Remote Screen"}, IPAddresses: ips, DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &k.PublicKey, k)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, err
}

func site(m *http.ServeMux) http.Handler {
	files, _ := fs.Sub(assets, "web")
	m.Handle("GET /", http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; connect-src 'self' ws: wss:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		m.ServeHTTP(w, r)
	})
}

func (h *host) viewer() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /stream", h.stream)
	m.HandleFunc("GET /mode", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(settings{Demo: h.cfg.Demo, Platform: h.cfg.Platform})
	})
	return site(m)
}

// This listener is loopback-only. Reject DNS rebinding and cross-origin forms.
func (h *host) dashboard(addr string) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /mode", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(h.status()) })
	m.HandleFunc("POST /control", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+addr || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "Forbidden", 403)
			return
		}
		var action struct {
			Action string
			ID     int
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&action) != nil {
			http.Error(w, "Bad request", 400)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		switch action.Action {
		case "rotate":
			h.rotate()
		case "disconnect":
			if s := h.sessions[action.ID]; s != nil {
				s.stop()
			}
		default:
			http.Error(w, "Unknown command", 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := site(m)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr {
			http.Error(w, "Forbidden", 403)
			return
		}
		handler.ServeHTTP(w, r)
	})
}
