package viewer

import (
	"encoding/binary"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"remote-screen/internal/protocol"
)

type accessUnit struct {
	data          []byte
	stamp         uint32
	received, due time.Time
	key           bool
}

type assembler struct {
	pending           map[uint16]*rtp.Packet
	rawBytes, packets int
	next              uint16
	started, fragment bool
	depacketizer      codecs.H264Packet
	unit              accessUnit
	sps, pps          bool
	first             time.Time
	missing           time.Time
}

const maxUnit = 24 << 20

func parameterStart(payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	switch payload[0] & 31 {
	case 7:
		return true
	case 24:
		return len(payload) > 3 && payload[3]&31 == 7
	case 28:
		return len(payload) > 1 && payload[1]&0x9f == 0x87
	}
	return false
}

// Drop the whole prediction chain after a hole. The host repeats parameter
// sets on each IDR, so recovery doesn't reuse stale decoder configuration.
func (a *assembler) reset() { *a = assembler{} }

func (a *assembler) push(p *rtp.Packet, now time.Time) (frames []accessUnit, lost int) {
	if len(p.Payload) == 0 {
		return
	}
	if a.pending == nil {
		a.pending = make(map[uint16]*rtp.Packet)
	}
	if !a.started {
		if !parameterStart(p.Payload) {
			if len(a.pending) < 512 {
				a.pending[p.SequenceNumber] = p
			}
			if a.missing.IsZero() {
				a.missing = now
			}
			return
		}
		a.next = p.SequenceNumber
		a.started = true
		for n := range a.pending {
			if int16(n-a.next) < 0 {
				delete(a.pending, n)
			}
		}
	}
	diff := int16(p.SequenceNumber - a.next)
	if diff < 0 {
		return
	}
	if diff > 2048 || len(a.pending) >= 512 {
		a.reset()
		if parameterStart(p.Payload) {
			frames, _ = a.push(p, now)
		}
		return frames, max(1, int(diff))
	}
	a.pending[p.SequenceNumber] = p
	for {
		q, ok := a.pending[a.next]
		if !ok {
			break
		}
		delete(a.pending, a.next)
		a.next++
		if !a.first.IsZero() && q.Timestamp != a.unit.stamp {
			a.reset()
			if parameterStart(q.Payload) {
				frames, _ = a.push(q, now)
			}
			return frames, 1
		}
		if a.first.IsZero() {
			a.first = now
			a.unit.stamp = q.Timestamp
		}
		a.rawBytes += len(q.Payload)
		a.packets++
		if a.rawBytes > maxUnit || a.packets > 32768 || !a.add(q.Payload) || q.Marker && a.fragment {
			a.reset()
			return frames, 1
		}
		if q.Marker {
			if len(a.unit.data) == 0 || a.unit.key && (!a.sps || !a.pps) {
				a.reset()
				return frames, 1
			}
			a.unit.received = now
			frames = append(frames, a.unit)
			a.first = time.Time{}
			a.rawBytes, a.packets = 0, 0
			a.unit = accessUnit{}
			a.sps, a.pps = false, false
		}
	}
	if len(a.pending) == 0 {
		a.missing = time.Time{}
	} else if a.missing.IsZero() {
		a.missing = now
	}
	return
}

// Check fragment continuity and STAP lengths before passing them to Pion.
// Incomplete assemblies expire even when the desktop goes completely quiet.
func (a *assembler) add(b []byte) bool {
	if len(b) == 0 || b[0]&0x80 != 0 {
		return false
	}
	kind := b[0] & 31
	if kind != 28 && a.fragment {
		return false
	}
	note := func(k byte) {
		switch k {
		case 5:
			a.unit.key = true
		case 7:
			a.sps = true
		case 8:
			a.pps = true
		}
	}
	switch kind {
	case 28:
		if len(b) < 3 || (b[1]&128 != 0) == a.fragment || b[1]&0xc0 == 0xc0 {
			return false
		}
		a.fragment = b[1]&0x40 == 0
		note(b[1] & 31)
	case 24:
		if len(b) < 4 {
			return false
		}
		for tail := b[1:]; len(tail) > 0; {
			if len(tail) < 3 {
				return false
			}
			n := int(binary.BigEndian.Uint16(tail))
			if n == 0 || n > len(tail)-2 {
				return false
			}
			note(tail[2] & 31)
			tail = tail[2+n:]
		}
	default:
		note(kind)
	}
	data, err := a.depacketizer.Unmarshal(b)
	if err != nil || len(a.unit.data)+len(data) > maxUnit {
		return false
	}
	a.unit.data = append(a.unit.data, data...)
	return true
}

func (a *assembler) expired(now time.Time, buffer time.Duration) bool {
	if !a.missing.IsZero() && now.Sub(a.missing) > buffer || !a.first.IsZero() && now.Sub(a.first) > max(180*time.Millisecond, buffer*3) {
		a.reset()
		return true
	}
	return false
}

type clock struct {
	stamp      uint32
	last, base time.Time
}

func (c *clock) deadline(stamp uint32, arrival time.Time, buffer time.Duration) time.Time {
	step := time.Duration(int32(stamp-c.stamp)) * time.Second / 90000
	c.base = c.base.Add(step)
	// Rebase on discontinuities. Correct slow sender/receiver clock drift
	// without copying short-term network jitter into presentation times.
	skew := arrival.Sub(c.base)
	if c.last.IsZero() || arrival.Sub(c.last) > 500*time.Millisecond || step < 0 || skew > 200*time.Millisecond || skew < -6*time.Millisecond {
		c.base = arrival
	} else {
		c.base = c.base.Add(min(time.Millisecond/8, skew/120))
	}
	c.stamp, c.last = stamp, arrival
	return c.base.Add(buffer)
}

type policy struct {
	active, quiet time.Duration
	video         bool
}

func (p *policy) sample(dt time.Duration, frames, bytes int) {
	if dt <= 0 || dt > 2*time.Second {
		p.active, p.quiet = 0, 0
		return
	}
	if time.Duration(frames)*time.Second >= 17*dt && bytes >= frames*420 {
		p.active += dt
		p.quiet = 0
	} else {
		p.quiet += dt
		p.active = 0
	}
	if p.active >= 1400*time.Millisecond {
		p.video = true
	}
	if p.quiet >= 3*time.Second {
		p.video = false
	}
}
func (p *policy) effective(pref string) string {
	if pref == protocol.Video || pref == protocol.Auto && p.video {
		return protocol.Video
	}
	return protocol.Desktop
}
