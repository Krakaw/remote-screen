package desktop

import (
	"errors"
	"os"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runName = "Remote Screen"

type windowsLogin struct{ path string }

func init() { systemLogin = windowsLogin{runKey} }

func loginCommand(mode loginMode) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	command := `"` + exe + `"`
	if mode == loginMinimized {
		command += " " + MinimizedArg
	}
	if len(utf16.Encode([]rune(command))) > 260 {
		return "", errLoginPath
	}
	return command, nil
}

func readRunEntry(k registry.Key) (loginMode, error) {
	value, typ, err := k.GetStringValue(runName)
	if errors.Is(err, registry.ErrNotExist) {
		return loginOff, nil
	}
	if err != nil {
		return loginOff, err
	}
	for _, mode := range []loginMode{loginOpen, loginMinimized} {
		command, err := loginCommand(mode)
		if err == nil && typ == registry.SZ && strings.EqualFold(value, command) {
			return mode, nil
		}
	}
	return loginOff, errLoginOccupied
}

func (item windowsLogin) read() (loginMode, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, item.path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return loginOff, nil
	}
	if err != nil {
		return loginOff, err
	}
	defer k.Close()
	return readRunEntry(k)
}

func (item windowsLogin) set(mode loginMode) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, item.path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	prev, err := readRunEntry(k)
	if err != nil || prev == mode {
		return err
	}
	if mode == loginOff {
		return k.DeleteValue(runName)
	}
	command, err := loginCommand(mode)
	if err != nil {
		return err
	}
	return k.SetStringValue(runName, command)
}
