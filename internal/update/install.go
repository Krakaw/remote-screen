package update

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"remote-screen/internal/distribution"
)

func (r Release) install(ctx context.Context, body io.Reader) error {
	stage, err := os.MkdirTemp(r.root, ".remote-screen-update-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(stage)
		}
	}()
	f, err := os.Create(filepath.Join(stage, "release.zip"))
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	const limit = 256 << 20
	size, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if size > limit || hex.EncodeToString(hash.Sum(nil)) != r.digest {
		return errors.New("release checksum mismatch")
	}
	z, err := zip.NewReader(f, size)
	if err != nil {
		return err
	}
	files := []string{}
	for _, other := range distribution.Targets {
		if other.OS != r.target.OS {
			files = append(files, r.target.Assets()+other.Part())
		}
	}
	// Replace the executable last on portable installs. Leave neighboring
	// documents and any user files alone.
	files = append(files, r.target.Files...)
	for _, name := range files {
		if err := extract(z, stage, name, name == r.target.Files[0]); err != nil {
			return err
		}
	}
	// Only one process may commit. A second window might have checked
	// before the first one finished replacing the executable.
	lock := filepath.Join(r.root, ".remote-screen-update.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return err
	}
	defer os.Remove(lock)
	current, err := os.Lstat(filepath.Join(r.root, r.target.Files[0]))
	if err != nil {
		return err
	}
	if !os.SameFile(current, r.original) {
		return errors.New("installation changed since update check")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.target.OS == "darwin" {
		name := strings.TrimSuffix(distribution.MacContents, "/Contents/")
		return swapBundle(filepath.Join(r.root, name), filepath.Join(stage, name))
	}
	cleanup, err = replace(r.root, stage, files)
	return err
}

func extract(z *zip.Reader, stage, name string, executable bool) error {
	for _, entry := range z.File {
		if entry.Name != name {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > 128<<20 {
			break
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		defer src.Close()
		path := filepath.Join(stage, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if executable {
			mode = 0755
		}
		dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, src)
		return errors.Join(err, dst.Close())
	}
	return fmt.Errorf("invalid or missing %s", name)
}

// Keep the backups if even one rollback fails.
func replace(root, stage string, files []string) (cleanup bool, err error) {
	info, err := os.Lstat(filepath.Join(root, "Downloads"))
	if err != nil || !info.IsDir() {
		return true, errors.New("expected a local Downloads directory")
	}
	var moved []string
	defer func() {
		if err == nil {
			return
		}
		for i := len(moved) - 1; i >= 0; i-- {
			name := moved[i]
			dst := filepath.Join(root, name)
			backup := filepath.Join(stage, "old-"+filepath.Base(name))
			if restore := os.Rename(backup, dst); restore != nil {
				cleanup = false
				err = errors.Join(err, restore)
			}
		}
	}()
	for _, name := range files {
		dst := filepath.Join(root, name)
		info, err := os.Lstat(dst)
		if err != nil || !info.Mode().IsRegular() {
			return true, fmt.Errorf("expected installed file %s", name)
		}
		if err := os.Rename(dst, filepath.Join(stage, "old-"+filepath.Base(name))); err != nil {
			return true, err
		}
		moved = append(moved, name)
		if err := os.Rename(filepath.Join(stage, name), dst); err != nil {
			return true, err
		}
	}
	return true, nil
}
