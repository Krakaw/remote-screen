package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remote-screen/internal/distribution"
)

func TestDownloadRoutes(t *testing.T) {
	dir := t.TempDir()
	const name = "remote-screen-windows-x64.zip"
	data := []byte("PK\x03\x04example content")
	for _, filename := range []string{name, "privkey.pem", "unlisted.zip"} {
		if err := os.WriteFile(filepath.Join(dir, filename), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(filepath.Join(dir, "privkey.pem"), filepath.Join(dir, "remote-screen-linux-x64.zip"))
	h := newHost(settings{Platform: "darwin"}, pattern)
	h.downloads = folderDownloads(dir)
	for _, handler := range []http.Handler{h.viewer(), h.dashboard("127.0.0.1:9000")} {
		get := func(method, path, partial string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "http://127.0.0.1:9000"+path, nil)
			if partial != "" {
				r.Header.Set("Range", partial)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w
		}
		manifest := get("GET", "/downloads/", "")
		var names map[string]string
		if json.Unmarshal(manifest.Body.Bytes(), &names) != nil || len(names) != 1 || names["windows"] != name {
			t.Fatal("unexpected manifest", manifest.Body.String())
		}
		res := get("GET", "/downloads/"+name, "")
		if res.Code != 200 || !bytes.Equal(data, res.Body.Bytes()) || res.Header().Get("Content-Type") != "application/zip" || res.Header().Get("Content-Disposition") != `attachment; filename="`+name+`"` || res.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("incorrect download", res.Code, res.Header())
		}
		head := get("HEAD", "/downloads/"+name, "")
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
			t.Fatal("invalid HEAD")
		}
		partial := get("GET", "/downloads/"+name, "bytes=2-5")
		if partial.Code != 206 || !bytes.Equal(partial.Body.Bytes(), data[2:6]) {
			t.Fatal("cannot resume")
		}
		for _, path := range []string{"privkey.pem", "unlisted.zip", "remote-screen-linux-x64.zip", "remote-screen-macos.zip", "%2E%2E%2Fprivkey.pem", name + "/other"} {
			if r := get("GET", "/downloads/"+path, ""); r.Code != 404 {
				t.Errorf("%s: got %d", path, r.Code)
			}
		}
		if r := get("POST", "/downloads/"+name, ""); r.Code != 405 {
			t.Fatal("download accepted POST")
		}
	}
}

func TestInstalledHostRedistribution(t *testing.T) {
	stage := t.TempDir()
	parts := distribution.Parts{}
	for _, target := range distribution.Targets {
		for _, name := range target.Files {
			path := filepath.Join(stage, name)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(name), 0644); err != nil {
				t.Fatal(err)
			}
		}
		root := stage
		if target.OS == "darwin" {
			root = filepath.Join(stage, distribution.MacContents)
		}
		b, err := distribution.Core(target, root)
		if err != nil {
			t.Fatal(err)
		}
		parts[target.OS] = b
	}
	archives := map[string][]byte{}
	for _, target := range distribution.Targets {
		b, err := parts.Archive(target, releaseDocs)
		if err != nil {
			t.Fatal(err)
		}
		archives[target.OS] = b
	}
	for _, target := range distribution.Targets {
		dir := t.TempDir()
		b := archives[target.OS]
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range z.File {
			if !filepath.IsLocal(f.Name) {
				t.Fatal("nonlocal path")
			}
			if f.Name == target.Files[0] && f.Mode().Perm()&0111 == 0 {
				t.Fatal("missing execute permission")
			}
			content, err := fs.ReadFile(z, f.Name)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, f.Name)
			if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, content, 0644); err != nil {
				t.Fatal(err)
			}
		}
		if target.OS == "darwin" {
			dir = filepath.Join(dir, distribution.MacContents)
		}
		if err := os.WriteFile(filepath.Join(dir, "local.key"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		c := bundledDownloads(target, dir)
		for osName, want := range archives {
			d, ok := c[osName]
			if !ok {
				t.Fatal("missing build", osName)
			}
			f, err := d.open()
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(f)
			f.Close()
			if err != nil || !bytes.Equal(got, want) || strings.Contains(string(got), "local.key") {
				t.Fatalf("%s changed %s during redistribution", target.OS, osName)
			}
		}
	}
}
