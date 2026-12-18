package main

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestMacStream(t *testing.T) {
	var input bytes.Buffer
	input.WriteString("encoder 1 0\ncursor 12 34\nvideo 6 123456\n")
	frame := []byte{0, 0, 0, 1, 0x65, '\n'}
	input.Write(frame)
	input.WriteString("still 8 0\n\x89PNG\r\n\x1a\n")
	input.WriteString("cursor -1 -1\n")
	var events []string
	out := &streamOutput{
		info: func(m mode, encoder string) {
			if m != modes[0] || encoder != "VideoToolbox (hardware)" {
				t.Fatalf("wrong mode or encoder: %v %v", m, encoder)
			}
			events = append(events, "info")
		},
		cursor: func(x, y int) {
			if x == 12 && y == 34 {
				events = append(events, "show")
			} else if x == -1 && y == -1 {
				events = append(events, "hide")
			} else {
				t.Fatal(x, y)
			}
		},
		video: func(data []byte, pts time.Duration) error {
			if !bytes.Equal(data, frame) || pts != 123456*time.Microsecond {
				t.Fatal("frame boundaries or timestamps corrupted")
			}
			events = append(events, "video")
			return nil
		},
		still: func(data []byte) {
			if string(data) != "\x89PNG\r\n\x1a\n" {
				t.Fatal("still frame corrupted")
			}
			events = append(events, "still")
		},
	}
	if err := readMacStream(&input, modes[0], out); err != io.EOF {
		t.Fatal(err)
	}
	if len(events) != 5 || events[0] != "info" || events[1] != "show" || events[2] != "video" || events[3] != "still" || events[4] != "hide" {
		t.Fatal(events)
	}
	for _, bad := range []string{"video -1 0\n", "video 999999999999 0\n", "video 6 1\nabc", "still 4194305 0\n", "still 8 0\nabc", "unknown 1 2\n"} {
		input.Reset()
		input.WriteString(bad)
		if err := readMacStream(&input, modes[0], out); err == nil || err == io.EOF {
			t.Fatal("accepted invalid frame")
		}
	}
}
