package input

import (
	"errors"
	"io"
)

// Each record is one Windows INPUT structure. The helper answers every record
// so that a refused keystroke is never mistaken for a delivered one.
const inputRecord = 40

var errRefused = errors.New("The unlock service refused the input.")

func serveUnlock(rw io.ReadWriter, locked func() bool, send func([]byte) bool) error {
	if !locked() {
		return errRefused
	}
	if _, err := rw.Write([]byte{1}); err != nil {
		return err
	}
	in := make([]byte, inputRecord)
	for {
		if _, err := io.ReadFull(rw, in); err != nil {
			return err
		}
		// Recheck every time. Once unlocked, this SYSTEM process must not be
		// usable to answer UAC prompts or drive administrator windows.
		if in[0] > 1 || in[1]|in[2]|in[3] != 0 || !locked() || !send(in) {
			return errRefused
		}
		if _, err := rw.Write([]byte{1}); err != nil {
			return err
		}
	}
}

func acknowledged(r io.Reader) error {
	var ack [1]byte
	if _, err := io.ReadFull(r, ack[:]); err != nil {
		return err
	}
	if ack[0] != 1 {
		return errRefused
	}
	return nil
}
