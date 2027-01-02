// Package privatefile stores small, per-user application credentials.
package privatefile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

const limit = 8192

func Path(app, name string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, app, name), nil
}

func Read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected a private regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("credential file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, errors.New("oversized credential file")
	}
	return data, err
}

// Write atomically replaces a file. Create refuses to replace an existing
// identity, even when two processes start for the first time together.
func Write(path string, data []byte) error  { return save(path, data, os.Rename) }
func Create(path string, data []byte) error { return save(path, data, os.Link) }

func save(path string, data []byte, commit func(string, string) error) error {
	if len(data) > limit {
		return errors.New("oversized credential file")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pairing-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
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
	return commit(f.Name(), path)
}
