package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	enumDevices  = user32.NewProc("EnumDisplayDevicesW")
	enumSettings = user32.NewProc("EnumDisplaySettingsW")
	fromRect     = user32.NewProc("MonitorFromRect")
	monitorInfo  = user32.NewProc("GetMonitorInfoW")
	getCursor    = user32.NewProc("GetCursorInfo")
)

func captureChild() bool {
	awareness := user32.NewProc("SetProcessDpiAwarenessContext")
	if awareness.Find() == nil {
		awareness.Call(^uintptr(3))
	}
	return false
}

func openGST(name string) (uintptr, error) {
	root := os.Getenv("GSTREAMER_1_0_ROOT_MSVC_X86_64")
	bin := filepath.Join(root, "bin")
	if !filepath.IsAbs(root) {
		tool, err := exec.LookPath("gst-launch-1.0.exe")
		if err != nil {
			return 0, err
		}
		bin = filepath.Dir(tool)
	}
	file := filepath.Join(bin, name+"-0.dll")
	library, err := windows.LoadLibraryEx(file, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	return uintptr(library), err
}

func platformEncoders() []string {
	return []string{nvenc, "qsvh264enc rate-control=cbr b-frames=0 gop-size=120", "mfh264enc low-latency=true bframes=0 cabac=false gop-size=120"}
}

// DISPLAY_DEVICEW, DEVMODEW and MONITORINFOEXW. Resolve the driver and
// monitor together so a disconnected display can never become monitor 0.
type device struct {
	Size        uint32
	Name        [32]uint16
	Description [128]uint16
	Flags       uint32
	ID, Key     [128]uint16
}
type deviceMode struct {
	Name                      [32]uint16
	Spec, Driver, Size, Extra uint16
	Fields                    uint32
	X, Y                      int32
	Rest                      [88]byte
	Width, Height             int32
	Tail                      [40]byte
}
type monitor struct {
	Size         uint32
	Bounds, Work windows.Rect
	Flags        uint32
	Name         [32]uint16
}
type cursorInfo struct {
	Size, Flags uint32
	Cursor      uintptr
	X, Y        int32
}
type target struct {
	handle uintptr
	name   [32]uint16
	bounds windows.Rect
}

func (t target) valid() bool {
	var info monitor
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := monitorInfo.Call(t.handle, uintptr(unsafe.Pointer(&info)))
	return ok != 0 && info.Flags&1 == 0 && info.Bounds == t.bounds && windows.UTF16ToString(info.Name[:]) == windows.UTF16ToString(t.name[:])
}

func virtualMonitor(slot int) (target, error) {
	var d, child device
	d.Size = uint32(unsafe.Sizeof(d))
	child.Size = d.Size
	for i := uintptr(0); ; i++ {
		ok, _, _ := enumDevices.Call(0, i, uintptr(unsafe.Pointer(&d)), 0)
		if ok == 0 {
			break
		}
		if d.Flags&13 != 1 {
			continue
		}
		if !strings.EqualFold(windows.UTF16ToString(d.Description[:]), "Virtual Display Driver") &&
			!strings.Contains(strings.ToLower(windows.UTF16ToString(d.ID[:])), "mttvdd") {
			continue
		}
		active := 0
		for j := uintptr(0); ; j++ {
			ok, _, _ = enumDevices.Call(uintptr(unsafe.Pointer(&d.Name[0])), j, uintptr(unsafe.Pointer(&child)), 0)
			if ok == 0 {
				break
			}
			if child.Flags&1 != 0 {
				active++
			}
		}
		if active != 1 {
			continue
		}
		slot--
		if slot != 0 {
			continue
		}
		var dm deviceMode
		dm.Size = uint16(unsafe.Sizeof(dm))
		ok, _, _ = enumSettings.Call(uintptr(unsafe.Pointer(&d.Name[0])), 0xffffffff, uintptr(unsafe.Pointer(&dm)))
		if ok == 0 || dm.Width <= 0 || dm.Height <= 0 || int64(dm.Width)*int64(dm.Height) > 16777216 {
			break
		}
		rect := windows.Rect{Left: dm.X, Top: dm.Y, Right: dm.X + dm.Width, Bottom: dm.Y + dm.Height}
		handle, _, _ := fromRect.Call(uintptr(unsafe.Pointer(&rect)), 0)
		t := target{handle, d.Name, rect}
		if handle != 0 && t.valid() {
			return t, nil
		}
		break
	}
	return target{}, errors.New("No matching secondary display. Add an extended MttVDD monitor for each viewer.")
}

func (t target) pointer(ctx context.Context, out *streamOutput) {
	ticker := time.NewTicker(time.Second / 120)
	defer ticker.Stop()
	lastX, lastY := -2, -2
	var sent time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			var c cursorInfo
			c.Size = uint32(unsafe.Sizeof(c))
			visible, _, _ := getCursor.Call(uintptr(unsafe.Pointer(&c)))
			x, y := -1, -1
			r := t.bounds
			if visible != 0 && c.Flags == 1 && c.X >= r.Left && c.X < r.Right && c.Y >= r.Top && c.Y < r.Bottom {
				x, y = int(c.X-r.Left), int(c.Y-r.Top)
			}
			if x != lastX || y != lastY || now.Sub(sent) >= 200*time.Millisecond {
				out.cursor(x, y)
				lastX, lastY, sent = x, y, now
			}
		}
	}
}
func capture(ctx context.Context, slot int, m mode, out *streamOutput) error {
	t, err := virtualMonitor(slot)
	if err != nil {
		return err
	}
	m = mode{Width: int(t.bounds.Right - t.bounds.Left), Height: int(t.bounds.Bottom - t.bounds.Top)}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go t.pointer(ctx, out)
	source := fmt.Sprintf("d3d11screencapturesrc capture-api=wgc monitor-handle=%d show-cursor=false ! video/x-raw,width=%d,height=%d,framerate=60/1", t.handle, m.Width, m.Height)
	return gstStream(ctx, m, out, gstSource{pipeline: source, encoders: platformEncoders(), validate: t.valid})
}
