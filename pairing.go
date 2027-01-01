package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"

	"remote-screen/internal/viewer"
)

func freshCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%08d", n)
}

// Keep test and plaintext sessions from disclosing a real desktop's HTTPS code.
func (h *host) loadPairingCode(opts hostOptions) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	name := "pairing-code"
	if opts.demo {
		name += "-demo"
	}
	if opts.plain {
		name += "-http"
	}
	h.codePath = filepath.Join(dir, "Remote Screen", name)
	info, err := os.Lstat(h.codePath)
	if errors.Is(err, os.ErrNotExist) {
		return saveCode(h.codePath, h.code)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file at %s", h.codePath)
	}
	if info.Size() == 8 {
		data, err := os.ReadFile(h.codePath)
		if err != nil {
			return err
		}
		if viewer.ValidCode(string(data)) {
			h.code = string(data)
			return nil
		}
	}
	// Replace a malformed file with the fresh code from newHost.
	return saveCode(h.codePath, h.code)
}

// Write privately and replace only after a complete write. A failed rotation
// must leave both the live host and the next launch on the previous code.
func saveCode(path, code string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pairing-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(code)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// Called with h.mu held. In-memory hosts used by tests have no codePath.
func (h *host) rotate() error {
	code := freshCode()
	for code == h.code {
		code = freshCode()
	}
	if h.codePath != "" {
		if err := saveCode(h.codePath, code); err != nil {
			return err
		}
	}
	h.code = code
	if h.sharing != nil {
		h.sharing.stop()
	}
	h.failures = 0
	return nil
}
