package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/godbus/dbus/v5"
)

func captureChild() bool { return false }

func capture(ctx context.Context, slot int, m mode, out *streamOutput) error {
	// Older PipeWire plugins may only support a composited cursor.
	metadata := os.Getenv("REMOTE_SCREEN_EMBED_CURSOR") != "1"
	cursorMode := uint32(1)
	if metadata {
		cursorMode = 2
	}
	// Each connection owns one Mutter session. Closing it on any exit also
	// releases the monitor if Start or PipeWire negotiation was interrupted.
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return errors.New("Run the host inside a GNOME Wayland desktop session.")
	}
	defer bus.Close()
	const api = "org.gnome.Mutter.ScreenCast"
	const sessionAPI = api + ".Session"
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	root := bus.Object(api, "/org/gnome/Mutter/ScreenCast")
	var session, stream dbus.ObjectPath
	if err = root.CallWithContext(setup, api+".CreateSession", 0, map[string]dbus.Variant{}).Store(&session); err != nil {
		return errors.New("Cannot start Mutter ScreenCast. Use a GNOME Wayland session on the host.")
	}
	obj := bus.Object(api, session)
	defer obj.Go(sessionAPI+".Stop", dbus.FlagNoReplyExpected, nil)
	props := map[string]dbus.Variant{"cursor-mode": dbus.MakeVariant(cursorMode)}
	if err = obj.CallWithContext(setup, sessionAPI+".RecordVirtual", 0, props).Store(&stream); err != nil {
		return errors.New("Mutter could not create a virtual monitor. Check the host's GNOME version.")
	}
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	defer bus.RemoveSignal(signals)
	if err = bus.AddMatchSignalContext(setup, dbus.WithMatchSender(api), dbus.WithMatchObjectPath(stream), dbus.WithMatchMember("PipeWireStreamAdded")); err != nil {
		return errors.New("Failed to subscribe to the PipeWire stream.")
	}
	if err = obj.CallWithContext(setup, sessionAPI+".Start", 0).Err; err != nil {
		return errors.New("GNOME refused to start the virtual monitor.")
	}
	for {
		select {
		case <-setup.Done():
			return errors.New("GNOME did not provide a PipeWire stream.")
		case sig := <-signals:
			if sig == nil {
				return errors.New("GNOME session ended.")
			}
			if sig.Path != stream || sig.Name != api+".Stream.PipeWireStreamAdded" || len(sig.Body) != 1 {
				continue
			}
			node, ok := sig.Body[0].(uint32)
			if !ok {
				return errors.New("Invalid PipeWire node.")
			}
			pipeline := fmt.Sprintf("pipewiresrc path=%d do-timestamp=true keepalive-time=500 ! video/x-raw,width=%d,height=%d,framerate=0/1,max-framerate=60/1", node, m.Width, m.Height)
			if metadata {
				pipeline += " ! tee name=t t. ! appsink name=pointer max-buffers=1 drop=true sync=false async=false t."
			}
			return gstStream(ctx, m, out, gstSource{pipeline: pipeline, metadata: metadata, encoders: platformEncoders()})
		}
	}
}
