//go:build darwin && cgo && !gstviewer

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework CoreMedia -framework CoreVideo -framework VideoToolbox -framework CoreFoundation
#include <stdlib.h>
void *newDecoder(int software);
int supportsHEVC(void *);
void selectHEVC(void *,int);
int decodeFrame(void *,void *,int,void **,int *,int *,int *);
void closeDecoder(void *);
void releaseSurface(void *);
*/
import "C"

import (
	"fmt"
	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
	"unsafe"
)

type decoder struct {
	ptr      unsafe.Pointer
	hw, hevc bool
}

func NewDecoder(software bool) (viewer.Decoder, error) {
	var sw C.int
	if software {
		sw = 1
	}
	return &decoder{ptr: C.newDecoder(sw)}, nil
}
func (d *decoder) SupportsHEVC() bool { return C.supportsHEVC(d.ptr) != 0 }
func (d *decoder) SetHEVC(enabled bool) {
	d.hevc = enabled
	var on C.int
	if enabled {
		on = 1
	}
	C.selectHEVC(d.ptr, on)
}
func (d *decoder) Name() string {
	if d.hevc {
		return "HEVC · Hardware"
	}
	if d.hw {
		return "H.264 · Hardware"
	}
	return "H.264 · Software"
}
func (d *decoder) Decode(data []byte) (*viewer.Frame, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var surface unsafe.Pointer
	var width, height, hw C.int
	status := C.decodeFrame(d.ptr, unsafe.Pointer(&data[0]), C.int(len(data)), &surface, &width, &height, &hw)
	if status != 0 {
		return nil, fmt.Errorf("VideoToolbox status %d", status)
	}
	if surface == nil {
		return nil, nil
	}
	d.hw = hw != 0
	return &viewer.Frame{Size: protocol.Mode{Width: int(width), Height: int(height)}, Surface: surface, Release: func() { C.releaseSurface(surface) }}, nil
}
func (d *decoder) Close() { C.closeDecoder(d.ptr); d.ptr = nil }
