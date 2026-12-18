package platform

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func loadLib(name string) (uintptr, error) {
	var path string
	if name == "SDL2-2.0" {
		exe, err := os.Executable()
		if err != nil {
			return 0, err
		}
		path = filepath.Join(filepath.Dir(exe), "SDL2.dll")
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
	} else {
		root := os.Getenv("GSTREAMER_1_0_ROOT_MSVC_X86_64")
		bin := filepath.Join(root, "bin")
		if !filepath.IsAbs(root) {
			tool, err := exec.LookPath("gst-launch-1.0.exe")
			if err != nil {
				return 0, err
			}
			bin = filepath.Dir(tool)
		}
		path = filepath.Join(bin, name+"-0.dll")
	}
	lib, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return uintptr(lib), err
}
