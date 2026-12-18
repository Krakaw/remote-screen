//go:build linux || (darwin && (gstviewer || sdlviewer))

package platform

import (
	"github.com/ebitengine/purego"
	"runtime"
)

func loadLib(name string) (uintptr, error) {
	path := "lib" + name + ".so.0"
	if runtime.GOOS == "darwin" {
		path = "/Library/Frameworks/GStreamer.framework/Libraries/lib" + name + ".0.dylib"
		if name == "SDL2-2.0" {
			path = "/opt/homebrew/lib/libSDL2.dylib"
			if runtime.GOARCH == "amd64" {
				path = "/usr/local/lib/libSDL2.dylib"
			}
		}
	}
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}
