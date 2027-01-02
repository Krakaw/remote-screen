package desktop

import (
	"errors"
	"image"
	"testing"

	"remote-screen/internal/input"
	"remote-screen/internal/viewer/platform"
)

type testLoginItem struct {
	mode            loginMode
	writes          int
	readErr, setErr error
}

func (f *testLoginItem) read() (loginMode, error) { return f.mode, f.readErr }
func (f *testLoginItem) set(mode loginMode) error {
	f.writes++
	if f.setErr == nil {
		f.mode = mode
	}
	return f.setErr
}

func TestLoginSettingsDuringSharing(t *testing.T) {
	f := &testLoginItem{}
	a := &app{phase: sharing, canReceiveInput: true, painter: newPainter(), screen: image.Pt(960, 640), scale: 1}
	a.login.item = f
	a.inputState = input.Status{Paired: true, Ready: true, Side: input.Right}
	a.side = input.Right
	click := func(name string) {
		t.Helper()
		a.paint()
		b := a.boxes[name]
		if b.Empty() {
			t.Fatal("missing", name)
		}
		center := b.Min.Add(b.Size().Div(2))
		a.handle(platform.Event{Kind: "click", X: center.X, Y: center.Y})
	}
	click("settings")
	a.paint()
	if !a.login.open || !a.boxes["cancel"].Empty() || !a.boxes["unpair"].Empty() || !a.boxes["minimizeLogin"].Empty() || f.writes != 0 {
		t.Fatal("opening Settings should only read the current state")
	}
	click("login")
	if a.login.mode != loginOpen || f.mode != loginOpen {
		t.Fatal("did not enable start at login")
	}
	click("minimizeLogin")
	if a.login.mode != loginMinimized || f.mode != loginMinimized {
		t.Fatal("did not enable minimized launch")
	}
	// The session can change focus while the panel is open.
	a.inputState.Remote = true
	a.handle(platform.Event{Kind: "key", Text: "escape"})
	if a.login.open || a.phase != sharing || !a.inputState.Paired || !a.inputState.Ready || !a.inputState.Remote {
		t.Fatal("Settings disturbed input sharing")
	}
	a.handle(platform.Event{Kind: "key", Text: "settings"})
	if !a.login.open || a.login.mode != loginMinimized {
		t.Fatal("shortcut did not restore login preference")
	}
	click("minimizeLogin")
	if a.login.mode != loginOpen {
		t.Fatal("did not return to normal launch")
	}
	f.setErr = errors.New("cannot write")
	click("login")
	if a.login.mode != loginOpen || a.login.message == "" {
		t.Fatal("failed update changed displayed state")
	}
	f.setErr = nil
	click("login")
	if a.login.mode != loginOff || f.mode != loginOff || a.login.message != "" {
		t.Fatal("could not turn off start at login")
	}
	f.readErr = errLoginOccupied
	a.handle(platform.Event{Kind: "refresh"})
	a.paint()
	if a.login.message == "" || !a.boxes["login"].Empty() {
		t.Fatal("unavailable setting should show an explanation")
	}
	click("doneSettings")
	if a.login.open || a.phase != sharing || !a.inputState.Paired {
		t.Fatal("Done disconnected the viewer")
	}
}

func TestSettingsButtonLayout(t *testing.T) {
	a := &app{canReceiveInput: true, painter: newPainter(), options: options{index: 3}}
	a.login.item = &testLoginItem{}
	a.info = HostInfo{Addresses: []string{"https://127.0.0.1:8484"}, Code: "00000000"}
	for _, size := range []image.Point{image.Pt(540, 510), image.Pt(820, 640), image.Pt(1920, 1280)} {
		a.screen, a.scale = size, 1
		if size.X == 1920 {
			a.scale = 2
		}
		for _, phase := range []phase{choose, setup, hosting, sharing} {
			a.phase = phase
			for _, panel := range []bool{false, true} {
				a.login.open = panel
				img := a.paint()
				if panel != a.boxes["settings"].Empty() || panel == a.boxes["doneSettings"].Empty() {
					t.Fatal("unexpected Settings button visibility", phase, panel)
				}
				for name, rect := range a.boxes {
					if !rect.In(img.Bounds()) {
						t.Fatal("clipped", name, size)
					}
					for other, b := range a.boxes {
						if name != other && rect.Overlaps(b) {
							t.Fatal("overlap", name, other, size)
						}
					}
				}
			}
		}
	}
}
