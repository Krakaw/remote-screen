package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"remote-screen/internal/input"
	"remote-screen/internal/protocol"
	"remote-screen/internal/update"
	"remote-screen/internal/viewer"
	"remote-screen/internal/viewer/platform"
)

type phase int

const (
	setup phase = iota
	probing
	verify
	connecting
	watching
	sharing
	disconnecting
	choose
	hosting
	confirmStop
	stoppingHost
)

type result struct {
	endpoint viewer.Endpoint
	err      error
	probe    bool
}
type app struct {
	nearby
	login        loginSettings
	release      update.Release
	checking     <-chan update.Release
	installing   <-chan error
	installed    bool
	cancelUpdate context.CancelFunc
	quit         bool
	startHost    StartHost
	server       Host
	info         HostInfo
	address      int
	inputID      int  // PC on the host screen
	showCode     bool // pairing code chosen over the PCs
	stopped      <-chan struct{}
	options
	win                           *platform.Window
	phase                         phase
	status, focus                 string
	selected, dirty, clear, quiet bool
	boxes                         map[string]image.Rectangle
	mouse                         image.Point
	hideAt, refresh               time.Time
	display                       *viewer.Display
	canReceiveInput               bool
	inputUpdates                  <-chan input.Status
	inputState                    input.Status
	savedInput                    *viewer.InputPair
	forgetAfterStop, removingPair bool
	resumeAfterStop               bool
	unpairWake                    chan struct{}
	conn                          viewer.Endpoint
	ctx                           context.Context
	stop                          context.CancelFunc
	done                          chan result
	screen                        image.Point
	scale                         float64
	painter                       *painter
}

// Prefer exact physical pixels, then the largest same-aspect mode that
// fits. Avoid selecting a portrait display for a landscape monitor.
func preferredSize(width, height int) int {
	if width <= 0 || height <= 0 {
		return 3
	}
	best, score := 3, 0.0
	for i, m := range protocol.Modes {
		if m.Width == width && m.Height == height {
			return i
		}
		if (width < height) != (m.Width < m.Height) {
			continue
		}
		x, y := float64(m.Width)/float64(width), float64(m.Height)/float64(height)
		fit := min(x, y) / max(x, y)
		quality := fit * fit * fit * min(x, 1/x)
		if m.Width > width || m.Height > height {
			quality *= .65
		}
		if quality > score {
			best, score = i, quality
		}
	}
	return best
}

// Size reports the drawable in backing pixels, already multiplied by the
// window scale. Don't use the panel resolution or include a camera cutout.
func fullscreenScreen(width, height int, scale float64) protocol.Screen {
	s := protocol.Screen{Mode: protocol.Mode{Width: width &^ 1, Height: height &^ 1}, Retina: scale >= 2}
	if !s.Valid() {
		return protocol.Screen{}
	}
	return s
}

func window(ctx context.Context, o options, chooseRole bool, start StartHost) error {
	w, err := platform.OpenWindow()
	if err != nil {
		return err
	}
	defer w.Close()
	if o.detectSize {
		width, height, scale := w.Monitor()
		o.index = preferredSize(width, height)
		if o.detectScale && scale >= 2 && protocol.Modes[o.index].Width >= 2560 {
			o.retina = true
		}
	}
	a := app{canReceiveInput: input.CanReceive, startHost: start, win: w, options: o, ctx: ctx, dirty: true, focus: "host", painter: newPainter(), mouse: image.Pt(-1, -1)}
	a.login.item = systemLogin
	defer a.closeHost()
	defer a.stopBrowsing()
	if chooseRole {
		a.phase = choose
		ch := make(chan update.Release, 1)
		a.checking = ch
		go func() {
			release, err := update.Check(ctx)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Update check:", err)
			}
			ch <- release
		}()
		defer func() {
			if a.installing != nil {
				a.cancelUpdate()
				<-a.installing
			}
		}()
	}
	if a.canReceiveInput {
		notices, cancel := context.WithCancel(ctx)
		defer cancel()
		a.unpairWake = make(chan struct{}, 1)
		go viewer.DeliverUnpairs(notices, a.unpairWake)
	}
	a.restorePair(chooseRole)
	w.ShowOnLaunch(o.startMinimized, a.phase == hosting)
	if o.host != "" {
		a.focus = "code"
	}
	if o.code != "" && o.side == "" {
		a.start()
	}
	defer func() {
		if a.done != nil {
			a.stop()
			<-a.done
		}
		if a.display != nil {
			a.display.Close()
		}
	}()
	previousWall := time.Now().UnixMilli()
	for ctx.Err() == nil {
		nowWall := time.Now().UnixMilli()
		if nowWall-previousWall > 10000 {
			a.suspend()
		}
		previousWall = nowWall
		for i := 0; i < 64; i++ {
			e, ok := w.Next()
			if !ok {
				break
			}
			if e.Kind == "quit" {
				return nil
			}
			a.handle(e)
			if a.quit {
				return nil
			}
		}
		select {
		case release := <-a.checking:
			a.checking = nil
			a.release = release
			a.dirty = true
		case err := <-a.installing:
			a.cancelUpdate()
			a.installing = nil
			a.dirty = true
			if err != nil {
				fmt.Fprintln(os.Stderr, "Update failed:", err)
				a.status = "Update failed. Try again or install the ZIP manually."
			} else {
				a.installed = true
			}
		case state := <-a.inputUpdates:
			a.inputState, a.dirty = state, true
			if state.Paired {
				a.code, a.pin = "", ""
				a.conn.Host = state.IP
				a.host = "https://" + state.IP
			}
		case r := <-a.done:
			a.finish(r)
		default:
		}
		now := time.Now()
		a.updateHost(now)
		a.updateNearby(now)
		width, height, scale := w.Size()
		if width <= 0 || height <= 0 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		var u viewer.Update
		if a.display != nil && a.phase != disconnecting {
			u = a.display.Poll(now)
			if u.Frame != nil && a.phase == connecting {
				a.phase = watching
				a.status = ""
				if a.fullscreen {
					w.Fullscreen()
					a.fullscreen = false
				}
				a.show()
			}
		}
		if width > 16384 || height > 16384 || int64(width)*int64(height) > 67108864 {
			u.Frame.Close()
			return errors.New("Window exceeds maximum render size")
		}
		if a.phase == watching {
			var target protocol.Screen
			if w.IsFullscreen() {
				target = fullscreenScreen(width, height, scale)
			}
			a.display.SetFullscreen(target)
		}
		scale = min(scale, float64(width)/540, float64(height)/510)
		if a.screen != image.Pt(width, height) || a.scale != scale {
			a.screen = image.Pt(width, height)
			a.scale = scale
			a.dirty = true
		}
		if a.phase == watching {
			if !a.quiet && now.After(a.hideAt) {
				a.quiet = true
				a.dirty = true
				w.Cursor(false)
			}
			if a.stats && now.After(a.refresh) {
				a.refresh = now.Add(500 * time.Millisecond)
				a.dirty = true
			}
		}
		if u.Changed || a.dirty || a.clear {
			draw := platform.Draw{Update: u, Native: a.native, UIChanged: a.dirty, Clear: a.clear}
			if a.dirty {
				draw.UI = a.paint()
			}
			err := w.Present(draw)
			u.Frame.Close()
			a.dirty = false
			a.clear = false
			if err != nil {
				if a.phase == setup || a.phase >= choose {
					return err
				}
				a.disconnect(err.Error())
			}
		}
		if a.phase == watching {
			time.Sleep(2 * time.Millisecond)
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	return nil
}

func (a *app) show() {
	a.hideAt = time.Now().Add(2800 * time.Millisecond)
	if a.quiet {
		a.win.Cursor(true)
	}
	a.quiet = false
	a.dirty = true
}
func (a *app) start() {
	if a.side != "" && a.savedInput != nil {
		a.resumePair()
		return
	}
	host, code, err := viewer.ParseAddress(a.host)
	if err != nil {
		a.status = err.Error()
		a.focus = "host"
		return
	}
	if code != "" {
		a.code = code
	}
	a.host = "https://" + host
	if !viewer.ValidCode(a.code) {
		a.status = "Enter the eight-digit code from the host."
		a.focus = "code"
		return
	}
	a.status = ""
	a.phase = probing
	a.dirty = true
	ctx, cancel := context.WithCancel(a.ctx)
	a.stop = cancel
	ch := make(chan result, 1)
	a.done = ch
	go func() { endpoint, err := viewer.Probe(ctx, host); ch <- result{endpoint, err, true} }()
}
func (a *app) connect(pin string) {
	a.phase = connecting
	a.dirty = true
	ctx, cancel := context.WithCancel(a.ctx)
	a.stop = cancel
	ch := make(chan result, 1)
	a.done = ch
	o := a.options
	o.pin = pin
	if o.side != "" {
		a.phase = sharing
		updates := make(chan input.Status, 1)
		a.inputUpdates = updates
		endpoint := a.conn
		var saved *viewer.InputPair
		if a.savedInput != nil {
			p := *a.savedInput
			p.Side, p.SwapCommand = a.side, a.swapCommand
			saved = &p
		}
		go func() {
			req := input.Request{Code: o.code, Side: o.side, SwapCommand: o.swapCommand}
			err := viewer.MaintainInput(ctx, endpoint, o.pin, req, saved, input.Open, func(s input.Status) {
				// A busy or minimized UI must not delay input or cleanup.
				select {
				case <-updates:
				default:
				}
				updates <- s
			})
			ch <- result{err: err}
		}()
		return
	}
	a.display = viewer.NewDisplay(a.mode)
	d, e := a.display, a.conn
	go func() { ch <- result{err: run(ctx, o, e, d)} }()
}
func (a *app) finish(r result) {
	a.stop()
	a.done = nil
	a.stop = nil
	if a.canReceiveInput && (a.inputUpdates != nil || a.removingPair) {
		a.loadPair()
		if a.savedInput != nil || a.inputState.Paired {
			a.code, a.pin = "", ""
		}
	}
	a.inputUpdates = nil
	a.inputState = input.Status{}
	a.dirty = true
	if a.display != nil {
		a.display.Close()
		a.display = nil
		a.clear = true
	}
	if a.phase == disconnecting {
		a.phase = setup
		if a.resumeAfterStop {
			a.resumeAfterStop = false
			if a.savedInput != nil {
				a.resumePair()
			}
		} else if a.forgetAfterStop {
			a.forgetAfterStop = false
			a.unpair()
		} else if a.removingPair {
			a.removingPair = false
			select {
			case a.unpairWake <- struct{}{}:
			default:
			}
			if r.err != nil {
				a.status = r.err.Error()
			}
		}
		return
	}
	if r.err != nil {
		a.status = r.err.Error()
		a.phase = setup
		a.focus = "code"
		a.selected = true
		a.show()
		return
	}
	if r.probe {
		a.conn = r.endpoint
		if !a.conn.Trusted && a.pin == "" {
			a.phase = verify
			return
		}
		a.connect(a.pin)
	}
}
func (a *app) suspend() {
	if a.phase == sharing && a.inputState.Paired {
		// Tear down any held input before reconnecting with local focus.
		a.resumeAfterStop = true
		a.disconnect("")
	} else if a.phase >= probing && a.phase <= sharing {
		a.disconnect("Session suspended. Pair again to reconnect.")
	}
}

func (a *app) disconnect(message string) {
	a.show()
	if a.done != nil {
		a.stop()
		a.phase = disconnecting
	} else {
		a.phase = setup
	}
	a.status = message
	a.focus = "code"
	a.clear = true
}
func (a *app) hit(p image.Point) string {
	for id, rect := range a.boxes {
		if p.In(rect) {
			return id
		}
	}
	return ""
}
func (a *app) handle(e platform.Event) {
	if e.Kind == "sleep" {
		a.suspend()
		a.dirty = true
		return
	}
	key := e.Text
	if e.Kind == "move" || e.Kind == "click" {
		p := image.Pt(e.X, e.Y)
		old, id := a.hit(a.mouse), a.hit(p)
		a.mouse = p
		if a.phase == watching {
			a.hideAt = time.Now().Add(2800 * time.Millisecond)
			if a.quiet {
				a.show()
				return
			}
		}
		if id != old {
			a.dirty = true
		}
		if e.Kind == "move" {
			return
		}
		key = id
	} else if e.Kind == "text" && a.phase == watching {
		key = strings.ToLower(key)
	}
	a.dirty = true
	if a.handleSettings(e, key) {
		return
	}
	if a.phase == watching {
		switch key {
		case "leave", "escape":
			a.disconnect("")
		case "stats", "statsClose", "d":
			a.stats = !a.stats
		case "full", "f":
			a.win.Fullscreen()
		case "native", "n":
			a.native = !a.native
		case "playback", "m":
			switch a.mode {
			case protocol.Auto:
				a.mode = protocol.Desktop
			case protocol.Desktop:
				a.mode = protocol.Video
			default:
				a.mode = protocol.Auto
			}
			saveMode(a.mode)
			a.display.SetMode(a.mode)
		}
		a.show()
		return
	}
	if a.phase >= choose {
		if e.Kind == "click" || e.Kind == "key" && key == "escape" {
			a.hostAction(key)
		}
		return
	}
	if a.phase == setup && (key == "back" && e.Kind == "click" || key == "escape" && e.Kind == "key") {
		a.back()
		return
	}
	if key == "unpair" && e.Kind == "click" && (a.phase == sharing && a.inputState.Paired || a.phase == setup && a.savedInput != nil && a.side != "") {
		a.unpair()
		return
	}
	if a.phase == disconnecting {
		return
	}
	if key == "cancel" || key == "escape" {
		a.disconnect("")
		return
	}
	if a.phase == verify {
		if e.Kind == "click" && key == "approve" {
			a.connect(a.conn.Fingerprint)
		}
		return
	}
	if a.phase != setup {
		return
	}
	if a.side != "" && a.savedInput != nil && e.Kind != "click" {
		return
	}
	if e.Kind == "click" && a.pickNearby(key) {
		return
	}
	if e.Kind == "text" || e.Kind == "paste" {
		text := strings.TrimSpace(e.Text)
		if e.Kind == "paste" && (strings.Contains(text, ":") || strings.Contains(text, ".")) {
			host, code, err := viewer.ParseAddress(text)
			if err != nil {
				a.status = err.Error()
				return
			}
			a.host = "https://" + host
			a.pin = ""
			a.code = code
			a.focus = "code"
			a.selected = false
			a.status = ""
			return
		}
		if a.focus == "code" {
			if a.selected || e.Kind == "paste" {
				a.code = ""
			}
			for _, ch := range text {
				if ch >= '0' && ch <= '9' && len(a.code) < 8 {
					a.code += string(ch)
				}
			}
		} else {
			if a.selected {
				a.host = ""
			}
			if len(a.host)+len(text) <= 255 {
				a.host += text
				a.code, a.pin = "", ""
			}
			if strings.Contains(a.host, "#") {
				a.host, _, _ = strings.Cut(a.host, "#")
				a.focus = "code"
			}
		}
		a.status = ""
		a.selected = false
		return
	}
	switch key {
	case "all":
		a.selected = true
	case "code", "host":
		a.focus = key
		a.selected = false
	case "tab":
		if a.focus == "code" {
			a.focus = "host"
		} else {
			a.focus = "code"
		}
		a.selected = true
	case "backspace":
		target := &a.host
		if a.focus == "code" {
			target = &a.code
		} else {
			a.code, a.pin = "", ""
		}
		if a.selected {
			*target = ""
		} else if len(*target) > 0 {
			_, n := utf8.DecodeLastRuneInString(*target)
			*target = (*target)[:len(*target)-n]
		}
		a.selected = false
		a.status = ""
	case "inputOption", "displayOption":
		if a.canReceiveInput {
			if key == "displayOption" {
				a.side = ""
			} else if a.side == "" {
				a.side = input.Right
				if p := a.savedInput; p != nil {
					a.side, a.swapCommand = p.Side, p.SwapCommand
				}
			}
			a.status = ""
		}
	case "left", "right":
		delta := 1
		if key == "left" {
			delta = -1
		}
		if a.side != "" {
			i := slices.Index(inputSides, a.side)
			a.side = inputSides[(i+len(inputSides)+delta)%len(inputSides)]
		} else {
			a.index = (a.index + len(protocol.Modes) + delta) % len(protocol.Modes)
		}
	case "swapCommand":
		if a.side != "" {
			a.swapCommand = !a.swapCommand
		}
	case "retina":
		if protocol.Modes[a.index].Width >= 2560 {
			a.retina = !a.retina
		}
	case "return", "connect":
		if a.side == "" || e.Kind == "click" {
			a.start()
		}
	}
}
func modePath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Remote Screen Viewer", "playback")
}
func savedMode() string {
	if p := modePath(); p != "" {
		if data, err := os.ReadFile(p); err == nil && (string(data) == "desktop" || string(data) == "video") {
			return string(data)
		}
	}
	return "auto"
}
func saveMode(m string) {
	if p := modePath(); p != "" && os.MkdirAll(filepath.Dir(p), 0700) == nil {
		_ = os.WriteFile(p, []byte(m), 0600)
	}
}
func modeTitle(s string) string {
	switch s {
	case "desktop":
		return "Desktop"
	case "video":
		return "Smooth video"
	default:
		return "Auto"
	}
}
func resolution(m protocol.Mode) string { return fmt.Sprintf("%d × %d", m.Width, m.Height) }
