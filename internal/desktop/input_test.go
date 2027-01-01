package desktop

import (
	"context"
	"image"
	"strings"
	"testing"

	"remote-screen/internal/input"
	"remote-screen/internal/viewer"
	"remote-screen/internal/viewer/platform"
)

type approvalHost struct {
	fakeHost
	id    int
	allow bool
}

func (h *approvalHost) ControlInput(id int, allow bool) { h.id, h.allow = id, allow }

func TestInputControls(t *testing.T) {
	a := app{painter: newPainter(), ctx: context.Background(), options: options{index: 5}, scale: 1, screen: image.Pt(540, 510)}
	if a.paint() == nil || !a.boxes["inputOption"].Empty() {
		t.Fatal("offered on unsupported viewer")
	}
	a.canReceiveInput = true
	click := func(name string) {
		t.Helper()
		a.paint()
		b := a.boxes[name]
		if b.Empty() {
			t.Fatal("missing", name)
		}
		p := b.Min.Add(b.Size().Div(2))
		a.handle(platform.Event{Kind: "click", X: p.X, Y: p.Y})
	}
	check := func() {
		t.Helper()
		img := a.paint()
		for name, b := range a.boxes {
			if !b.In(img.Bounds()) {
				t.Fatal("clipped", name)
			}
			for other, r := range a.boxes {
				if name != other && b.Overlaps(r) {
					t.Fatal("overlap", name, other)
				}
			}
		}
	}
	click("inputOption")
	check()
	if !a.boxes["retina"].Empty() || a.side != input.Right {
		t.Fatal("display options leaked into input")
	}
	click("left")
	click("swapCommand")
	if !a.swapCommand || a.side != input.Shortcut || a.index != 5 {
		t.Fatal("sharing controls changed resolution")
	}
	click("displayOption")
	check()
	if a.side != "" || a.boxes["retina"].Empty() || !a.boxes["swapCommand"].Empty() {
		t.Fatal("display choice not restored")
	}
	click("inputOption")
	a.host, a.code = "https://127.0.0.1:8484", "00000000"
	a.handle(platform.Event{Kind: "key", Text: "return"})
	if a.phase != setup || a.done != nil {
		t.Fatal("started sharing without clicking request")
	}
	connect := a.boxes["connect"]
	a.phase = verify
	a.conn = viewer.Endpoint{Host: "127.0.0.1:8484", Fingerprint: strings.Repeat("a", 64)}
	check()
	if connect.Overlaps(a.boxes["approve"]) {
		t.Fatal("double click could approve the fingerprint")
	}
	a.phase = sharing
	for _, s := range []input.Status{{}, {Pending: true, Check: "002211"}, {Side: input.Left}, {Ready: true, Side: input.Left, Remote: true}} {
		a.inputState = s
		check()
	}
	click("cancel")
	if a.phase != setup || a.side != input.Right {
		t.Fatal("lost input choice")
	}
	click("back")
	if a.side != "" || a.swapCommand {
		t.Fatal("role switch retained permissions")
	}

	h := &approvalHost{}
	a.phase, a.server = hosting, h
	a.info = HostInfo{Addresses: []string{"https://127.0.0.1"}, Code: "11223344"}
	check()
	previous := a.boxes
	a.info.Input = input.Status{ID: 25, IP: "192.168.2.12", Pending: true, Check: "001122", Side: input.Right}
	check()
	for _, b := range previous {
		if b.Overlaps(a.boxes["approveInput"]) {
			t.Fatal("approval overlaps an existing action")
		}
	}
	click("approveInput")
	if h.id != 25 || !h.allow {
		t.Fatal("wrong local approval")
	}
	a.info.Input.Pending = false
	a.info.Input.Ready = true
	h.Input = a.info.Input
	check()
	click("stopInput")
	if h.id != 25 || h.allow {
		t.Fatal("cannot stop")
	}
	click("stopHost")
	if a.phase != confirmStop {
		t.Fatal("shutdown ignored the input session")
	}
}
