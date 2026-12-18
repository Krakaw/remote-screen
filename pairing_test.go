package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"remote-screen/internal/viewer"
)

func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
}

func rotateFromDashboard(h *host) int {
	const addr = "127.0.0.1:12345"
	req := httptest.NewRequest("POST", "http://"+addr+"/control", strings.NewReader(`{"Action":"rotate"}`))
	req.Header.Set("Origin", "http://"+addr)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.dashboard(addr).ServeHTTP(w, req)
	return w.Code
}

func TestPersistPairingCode(t *testing.T) {
	isolateConfig(t)
	launch := func(opts hostOptions) *host {
		t.Helper()
		h := newHost(settings{}, pattern)
		if err := h.loadPairingCode(opts); err != nil {
			t.Fatal(err)
		}
		return h
	}
	opts := hostOptions{}
	first := launch(opts)
	if !viewer.ValidCode(first.code) || launch(opts).code != first.code {
		t.Fatal("initial code not persisted")
	}
	info, err := os.Stat(first.codePath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("pairing code is not private")
	}
	for _, other := range []hostOptions{{plain: true}, {demo: true}, {demo: true, plain: true}} {
		if launch(other).codePath == first.codePath {
			t.Fatal("test or HTTP host shared the desktop HTTPS credential")
		}
	}
	if err := os.WriteFile(first.codePath, []byte("00001234"), 0600); err != nil {
		t.Fatal(err)
	}
	h := launch(opts)
	old := h.code
	if old != "00001234" {
		t.Fatal("lost leading zeros")
	}
	if rotateFromDashboard(h) != http.StatusNoContent || h.code == old {
		t.Fatal("could not rotate")
	}
	next := launch(opts)
	if next.code != h.code {
		t.Fatal("rotation did not survive restart")
	}
	if _, err := next.join(request{Code: old, Mode: modes[0]}, "", nil); err != errInvalidCode {
		t.Fatal("accepted revoked code after restart")
	}

	// A non-directory in the path fails even when tests run as root.
	next.codePath = filepath.Join(h.codePath, "unwritable")
	if rotateFromDashboard(next) != http.StatusInternalServerError || next.code != h.code || launch(opts).code != h.code {
		t.Fatal("failed rotation changed the live or saved code")
	}
	if err := os.WriteFile(h.codePath, []byte("bad-code"), 0600); err != nil {
		t.Fatal(err)
	}
	repaired := launch(opts)
	if !viewer.ValidCode(repaired.code) || launch(opts).code != repaired.code {
		t.Fatal("invalid code not repaired")
	}
}
