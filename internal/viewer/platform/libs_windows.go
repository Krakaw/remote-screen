package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"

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
	// Before Windows 11 24H2 the manifest cannot prevent a terminal from
	// opening with the app. Close it if no shell or other program shares it.
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	var pids [2]uint32
	if n, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids)), 2); n == 1 {
		kernel32.NewProc("FreeConsole").Call()
	}
	lib, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return uintptr(lib), err
}
