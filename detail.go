package main

import (
	"context"
	"strconv"
	"time"

	"github.com/pion/webrtc/v4"
)

// A reliable, ordered channel carries one lossless still after the screen
// settles. Changed screen content invalidates pending transfers immediately.
// Keep only a few chunks in SCTP so cursor traffic doesn't wait behind a PNG.
type detailSender struct {
	channel *webrtc.DataChannel
	active  bool // accessed only by the capture reader
	changes chan []byte
}

func newDetails(pc *webrtc.PeerConnection) (*detailSender, error) {
	channel, err := pc.CreateDataChannel("detail", nil)
	if err != nil {
		return nil, err
	}
	return &detailSender{channel: channel, changes: make(chan []byte, 1)}, nil
}

// All changes come from the serial capture reader.
func (d *detailSender) publish(png []byte) {
	if !d.active && png == nil {
		return
	}
	d.active = png != nil
	select {
	case <-d.changes:
	default:
	}
	d.changes <- png
}

func (d *detailSender) run(ctx context.Context) {
	var next []byte
	for {
		select {
		case <-ctx.Done():
			return
		case next = <-d.changes:
		}
		// The channel opens asynchronously after the video transport.
		for d.channel.ReadyState() != webrtc.DataChannelStateOpen {
			select {
			case <-ctx.Done():
				return
			case next = <-d.changes:
			case <-time.After(25 * time.Millisecond):
			}
		}
		// Each transfer begins with a byte count. Zero clears any partial or
		// displayed image. A later count also supersedes an incomplete transfer.
		if err := d.channel.SendText(strconv.Itoa(len(next))); err != nil {
			return
		}
		for len(next) > 0 && len(d.changes) == 0 && ctx.Err() == nil {
			if d.channel.BufferedAmount() > 48<<10 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(3 * time.Millisecond):
				}
				continue
			}
			n := min(len(next), 12<<10)
			if err := d.channel.Send(next[:n]); err != nil {
				return
			}
			next = next[n:]
		}
	}
}
