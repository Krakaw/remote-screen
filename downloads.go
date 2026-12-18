package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"remote-screen/internal/distribution"
)

//go:embed README.md VIEWER.md THIRD_PARTY_NOTICES.txt
var releaseDocs embed.FS

type download struct {
	name string
	open func() (io.ReadSeekCloser, error)
}

type catalog map[string]download

func localDownloads() catalog {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	dir := filepath.Dir(exe)
	for _, t := range distribution.Targets {
		if t.OS != runtime.GOOS {
			continue
		}
		root := dir
		if t.OS == "darwin" {
			if filepath.Base(dir) != "MacOS" {
				break
			}
			root = filepath.Dir(dir)
		}
		if filepath.Base(exe) != filepath.Base(t.Files[0]) {
			break
		}
		return bundledDownloads(t, root)
	}
	// Standalone command line builds use the archives beside the binary
	// (dist) or in its dist subdirectory (local source builds).
	if builds := folderDownloads(dir); len(builds) > 0 {
		return builds
	}
	if builds := folderDownloads(filepath.Join(dir, "dist")); len(builds) > 0 {
		return builds
	}
	// go run builds in a temporary folder. Only use the checkout's dist
	// directory when running directly from that checkout.
	_, file, _, ok := runtime.Caller(0)
	if cwd, err := os.Getwd(); ok && err == nil && filepath.Dir(file) == cwd {
		return folderDownloads(filepath.Join(cwd, "dist"))
	}
	return nil
}

func folderDownloads(dir string) catalog {
	c := catalog{}
	for _, t := range distribution.Targets {
		f, err := distribution.OpenFile(dir, t.Name)
		if err != nil {
			continue
		}
		f.Close()
		c[t.OS] = download{t.Name, func() (io.ReadSeekCloser, error) {
			return distribution.OpenFile(dir, t.Name)
		}}
	}
	return c
}

type archiveReader struct{ *bytes.Reader }

func (archiveReader) Close() error { return nil }

func bundledDownloads(local distribution.Target, root string) catalog {
	// Defer compression until someone actually downloads the application.
	// The dashboard and LAN site share the same immutable package data.
	for _, t := range distribution.Targets {
		if t.OS == local.OS {
			continue
		}
		f, err := distribution.OpenFile(root, strings.TrimPrefix(local.Assets(), distribution.MacContents)+t.Part())
		if err != nil {
			return folderDownloads(root)
		}
		f.Close()
	}
	// Retain at most one assembled ZIP. Active transfers keep their own
	// reader, so changing the selection cannot interrupt a download.
	var mu sync.Mutex
	var parts distribution.Parts
	var cachedName string
	var cached []byte
	c := catalog{}
	for _, t := range distribution.Targets {
		c[t.OS] = download{t.Name, func() (io.ReadSeekCloser, error) {
			mu.Lock()
			defer mu.Unlock()
			if parts == nil {
				data, err := distribution.Load(local, root)
				if err != nil {
					return nil, err
				}
				parts = data
			}
			if cachedName != t.Name {
				data, err := parts.Archive(t, releaseDocs)
				if err != nil {
					return nil, err
				}
				cachedName, cached = t.Name, data
			}
			return archiveReader{bytes.NewReader(cached)}, nil
		}}
	}
	return c
}

func (c catalog) register(m *http.ServeMux) {
	names := map[string]string{}
	// Only register the known archives. No filesystem path comes from a request.
	for osName, d := range c {
		names[osName] = d.name
		m.HandleFunc("GET /downloads/"+d.name, func(w http.ResponseWriter, r *http.Request) {
			f, err := d.open()
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="`+d.name+`"`)
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			http.ServeContent(w, r, d.name, time.Time{}, f)
		})
	}
	m.HandleFunc("GET /downloads/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(names)
	})
}
