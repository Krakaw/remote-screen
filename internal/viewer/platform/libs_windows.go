package platform

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
	"remote-screen/internal/gstlib"
)

func loadLib(name string) (uintptr, error) {
	if name != "SDL2-2.0" {
		return gstlib.Load(name)
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	path := filepath.Join(filepath.Dir(exe), "SDL2.dll")
	if _, err := os.Stat(path); err != nil {
		path, err = exec.LookPath("SDL2.dll")
		if err != nil {
			return 0, err
		}
	}
	set := windows.NewLazySystemDLL("user32.dll").NewProc("SetProcessDpiAwarenessContext")
	if set.Find() == nil {
		set.Call(^uintptr(3))
	}
	lib, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return uintptr(lib), err
}
