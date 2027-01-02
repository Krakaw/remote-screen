package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"remote-screen/internal/input"
	"remote-screen/internal/viewer"
)

// Host is one in-process server owned by the desktop window. A paired Mac
// restores this role when the app starts without an explicit subcommand.
type Host interface {
	Info() HostInfo
	OpenDashboard() error
	Errors() <-chan error
	Stop()
}

type HostInfo struct {
	Addresses                    []string
	Code, Fingerprint, Dashboard string
	Name                         string
	Connected                    int
	Inputs                       []input.Status
	InputError                   string
}

// ShowSettings opens native preferences on platforms that provide them.
var ShowSettings func()

type StartHost func() (Host, error)

func (a *app) hostAction(key string) {
	switch a.phase {
	case choose:
		if a.installed {
			a.quit = key == "quitUpdated"
			return
		}
		if a.installing != nil {
			return
		}
		switch key {
		case "update":
			if a.release.Tag == "" {
				return
			}
			ctx, cancel := context.WithCancel(a.ctx)
			ch := make(chan error, 1)
			a.installing, a.cancelUpdate, a.status = ch, cancel, ""
			go func() { ch <- a.release.Install(ctx) }()
		case "viewer":
			a.phase, a.focus, a.status = setup, "host", ""
			if a.host != "" {
				a.focus = "code"
			}
		case "startHost":
			h, err := a.startHost()
			if err != nil {
				a.status = err.Error()
				return
			}
			a.server = h
			a.info = h.Info()
			a.address = 0
			a.phase, a.status = hosting, ""
		}
	case hosting, confirmStop:
		switch key {
		case "approveInput", "stopInput":
			if h, ok := a.server.(interface{ ControlInput(int, bool) }); ok && len(a.info.Inputs) != 0 {
				// Act on the PC that was on screen, even if the list has since changed.
				h.ControlInput(a.inputID, key == "approveInput")
				a.refresh = time.Time{}
			}
		case "nextInput":
			if list := a.info.Inputs; len(list) != 0 {
				next := slices.IndexFunc(list, func(s input.Status) bool { return s.ID == a.inputID }) + 1
				a.showCode = !a.showCode && next == len(list)
				if !a.showCode {
					a.inputID = list[next%len(list)].ID
				}
			}
		case "dashboard":
			if err := a.server.OpenDashboard(); err != nil {
				a.status = "Open " + a.info.Dashboard + " on this computer."
			}
		case "nextAddress":
			a.address = (a.address + 1) % len(a.info.Addresses)
		case "stopHost":
			if info := a.server.Info(); (info.Connected > 0 || len(info.Inputs) != 0) && a.phase != confirmStop {
				a.phase = confirmStop
			} else {
				a.endHost("")
			}
		case "keepHost", "escape":
			a.phase = hosting
		}
	}
}

// Release native controls on the UI thread before stopping a host on a worker.
func (a *app) detachHost() Host {
	h := a.server
	a.server = nil
	if ui, ok := h.(interface{ CloseUI() }); ok {
		ui.CloseUI()
	}
	return h
}

func (a *app) endHost(message string) {
	h := a.detachHost()
	a.info = HostInfo{}
	a.phase, a.status, a.dirty = stoppingHost, message, true
	ch := make(chan struct{})
	a.stopped = ch
	go func() { h.Stop(); close(ch) }()
}

func (a *app) updateHost(now time.Time) {
	if a.server != nil {
		select {
		case err := <-a.server.Errors():
			a.endHost(err.Error())
			return
		default:
		}
		if !now.Before(a.refresh) {
			a.refresh = now.Add(500 * time.Millisecond)
			info := a.server.Info()
			if info.Name != a.info.Name || info.Code != a.info.Code || info.Connected != a.info.Connected || !slices.Equal(info.Inputs, a.info.Inputs) || info.InputError != a.info.InputError {
				a.info = info
				a.dirty = true
			}
		}
	}
	select {
	case <-a.stopped:
		a.stopped = nil
		a.phase, a.dirty = choose, true
	default:
	}
}

func (a *app) closeHost() {
	if a.server != nil {
		a.detachHost().Stop()
	}
	if a.stopped != nil {
		<-a.stopped
	}
}

func (a *app) back() {
	a.phase = choose
	a.side, a.swapCommand = "", false
	a.code, a.pin, a.status = "", "", ""
	a.conn = viewer.Endpoint{}
	a.selected = false
	a.focus = "host"
}

func (p *painter) fingerprint(x, y, w int, fp string) {
	p.box(x, y, w, 102, 10, paper)
	for i := 0; i < 16 && len(fp) == 64; i++ {
		p.text(x+22+90*(i%4), y+23+20*(i/4), -15, ink, fp[i*4:i*4+4])
	}
}

func (p *painter) message(x, y, w int) {
	p.messageText(x, y, w, p.status)
}

func (p *painter) messageText(x, y, w int, text string) {
	line, rest := "", strings.TrimSpace(text)
	for rest != "" {
		word, tail, _ := strings.Cut(rest, " ")
		next := strings.TrimSpace(line + " " + word)
		if line != "" && p.measure(14, next) > w {
			break
		}
		line, rest = next, tail
	}
	p.text(x, y, 14, orange, p.clip(line, 14, w))
	p.text(x, y+19, 14, orange, p.clip(rest, 14, w))
}
