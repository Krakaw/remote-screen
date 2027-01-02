//go:build darwin && cgo && !sdlviewer

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Metal -framework QuartzCore -framework CoreVideo -framework CoreGraphics
int openWindow(void);
void showOnLaunch(int hosting);
void closeWindow(void);
int nextEvent(char *text,int *x,int *y);
double monitorSize(int *w,int *h);
double windowSize(int *w,int *h);
void toggleFullscreen(void);
int isFullscreen(void);
void cursorVisible(int visible);
void drawStart(int clear,int reset,int x,int y,int w,int h,int sw,int sh);
int presentSurface(void *buffer, double age);
double presentationDelay(void);
void drawBitmap(int id,void *data,int x,int y,int w,int h);
void drawEnd(int px,int py);
*/
import "C"

import (
	"errors"
	"image"
	"time"
	"unsafe"

	"remote-screen/internal/protocol"
)

type Window struct{ size protocol.Mode }

func OpenWindow() (*Window, error) {
	if C.openWindow() == 0 {
		return nil, errors.New("Cannot initialize a Metal window")
	}
	return &Window{}, nil
}
func (*Window) ShowOnLaunch(_, hosting bool) {
	C.showOnLaunch(boolean(hosting))
}
func (*Window) PresentationDelay() time.Duration {
	return time.Duration(float64(C.presentationDelay()) * float64(time.Second))
}
func (*Window) Close() { C.closeWindow() }
func (*Window) Monitor() (int, int, float64) {
	var w, h C.int
	s := C.monitorSize(&w, &h)
	return int(w), int(h), float64(s)
}
func (*Window) Size() (int, int, float64) {
	var w, h C.int
	s := C.windowSize(&w, &h)
	return int(w), int(h), float64(s)
}
func (*Window) Next() (Event, bool) {
	var x, y C.int
	var text [1024]C.char
	event := C.nextEvent(&text[0], &x, &y)
	if event == 0 {
		return Event{}, false
	}
	return Event{Kind: []string{"", "move", "click", "key", "text", "paste", "quit", "sleep"}[event], Text: C.GoString(&text[0]), X: int(x), Y: int(y)}, true
}
func (*Window) IsFullscreen() bool  { return C.isFullscreen() != 0 }
func (*Window) Fullscreen()         { C.toggleFullscreen() }
func (*Window) Cursor(visible bool) { C.cursorVisible(boolean(visible)) }
func boolean(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
func bitmap(id int, r image.Rectangle, img *image.RGBA) {
	var ptr unsafe.Pointer
	if img != nil {
		ptr = unsafe.Pointer(unsafe.SliceData(img.Pix))
	}
	C.drawBitmap(C.int(id), ptr, C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy()))
}
func (w *Window) Present(b Draw) error {
	u := b.Update
	if b.Clear {
		w.size = protocol.Mode{}
	}
	if u.Frame != nil {
		w.size = u.Frame.Size
	}
	width, height, _ := w.Size()
	rect := Fit(width, height, w.size, b.Native)
	C.drawStart(boolean(b.Clear), boolean(u.Reset), C.int(rect.Min.X), C.int(rect.Min.Y), C.int(rect.Dx()), C.int(rect.Dy()), C.int(w.size.Width), C.int(w.size.Height))
	defer C.drawEnd(C.int(u.Pointer.X), C.int(u.Pointer.Y))
	if u.Frame != nil && C.presentSurface(u.Frame.Surface, C.double(u.Frame.Age().Seconds())) == 0 {
		return errors.New("Metal lost its video surface. Reconnect the display")
	}
	for _, p := range u.Patches {
		bitmap(p.ID, p.Rect, p.Image)
	}
	if b.UIChanged {
		r := image.Rectangle{}
		if b.UI != nil {
			r = b.UI.Rect
		}
		bitmap(-2, r, b.UI)
	}
	return nil
}
