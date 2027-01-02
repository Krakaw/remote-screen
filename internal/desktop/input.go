package desktop

import (
	"cmp"

	"remote-screen/internal/identity"
	"remote-screen/internal/input"
)

var inputSides = []string{input.Right, input.Below, input.Left, input.Above, input.Shortcut}

func sideName(side string) string {
	switch side {
	case input.Left:
		return "Left"
	case input.Right:
		return "Right"
	case input.Above:
		return "Above"
	case input.Below:
		return "Below"
	default:
		return "Shortcut only"
	}
}

func (p *painter) inputOptions(x, y, w int) {
	a, b := ink, white
	bgA, bgB := paper, charcoal
	if p.side == "" {
		a, b, bgA, bgB = b, a, bgB, bgA
	}
	p.button("displayOption", x, y-27, 148, 41, "Extra monitor", a, bgA)
	p.button("inputOption", x+155, y-27, w-155, 41, "Share mouse and keyboard", b, bgB)
}

func (p *painter) inputFocus(x, y, w int, state input.Status, elsewhere string) {
	label, fg, bg := elsewhere, ink, paper
	if state.Remote {
		label, fg, bg = "Controlling the PC", 0x1d654b, 0xe5f4ec
	}
	p.box(x, y, w, 62, 10, bg)
	side := sideName(state.Side)
	sideWidth := p.measure(14, side)
	p.text(x+17, y+38, -19, fg, p.clip(label, -19, w-44-sideWidth))
	p.text(x+w-17-sideWidth, y+37, 14, fg, side)
	help := map[string]string{
		input.Right:    "Push through the Mac’s right edge to enter the PC.",
		input.Left:     "Push through the Mac’s left edge to enter the PC.",
		input.Above:    "Push through the Mac’s top edge to enter the PC.",
		input.Below:    "Push through the Mac’s bottom edge to enter the PC.",
		input.Shortcut: "Edge switching is off for this connection.",
	}[state.Side]
	if state.Remote && state.Side != input.Shortcut {
		help = "Push back through the same edge to return."
		if state.Relative {
			help = "Use the shortcut to return on this desktop."
		}
	}
	p.text(x, y+94, 14, ink, help)
	p.text(x, y+119, 14, ink, "Press Ctrl + Option + Space on the Mac to switch.")
}

func (p *painter) viewerInput(x, y, w int) {
	s := p.inputState
	title, action := "Requesting sharing…", "Cancel"
	switch {
	case s.Pending:
		title = "Check the request on the Mac"
		p.text(x, y+98, 15, ink, "Compare this number with the Mac’s host window")
		if s.Remember {
			p.text(x, y+121, 15, ink, "to pair once and reconnect automatically.")
		} else {
			p.text(x, y+121, 15, ink, "or dashboard before approving the request.")
		}
		p.box(x, y+150, w, 71, 10, paper)
		p.text(x+(w-p.measure(-30, s.Check))/2, y+196, -30, ink, s.Check)
	case s.Paired && s.Offline:
		title = "Reconnecting to the Mac…"
		p.text(x, y+105, -18, ink, "Your pairing is saved.")
		p.text(x, y+136, 15, ink, "Sharing resumes when both devices are ready.")
		p.text(x, y+160, 15, ink, "Control will start on the Mac.")
		if s.Error != "" {
			p.messageText(x, y+215, w, s.Error)
		}
	case s.Ready:
		title, action = "Sharing mouse and keyboard", "Stop sharing"
		p.inputFocus(x, y+81, w, s, "Controlling the Mac")
		p.text(x, y+241, 14, muted, "Minimize this window to use your own apps.")
	case s.Side != "":
		title = "Allow input on this PC"
		p.text(x, y+101, 15, ink, "If prompted, allow remote interaction with both")
		p.text(x, y+124, 15, ink, "the pointer and keyboard.")
	}
	p.text(x, y+11, -23, ink, title)
	p.text(x, y+48, 15, muted, p.clip(identity.Label(s.Name, p.conn.Host), 15, w))
	if s.Paired {
		p.button("unpair", x, y+279, 112, 46, "Unpair", ink, paper)
		p.button("cancel", x+124, y+279, w-124, 46, "Pause sharing", white, orange)
	} else {
		p.button("cancel", x, y+279, w, 46, action, white, orange)
	}
}

// shownInput is the PC on the host screen, or nil for the pairing code. A
// request comes first. The newest PC stands in for one that has gone.
func (a *app) shownInput() *input.Status {
	list := a.info.Inputs
	var shown *input.Status
	for i := range list {
		if list[i].Pending {
			return &list[i]
		}
		if shown == nil || shown.ID != a.inputID {
			shown = &list[i]
		}
	}
	if a.showCode {
		return nil
	}
	return shown
}

func (p *painter) hostInput(x, y, w int, s input.Status) {
	p.inputID, p.showCode = s.ID, false
	name := cmp.Or(s.Name, "this PC")
	title := "Sharing with " + name
	if s.Pending {
		title = "Share with " + name + "?"
		if s.Remember {
			title = "Pair with " + name + "?"
		}
	} else if s.Offline {
		title = "Paired with " + name
	}
	p.text(x, y+11, -23, ink, p.clip(title, -23, w))
	p.text(x, y+49, 15, muted, p.clip(s.IP+" · "+sideName(s.Side), 15, w-130))
	if !s.Pending {
		next := "Next PC  ›"
		if s.ID == p.info.Inputs[len(p.info.Inputs)-1].ID {
			next = "Pair another  ›"
		}
		p.button("nextInput", x+w-122, y+28, 122, 31, next, ink, paper)
	}
	if s.Pending {
		if s.Remember {
			p.text(x, y+83, 14, ink, "Allow input on this PC when you switch. It will")
			p.text(x, y+104, 14, ink, "reconnect automatically until either side unpairs.")
		} else {
			p.text(x, y+83, 14, ink, "When you switch, the PC receives your keystrokes")
			p.text(x, y+104, 14, ink, "and clicks. Check this number on the PC first.")
		}
		p.box(x, y+121, w, 59, 10, paper)
		p.text(x+(w-p.measure(-30, s.Check))/2, y+160, -30, ink, s.Check)
		p.button("stopInput", x, y+198, 106, 46, "Decline", ink, paper)
		label := "Numbers match · Allow"
		if s.Remember {
			label = "Numbers match · Pair"
		}
		p.button("approveInput", x+118, y+198, w-118, 46, label, white, orange)
	} else if s.Offline {
		p.text(x, y+104, -17, ink, "Waiting for the PC")
		p.text(x, y+132, 14, ink, "It can reconnect without another code.")
		if s.Error != "" {
			p.messageText(x, y+174, w, s.Error)
		}
	} else if s.Ready {
		elsewhere := "Controlling the Mac"
		for _, other := range p.info.Inputs {
			if other.Remote {
				elsewhere = "Controlling " + cmp.Or(other.Name, other.IP)
			}
		}
		p.inputFocus(x, y+80, w, s, elsewhere)
	} else {
		p.text(x, y+113, 15, ink, "Waiting for input permissions…")
		p.text(x, y+145, 14, muted, "Allow remote interaction on the PC and Accessibility")
		p.text(x, y+165, 14, muted, "on the Mac if prompted.")
	}
	if !s.Pending {
		label := "Stop sharing"
		if s.Paired {
			label = "Unpair PC"
		}
		// Keep clear of the approve button. A request can replace this screen mid-click.
		p.button("stopInput", x, y+226, 106, 43, label, white, orange)
	}
	p.button("dashboard", x, y+280, 202, 43, "Open dashboard", ink, paper)
	p.button("stopHost", x+214, y+280, w-214, 43, "Stop hosting", ink, paper)
}
