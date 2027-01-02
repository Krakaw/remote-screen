package desktop

import (
	"context"
	"runtime"
	"time"

	"remote-screen/internal/input"
	"remote-screen/internal/viewer"
)

// A remembered pairing is also the user's last choice of role. Explicit
// display launches still take precedence over input sharing.
func (a *app) restorePair(chooseRole bool) {
	if runtime.GOOS == "darwin" && chooseRole {
		if pairs, err := input.LoadHostPairs(); err != nil {
			a.status = "Could not read the saved input viewers."
		} else if len(pairs) > 0 {
			a.hostAction("startHost")
		}
		return
	}
	if !a.canReceiveInput {
		return
	}
	a.loadPair()
	if a.savedInput == nil || a.side == "" && (a.code != "" || a.host != "") {
		return
	}
	if a.host != "" {
		address, _, _ := viewer.ParseAddress(a.host)
		if address != a.savedInput.Address {
			a.status = "Unpair your saved Mac before pairing a different one."
			return
		}
	}
	if a.side == "" {
		a.side = a.savedInput.Side
	}
	a.swapCommand = a.savedInput.SwapCommand
	a.resumePair()
}

func (a *app) loadPair() {
	pair, err := viewer.LoadInputPair()
	a.savedInput = pair
	if err != nil {
		a.status = err.Error()
	}
}

func (a *app) resumePair() {
	p := a.savedInput
	a.host, a.code, a.pin, a.status = "https://"+p.Address, "", "", ""
	a.conn = viewer.Endpoint{Host: p.Address}
	a.inputState = input.Status{Paired: true, Offline: true, Side: a.side, Name: p.Name, IP: p.Address}
	a.connect("")
}

// Let the receiver release any held input before destroying its identity.
func (a *app) unpair() {
	if a.done != nil {
		a.forgetAfterStop = true
		a.disconnect("")
		return
	}
	a.code, a.pin = "", ""
	if a.savedInput == nil {
		return
	}
	p := *a.savedInput
	a.phase, a.dirty = disconnecting, true
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	done := make(chan result, 1)
	a.stop, a.done = cancel, done
	a.removingPair = true
	go func() { done <- result{err: p.Unpair(ctx)} }()
}
