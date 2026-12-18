//go:build linux || (darwin && gsttest)

package main

import (
	"github.com/ebitengine/purego"
	"runtime"
)

func openGST(name string) (uintptr, error) {
	file := "lib" + name + ".so.0"
	if runtime.GOOS == "darwin" {
		file = "/Library/Frameworks/GStreamer.framework/Libraries/lib" + name + ".0.dylib"
	}
	return purego.Dlopen(file, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}
func platformEncoders() []string {
	return []string{nvenc, "vah264enc rate-control=cbr b-frames=0 key-int-max=120"}
}
