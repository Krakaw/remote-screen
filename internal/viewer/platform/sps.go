package platform

import "bytes"

// roomyDPB declares one decoded picture buffer more than the stream's
// reference count. GStreamer's hardware H.264 decoders (GstH264Decoder, seen
// in 1.28) stop low-latency output once the DPB is full of references and hold
// each picture until the next one arrives. VideoToolbox streams always fill it.
// Anything unrecognized is returned unchanged.
func roomyDPB(au []byte) []byte {
	for from := 0; ; {
		i := bytes.Index(au[from:], []byte{0, 0, 1})
		if i < 0 || from+i+3 >= len(au) {
			return au
		}
		start := from + i + 3
		switch au[start] & 31 {
		case 1, 5:
			return au
		case 7:
			end := len(au)
			if n := bytes.Index(au[start:], []byte{0, 0, 1}); n >= 0 {
				end = start + n
			}
			sps := bytes.TrimRight(au[start:end], "\x00")
			fixed := roomySPS(sps)
			if fixed == nil {
				return au
			}
			out := make([]byte, 0, len(au)+2)
			out = append(out, au[:start]...)
			out = append(out, fixed...)
			return append(out, au[start+len(sps):]...)
		}
		from = start
	}
}

// roomySPS returns nil when the SPS needs no change or cannot be parsed.
func roomySPS(nal []byte) []byte {
	r := bitReader{data: bytes.ReplaceAll(nal, []byte{0, 0, 3}, []byte{0, 0})}
	r.skip(8)
	profile := r.bits(8)
	r.skip(16)
	r.ue()
	switch profile {
	case 66, 77, 88:
	case 100:
		if r.ue() == 3 {
			r.skip(1)
		}
		r.ue()
		r.ue()
		r.skip(1)
		if r.bits(1) == 1 { // scaling matrices
			return nil
		}
	default:
		return nil
	}
	r.ue()
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		return nil
	}
	refs := r.ue()
	r.skip(1)
	r.ue()
	r.ue()
	if r.bits(1) == 0 { // interlaced
		return nil
	}
	r.skip(1)
	if r.bits(1) == 1 { // cropping
		for range 4 {
			r.ue()
		}
	}
	// Without these limits decoders infer a DPB from the level.
	if r.bits(1) == 0 {
		return nil
	}
	if r.bits(1) == 1 && r.bits(8) == 255 { // aspect ratio
		r.skip(32)
	}
	if r.bits(1) == 1 { // overscan
		r.skip(1)
	}
	if r.bits(1) == 1 { // video signal
		r.skip(4)
		if r.bits(1) == 1 {
			r.skip(24)
		}
	}
	if r.bits(1) == 1 { // chroma location
		r.ue()
		r.ue()
	}
	if r.bits(1) == 1 { // timing
		r.skip(65)
	}
	hrd := false
	for range 2 {
		if r.bits(1) == 1 {
			hrd = true
			n := r.ue()
			r.skip(8)
			for i := 0; i <= n && !r.bad; i++ {
				r.ue()
				r.ue()
				r.skip(1)
			}
			r.skip(20)
		}
	}
	if hrd {
		r.skip(1)
	}
	r.skip(1)
	if r.bits(1) == 0 {
		return nil
	}
	r.skip(1)
	for range 4 {
		r.ue()
	}
	reorder := r.ue()
	pos := r.pos
	// 16 is the largest DPB H.264 allows.
	if size := r.ue(); r.bad || reorder != 0 || size > refs || refs >= 16 {
		return nil
	}

	// max_dec_frame_buffering is the last SPS field, so only the stop bit follows.
	out := append([]byte(nil), r.data[:(pos+7)/8]...)
	if pos%8 != 0 {
		out[len(out)-1] &= 0xff << (8 - pos%8)
	}
	put := func(bit int) {
		if pos%8 == 0 {
			out = append(out, 0)
		}
		out[pos/8] |= byte(bit << (7 - pos%8))
		pos++
	}
	code, width := refs+2, 0
	for code>>width > 1 {
		width++
		put(0)
	}
	for ; width >= 0; width-- {
		put(code >> width & 1)
	}
	put(1)

	escaped, zeros := make([]byte, 0, len(out)+2), 0
	for _, b := range out {
		if zeros == 2 && b <= 3 {
			escaped, zeros = append(escaped, 3), 0
		}
		escaped = append(escaped, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return escaped
}

type bitReader struct {
	data []byte
	pos  int
	bad  bool
}

func (r *bitReader) skip(n int) {
	r.pos += n
	if r.pos > len(r.data)*8 {
		r.bad = true
	}
}

func (r *bitReader) bits(n int) int {
	v := 0
	for range n {
		if r.pos >= len(r.data)*8 {
			r.bad = true
			return 0
		}
		v = v<<1 | int(r.data[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return v
}

func (r *bitReader) ue() int {
	zeros := 0
	for r.bits(1) == 0 {
		if zeros++; r.bad || zeros > 31 {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.bits(zeros)
}
