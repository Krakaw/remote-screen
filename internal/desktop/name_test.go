package desktop

import (
	"image"
	"testing"

	"remote-screen/internal/identity"
	"remote-screen/internal/viewer/platform"
)

func TestRenameInSettings(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	a := &app{phase: setup, painter: newPainter(), screen: image.Pt(540, 510), scale: 1, options: options{index: 3}, focus: "code"}
	a.login.item = &testLoginItem{}
	key := func(kind, text string) { a.handle(platform.Event{Kind: kind, Text: text}) }
	key("key", "settings")
	key("key", "all")
	key("text", "Front")
	key("text", " ")
	key("text", "deskk")
	key("key", "backspace")
	if a.code != "" || a.host != "" || identity.Name() != identity.Default() {
		t.Fatal("editing leaked into pairing or applied early")
	}
	key("key", "return")
	if a.login.open || a.focus != "code" || identity.Name() != "Front-desk" {
		t.Fatal("name not saved:", identity.Name())
	}
	key("key", "settings")
	key("key", "all")
	key("key", "backspace")
	key("key", "escape")
	if identity.Name() != identity.Default() {
		t.Fatal("clearing the name did not restore the hostname")
	}
}
