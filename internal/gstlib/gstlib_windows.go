// Package gstlib loads GStreamer from its Windows installation directory.
package gstlib

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

var bin = sync.OnceValues(func() (string, error) {
	root := os.Getenv("GSTREAMER_1_0_ROOT_MSVC_X86_64")
	dir := filepath.Join(root, "bin")
	if !filepath.IsAbs(root) {
		tool, err := exec.LookPath("gst-launch-1.0.exe")
		if err != nil {
			return "", err
		}
		dir = filepath.Dir(tool)
	}
	// GStreamer loads plugins with a plain LoadLibrary, which finds their
	// dependencies in bin only through PATH. The installer does not add it.
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The shared registry remembers plugins that failed without that PATH
	// and never retries them, so keep a separate one.
	if os.Getenv("GST_REGISTRY") == "" && os.Getenv("GST_REGISTRY_1_0") == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			os.Setenv("GST_REGISTRY", filepath.Join(cache, "Remote Screen", "gstreamer.bin"))
		}
	}
	return dir, nil
})

func Load(name string) (uintptr, error) {
	dir, err := bin()
	if err != nil {
		return 0, err
	}
	lib, err := windows.LoadLibraryEx(filepath.Join(dir, name+"-0.dll"), 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return uintptr(lib), err
}
