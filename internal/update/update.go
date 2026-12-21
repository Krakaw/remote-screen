// Package update installs stable GitHub releases from the desktop role picker.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"remote-screen/internal/distribution"
)

// Version is set only for tagged packages.
var Version string

type Release struct {
	Tag      string
	target   distribution.Target
	root     string
	digest   string
	original os.FileInfo
}

func get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 5 {
			return errors.New("invalid release redirect")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub: %s", resp.Status)
	}
	return resp.Body, nil
}

func Check(ctx context.Context) (Release, error) {
	if !semver.IsValid(Version) || os.Getenv("REMOTE_SCREEN_NO_UPDATE") != "" {
		return Release{}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return Release{}, err
	}
	for _, t := range distribution.Targets {
		if t.OS != runtime.GOOS {
			continue
		}
		root := filepath.Dir(exe)
		if t.OS == "darwin" {
			root = filepath.Dir(filepath.Dir(filepath.Dir(root)))
		}
		if filepath.Join(root, t.Files[0]) != exe {
			return Release{}, nil
		}
		original, err := os.Lstat(exe)
		if err != nil {
			return Release{}, err
		}
		if !original.Mode().IsRegular() {
			return Release{}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		body, err := get(ctx, "https://api.github.com/repos/Krakaw/remote-screen/releases/latest")
		if err != nil {
			return Release{}, err
		}
		defer body.Close()
		release, err := latest(body, Version, t, root)
		release.original = original
		return release, err
	}
	return Release{}, nil
}

func latest(body io.Reader, current string, t distribution.Target, root string) (Release, error) {
	var meta struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct{ Name, Digest string }
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&meta); err != nil {
		return Release{}, err
	}
	tag := meta.Tag
	if meta.Draft || meta.Prerelease || semver.Canonical(tag) != tag || semver.Prerelease(tag) != "" || semver.Compare(tag, current) <= 0 {
		return Release{}, nil
	}
	for _, asset := range meta.Assets {
		if asset.Name == t.Name {
			digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
			if raw, err := hex.DecodeString(digest); ok && err == nil && len(raw) == sha256.Size {
				return Release{Tag: tag, target: t, root: root, digest: digest}, nil
			}
		}
	}
	return Release{}, errors.New("missing release asset or SHA-256 digest")
}

func (r Release) Install(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	body, err := get(ctx, "https://github.com/Krakaw/remote-screen/releases/download/"+r.Tag+"/"+r.target.Name)
	if err != nil {
		return err
	}
	defer body.Close()
	return r.install(ctx, body)
}
