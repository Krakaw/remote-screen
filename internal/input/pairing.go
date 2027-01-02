package input

import (
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"

	"remote-screen/internal/identity"
	"remote-screen/internal/privatefile"
)

const (
	Pair     = "pair"
	Resume   = "resume"
	Unpair   = "unpair"
	Saved    = "saved"
	Paired   = "paired"
	Unpaired = "unpaired"
)

// Pair and Resume proofs are valid only for this TLS connection, purpose
// and position. Revocation is deliberately deliverable after a network
// outage and destruction of the viewer key. It can only remove that key,
// which is generated afresh for each approved pairing.
func (r Request) binding(state *tls.ConnectionState) ([]byte, error) {
	if !ValidSide(r.Side) {
		return nil, ErrProtocol
	}
	if r.Action == Unpair {
		return []byte("Remote Screen input v1: revoke this key/" + r.Side), nil
	}
	if state == nil || (r.Action != Pair && r.Action != Resume) {
		return nil, ErrProtocol
	}
	return state.ExportKeyingMaterial("EXPORTER-Remote-Screen-Input-v1", []byte(r.Action+"/"+r.Side), 32)
}

func (r *Request) Sign(state *tls.ConnectionState, key ed25519.PrivateKey) error {
	if len(key) != ed25519.PrivateKeySize {
		return ErrProtocol
	}
	data, err := r.binding(state)
	if err != nil {
		return err
	}
	r.PublicKey = key.Public().(ed25519.PublicKey)
	r.Proof = ed25519.Sign(key, data)
	return nil
}

func (r Request) Authentic(state *tls.ConnectionState) bool {
	if len(r.PublicKey) != ed25519.PublicKeySize || len(r.Proof) != ed25519.SignatureSize {
		return false
	}
	data, err := r.binding(state)
	return err == nil && ed25519.Verify(r.PublicKey, data, r.Proof)
}

// HostPair contains only the viewer's public key. The name and address are for display.
type HostPair struct {
	PublicKey []byte
	IP, Side  string
	Name      string `json:",omitempty"`
	Screen    Screen // as last reported
	Place     *Place `json:",omitempty"`
}

func hostPairPath() (string, error) {
	return privatefile.Path("Remote Screen", "input-viewer.json")
}

func LoadHostPairs() ([]HostPair, error) {
	path, err := hostPairPath()
	if err != nil {
		return nil, err
	}
	data, err := privatefile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	invalid := errors.New("invalid saved input viewers")
	var pairs []HostPair
	if json.Unmarshal(data, &pairs) != nil {
		// Versions limited to one viewer saved it as a bare object.
		pairs = make([]HostPair, 1)
		if json.Unmarshal(data, &pairs[0]) != nil {
			return nil, invalid
		}
	}
	for i := range pairs {
		p := &pairs[i]
		if len(p.PublicKey) != ed25519.PublicKeySize || !ValidSide(p.Side) || net.ParseIP(p.IP) == nil {
			return nil, invalid
		}
		p.Name = identity.Valid(p.Name)
		if !p.Screen.Valid() {
			p.Screen = Screen{}
		}
		if p.Place != nil && !p.Place.Valid() {
			p.Place = nil
		}
	}
	return pairs, nil
}

// SaveHostPairs replaces the whole list. Any viewer left out is revoked.
func SaveHostPairs(pairs []HostPair) error {
	path, err := hostPairPath()
	if err != nil {
		return err
	}
	if len(pairs) == 0 {
		if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(pairs)
	if err != nil {
		return err
	}
	return privatefile.Write(path, data)
}
