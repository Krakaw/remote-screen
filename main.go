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
	"sync"
	"syscall"
	"time"

	"remote-screen/internal/desktop"
	"remote-screen/internal/discovery"
	"remote-screen/internal/identity"
	"remote-screen/internal/input"
	"remote-screen/internal/privatefile"
)

//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --in windows/winres.json --arch amd64

//go:embed web
var assets embed.FS

type settings struct {
	Name         string
	URLs         []string
	Fingerprint  string
	Platform     string
	Demo         bool
	LiveResize   bool
	HEVC         bool
	InputSharing bool
	InputPairing bool
}

// AppKit requires its event loop on the process main thread.
func init() { runtime.LockOSThread() }

func main() {
	if captureChild() {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runApp(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		showStartupError(err)
		log.Fatal(err)
	}
}

type hostOptions struct {
	addr, cert, key     string
	plain, noOpen, demo bool
}

const defaultListen = "0.0.0.0:8484"

func runApp(ctx context.Context, args []string) error {
	start := func() (desktop.Host, error) {
		h, err := startHost(hostOptions{addr: defaultListen})
		if err != nil {
			return nil, err
		}
		return desktopHost(h), nil
	}
	if len(args) == 0 {
		return desktop.Run(ctx, nil, true, start)
	}
	if len(args) == 1 && args[0] == desktop.MinimizedArg && runtime.GOOS != "darwin" {
		return desktop.Run(ctx, args, true, start)
	}
	switch args[0] {
	case "viewer":
		return desktop.Run(ctx, args[1:], false, start)
	case "host":
		args = args[1:]
	case "unlock":
		return input.Unlock(args[1:])
	case "help", "-help", "--help", "-h":
		fmt.Println("Remote Screen\n\n  remote-screen                 Choose Host or Viewer\n  remote-screen host [flags]    Start the host and open its dashboard\n  remote-screen viewer [flags]  Connect to a host\n  remote-screen unlock install  Let a paired Mac unlock this Windows PC\n\nUse host -help or viewer -help for options. Host flags also work without a subcommand.")
		return nil
	default:
		if !strings.HasPrefix(args[0], "-") {
			return errors.New("Choose host or viewer, or use -help")
		}
	}
	// Preserve existing scripted host launches with flags and no subcommand.
	var opts hostOptions
	flags := flag.NewFlagSet("remote-screen host", flag.ContinueOnError)
	flags.StringVar(&opts.addr, "listen", defaultListen, "viewer IPv4 address and port")
	flags.BoolVar(&opts.plain, "http", false, "use unencrypted HTTP (trusted networks only)")
	flags.StringVar(&opts.cert, "cert", "", "PEM certificate for HTTPS")
	flags.StringVar(&opts.key, "key", "", "PEM private key for HTTPS")
	flags.BoolVar(&opts.noOpen, "no-open", false, "do not open the host dashboard")
	flags.BoolVar(&opts.demo, "test-pattern", false, "test streaming without creating or reading any displays")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("Unexpected host argument")
	}
	h, err := startHost(opts)
	if err != nil {
		return err
	}
	defer h.Stop()
	cfg := h.cfg
	fmt.Printf("Remote Screen\n\nHost controls    %s\nViewer           %s\n", h.dashboardURL, strings.Join(cfg.URLs, "\n                 "))
	if cfg.Fingerprint != "" {
		fmt.Println("SHA-256         ", cfg.Fingerprint)
	} else {
		fmt.Println("Warning: pairing and WebRTC signaling are unencrypted.")
	}
	if opts.demo {
		fmt.Println("Test pattern enabled. No desktops will be created or captured.")
	}
	fmt.Println("Press Ctrl+C to stop.")
	return runUI(ctx, h, !opts.noOpen)
}

func runConsole(ctx context.Context, h *runningHost, show bool) error {
	if show {
		if err := h.OpenDashboard(); err != nil {
			log.Println("Open the host controls link in your browser.")
		}
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-h.Errors():
		return err
	}
}

type runningHost struct {
	*host
	dashboardURL string
	servers      []*http.Server
	issues       chan error
	cancel       context.CancelFunc
	serving      sync.WaitGroup
}

func startHost(opts hostOptions) (*runningHost, error) {
	if (opts.cert == "") != (opts.key == "") || opts.plain && opts.cert != "" {
		return nil, errors.New("Supply both -cert and -key for HTTPS, or neither")
	}
	public, err := net.Listen("tcp4", opts.addr)
	if err != nil {
		return nil, fmt.Errorf("Cannot listen on %s. Check for another host. %w", opts.addr, err)
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		public.Close()
		return nil, err
	}
	cfg := settings{InputSharing: runtime.GOOS == "darwin" && !opts.plain && !opts.demo, Platform: runtime.GOOS, Demo: opts.demo, LiveResize: runtime.GOOS == "darwin", HEVC: hasHEVCEncoder()}
	cfg.InputPairing = cfg.InputSharing
	source := capture
	if opts.demo {
		source = pattern
	}
	endpoint := public.Addr().(*net.TCPAddr)
	ips := addresses(endpoint.IP)
	scheme := "http"
	if !opts.plain {
		scheme = "https"
		pair, err := certificate(opts.cert, opts.key, ips, cfg.InputPairing)
		if err != nil {
			local.Close()
			public.Close()
			return nil, err
		}
		fp := sha256.Sum256(pair.Certificate[0])
		cfg.Fingerprint = strings.ToUpper(hex.EncodeToString(fp[:]))
		public = tls.NewListener(public, &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	}
	for _, ip := range ips {
		if len(ips) > 1 && ip.IsLoopback() {
			continue
		}
		cfg.URLs = append(cfg.URLs, fmt.Sprintf("%s://%s:%d", scheme, ip, endpoint.Port))
	}
	serverHost := newHost(cfg, source)
	if err := serverHost.loadPairingCode(opts); err != nil {
		local.Close()
		public.Close()
		return nil, fmt.Errorf("cannot initialize the host pairing code: %w", err)
	}
	if cfg.InputPairing {
		if err := serverHost.loadInputPeers(); err != nil {
			local.Close()
			public.Close()
			return nil, fmt.Errorf("cannot read the saved input viewers: %w", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &runningHost{cancel: cancel, host: serverHost, dashboardURL: "http://" + local.Addr().String() + "/", issues: make(chan error, 2)}
	for listener, handler := range map[net.Listener]http.Handler{local: h.dashboard(local.Addr().String()), public: h.viewer()} {
		server := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
		h.servers = append(h.servers, server)
		h.serving.Go(func() {
			if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				h.issues <- err
			}
		})
	}
	if !opts.plain && !endpoint.IP.IsLoopback() {
		h.serving.Go(func() { discovery.Advertise(ctx, endpoint) })
	}
	return h, nil
}

func (h *runningHost) Errors() <-chan error { return h.issues }
func (h *runningHost) Info() desktop.HostInfo {
	s := h.status()
	return desktop.HostInfo{Name: s.Name, Addresses: s.URLs, Code: s.Code, Fingerprint: s.Fingerprint, Connected: len(s.Displays), Inputs: s.Inputs, InputError: s.InputError, Dashboard: h.dashboardURL}
}
func (h *runningHost) Stop() {
	h.cancel()
	for _, s := range h.servers {
		s.Close()
	}
	h.serving.Wait()
	h.shutdown()
}
func (h *runningHost) OpenDashboard() error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", h.dashboardURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", h.dashboardURL)
	default:
		cmd = exec.Command("xdg-open", h.dashboardURL)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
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

// The generated leaf certificate still rotates each launch. Only a real
// HTTPS Mac host keeps a signing key for previously paired viewers.
func hostKey(persistent bool) (*ecdsa.PrivateKey, error) {
	if !persistent {
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	path, err := privatefile.Path("Remote Screen", "host-key.der")
	if err != nil {
		return nil, err
	}
	data, err := privatefile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		raw, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := privatefile.Create(path, raw); !errors.Is(err, os.ErrExist) {
			return key, err
		}
		data, err = privatefile.Read(path)
	}
	if err != nil {
		return nil, err
	}
	return x509.ParseECPrivateKey(data)
}

func certificate(cert, key string, ips []net.IP, persistent bool) (tls.Certificate, error) {
	if cert != "" {
		return tls.LoadX509KeyPair(cert, key)
	}
	k, err := hostKey(persistent)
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

func (h *host) site(m *http.ServeMux) http.Handler {
	h.downloads.register(m)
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
	if h.cfg.InputSharing {
		m.HandleFunc("GET /input", h.shareInput)
	}
	m.HandleFunc("GET /mode", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(settings{Name: identity.Name(), Demo: h.cfg.Demo, Platform: h.cfg.Platform, LiveResize: h.cfg.LiveResize, HEVC: h.cfg.HEVC, InputSharing: h.cfg.InputSharing, InputPairing: h.cfg.InputPairing})
	})
	return h.site(m)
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
			Place  input.Place
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&action) != nil {
			http.Error(w, "Bad request", 400)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		switch action.Action {
		case "rotate":
			if err := h.rotate(); err != nil {
				log.Printf("Cannot save new pairing code: %v", err)
				http.Error(w, "Could not save a new pairing code. The previous code is still active.", http.StatusInternalServerError)
				return
			}
		case "approveInput", "stopInput":
			if !h.controlInput(action.ID, action.Action == "approveInput") {
				http.Error(w, "Request expired", http.StatusConflict)
				return
			}
		case "placeInput":
			found, err := h.placeInput(action.ID, action.Place)
			if err != nil {
				log.Printf("Cannot save the screen arrangement: %v", err)
				http.Error(w, "Could not save the screen arrangement.", http.StatusInternalServerError)
				return
			}
			if !found {
				http.Error(w, "Request expired", http.StatusConflict)
				return
			}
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
	handler := h.site(m)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr {
			http.Error(w, "Forbidden", 403)
			return
		}
		handler.ServeHTTP(w, r)
	})
}
