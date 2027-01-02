package desktop

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"remote-screen/internal/privatefile"
)

const loginMarker = "X-RemoteScreen-Managed=true"

type xdgLogin struct{}

func init() { systemLogin = xdgLogin{} }

func loginPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "com.krakaw.RemoteScreen.desktop"), nil
}

// The desktop entry format has two escaping layers: first quote the Exec
// argument, then escape the resulting backslashes for the key-file reader.
func desktopCommand(executable string, mode loginMode) (string, error) {
	if !filepath.IsAbs(executable) || !utf8.ValidString(executable) || strings.ContainsAny(executable, "\x00\n\r\t=") {
		return "", errLoginPath
	}
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "\x60", "\\\x60", "%", "%%").Replace(executable)
	command := `"` + strings.ReplaceAll(quoted, `\`, `\\`) + `"`
	// Some launchers check argv[0] before expanding %% to %. Use an
	// absolute executable argument in that case, without invoking a shell.
	if strings.Contains(executable, "%") {
		command = "/usr/bin/env " + command
	}
	if mode == loginMinimized {
		command += " " + MinimizedArg
	}
	return command, nil
}

func desktopEntry(executable string, mode loginMode) (string, error) {
	command, err := desktopCommand(executable, mode)
	if err != nil {
		return "", err
	}
	return "[Desktop Entry]\nType=Application\nName=Remote Screen\nComment=Start Remote Screen at login\n" +
		"Exec=" + command + "\nTerminal=false\n" + loginMarker + "\n", nil
}

// XDG startup editors can disable an existing entry without deleting it.
// Never replace or remove an unrelated file at the same path.
func readEntry(path string) (loginMode, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return loginOff, false, nil
	}
	if err != nil {
		return loginOff, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 {
		return loginOff, false, errLoginOccupied
	}
	f, err := os.Open(path)
	if err != nil {
		return loginOff, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return loginOff, false, err
	}
	var desktop, owned, disabled bool
	var command string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			desktop = line == "[Desktop Entry]"
		} else if desktop {
			switch {
			case line == loginMarker:
				owned = true
			case line == "Hidden=true" || line == "X-GNOME-Autostart-enabled=false":
				disabled = true
			case strings.HasPrefix(line, "Exec="):
				command = strings.TrimPrefix(line, "Exec=")
			}
		}
	}
	if !owned || command == "" || len(data) > 16384 {
		return loginOff, false, errLoginOccupied
	}
	if disabled {
		return loginOff, true, nil
	}
	mode := loginOpen
	if strings.HasSuffix(command, " "+MinimizedArg) {
		mode = loginMinimized
	}
	exe, err := os.Executable()
	expected, formatErr := desktopCommand(exe, mode)
	if err != nil || formatErr != nil || command != expected {
		return mode, true, errLoginMoved
	}
	return mode, true, nil
}

func (xdgLogin) read() (loginMode, error) {
	path, err := loginPath()
	if err != nil {
		return loginOff, err
	}
	mode, _, err := readEntry(path)
	return mode, err
}

func (xdgLogin) set(mode loginMode) error {
	path, err := loginPath()
	if err != nil {
		return err
	}
	_, exists, err := readEntry(path)
	if err != nil && !errors.Is(err, errLoginMoved) {
		return err
	}
	if mode == loginOff {
		if !exists {
			return nil
		}
		return os.Remove(path)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	entry, err := desktopEntry(exe, mode)
	if err != nil {
		return err
	}
	if !exists {
		return privatefile.Create(path, []byte(entry))
	}
	return privatefile.Write(path, []byte(entry))
}
