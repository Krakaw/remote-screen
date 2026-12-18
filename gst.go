//go:build windows || linux || gsttest

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

// Runtime bindings to the GStreamer 1.x C API. Keep each pipeline in-process
// so live bitrate changes and keyframe requests don't restart the display.
type gstAPI struct {
	init      func(uintptr, uintptr, uintptr) int32
	parse     func(string, *uintptr) uintptr
	freeError func(uintptr)
	byName    func(uintptr, string) uintptr
	state     func(uintptr, int32) int32
	unref     func(uintptr)
	miniUnref func(uintptr)
	pull      func(uintptr, uint64) uintptr
	buffer    func(uintptr) uintptr
	size      func(uintptr) uintptr
	extract   func(uintptr, uintptr, []byte, uintptr) uintptr
	set       func(uintptr, string, string)
	pad       func(uintptr, string) uintptr
	sendEvent func(uintptr, uintptr) int32
	force     func(uint64, int32, uint32) uintptr
	getBus    func(uintptr) uintptr
	busPop    func(uintptr, uint32) uintptr
	roiType   func() uintptr
	getROI    func(uintptr, uintptr) *roiMeta
	quark     func(string) uint32
}

// GstVideoRegionOfInterestMeta prefix, including the embedded GstMeta.
type roiMeta struct {
	Flags                  uint32
	Info                   uintptr
	Type, ID, Parent, X, Y uint32
}

var gst = sync.OnceValues(loadGST)

func loadGST() (api *gstAPI, err error) {
	// RegisterLibFunc panics for missing symbols on older runtimes.
	defer func() {
		if reason := recover(); reason != nil {
			api = nil
			err = fmt.Errorf("GStreamer binding: %v", reason)
		}
	}()
	g := &gstAPI{}
	libs := []struct {
		name     string
		bindings map[string]any
	}{
		{"gstreamer-1.0", map[string]any{
			"gst_init_check": &g.init, "gst_parse_launch": &g.parse, "gst_bin_get_by_name": &g.byName,
			"gst_element_set_state": &g.state, "gst_object_unref": &g.unref, "gst_mini_object_unref": &g.miniUnref,
			"gst_sample_get_buffer": &g.buffer, "gst_buffer_get_size": &g.size, "gst_buffer_extract": &g.extract,
			"gst_util_set_object_arg": &g.set, "gst_element_get_static_pad": &g.pad, "gst_pad_send_event": &g.sendEvent,
			"gst_element_get_bus": &g.getBus, "gst_bus_pop_filtered": &g.busPop, "gst_buffer_get_meta": &g.getROI,
		}},
		{"gstapp-1.0", map[string]any{"gst_app_sink_try_pull_sample": &g.pull}},
		{"gstvideo-1.0", map[string]any{"gst_video_event_new_upstream_force_key_unit": &g.force, "gst_video_region_of_interest_meta_api_get_type": &g.roiType}},
		{"glib-2.0", map[string]any{"g_error_free": &g.freeError, "g_quark_from_string": &g.quark}},
	}
	for _, lib := range libs {
		handle, e := openGST(lib.name)
		if e != nil {
			return nil, e
		}
		for name, fn := range lib.bindings {
			purego.RegisterLibFunc(fn, handle, name)
		}
	}
	if g.init(0, 0, 0) == 0 {
		return nil, errors.New("GStreamer initialization failed")
	}
	return g, nil
}

type gstSource struct {
	pipeline string
	encoders []string
	metadata bool
	validate func() bool
}

const nvenc = "nvh264enc rc-mode=cbr zerolatency=true bframes=0 gop-size=120"
const software = "x264enc tune=zerolatency speed-preset=ultrafast key-int-max=120 bframes=0 byte-stream=true"

func gstStream(ctx context.Context, m mode, out *streamOutput, source gstSource) error {
	g, err := gst()
	if err != nil {
		log.Print(err)
		return errors.New("Install the 64-bit GStreamer runtime and required plugins on the host.")
	}
	for _, encoder := range append(source.encoders, software) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if source.validate != nil && !source.validate() {
			return errors.New("The virtual display changed. Reconnect the viewer.")
		}
		name := strings.Fields(encoder)[0]
		raw := "NV12"
		if name == "x264enc" {
			raw = "I420"
		}
		pipeline := source.pipeline
		if out.tile != nil && m.Width*m.Height <= 16777216 {
			pipeline += " ! tee name=detailtee detailtee. ! queue leaky=downstream max-size-buffers=1 max-size-bytes=0 max-size-time=0 ! videoconvert ! video/x-raw,format=BGRA ! appsink name=regions drop=true max-buffers=1 async=false sync=false detailtee."
		}
		launch := pipeline + " ! queue leaky=downstream max-size-buffers=1 max-size-bytes=0 max-size-time=0 ! videoconvert ! video/x-raw,format=" + raw +
			" ! " + encoder + " name=enc bitrate=" + strconv.Itoa(int(out.kbps.Load())) +
			" ! video/x-h264,profile=constrained-baseline ! h264parse config-interval=-1 ! video/x-h264,stream-format=byte-stream,alignment=au ! appsink name=video sync=false max-buffers=2"
		started, err := g.play(ctx, launch, source, name, m, out)
		if started || ctx.Err() != nil {
			return err
		}
		log.Printf("Could not start %s: %v", name, err)
	}
	return errors.New("No working H.264 capture pipeline. Check GStreamer capture, h264parse and encoder plugins on the host.")
}

func (g *gstAPI) play(ctx context.Context, launch string, source gstSource, name string, m mode, out *streamOutput) (bool, error) {
	var parseError uintptr
	pipe := g.parse(launch, &parseError)
	if pipe != 0 {
		defer g.unref(pipe)
	}
	if parseError != 0 {
		g.freeError(parseError)
		return false, errors.New("missing or incompatible plugin")
	}
	if pipe == 0 {
		return false, errors.New("invalid pipeline")
	}
	video, enc, bus := g.byName(pipe, "video"), g.byName(pipe, "enc"), g.getBus(pipe)
	for _, obj := range []uintptr{video, enc, bus} {
		if obj != 0 {
			defer g.unref(obj)
		}
	}
	if video == 0 || enc == 0 || bus == 0 {
		return false, errors.New("incomplete pipeline")
	}
	pad := g.pad(enc, "src")
	if pad != 0 {
		defer g.unref(pad)
	}
	defer g.state(pipe, 1) // GST_STATE_NULL
	if g.state(pipe, 4) == 0 {
		return false, errors.New("cannot enter PLAYING")
	}
	if source.metadata {
		cursor := g.byName(pipe, "pointer")
		if cursor == 0 {
			return false, errors.New("missing PipeWire metadata sink")
		}
		defer g.unref(cursor)
		sub, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); g.readPointer(sub, cursor, out) }()
		defer func() { stop(); <-done }()
	}
	if out.tile != nil {
		if raw := g.byName(pipe, "regions"); raw != 0 {
			defer g.unref(raw)
			sub, stop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); g.readRegions(sub, raw, m, source.validate, out.tile) }()
			defer func() { stop(); <-done }()
		}
	}
	start := time.Now()
	rate := int32(0)
	live := false
	var keys uint32
	for ctx.Err() == nil {
		if msg := g.busPop(bus, 3); msg != 0 { // GST_MESSAGE_EOS | GST_MESSAGE_ERROR
			g.miniUnref(msg)
			return live, errors.New("GStreamer stopped. Check the virtual display and capture permissions.")
		}
		if !live && time.Since(start) > 4*time.Second {
			return false, errors.New("encoder produced no frames")
		}
		if next := out.kbps.Load(); rate != next {
			rate = next
			g.set(enc, "bitrate", strconv.Itoa(int(rate)))
		}
		if pad != 0 && out.key.Swap(false) {
			keys++
			g.sendEvent(pad, g.force(^uint64(0), 1, keys))
		}
		sample := g.pull(video, uint64(40*time.Millisecond))
		if sample == 0 {
			continue
		}
		buffer := g.buffer(sample)
		length := g.size(buffer)
		if length < 5 || length > 24<<20 {
			g.miniUnref(sample)
			return live, errors.New("Invalid H.264 frame size.")
		}
		frame := make([]byte, length)
		n := g.extract(buffer, 0, frame, length)
		g.miniUnref(sample)
		if n != length {
			return live, errors.New("Incomplete H.264 frame.")
		}
		if source.validate != nil && !source.validate() {
			return true, errors.New("Display configuration changed. Reconnect the viewer.")
		}
		if !live {
			live = true
			out.info(m, name)
		}
		if err := out.video(frame, time.Since(start)); err != nil {
			return live, err
		}
	}
	return live, ctx.Err()
}

// Only read the newest raw sample. The separate leaky branch keeps PNG
// compression and raw frame copies off the video and cursor pipelines.
func (g *gstAPI) readRegions(ctx context.Context, sink uintptr, m mode, validate func() bool, emit func(int, []byte)) {
	regions := newRegions(m, emit)
	worker, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); regions.run(worker) }()
	defer func() { stop(); <-done; regions.scan(nil, 0, time.Now()) }()
	frame := make([]byte, m.Width*m.Height*4)
	tick := time.NewTicker(time.Second / 24)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			sample := g.pull(sink, 0)
			if sample == 0 {
				continue
			}
			buf := g.buffer(sample)
			size := uintptr(len(frame))
			ok := g.size(buf) == size && g.extract(buf, 0, frame, size) == size
			g.miniUnref(sample)
			if !ok || (validate != nil && !validate()) {
				return
			}
			regions.scan(frame, m.Width*4, now)
		}
	}
}

func (g *gstAPI) readPointer(ctx context.Context, sink uintptr, out *streamOutput) {
	roi, cursor := g.roiType(), g.quark("cursor")
	x, y := -1, -1
	var sent time.Time
	for ctx.Err() == nil {
		sample := g.pull(sink, uint64(40*time.Millisecond))
		if sample != 0 {
			a, b := -1, -1
			if meta := g.getROI(g.buffer(sample), roi); meta != nil && meta.Type == cursor {
				a, b = int(int32(meta.X)), int(int32(meta.Y))
			}
			g.miniUnref(sample)
			if x != a || y != b {
				x, y = a, b
				sent = time.Time{}
			}
		}
		if time.Since(sent) > 200*time.Millisecond {
			out.cursor(x, y)
			sent = time.Now()
		}
	}
}

func gstPattern(ctx context.Context, slot int, m mode, out *streamOutput) error {
	src := fmt.Sprintf("videotestsrc is-live=true pattern=ball ! video/x-raw,width=%d,height=%d,framerate=60/1", m.Width, m.Height)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		tick := time.NewTicker(time.Second / 60)
		defer tick.Stop()
		for x := 0; ; x = (x + 6) % m.Width {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				out.cursor(x, m.Height/2)
			}
		}
	}()
	return gstStream(ctx, m, out, gstSource{pipeline: src, encoders: platformEncoders()})
}
