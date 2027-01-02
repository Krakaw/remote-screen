package desktop

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsLogin(t *testing.T) {
	// Use a disposable test key, never the user's Run key.
	item := windowsLogin{fmt.Sprintf(`Software\RemoteScreenTest-%d`, time.Now().UnixNano())}
	defer registry.DeleteKey(registry.CURRENT_USER, item.path)
	exe, _ := os.Executable()
	if mode, err := item.read(); err != nil || mode != loginOff {
		t.Fatal("unexpected initial login mode", mode, err)
	}
	for _, mode := range []loginMode{loginOpen, loginMinimized, loginOff} {
		if err := item.set(mode); err != nil {
			t.Fatal(err)
		}
		if m, err := item.read(); err != nil || m != mode {
			t.Fatal("wrong login mode", mode, m, err)
		}
		k, err := registry.OpenKey(registry.CURRENT_USER, item.path, registry.QUERY_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		value, _, err := k.GetStringValue(runName)
		k.Close()
		expected := `"` + exe + `"`
		if mode == loginMinimized {
			expected += " -start-minimized"
		}
		if mode == loginOff {
			if !errors.Is(err, registry.ErrNotExist) {
				t.Fatal("login item not removed", err)
			}
		} else if err != nil || value != expected {
			t.Fatal("unexpected startup command", value, err)
		}
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, item.path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetStringValue(runName, "another program"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []loginMode{loginOpen, loginOff} {
		if !errors.Is(item.set(mode), errLoginOccupied) {
			t.Fatal("changed an unrelated login item")
		}
	}
}
