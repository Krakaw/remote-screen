package desktop

import (
	"image"
	"testing"
	"time"

	"remote-screen/internal/discovery"
	"remote-screen/internal/viewer/platform"
)

func TestNearbyHosts(t *testing.T) {
	ch := make(chan discovery.Host, 4)
	a := app{phase: setup, painter: newPainter(), screen: image.Pt(540, 510), scale: 1}
	a.found = ch
	a.host, a.code, a.pin = "manual", "12345678", "saved"
	now := time.Now()
	first := discovery.Host{Address: "192.168.0.3:8484", Name: "Mac"}
	second := discovery.Host{Address: "192.168.0.4:9494", Name: "PC"}
	for _, h := range []discovery.Host{first, first, second} {
		ch <- h
		a.updateNearby(now)
	}
	if len(a.hosts) != 2 || a.host != "manual" || a.code != "12345678" || a.pin != "saved" {
		t.Fatal("discovery changed manual input or duplicated a host")
	}
	click := func(key string) {
		img := a.paint()
		b := a.boxes[key]
		if b.Empty() || !b.In(img.Bounds()) {
			t.Fatal("missing control", key)
		}
		center := b.Min.Add(b.Size().Div(2))
		a.handle(platform.Event{Kind: "click", X: center.X, Y: center.Y})
	}
	click("nextNearby")
	click("use:" + second.Address)
	if a.host != "https://"+second.Address || a.code != "" || a.pin != "" || a.focus != "code" || a.phase != setup {
		t.Fatal("unsafe selection")
	}
	ch <- second
	a.updateNearby(now.Add(time.Second))
	a.updateNearby(now.Add(discovery.Lifetime))
	if len(a.hosts) != 1 || a.hosts[0].Host != second {
		t.Fatal("incorrect expiry")
	}
	a.updateNearby(now.Add(discovery.Lifetime + time.Second))
	if len(a.hosts) != 0 || a.host != "https://"+second.Address {
		t.Fatal("expiry changed selected host")
	}
}
