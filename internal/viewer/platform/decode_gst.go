//go:build linux || windows || (darwin && gstviewer)

package platform

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
)

// GStreamer owns all compressed buffers after push. The appsink caps force
// system-memory I420, so no OS-specific GPU pointers cross the Go boundary.
type gstAPI struct {
	init             func(uintptr, uintptr, uintptr) int32
	parse            func(string, *uintptr) uintptr
	freeError        func(uintptr)
	byName           func(uintptr, string) uintptr
	state            func(uintptr, int32) int32
	unref, miniUnref func(uintptr)
	alloc            func(uintptr, uintptr, uintptr) uintptr
	fill             func(uintptr, uintptr, []byte, uintptr) uintptr
	push             func(uintptr, uintptr) int32
	pull             func(uintptr, uint64) uintptr
	caps, buffer     func(uintptr) uintptr
	structure        func(uintptr, uint32) uintptr
	integer          func(uintptr, string, *int32) int32
	size             func(uintptr) uintptr
	extract          func(uintptr, uintptr, []byte, uintptr) uintptr
	bus              func(uintptr) uintptr
	pop              func(uintptr, uint32) uintptr
}

var gst = sync.OnceValues(func() (g *gstAPI, err error) {
	defer func() {
		if recover() != nil {
			g = nil
			err = errors.New("Incompatible GStreamer runtime")
		}
	}()
	g = &gstAPI{}
	for _, lib := range []struct {
		name    string
		symbols map[string]any
	}{
		{"gstreamer-1.0", map[string]any{
			"gst_init_check": &g.init, "gst_parse_launch": &g.parse, "gst_bin_get_by_name": &g.byName,
			"gst_element_set_state": &g.state, "gst_object_unref": &g.unref, "gst_mini_object_unref": &g.miniUnref,
			"gst_buffer_new_allocate": &g.alloc, "gst_buffer_fill": &g.fill, "gst_sample_get_buffer": &g.buffer,
			"gst_sample_get_caps": &g.caps, "gst_caps_get_structure": &g.structure, "gst_structure_get_int": &g.integer,
			"gst_buffer_get_size": &g.size, "gst_buffer_extract": &g.extract, "gst_element_get_bus": &g.bus, "gst_bus_pop_filtered": &g.pop,
		}},
		{"gstapp-1.0", map[string]any{"gst_app_src_push_buffer": &g.push, "gst_app_sink_try_pull_sample": &g.pull}},
		{"glib-2.0", map[string]any{"g_error_free": &g.freeError}},
	} {
		handle, e := loadLib(lib.name)
		if e != nil {
			return nil, errors.New("Install the 64-bit GStreamer runtime and plugins")
		}
		for name, p := range lib.symbols {
			purego.RegisterLibFunc(p, handle, name)
		}
	}
	if g.init(0, 0, 0) == 0 {
		return nil, errors.New("Cannot start GStreamer")
	}
	return g, nil
})

type gstDecoder struct {
	active  string
	started bool

	*gstAPI
	pipe, src, sink, busHandle uintptr
	candidates                 []string
	name                       string
	pool                       sync.Pool
}

func NewDecoder(software bool) (viewer.Decoder, error) {
	g, err := gst()
	if err != nil {
		return nil, err
	}
	d := &gstDecoder{gstAPI: g}
	if !software {
		switch runtime.GOOS {
		case "windows":
			d.candidates = []string{"d3d11h264dec", "nvh264dec", "qsvh264dec"}
		case "linux":
			// Convert on the GPU. Reading the decoder's own surfaces back is
			// slow on Intel, so without vapostproc use the other decoders.
			d.candidates = []string{"vah264dec ! vapostproc ! video/x-raw,format=I420", "nvh264dec", "v4l2slh264dec"}
		case "darwin":
			d.candidates = []string{"vtdec_hw"}
		}
	}
	// Only parallelize slices of the current picture. Frame threading
	// would wait for future input and stall the last frame on an idle desktop.
	d.candidates = append(d.candidates, "avdec_h264 max-threads=4 thread-type=slice", "openh264dec")
	if !d.open() {
		return nil, errDecoder
	}
	return d, nil
}

var errDecoder = errors.New("No working H.264 decoder. Install GStreamer h264parse and libav")

func (d *gstDecoder) Name() string { return d.name }
func (d *gstDecoder) Close() {
	if d.pipe != 0 {
		d.state(d.pipe, 1)
	}
	for _, obj := range []uintptr{d.src, d.sink, d.busHandle, d.pipe} {
		if obj != 0 {
			d.unref(obj)
		}
	}
	d.src, d.sink, d.busHandle, d.pipe = 0, 0, 0, 0
}
func (d *gstDecoder) open() bool {
	for len(d.candidates) > 0 {
		dec := d.candidates[0]
		d.candidates = d.candidates[1:]
		var failure uintptr
		pipeline := "appsrc name=input is-live=true format=time do-timestamp=true caps=video/x-h264,stream-format=byte-stream,alignment=au ! h264parse ! " + dec +
			" ! videoconvert n-threads=4 ! video/x-raw,format=I420 ! appsink name=frames sync=false async=false drop=true max-buffers=1"
		d.pipe = d.parse(pipeline, &failure)
		if failure != 0 {
			d.freeError(failure)
			d.Close()
			continue
		}
		if d.pipe == 0 {
			continue
		}
		d.src = d.byName(d.pipe, "input")
		d.sink = d.byName(d.pipe, "frames")
		d.busHandle = d.bus(d.pipe)
		if d.src == 0 || d.sink == 0 || d.busHandle == 0 || d.state(d.pipe, 4) == 0 {
			d.Close()
			continue
		}
		d.started = false
		d.active = dec
		d.name = strings.Fields(dec)[0]
		if d.name == "avdec_h264" || d.name == "openh264dec" {
			d.name += " (software)"
		} else {
			d.name += " (hardware)"
		}
		return true
	}
	return false
}

func (d *gstDecoder) Decode(data []byte) (*viewer.Frame, error) {
	if d.pipe == 0 {
		return nil, fmt.Errorf("%v: %w", errDecoder, io.ErrClosedPipe)
	}
	frame, err := d.decode(data)
	if err == nil {
		d.started = true
		return frame, nil
	}
	// Retry a known-good plugin after a discontinuity. Only skip a
	// plugin when it cannot produce a first frame on a fresh pipeline.
	if d.started {
		d.candidates = append([]string{d.active}, d.candidates...)
	}
	// A decoder plugin may be installed without a compatible GPU. Try
	// the next one on a fresh IDR requested by the receiver.
	d.Close()
	if !d.open() {
		return nil, errDecoder
	}
	return nil, err
}
func (d *gstDecoder) decode(data []byte) (*viewer.Frame, error) {
	if strings.HasSuffix(d.name, "(hardware)") {
		data = roomyDPB(data)
	}
	n := uintptr(len(data))
	b := d.alloc(0, n, 0)
	if b == 0 {
		return nil, errors.New("Cannot allocate compressed frame")
	}
	if d.fill(b, 0, data, n) != n {
		d.miniUnref(b)
		return nil, errDecoder
	}
	if d.push(d.src, b) != 0 {
		return nil, errDecoder
	}
	wait := 350 * time.Millisecond
	if !d.started {
		wait = time.Second
	}
	sample := d.pull(d.sink, uint64(wait))
	if msg := d.pop(d.busHandle, 3); msg != 0 {
		d.miniUnref(msg)
		if sample != 0 {
			d.miniUnref(sample)
		}
		return nil, errDecoder
	}
	if sample == 0 {
		return nil, fmt.Errorf("%s did not decode in time", d.name)
	}
	defer d.miniUnref(sample)
	caps := d.caps(sample)
	buf := d.buffer(sample)
	if caps == 0 || buf == 0 {
		return nil, errDecoder
	}
	info := d.structure(caps, 0)
	var w, h int32
	if info == 0 || d.integer(info, "width", &w) == 0 || d.integer(info, "height", &h) == 0 || w <= 0 || h <= 0 || int64(w)*int64(h) > 16777216 {
		return nil, errDecoder
	}
	_, _, tight := i420(int(w), int(h))
	size := uintptr(tight)
	// VA buffers are rounded up to a page. More padding than that means the
	// rows or planes are not where i420 expects them.
	if got := d.size(buf); got < size || got-size >= 4096 {
		return nil, errors.New("Unexpected decoder stride")
	}
	ptr, _ := d.pool.Get().(*[]byte)
	if ptr == nil || uintptr(len(*ptr)) != size {
		pixels := make([]byte, size)
		ptr = &pixels
	}
	if d.extract(buf, 0, *ptr, size) != size {
		return nil, errDecoder
	}
	return &viewer.Frame{Size: protocol.Mode{Width: int(w), Height: int(h)}, Pixels: *ptr, Release: func() { d.pool.Put(ptr) }}, nil
}
