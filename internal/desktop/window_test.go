package desktop

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
	"remote-screen/internal/viewer/platform"
)

func TestMonitorChoice(t *testing.T) {
	for _, v := range []struct{ w, h, index int }{{1920, 1080, 3}, {2560, 1600, 6}, {2880, 1800, 6}, {3840, 2160, 5}, {1080, 1920, 7}, {0, 0, 3}} {
		if n := preferredSize(v.w, v.h); n != v.index {
			t.Errorf("%dx%d selected %v", v.w, v.h, protocol.Modes[n])
		}
	}
}

func TestForm(t *testing.T) {
	a := &app{painter: newPainter(), focus: "host", options: options{index: 3, mode: "auto"}, ctx: context.Background()}
	a.handle(platform.Event{Kind: "paste", Text: "https://127.0.0.1:8484/#00001234"})
	if a.host != "https://127.0.0.1:8484" || a.code != "00001234" || a.focus != "code" {
		t.Fatal("could not paste viewer link")
	}
	a.handle(platform.Event{Kind: "key", Text: "all"})
	a.handle(platform.Event{Kind: "paste", Text: "0022 3333"})
	if a.code != "00223333" {
		t.Fatal("leading zeros lost")
	}
	a.handle(platform.Event{Kind: "key", Text: "right"})
	if a.index != 4 {
		t.Fatal("resolution control")
	}
	for _, dims := range []image.Point{{X: 540, Y: 510}, {X: 820, Y: 640}, {X: 1920, Y: 1280}} {
		a.screen = dims
		a.scale = 1
		if dims.X == 1920 {
			a.scale = 2
		}
		for _, phase := range []phase{choose, hosting, confirmStop, stoppingHost, setup, verify, connecting, watching} {
			a.phase = phase
			a.info = HostInfo{Addresses: []string{"https://192.168.1.42:8484", "https://10.0.0.45:8484"}, Code: "00001111", Fingerprint: strings.Repeat("01234567", 8)}
			a.stats = true
			a.conn = viewer.Endpoint{Host: "localhost:8484", Fingerprint: "0000111122223333444455556666777788889999AAAABBBBCCCCDDDDEEEEFFFF"}
			a.display = viewer.NewDisplay("auto")
			rendered := a.paint()
			for id, b := range a.boxes {
				if !b.In(rendered.Rect) {
					t.Fatal("control clipped", phase, id, b, rendered.Rect)
				}
				if a.hit(b.Min.Add(b.Size().Div(2))) != id {
					t.Fatal("overlapping controls", phase, id)
				}
			}
			if phase == verify {
				a.handle(platform.Event{Kind: "key", Text: "return"})
				if a.phase != verify {
					t.Fatal("keyboard bypassed fingerprint approval")
				}
			}
		}
	}
}

type fakeHost struct {
	HostInfo
	stops, opens int
	err          chan error
}

func (f *fakeHost) Info() HostInfo       { return f.HostInfo }
func (f *fakeHost) OpenDashboard() error { f.opens++; return nil }
func (f *fakeHost) Stop()                { f.stops++ }
func (f *fakeHost) Errors() <-chan error { return f.err }

func TestSwitchRoles(t *testing.T) {
	f := &fakeHost{HostInfo: HostInfo{Addresses: []string{"https://192.168.1.42:8484", "https://10.0.0.45:8484"}, Code: "12345678", Fingerprint: strings.Repeat("01234567", 8)}, err: make(chan error, 1)}
	starts := 0
	a := app{phase: choose, painter: newPainter(), screen: image.Pt(960, 640), scale: 1, startHost: func() (Host, error) { starts++; return f, nil }}
	click := func(name string) {
		t.Helper()
		a.paint()
		b, ok := a.boxes[name]
		if !ok {
			t.Fatal("missing button", name, a.phase)
		}
		centre := b.Min.Add(b.Size().Div(2))
		a.handle(platform.Event{Kind: "click", X: centre.X, Y: centre.Y})
	}
	click("viewer")
	a.handle(platform.Event{Kind: "paste", Text: "https://127.0.0.1:8484/#00001111"})
	click("back")
	if a.phase != choose || starts != 0 || a.code != "" {
		t.Fatal("viewer started a listener or retained code")
	}
	click("startHost")
	if starts != 1 || a.phase != hosting || a.server == nil {
		t.Fatal("host failed")
	}
	click("nextAddress")
	click("dashboard")
	if a.address != 1 || f.opens != 1 {
		t.Fatal("host controls")
	}
	f.Connected = 2
	f.Code = "00123456"
	a.updateHost(time.Now())
	if a.info.Code != f.Code || a.info.Connected != 2 {
		t.Fatal("host status stale")
	}
	click("stopHost")
	if a.phase != confirmStop {
		t.Fatal("missing confirmation for active viewers")
	}
	click("keepHost")
	click("stopHost")
	click("stopHost")
	wait := func() {
		t.Helper()
		select {
		case <-a.stopped:
		case <-time.After(time.Second):
			t.Fatal("host did not stop")
		}
		a.updateHost(time.Now())
		if a.phase != choose || a.info.Code != "" || a.server != nil {
			t.Fatal("stale host state")
		}
	}
	wait()
	click("viewer")
	click("back")
	click("startHost")
	f.err <- errors.New("host stopped")
	a.updateHost(time.Now())
	wait()
	if f.stops != 2 || starts != 2 || a.status == "" {
		t.Fatal("unexpected host lifecycle")
	}
}

func TestViewerReconnectCode(t *testing.T) {
	a := app{phase: watching, options: options{host: "https://localhost:8484", code: "00123456"}}
	a.handle(platform.Event{Kind: "key", Text: "escape"})
	if a.phase != setup || a.code != "00123456" {
		t.Fatal("disconnect lost pairing code")
	}
	a.focus = "host"
	a.handle(platform.Event{Kind: "key", Text: "backspace"})
	if a.code != "" {
		t.Fatal("pairing code carried over to edited address")
	}
}

func TestFullscreenScreen(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		scale         float64
		want          protocol.Screen
	}{
		{4112, 2580, 2, protocol.Screen{Mode: protocol.Mode{Width: 4112, Height: 2580}, Retina: true}},
		{1920, 1080, 1, protocol.Screen{Mode: protocol.Mode{Width: 1920, Height: 1080}}},
		{2561, 1441, 1, protocol.Screen{Mode: protocol.Mode{Width: 2560, Height: 1440}}},
		{0, 0, 2, protocol.Screen{}},
		{8192, 4320, 2, protocol.Screen{}},
	} {
		if got := fullscreenScreen(tc.width, tc.height, tc.scale); got != tc.want {
			t.Errorf("fullscreen %dx%d at %g× got %+v, want %+v", tc.width, tc.height, tc.scale, got, tc.want)
		}
	}
}

func TestUpdateControls(t *testing.T) {
	a := app{phase: choose, painter: newPainter(), screen: image.Pt(960, 640), scale: 1}
	a.release.Tag = "v2.0.0"
	a.paint()
	if a.boxes["update"].Empty() {
		t.Fatal("missing update button")
	}
	a.installing = make(chan error)
	a.paint()
	a.hostAction("viewer")
	if len(a.boxes) != 0 || a.phase != choose {
		t.Fatal("allowed role change during installation")
	}
	a.installing = nil
	a.installed = true
	a.paint()
	if a.boxes["quitUpdated"].Empty() || len(a.boxes) != 1 {
		t.Fatal("expected quit after update")
	}
	a.hostAction("quitUpdated")
	if !a.quit {
		t.Fatal("failed to quit")
	}
}

func TestNativeSettings(t *testing.T) {
	previous := ShowSettings
	defer func() { ShowSettings = previous }()
	opened := 0
	ShowSettings = func() { opened++ }
	a := app{phase: choose, painter: newPainter(), screen: image.Pt(960, 640), scale: 1}
	a.paint()
	b := a.boxes["settings"]
	if b.Empty() {
		t.Fatal("missing Settings button")
	}
	center := b.Min.Add(b.Size().Div(2))
	a.handle(platform.Event{Kind: "click", X: center.X, Y: center.Y})
	a.handle(platform.Event{Kind: "key", Text: "settings"})
	if opened != 2 || a.phase != choose {
		t.Fatal("settings should preserve the role picker")
	}
	a.installing = make(chan error)
	a.paint()
	a.handle(platform.Event{Kind: "key", Text: "settings"})
	if opened != 2 || !a.boxes["settings"].Empty() {
		t.Fatal("opened settings while updating")
	}
}
