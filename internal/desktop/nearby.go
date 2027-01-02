package desktop

import (
	"context"
	"fmt"
	"slices"
	"time"

	"remote-screen/internal/discovery"
)

type listing struct {
	discovery.Host
	expires time.Time
}

type nearby struct {
	cancelBrowse context.CancelFunc
	found        <-chan discovery.Host
	hosts        []listing
	current      int
}

func (n *nearby) stopBrowsing() {
	if n.cancelBrowse != nil {
		n.cancelBrowse()
	}
	*n = nearby{}
}

func (a *app) updateNearby(now time.Time) {
	if a.phase != setup || a.side != "" && a.savedInput != nil {
		if a.found != nil {
			a.stopBrowsing()
		}
		return
	}
	if a.found == nil {
		ctx, cancel := context.WithCancel(a.ctx)
		ch := make(chan discovery.Host, 32)
		a.found, a.cancelBrowse = ch, cancel
		go discovery.Browse(ctx, ch)
	}
	before := len(a.hosts)
	a.hosts = slices.DeleteFunc(a.hosts, func(h listing) bool { return !now.Before(h.expires) })
	if len(a.hosts) != before {
		a.current = 0
		a.dirty = true
	}
	select {
	case h := <-a.found:
		for i, old := range a.hosts {
			if old.Address == h.Address {
				a.hosts[i] = listing{h, now.Add(discovery.Lifetime)}
				a.dirty = a.dirty || old.Host != h
				return
			}
		}
		if len(a.hosts) < 64 {
			a.hosts = append(a.hosts, listing{h, now.Add(discovery.Lifetime)})
			a.dirty = true
		}
	default:
	}
}

func (p *painter) nearbyControls(x, y, w int) {
	count := len(p.hosts)
	if count == 0 {
		p.text(x, y+25, 14, muted, "Searching the LAN… You can also paste an address.")
		return
	}
	h := p.hosts[p.current]
	width := w
	if count > 1 {
		width -= 96
		p.button("nextNearby", x+width+6, y, 90, 36, fmt.Sprintf("%d / %d  ›", p.current+1, count), ink, paper)
	}
	title := "Use " + h.Address
	if h.Name != "" {
		title += "  ·  " + p.clip(h.Name, -14, width-p.measure(-14, title+"  ·  ")-22)
	}
	p.button("use:"+h.Address, x, y, width, 36, title, ink, paper)
}

func (a *app) pickNearby(key string) bool {
	if len(a.hosts) == 0 {
		return false
	}
	h := a.hosts[a.current]
	switch key {
	case "nextNearby":
		a.current = (a.current + 1) % len(a.hosts)
	case "use:" + h.Address:
		address := "https://" + h.Address
		if a.host != address {
			a.code, a.pin = "", ""
		}
		a.host, a.focus, a.selected, a.status = address, "code", false, ""
	default:
		return false
	}
	return true
}
