package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"remote-screen/internal/distribution"
)

func TestLatest(t *testing.T) {
	target := distribution.Targets[1]
	for _, tag := range []string{"v1.10.0", "v1.9.0", "v1.8.1", "v2.0.0-rc.1", "v3.0", "invalid"} {
		body := fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"digest":"sha256:%064d"}]}`, tag, target.Name, 1)
		r, err := latest(strings.NewReader(body), "v1.9.0", target, "")
		if err != nil || (r.Tag != "") != (tag == "v1.10.0") {
			t.Errorf("%s: got %q, %v", tag, r.Tag, err)
		}
	}
	for _, digest := range []string{"", "sha256:123", "sha256:" + strings.Repeat("z", 64)} {
		body := fmt.Sprintf(`{"tag_name":"v2.0.0","assets":[{"name":%q,"digest":%q}]}`, target.Name, digest)
		if _, err := latest(strings.NewReader(body), "v1.9.0", target, ""); err == nil {
			t.Error("accepted", digest)
		}
	}
}

func TestInstall(t *testing.T) {
	for _, target := range distribution.Targets {
		if target.OS == "darwin" && runtime.GOOS != "darwin" {
			continue
		}
		t.Run(target.OS, func(t *testing.T) {
			root := t.TempDir()
			files := append([]string{}, target.Files...)
			for _, other := range distribution.Targets {
				if target.OS != other.OS {
					files = append(files, target.Assets()+other.Part())
				}
			}
			var data bytes.Buffer
			z := zip.NewWriter(&data)
			for _, name := range files {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
					t.Fatal(err)
				}
				w, err := z.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write([]byte("new")); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(filepath.Join(root, target.Files[0]))
			if err != nil {
				t.Fatal(err)
			}
			r := Release{"v2.0.0", target, root, fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), original}
			check := func(want string) {
				for _, name := range files {
					b, err := os.ReadFile(filepath.Join(root, name))
					if err != nil || string(b) != want {
						t.Fatalf("%s: %q %v", name, b, err)
					}
				}
			}
			if err := r.install(t.Context(), strings.NewReader("bad")); err == nil {
				t.Fatal("accepted bad checksum")
			}
			check("old")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := r.install(ctx, bytes.NewReader(data.Bytes())); err == nil {
				t.Fatal("ignored cancellation")
			}
			check("old")
			if err := r.install(t.Context(), bytes.NewReader(data.Bytes())); err != nil {
				t.Fatal(err)
			}
			check("new")
			if err := r.install(t.Context(), bytes.NewReader(data.Bytes())); err == nil {
				t.Fatal("installed over a changed executable")
			}
		})
	}
}

func TestRollback(t *testing.T) {
	root, stage := t.TempDir(), t.TempDir()
	for _, dir := range []string{root, stage} {
		if err := os.Mkdir(filepath.Join(dir, "Downloads"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Downloads/a"), []byte(dir), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if cleanup, err := replace(root, stage, []string{"Downloads/a", "missing"}); !cleanup || err == nil {
		t.Fatal(cleanup, err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "Downloads/a")); err != nil || string(b) != root {
		t.Fatal(string(b), err)
	}
}
