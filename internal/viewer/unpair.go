package viewer

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"remote-screen/internal/input"
	"remote-screen/internal/privatefile"
)

// An offline unpair destroys the viewer's private key immediately. The
// outstanding notice can only revoke this specific public key on the Mac.
type unpairNotice struct {
	Address, HostKey string
	Request          input.Request
}

func (n unpairNotice) path() (string, error) {
	return privatefile.Path("Remote Screen Viewer", filepath.Join("unpair", hex.EncodeToString(n.Request.PublicKey)+".json"))
}

func (p *InputPair) Unpair(ctx context.Context) error {
	if len(p.Seed) != ed25519.SeedSize {
		return errSavedPair
	}
	n := unpairNotice{p.Address, p.HostKey, input.Request{Action: input.Unpair, Side: p.Side}}
	if err := n.Request.Sign(nil, ed25519.NewKeyFromSeed(p.Seed)); err != nil {
		return err
	}
	if err := p.remove(); err != nil {
		return err
	}
	path, err := n.path()
	data, _ := json.Marshal(n)
	queued := err == nil && privatefile.Write(path, data) == nil
	if n.send(ctx) {
		if queued {
			os.Remove(path)
		}
	} else if !queued {
		return errors.New("Unpaired locally. Remove the Linux viewer on the Mac too.")
	}
	return nil
}

func (n unpairNotice) send(ctx context.Context) bool {
	if n.Request.Action != input.Unpair || n.Request.Code != "" || !n.Request.Authentic(nil) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	p := InputPair{Address: n.Address, HostKey: n.HostKey}
	e, err := p.resolve(ctx)
	if err != nil {
		return false
	}
	cfg, err := e.tlsConfig(e.Fingerprint)
	if err != nil {
		return false
	}
	c, err := e.socket(ctx, cfg, "/input")
	if err != nil {
		return false
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	c.SetReadLimit(512)
	c.SetWriteDeadline(time.Now().Add(input.Timeout))
	c.SetReadDeadline(time.Now().Add(input.Timeout))
	var msg input.Event
	return c.WriteJSON(n.Request) == nil && c.ReadJSON(&msg) == nil && msg.Type == input.Unpaired
}

// Retry notices only while the viewer app is open. When the queue is
// empty the worker waits without any timers or network activity.
func DeliverUnpairs(ctx context.Context, wake <-chan struct{}) {
	dir, err := privatefile.Path("Remote Screen Viewer", "unpair")
	if err != nil {
		return
	}
	for ctx.Err() == nil {
		var retry <-chan time.Time
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			path := filepath.Join(dir, entry.Name())
			data, err := privatefile.Read(path)
			var n unpairNotice
			if err != nil || json.Unmarshal(data, &n) != nil {
				continue
			}
			if expected, err := n.path(); err != nil || expected != path {
				continue
			}
			if n.send(ctx) {
				os.Remove(path)
			} else {
				retry = time.After(30 * time.Second)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-retry:
		}
	}
}
