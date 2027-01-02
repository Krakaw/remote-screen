//go:build windows || linux || (darwin && sdlviewer)

package platform

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"remote-screen/internal/protocol"
)

// SDL2 ABI for the supported little-endian desktop targets.
const (
	iyuv   = 0x56555949
	rgba32 = 0x16762004
)

type sdlRect struct{ X, Y, W, H int32 }

func rect(r image.Rectangle) *sdlRect {
	return &sdlRect{int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy())}
}

type sdlDisplay struct {
	Format                 uint32
	Width, Height, Refresh int32
	Driver                 uintptr
}
type sdlAPI struct {
	videoDriver                                      func() string
	loadObject                                       func(string) uintptr
	unloadObject                                     func(uintptr)
	displayIndex                                     func(uintptr) int32
	displayMode                                      func(int32, *sdlDisplay) int32
	ready, quit, startText, stopText                 func()
	init                                             func(uint32) int32
	hint                                             func(string, string) int32
	errorText                                        func() string
	create                                           func(string, int32, int32, int32, int32, uint32) uintptr
	renderer                                         func(uintptr, int32, uint32) uintptr
	minimum                                          func(uintptr, int32, int32)
	minimize                                         func(uintptr)
	output                                           func(uintptr, *int32, *int32) int32
	size                                             func(uintptr, *int32, *int32)
	screen                                           func(uintptr, uint32) int32
	cursor                                           func(int32) int32
	poll                                             func(*[64]byte) int32
	clipboard                                        func() *byte
	free                                             func(*byte)
	texture                                          func(uintptr, uint32, int32, int32, int32) uintptr
	blend                                            func(uintptr, int32) int32
	upload                                           func(uintptr, *sdlRect, []byte, int32) int32
	uploadYUV                                        func(uintptr, *sdlRect, []byte, int32, []byte, int32, []byte, int32) int32
	yuvMode                                          func(int32)
	clear                                            func(uintptr) int32
	copy                                             func(uintptr, uintptr, *sdlRect, *sdlRect) int32
	present, dispose, destroyWindow, destroyRenderer func(uintptr)
}

func loadSDL() (api *sdlAPI, err error) {
	defer func() {
		if recover() != nil {
			api = nil
			err = errors.New("Incompatible SDL2 runtime")
		}
	}()
	lib, e := loadLib("SDL2-2.0")
	if e != nil {
		return nil, errors.New("Install the 64-bit SDL2 runtime for the viewer window")
	}
	a := &sdlAPI{}
	for name, ptr := range map[string]any{
		"GetCurrentVideoDriver": &a.videoDriver, "LoadObject": &a.loadObject, "UnloadObject": &a.unloadObject,
		"GetWindowDisplayIndex": &a.displayIndex, "GetCurrentDisplayMode": &a.displayMode, "SetMainReady": &a.ready, "Init": &a.init, "Quit": &a.quit, "SetHint": &a.hint, "GetError": &a.errorText,
		"CreateWindow": &a.create, "CreateRenderer": &a.renderer, "SetWindowMinimumSize": &a.minimum, "MinimizeWindow": &a.minimize,
		"GetRendererOutputSize": &a.output, "GetWindowSize": &a.size, "SetWindowFullscreen": &a.screen,
		"ShowCursor": &a.cursor, "PollEvent": &a.poll, "StartTextInput": &a.startText, "StopTextInput": &a.stopText,
		"GetClipboardText": &a.clipboard, "free": &a.free, "CreateTexture": &a.texture, "SetTextureBlendMode": &a.blend,
		"UpdateTexture": &a.upload, "UpdateYUVTexture": &a.uploadYUV, "SetYUVConversionMode": &a.yuvMode, "RenderClear": &a.clear, "RenderCopy": &a.copy, "RenderPresent": &a.present,
		"DestroyTexture": &a.dispose, "DestroyWindow": &a.destroyWindow, "DestroyRenderer": &a.destroyRenderer,
	} {
		purego.RegisterLibFunc(ptr, lib, "SDL_"+name)
	}
	return a, nil
}

// SDL2 on Wayland can crash in CreateRenderer when its GL libraries are
// missing, even when a software renderer is requested. Prefer desktop GL
// and fall back to GLES on desktops that ship only the latter.
func (a *sdlAPI) waylandGraphics() bool {
	available := func(name string) bool {
		lib := a.loadObject(name)
		if lib == 0 {
			return false
		}
		a.unloadObject(lib)
		return true
	}
	if !available(cmp.Or(os.Getenv("SDL_VIDEO_EGL_DRIVER"), "libEGL.so.1")) {
		return false
	}
	driver := os.Getenv("SDL_VIDEO_GL_DRIVER")
	if os.Getenv("SDL_RENDER_DRIVER") == "opengles2" {
		return available(cmp.Or(driver, "libGLESv2.so.2"))
	}
	if available(cmp.Or(driver, "libGL.so.1")) {
		return true
	}
	return available("libGLESv2.so.2") && a.hint("SDL_RENDER_DRIVER", "opengles2") != 0
}

type texture struct {
	handle uintptr
	rect   image.Rectangle
}
type Window struct {
	*sdlAPI
	window, gpu      uintptr
	scale            float64
	full             bool
	video, arrow, ui texture
	tiles            map[int]texture
}

func OpenWindow() (*Window, error) {
	a, err := loadSDL()
	if err != nil {
		return nil, err
	}
	a.ready()
	a.hint("SDL_RENDER_SCALE_QUALITY", "linear")
	a.yuvMode(3) // BT.601 or BT.709 by height, as GStreamer assumes
	if runtime.GOOS == "windows" {
		a.hint("SDL_RENDER_DRIVER", "direct3d11")
		a.hint("SDL_WINDOWS_DPI_AWARENESS", "permonitorv2")
	}
	if a.init(0x20) != 0 {
		return nil, errors.New(a.errorText())
	}
	if runtime.GOOS == "linux" && a.videoDriver() == "wayland" && !a.waylandGraphics() {
		a.quit()
		return nil, errors.New("Wayland needs EGL and OpenGL. Install libegl1 and libgl1 or the equivalent graphics drivers")
	}
	w := &Window{sdlAPI: a, tiles: make(map[int]texture), scale: 1}
	w.window = a.create("Remote Screen", 0x2fff0000, 0x2fff0000, 960, 640, 0x2024)
	if w.window == 0 {
		err = errors.New(a.errorText())
		a.quit()
		return nil, err
	}
	a.minimum(w.window, 540, 510)
	w.gpu = a.renderer(w.window, -1, 2)
	if w.gpu == 0 {
		w.gpu = a.renderer(w.window, -1, 1)
	}
	if w.gpu == 0 {
		err = errors.New(a.errorText())
		w.Close()
		return nil, err
	}
	a.startText()
	if err = w.makeArrow(); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

func (w *Window) ShowOnLaunch(minimized, _ bool) {
	if minimized {
		w.minimize(w.window)
	}
}

func (w *Window) makeArrow() error {
	img := image.NewRGBA(image.Rect(0, 0, 20, 26))
	for y, row := range []string{
		"W", "WW", "WBW", "WBBW", "WBBBW", "WBBBBW", "WBBBBBW", "WBBBBBBW",
		"WBBBBBBBW", "WBBBBBBBBW", "WBBBBBBBBBW", "WBBBBBBBBBBW", "WBBBBBBBBBBBW",
		"WBBBBBBBBBBBBW", "WBBBBBBBBBBBBBW", "WBBBBBBBBBBBBBBW", "WBBBBBBBBWWWWWWW",
		"WBBBBWBBBW", "WBBBW WBBBW", "WBBW  WBBBW", "WBW    WBBBW", "WW     WBBBW",
		"W       WBBBW", "        WBBBW", "         WWW",
	} {
		for x, c := range row {
			if c == 'W' {
				img.Set(x, y, color.White)
			} else if c == 'B' {
				img.Set(x, y, color.Black)
			}
		}
	}
	return w.update(&w.arrow, img.Bounds(), img.Pix, rgba32)
}

// SDL_RenderPresent exposes no per-frame presentation timestamp.
func (*Window) PresentationDelay() time.Duration { return 0 }

func (w *Window) Close() {
	w.cursor(1)
	w.stopText()
	if w.gpu != 0 {
		w.destroyRenderer(w.gpu)
	}
	w.destroyWindow(w.window)
	w.quit()
}
func (w *Window) Monitor() (int, int, float64) {
	var m sdlDisplay
	w.displayMode(w.displayIndex(w.window), &m)
	_, _, s := w.Size()
	return int(m.Width), int(m.Height), s
}
func (w *Window) Size() (int, int, float64) {
	var x, y, width, height int32
	w.output(w.gpu, &x, &y)
	w.size(w.window, &width, &height)
	if width > 0 {
		w.scale = float64(x) / float64(width)
	}
	return int(x), int(y), w.scale
}
func (w *Window) Cursor(show bool) {
	if show {
		w.cursor(1)
	} else {
		w.cursor(0)
	}
}
func (w *Window) IsFullscreen() bool { return w.full }
func (w *Window) Fullscreen() {
	flag := uint32(0x1001)
	if w.full {
		flag = 0
	}
	if w.screen(w.window, flag) == 0 {
		w.full = !w.full
	}
}
func (w *Window) paste() string {
	ptr := w.clipboard()
	if ptr == nil {
		return ""
	}
	defer w.free(ptr)
	var b []byte
	for i := 0; i < 1024; i++ {
		c := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if c == 0 {
			break
		}
		b = append(b, c)
	}
	return string(b)
}
func (w *Window) Next() (Event, bool) {
	var b [64]byte
	for w.poll(&b) != 0 {
		switch binary.LittleEndian.Uint32(b[:]) {
		case 0x100:
			return Event{Kind: "quit"}, true
		case 0x103, 0x104:
			return Event{Kind: "sleep"}, true
		case 0x200:
			switch b[12] {
			case 14:
				return Event{Kind: "quit"}, true
			case 3, 5, 6, 9, 12, 18:
				return Event{Kind: "refresh"}, true
			case 11:
				w.cursor(1)
			}
		case 0x300:
			key := binary.LittleEndian.Uint32(b[20:])
			mod := binary.LittleEndian.Uint16(b[24:])
			if mod&0x0cc0 != 0 {
				if key == ',' && b[13] == 0 {
					return Event{Kind: "key", Text: "settings"}, true
				}
				if key == 'v' {
					return Event{Kind: "paste", Text: w.paste()}, true
				}
				if key == 'a' {
					return Event{Kind: "key", Text: "all"}, true
				}
			}
			name := map[uint32]string{8: "backspace", 13: "return", 9: "tab", 27: "escape", 1073741904: "left", 1073741903: "right", 1073741912: "return"}[key]
			if name != "" {
				return Event{Kind: "key", Text: name}, true
			}
		case 0x303:
			text := b[12:44]
			if end := bytes.IndexByte(text, 0); end >= 0 {
				text = text[:end]
			}
			return Event{Kind: "text", Text: string(text)}, true
		case 0x400, 0x401:
			kind := "move"
			if b[0] == 1 {
				kind = "click"
			}
			return Event{Kind: kind, X: int(float64(int32(binary.LittleEndian.Uint32(b[20:]))) * w.scale), Y: int(float64(int32(binary.LittleEndian.Uint32(b[24:]))) * w.scale)}, true
		case 0x2000, 0x2001:
			// GPU reset invalidates the stored tiles. Return to pairing rather
			// than showing cached screen data from a lost device.
			w.reset()
			w.drop(&w.arrow)
			_ = w.makeArrow()
			return Event{Kind: "sleep"}, true
		}
	}
	return Event{}, false
}
func (w *Window) drop(t *texture) {
	if t.handle != 0 {
		w.dispose(t.handle)
	}
	*t = texture{}
}
func (w *Window) reset() {
	for _, t := range w.tiles {
		w.drop(&t)
	}
	clear(w.tiles)
	w.drop(&w.ui)
	w.drop(&w.video)
}
func (w *Window) update(t *texture, r image.Rectangle, data []byte, format uint32) error {
	if t.handle == 0 || r.Size() != t.rect.Size() {
		w.drop(t)
		t.handle = w.texture(w.gpu, format, 1, int32(r.Dx()), int32(r.Dy()))
		if t.handle == 0 {
			return fmt.Errorf("Texture allocation failed: %s", w.errorText())
		}
		if format == rgba32 {
			w.blend(t.handle, 1)
		}
	}
	t.rect = r
	if format == iyuv {
		y, uv, _ := i420(r.Dx(), r.Dy())
		u := y * r.Dy()
		v := u + uv*r.Dy()/2
		if w.uploadYUV(t.handle, nil, data[:u], int32(y), data[u:v], int32(uv), data[v:], int32(uv)) != 0 {
			return errors.New(w.errorText())
		}
		return nil
	}
	if w.upload(t.handle, nil, data, int32(r.Dx()*4)) != 0 {
		return errors.New(w.errorText())
	}
	return nil
}
func (w *Window) Present(b Draw) error {
	u := b.Update
	if b.Clear {
		w.reset()
	} else if u.Reset {
		for _, t := range w.tiles {
			w.drop(&t)
		}
		clear(w.tiles)
	}
	if u.Frame != nil {
		m := u.Frame.Size
		if err := w.update(&w.video, image.Rect(0, 0, m.Width, m.Height), u.Frame.Pixels, iyuv); err != nil {
			return err
		}
	}
	for _, p := range u.Patches {
		t := w.tiles[p.ID]
		if p.Image == nil {
			w.drop(&t)
			delete(w.tiles, p.ID)
			continue
		}
		if err := w.update(&t, p.Rect, p.Image.Pix, rgba32); err != nil {
			return err
		}
		w.tiles[p.ID] = t
	}
	if b.UIChanged {
		if b.UI == nil {
			w.drop(&w.ui)
		} else if err := w.update(&w.ui, b.UI.Rect, b.UI.Pix, rgba32); err != nil {
			return err
		}
	}
	width, height, scale := w.Size()
	w.clear(w.gpu)
	if w.video.handle != 0 {
		m := protocol.Mode{Width: w.video.rect.Dx(), Height: w.video.rect.Dy()}
		dest := Fit(width, height, m, b.Native)
		w.copy(w.gpu, w.video.handle, nil, rect(dest))
		transform := func(pt image.Point) image.Point {
			return image.Pt(dest.Min.X+pt.X*dest.Dx()/m.Width, dest.Min.Y+pt.Y*dest.Dy()/m.Height)
		}
		for _, t := range w.tiles {
			w.copy(w.gpu, t.handle, nil, rect(image.Rectangle{Min: transform(t.rect.Min), Max: transform(t.rect.Max)}))
		}
		if pt := image.Pt(u.Pointer.X, u.Pointer.Y); pt.In(w.video.rect) {
			pos := transform(pt)
			w.copy(w.gpu, w.arrow.handle, nil, rect(image.Rect(0, 0, int(20*scale), int(26*scale)).Add(pos)))
		}
	}
	if w.ui.handle != 0 {
		w.copy(w.gpu, w.ui.handle, nil, rect(w.ui.rect))
	}
	w.present(w.gpu)
	return nil
}
