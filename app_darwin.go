package main

/*
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdlib.h>

int isAppBundle(void);
void startupAlert(const char *message);
void runApp(uintptr_t handle, const char *dashboard, int show);
void stopApp(void);
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"
)

var bundledApp = C.isAppBundle() != 0

func showStartupError(err error) {
	if bundledApp {
		message := C.CString(err.Error())
		defer C.free(unsafe.Pointer(message))
		C.startupAlert(message)
	}
}

func runUI(ctx context.Context, h *host, dashboard string, show bool) {
	if !bundledApp {
		runConsole(ctx, dashboard, show)
		return
	}
	handle := cgo.NewHandle(h)
	defer handle.Delete()
	url := C.CString(dashboard)
	defer C.free(unsafe.Pointer(url))
	var open C.int
	if show {
		open = 1
	}
	cancel := context.AfterFunc(ctx, func() { C.stopApp() })
	defer cancel()
	C.runApp(C.uintptr_t(handle), url, open)
}

//export hostDisplayCount
func hostDisplayCount(handle C.uintptr_t) C.int {
	return C.int(len(cgo.Handle(handle).Value().(*host).status().Displays))
}

//export hostPairingCode
func hostPairingCode(handle C.uintptr_t) *C.char {
	return C.CString(cgo.Handle(handle).Value().(*host).status().Code)
}
