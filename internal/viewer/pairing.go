package viewer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"github.com/gorilla/websocket"
	"remote-screen/internal/discovery"
	"remote-screen/internal/identity"
	"remote-screen/internal/input"
	"remote-screen/internal/privatefile"
)

// InputPair is local to the viewer. Neither setup number is saved.
// HostKey pins the Mac's TLS public key across fresh certificates and IPs.
type InputPair struct {
	Address, HostKey, Side string
	Name                   string `json:",omitempty"`
	SwapCommand            bool
	Seed                   []byte
	PortalToken            string `json:",omitempty"`
}

var (
	ErrUnpaired    = errors.New("The Mac ended this pairing. Pair again to share input.")
	errSavedPair   = errors.New("Cannot read the saved Mac pairing. Check the viewer configuration.")
	errSavePair    = errors.New("Cannot save the Mac pairing. Check the viewer configuration.")
	errChangedHost = errors.New("The host identity changed. Waiting for the paired Mac.")
)

func pairPath() (string, error) {
	return privatefile.Path("Remote Screen Viewer", "input-mac.json")
}

func LoadInputPair() (*InputPair, error) {
	path, err := pairPath()
	if err != nil {
		return nil, err
	}
	data, err := privatefile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p InputPair
	if err != nil || json.Unmarshal(data, &p) != nil {
		return nil, errSavedPair
	}
	addr, code, err := ParseAddress(p.Address)
	key, decodeErr := hex.DecodeString(p.HostKey)
	if err != nil || code != "" || addr != p.Address || decodeErr != nil || len(key) != 32 || !input.ValidSide(p.Side) || len(p.Seed) != ed25519.SeedSize {
		return nil, errSavedPair
	}
	p.Name = identity.Valid(p.Name)
	return &p, nil
}

func (p *InputPair) save(first bool) error {
	path, err := pairPath()
	if err != nil {
		return errSavePair
	}
	data, err := json.Marshal(p)
	if err != nil {
		return errSavePair
	}
	if first {
		if privatefile.Create(path, data) != nil {
			return errSavePair
		}
		return nil
	}
	old, err := p.current()
	if err != nil {
		return err
	}
	if old.Address == p.Address && old.Name == p.Name && old.Side == p.Side && old.SwapCommand == p.SwapCommand && old.PortalToken == p.PortalToken {
		return nil
	}
	if privatefile.Write(path, data) != nil {
		return errSavePair
	}
	return nil
}

func (p *InputPair) current() (*InputPair, error) {
	old, err := LoadInputPair()
	if err != nil {
		return nil, err
	}
	if old == nil || old.HostKey != p.HostKey || !bytes.Equal(old.Seed, p.Seed) {
		return nil, ErrUnpaired
	}
	return old, nil
}

// Only erase the identity belonging to this session. A delayed disconnect
// from an earlier connection must never forget a subsequent pairing.
func (p *InputPair) remove() error {
	old, err := LoadInputPair()
	if err != nil || old == nil {
		return err
	}
	if !bytes.Equal(old.Seed, p.Seed) || old.HostKey != p.HostKey {
		return ErrUnpaired
	}
	path, err := pairPath()
	if err != nil {
		return err
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("Cannot remove the saved pairing. Check file permissions.")
	}
	return nil
}

func (p *InputPair) sign(c *websocket.Conn, req *input.Request) error {
	conn, ok := c.NetConn().(*tls.Conn)
	if !ok || len(p.Seed) != ed25519.SeedSize {
		return input.ErrProtocol
	}
	state := conn.ConnectionState()
	return req.Sign(&state, ed25519.NewKeyFromSeed(p.Seed))
}

func (p *InputPair) probe(ctx context.Context, address string) (Endpoint, error) {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	e, err := Probe(ctx, address)
	if err != nil {
		return Endpoint{}, err
	}
	if e.HostKey != p.HostKey {
		return Endpoint{}, errChangedHost
	}
	return e, nil
}

// LAN announcements are only hints. A moved host must present the original
// key before we make an HTTP request or sign anything for it.
func (p *InputPair) resolve(ctx context.Context) (Endpoint, error) {
	e, err := p.probe(ctx, p.Address)
	if err == nil || ctx.Err() != nil {
		return e, err
	}
	_, port, _ := net.SplitHostPort(p.Address)
	scan, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	found := make(chan discovery.Host, 16)
	go discovery.Browse(scan, found)
	seen := map[string]bool{p.Address: true}
	for len(seen) <= 16 {
		select {
		case <-scan.Done():
			return Endpoint{}, err
		case h := <-found:
			_, candidatePort, _ := net.SplitHostPort(h.Address)
			if candidatePort != port || seen[h.Address] {
				continue
			}
			seen[h.Address] = true
			if next, probeErr := p.probe(scan, h.Address); probeErr == nil {
				return next, nil
			}
		}
	}
	return Endpoint{}, err
}

func newInputPair(e Endpoint, req input.Request) *InputPair {
	seed := make([]byte, ed25519.SeedSize)
	rand.Read(seed)
	return &InputPair{Address: e.Host, HostKey: e.HostKey, Seed: seed, Side: req.Side, SwapCommand: req.SwapCommand}
}
