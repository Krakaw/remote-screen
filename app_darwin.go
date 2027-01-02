package main

/*
#cgo LDFLAGS: -framework AppKit -framework WebKit -framework ServiceManagement
void showSettings(void);
#include <stdlib.h>

int isAppBundle(void);
void startupAlert(const char *message);
void runApp(uintptr_t handle, const char *dashboard, int show);
void stopApp(void);
void attachHostMenu(uintptr_t handle, const char *dashboard);
void showHostDashboard(void);
void detachHostMenu(void);
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"

	"remote-screen/internal/desktop"
	"remote-screen/internal/identity"
)

var bundledApp = C.isAppBundle() != 0

func init() {
	if bundledApp {
		desktop.ShowSettings = func() { C.showSettings() }
	}
}

func showStartupError(err error) {
	if bundledApp {
		message := C.CString(err.Error())
		defer C.free(unsafe.Pointer(message))
		C.startupAlert(message)
	}
}

// With the role picker, the native desktop already pumps AppKit events.
type menuHost struct {
	*runningHost
	handle cgo.Handle
}

func desktopHost(h *runningHost) desktop.Host {
	if !bundledApp {
		return h
	}
	url := C.CString(h.dashboardURL)
	defer C.free(unsafe.Pointer(url))
	handle := cgo.NewHandle(h.host)
	C.attachHostMenu(C.uintptr_t(handle), url)
	return menuHost{h, handle}
}

func (menuHost) OpenDashboard() error {
	C.showHostDashboard()
	return nil
}

func (h menuHost) CloseUI() {
	C.detachHostMenu()
	h.handle.Delete()
}

// An explicit host launch has no desktop window and owns the event loop.
func runUI(ctx context.Context, h *runningHost, show bool) error {
	if !bundledApp {
		return runConsole(ctx, h, show)
	}
	handle := cgo.NewHandle(h.host)
	defer handle.Delete()
	url := C.CString(h.dashboardURL)
	defer C.free(unsafe.Pointer(url))
	var open C.int
	if show {
		open = 1
	}
	done := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		defer close(result)
		select {
		case <-ctx.Done():
		case err := <-h.Errors():
			result <- err
		case <-done:
			return
		}
		C.stopApp()
	}()
	C.runApp(C.uintptr_t(handle), url, open)
	close(done)
	return <-result
}

//export computerName
func computerName() *C.char { return C.CString(identity.Name()) }

//export setComputerName
func setComputerName(name *C.char) C.int {
	if identity.Set(C.GoString(name)) != nil {
		return 0
	}
	return 1
}

//export hostDisplayCount
func hostDisplayCount(handle C.uintptr_t) C.int {
	return C.int(len(cgo.Handle(handle).Value().(*host).status().Displays))
}

//export hostPairingCode
func hostPairingCode(handle C.uintptr_t) *C.char {
	return C.CString(cgo.Handle(handle).Value().(*host).status().Code)
}

//export hostInputState
func hostInputState(handle C.uintptr_t) C.int {
	h := cgo.Handle(handle).Value().(*host)
	h.mu.Lock()
	defer h.mu.Unlock()
	// A request needs an answer. Otherwise show the PC furthest along.
	state := 0
	for _, s := range h.sharing {
		switch {
		case s.Pending:
			return 1
		case s.Remote:
			state = 4
		case s.Ready:
			state = max(state, 3)
		default:
			state = max(state, 2)
		}
	}
	if state == 0 && len(h.inputPeers) > 0 {
		state = 5
	}
	return C.int(state)
}
