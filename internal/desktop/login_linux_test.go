package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXDGLogin(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	path := filepath.Join(root, "autostart", "com.krakaw.RemoteScreen.desktop")
	item := xdgLogin{}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if mode, err := item.read(); err != nil || mode != loginOff {
		t.Fatal("unexpected initial mode", mode, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading the setting created a login entry")
	}
	for _, mode := range []loginMode{loginOpen, loginMinimized, loginOpen} {
		if err := item.set(mode); err != nil {
			t.Fatal(err)
		}
		if got, err := item.read(); err != nil || got != mode {
			t.Fatal("unexpected saved mode", got, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := `Exec="` + exe + `"`
		if mode == loginMinimized {
			want += " -start-minimized"
		}
		if !strings.Contains(string(data), "\n"+want+"\n") || strings.Contains(string(data), "-test.") {
			t.Fatal("expected just the app path and optional minimized flag")
		}
	}
	entry, _ := desktopEntry(exe, loginMinimized)
	for _, disabled := range []string{"Hidden=true", "X-GNOME-Autostart-enabled=false"} {
		if err := os.WriteFile(path, []byte(entry+disabled+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if mode, err := item.read(); err != nil || mode != loginOff {
			t.Fatal("ignored desktop override", disabled, mode, err)
		}
		if err := item.set(loginOpen); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := desktopEntry("/opt/old/Remote Screen", loginOpen)
	if err := os.WriteFile(path, []byte(other), 0600); err != nil {
		t.Fatal(err)
	}
	if mode, err := item.read(); !errors.Is(err, errLoginMoved) || mode != loginOpen {
		t.Fatal("lost track of an old installation")
	}
	if err := item.set(loginOff); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed to remove login item")
	}
}

func TestXDGLoginPreservesUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path, err := loginPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const unrelated = "[Desktop Entry]\nName=Unrelated\nExec=/bin/true\n"
	item := xdgLogin{}
	for _, link := range []bool{false, true} {
		if link {
			if err := os.Rename(path, path+".other"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".other", path); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte(unrelated), 0600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []loginMode{loginOpen, loginOff} {
			if !errors.Is(item.set(mode), errLoginOccupied) {
				t.Fatal("accepted an unrelated startup item")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != unrelated {
				t.Fatal("changed an unrelated file", err)
			}
		}
	}
}

func TestXDGLoginQuoting(t *testing.T) {
	for _, invalid := range []string{"./relative", "/tmp/one\nExec=two", "/tmp/name=exe", "/tmp/path\x00"} {
		if _, err := desktopEntry(invalid, loginOpen); !errors.Is(err, errLoginPath) {
			t.Fatal("accepted invalid path")
		}
	}
	for _, tc := range []struct{ path, want string }{
		{`/opt/Remote Screen/application`, `"/opt/Remote Screen/application"`},
		{`/opt/with $dollar/"quote"\app`, `"/opt/with \\$dollar/\\"quote\\"\\\\app"`},
		{`/opt/50%/application`, `/usr/bin/env "/opt/50%%/application"`},
	} {
		got, err := desktopCommand(tc.path, loginOpen)
		if err != nil || got != tc.want {
			t.Errorf("got %q, want %q (%v)", got, tc.want, err)
		}
	}
}
