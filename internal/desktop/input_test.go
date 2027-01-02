package desktop

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"testing"

	"remote-screen/internal/input"
	"remote-screen/internal/privatefile"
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
	a.info.Inputs = []input.Status{{ID: 25, IP: "192.168.2.12", Pending: true, Check: "001122", Side: input.Right}}
	check()
	approve := a.boxes["approveInput"]
	for _, b := range previous {
		if b.Overlaps(approve) {
			t.Fatal("approval overlaps an existing action")
		}
	}
	click("approveInput")
	if h.id != 25 || !h.allow {
		t.Fatal("wrong local approval")
	}
	a.info.Inputs = []input.Status{{ID: 25, Ready: true, Side: input.Right}}
	h.Inputs = a.info.Inputs
	check()
	click("stopInput")
	if h.id != 25 || h.allow {
		t.Fatal("cannot stop")
	}

	// Page through two PCs and back to the code needed to pair another.
	a.info.Inputs = []input.Status{
		{ID: 31, Name: "left-pc", Side: input.Left, Paired: true, Ready: true, Remote: true},
		{ID: 32, Name: "right-pc", Side: input.Right, Paired: true, Ready: true},
	}
	check()
	for _, want := range []int{32, 0, 31, 32} {
		if s := a.shownInput(); want == 0 && s != nil || want != 0 && (s == nil || s.ID != want) {
			t.Fatal("wrong screen", want, s)
		}
		for name, b := range a.boxes {
			if b.Overlaps(approve) {
				t.Fatal("a new request could be approved by a click on", name)
			}
		}
		click("nextInput")
		check()
	}
	if a.shownInput() != nil {
		t.Fatal("no way back to the pairing code")
	}
	a.info.Inputs = append(a.info.Inputs, input.Status{ID: 33, Pending: true, Check: "001122", Side: input.Above})
	check()
	if a.inputID != 33 || a.boxes["approveInput"].Empty() {
		t.Fatal("request hidden behind a paired PC")
	}
	a.info.Inputs = a.info.Inputs[:2]
	check()
	click("nextInput")
	click("nextInput")
	a.paint()
	a.info.Inputs = a.info.Inputs[1:] // the PC on screen leaves before the click
	b := a.boxes["stopInput"]
	a.handle(platform.Event{Kind: "click", X: b.Min.X + 5, Y: b.Min.Y + 5})
	if h.id != 31 || h.allow {
		t.Fatal("unpaired a PC that was not on screen", h.id)
	}
	click("stopHost")
	if a.phase != confirmStop {
		t.Fatal("shutdown ignored the input session")
	}
}

func TestPairedViewerControls(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	pair := viewer.InputPair{Address: "127.0.0.1:8484", HostKey: strings.Repeat("ab", 32),
		Side: input.Above, SwapCommand: true, Seed: make([]byte, 32)}
	path, err := privatefile.Path("Remote Screen Viewer", "input-mac.json")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(pair)
	if err := privatefile.Create(path, data); err != nil {
		t.Fatal(err)
	}

	// Cancel networking to exercise only the window lifecycle.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := &app{canReceiveInput: true, ctx: ctx, painter: newPainter(), options: options{index: 3}, screen: image.Pt(540, 510), scale: 1}
	a.host = "https://127.0.0.1:8484"
	a.restorePair(false)
	if a.phase != setup || a.done != nil || a.side != "" {
		t.Fatal("paired viewer intercepted explicit display launch")
	}
	a.host = ""
	a.restorePair(false)
	if a.phase != sharing || a.side != pair.Side || !a.swapCommand || !a.inputState.Paired ||
		a.code != "" || a.pin != "" || a.inputState.Pending {
		t.Fatal("saved input was not restored")
	}
	check := func(names ...string) {
		t.Helper()
		for _, scale := range []int{1, 2} {
			a.screen, a.scale = image.Pt(540*scale, 510*scale), float64(scale)
			img := a.paint()
			for _, name := range names {
				if a.boxes[name].Empty() {
					t.Fatal("missing", name)
				}
			}
			for id, rect := range a.boxes {
				if !rect.In(img.Bounds()) || a.hit(rect.Min.Add(rect.Size().Div(2))) != id {
					t.Fatal("bad paired control", id)
				}
				if id == "host" || id == "code" || id == "approve" {
					t.Fatal("offered another pairing", id)
				}
			}
		}
	}
	click := func(name string) {
		b := a.boxes[name]
		p := b.Min.Add(b.Size().Div(2))
		a.handle(platform.Event{Kind: "click", X: p.X, Y: p.Y})
	}
	check("cancel", "unpair")
	a.inputState.Ready, a.inputState.Offline = true, false
	check("cancel", "unpair")
	a.handle(platform.Event{Kind: "sleep"})
	a.finish(<-a.done)
	if a.phase != sharing || !a.inputState.Paired || a.inputState.Remote {
		t.Fatal("sleep forgot the pairing or remote focus was retained")
	}
	a.handle(platform.Event{Kind: "key", Text: "escape"})
	a.finish(<-a.done)
	if a.savedInput == nil || a.phase != setup {
		t.Fatal("pause removed saved pairing")
	}
	check("unpair", "connect", "displayOption", "swapCommand", "left", "right")
	click("connect")
	if a.phase != sharing || !a.inputState.Paired {
		t.Fatal("resume asked for a code")
	}
	check("cancel", "unpair")
	click("unpair")
	a.finish(<-a.done)
	if a.phase != disconnecting || !a.removingPair {
		t.Fatal("unpair did not wait for device cleanup")
	}
	a.finish(<-a.done)
	if p, err := viewer.LoadInputPair(); p != nil || err != nil || a.phase != setup || a.savedInput != nil {
		t.Fatal("unpair did not clear trust")
	}
	a.paint()
	if a.boxes["code"].Empty() || !a.boxes["unpair"].Empty() {
		t.Fatal("could not pair again")
	}
}
