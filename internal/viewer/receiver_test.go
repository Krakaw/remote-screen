package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"remote-screen/internal/protocol"
)

var testIDR = []byte{0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x33, 0, 0, 0, 1, 0x68, 0x12, 0x34, 0, 0, 0, 1, 0x65, 0x10, 0x40}

func TestWire(t *testing.T) {
	var f struct {
		Pairing     protocol.Request
		Tile, Clear string
		Pointer     []byte
		Activity    [][4]any
	}
	data, err := os.ReadFile("../../tests/protocol.json")
	if err != nil || json.Unmarshal(data, &f) != nil {
		t.Fatal("missing fixture")
	}
	if f.Pairing.Code != "00341234" || f.Pairing.Mode.Count() != 70 || !f.Pairing.Retina || !f.Pairing.Regions {
		t.Fatal(f.Pairing)
	}
	id, n, ok := protocol.Header(f.Tile)
	if !ok || n != 8 || f.Pairing.Rect(id) != image.Rect(2304, 1536, 2560, 1600) || protocol.TileHeader(id, 0) != f.Clear {
		t.Fatal("wrong tile")
	}
	p, ok := protocol.ReadPointer(f.Pointer)
	if !ok || p.Y != -1 || p.X != 42 || !bytes.Equal(p.Bytes(), f.Pointer) {
		t.Fatal(p)
	}
	d := NewDisplay("auto")
	d.point(f.Pointer)
	d.point(protocol.Pointer{Serial: 1, X: 99}.Bytes())
	d.point(f.Pointer)
	if d.Poll(time.Now()).Pointer.X != 99 {
		t.Fatal("stale cursor")
	}
	var policy policy
	for _, row := range f.Activity {
		policy.sample(time.Duration(row[0].(float64))*time.Millisecond, int(row[1].(float64)), int(row[2].(float64)))
		if policy.video != row[3].(bool) || policy.effective("desktop") != "desktop" || policy.effective("video") != "video" {
			t.Fatal(row)
		}
	}
}

func TestAssembler(t *testing.T) {
	au := append(bytes.Clone(testIDR), bytes.Repeat([]byte{0x42}, 85)...)
	pay := &codecs.H264Payloader{}
	pieces := pay.Payload(36, au)
	if len(pieces) != 4 {
		t.Fatal(len(pieces))
	}
	var a assembler
	now := time.Now()
	packet := func(i int) *rtp.Packet {
		return &rtp.Packet{Header: rtp.Header{Timestamp: 123, SequenceNumber: uint16(65534 + i), Marker: i == 3}, Payload: pieces[i]}
	}
	for _, i := range []int{1, 0, 1, 3, 3} {
		frames, lost := a.push(packet(i), now)
		if lost != 0 || len(frames) != 0 {
			t.Fatal("partial frame emitted")
		}
	}
	frames, lost := a.push(packet(2), now)
	if lost != 0 || len(frames) != 1 || !frames[0].key || !bytes.Equal(frames[0].data, au) {
		t.Fatal("failed reordered IDR across wrap")
	}
	if a.expired(now.Add(10*time.Second), time.Second) {
		t.Fatal("idle desktop counted as lost frame")
	}
	// Missing FU fragment must discard the dependency chain.
	a.reset()
	for _, i := range []int{0, 1, 3} {
		a.push(packet(i), now)
	}
	if a.expired(now.Add(20*time.Millisecond), 30*time.Millisecond) || !a.expired(now.Add(60*time.Millisecond), 30*time.Millisecond) {
		t.Fatal("bad gap deadline")
	}
	if f, _ := a.push(packet(2), now); len(f) != 0 {
		t.Fatal("late fragment accepted")
	}
	for i := 0; i < 4; i++ {
		frames, _ = a.push(packet(i), now)
	}
	if len(frames) != 1 || !bytes.Equal(frames[0].data, au) {
		t.Fatal("failed IDR recovery")
	}
	for _, p := range [][]byte{{28, 0x45, 1}, {24, 0, 4, 5}, {28, 0x85}, {0x80}, {24, 0, 0}, nil} {
		if new(assembler).add(p) {
			t.Fatalf("accepted malformed payload %v", p)
		}
	}
}

func TestPlayout(t *testing.T) {
	now := time.Now()
	var c clock
	start := c.deadline(0xfffffff0, now, 30*time.Millisecond)
	after := c.deadline(0xfffffff0+900-1<<32, now.Add(12*time.Millisecond), 30*time.Millisecond)
	if delta := after.Sub(start); delta < 10*time.Millisecond || delta > 11*time.Millisecond {
		t.Fatal(delta)
	}
	if at := c.deadline(500, now.Add(time.Minute), 30*time.Millisecond); at != now.Add(time.Minute+30*time.Millisecond) {
		t.Fatal("failed idle rebase")
	}
	d := NewDisplay(protocol.Auto)
	size := protocol.Mode{Width: 256, Height: 256}
	freed := 0
	for i := range 10 {
		d.enqueue(&Frame{Size: size, due: now.Add(time.Duration(i) * time.Millisecond), Release: func() { freed++ }}, "test", time.Millisecond)
	}
	if d.Stats().Depth != 8 || freed != 2 {
		t.Fatal("queue unbounded")
	}
	if d.Poll(now).Frame != nil {
		t.Fatal("early presentation")
	}
	u := d.Poll(now.Add(20 * time.Millisecond))
	if u.Frame == nil || freed != 9 || d.Stats().Dropped != 9 {
		t.Fatalf("expected newest surface, freed %d", freed)
	}
	u.Frame.Close()
	d.Close()
	if freed != 10 {
		t.Fatal("surface leaked")
	}
}

func TestOverlay(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 256, 64))); err != nil {
		t.Fatal(err)
	}
	if decodePNG(encoded.Bytes(), image.Pt(1, 1)) != nil {
		t.Fatal("wrong PNG size accepted")
	}
	d := NewDisplay("desktop")
	d.enqueue(&Frame{Size: protocol.Mode{Width: 2560, Height: 1600}}, "mock", 0)
	o := newOverlays(d)
	data := encoded.Bytes()
	o.message(true, []byte(protocol.TileHeader(69, len(data))))
	o.message(false, data[:8])
	o.message(true, []byte("tile 68 0"))
	o.message(false, data[8:])
	if len(o.pending) != 1 {
		t.Fatal("unrelated clear cancelled transfer")
	}
	o.message(true, []byte("tile 69 0"))
	if len(o.pending) != 0 {
		t.Fatal("stale decode job")
	}
	o.message(true, []byte("tile 70 10"))
	if o.part != nil {
		t.Fatal("out of bounds tile")
	}
	o.message(true, []byte("tile 68 2"))
	o.message(false, []byte("abc"))
	if o.part != nil {
		t.Fatal("oversize chunk")
	}
	o.message(true, []byte(protocol.TileHeader(69, len(data))))
	o.message(false, data)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); o.run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(time.Second)
	for d.Stats().Tiles != 1 {
		if time.Now().After(deadline) {
			t.Fatal("tile not decoded")
		}
		time.Sleep(time.Millisecond)
	}
	o.close()
	if d.Stats().Tiles != 0 {
		t.Fatal("tile survived channel close")
	}
}

func FuzzRTP(f *testing.F) {
	f.Add([]byte{0x78, 0, 1, 0x67}, uint16(65535))
	f.Add([]byte{0x7c, 0x85, 1}, uint16(3))
	f.Fuzz(func(t *testing.T, b []byte, n uint16) {
		if len(b) > 4096 {
			return
		}
		var a assembler
		a.add(b)
		a.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: n, Marker: true}, Payload: b}, time.Now())
	})
}

func FuzzDetail(f *testing.F) {
	f.Add("tile 69 10", []byte("test"))
	f.Add("4194305", []byte{})
	f.Fuzz(func(t *testing.T, h string, b []byte) {
		o := newOverlays(NewDisplay("auto"))
		o.message(true, []byte(h))
		o.message(false, b)
		if o.part != nil && len(o.part.data) > protocol.MaxStillBytes {
			t.Fatal("unbounded overlay")
		}
	})
}

func TestReplacementAndLateTile(t *testing.T) {
	d := NewDisplay("auto")
	defer d.Close()
	size := protocol.Mode{Width: 2560, Height: 1600}
	d.enqueue(&Frame{Size: size}, "mock", 0)
	d.Poll(time.Now()).Frame.Close()
	o := newOverlays(d)
	_, gen := d.geometry()
	for _, id := range []int{68, 69} {
		d.patch(id, image.NewRGBA(image.Rect(0, 0, 256, 64)), gen)
	}
	d.Poll(time.Now())
	o.message(true, []byte("tile 69 16"))
	o.message(false, []byte("first"))
	u := d.Poll(time.Now())
	if u.Reset || len(u.Patches) != 1 || u.Patches[0].ID != 69 || u.Patches[0].Image != nil {
		t.Fatal("replacement did not expose underlying video")
	}
	o.message(true, []byte("tile 69 0"))
	o.message(false, []byte("cancelled"))
	if d.Stats().Tiles != 1 || !d.visible[68] || d.Poll(time.Now()).Reset {
		t.Fatal("late chunk cleared an adjacent tile")
	}
	d.enqueue(&Frame{Size: protocol.Modes[0], due: time.Now().Add(time.Second)}, "mock", 0)
	d.patch(1, image.NewRGBA(image.Rect(0, 0, 256, 256)), gen)
	_, next := d.geometry()
	d.patch(2, image.NewRGBA(image.Rect(0, 0, 256, 256)), next)
	if u := d.Poll(time.Now()); !u.Reset || len(u.Patches) > 0 {
		t.Fatal("tiles drawn against old geometry")
	}
	u = d.Poll(time.Now().Add(2 * time.Second))
	if len(u.Patches) != 1 || u.Patches[0].ID != 2 || u.Frame == nil {
		t.Fatal("stale completion or missing patch")
	}
	u.Frame.Close()
}

func TestLegacyStill(t *testing.T) {
	d := NewDisplay("desktop")
	defer d.Close()
	pic := image.NewRGBA(image.Rect(0, 0, 64, 64))
	// High contrast single-pixel stripes should survive the PNG path exactly.
	for i := 0; i < len(pic.Pix); i += 4 {
		pic.Pix[i] = byte(i / 4 % 2 * 255)
		pic.Pix[i+3] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	d.enqueue(&Frame{Size: protocol.Mode{Width: 64, Height: 64}}, "mock", 0)
	d.Poll(time.Now()).Frame.Close()
	o := newOverlays(d)
	o.message(true, []byte(strconv.Itoa(b.Len())))
	o.message(false, b.Bytes())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); o.run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(time.Second)
	for d.Stats().Tiles == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no still received")
		}
		time.Sleep(time.Millisecond)
	}
	u := d.Poll(time.Now())
	if len(u.Patches) != 1 || u.Patches[0].ID != protocol.Full || !bytes.Equal(u.Patches[0].Image.Pix, pic.Pix) {
		t.Fatal("full image mismatch")
	}
	o.message(true, []byte("0"))
	if d.Stats().Tiles != 0 {
		t.Fatal("still survived clear")
	}
}

func TestRejectInvalidLengths(t *testing.T) {
	for _, bad := range []string{"", " 1", "1 ", "-0", "+1", "4194305", "tile -1 2", "tile 1 -0", "tile 1 307201", "tile 1024 2", "tile 2 3 extra"} {
		if _, _, ok := protocol.Header(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFullscreenScaleChange(t *testing.T) {
	d := NewDisplay(protocol.Desktop)
	initial := protocol.Screen{Mode: protocol.Mode{Width: 2560, Height: 1440}}
	full := initial
	full.Retina = true
	d.SetFullscreen(full)
	if d.target(initial) != full {
		t.Fatal("ignored Retina change")
	}
	d.enqueue(&Frame{Size: initial.Mode}, "test", 0)
	d.Poll(time.Now()).Frame.Close()
	_, gen := d.geometry()
	d.patch(0, image.NewRGBA(initial.Rect(0)), gen)
	o := newOverlays(d)
	o.message(true, []byte(protocol.ResetTiles))
	d.patch(0, image.NewRGBA(initial.Rect(0)), gen)
	if u := d.Poll(time.Now()); !u.Reset || len(u.Patches) > 0 || d.Stats().Tiles != 0 {
		t.Fatal("stale overlay after scale change")
	}
	d.SetFullscreen(protocol.Screen{})
	if d.target(initial) != initial {
		t.Fatal("failed to restore windowed scale")
	}
}

func TestHEVCAssembler(t *testing.T) {
	var au []byte
	for _, k := range []byte{32, 33, 34, 19} {
		au = append(au, 0, 0, 0, 1, k<<1, 1, 42)
	}
	au = append(au, bytes.Repeat([]byte{123}, 210)...)
	pieces := (&codecs.H265Payloader{SkipAggregation: true}).Payload(44, au)
	if len(pieces) < 6 {
		t.Fatal("missing fragments")
	}
	now := time.Now()
	a := assembler{hevc: true}
	packet := func(i int) *rtp.Packet {
		return &rtp.Packet{Header: rtp.Header{Timestamp: 10, SequenceNumber: uint16(65534 + i), Marker: i == len(pieces)-1}, Payload: pieces[i]}
	}
	// Missing middle FU, then restart with reordered parameter sets.
	for i := range pieces {
		if i != 4 {
			if frames, _ := a.push(packet(i), now); len(frames) != 0 {
				t.Fatal("emitted partial frame")
			}
		}
	}
	if !a.expired(now.Add(time.Second), 30*time.Millisecond) {
		t.Fatal("missing FU did not expire")
	}
	for _, i := range []int{1, 0, 3, 2} {
		a.push(packet(i), now)
	}
	for i := 4; i < len(pieces); i++ {
		frames, lost := a.push(packet(i), now)
		if lost != 0 {
			t.Fatal("lost valid fragment")
		}
		if i == len(pieces)-1 && (len(frames) != 1 || !frames[0].key || !bytes.Equal(frames[0].data, au)) {
			t.Fatal("incorrect reassembled HEVC frame")
		}
	}
	for _, bad := range [][]byte{{98, 1, 0x53, 3}, {98, 1, 0xd3, 4}, {98, 1, 0x93}, {96, 1, 1}, {64, 0, 2}, {0x80, 1, 1}, {1}, nil} {
		a.reset()
		if a.add(bad) {
			t.Fatalf("accepted invalid HEVC packet %v", bad)
		}
	}
	a.reset()
	if !a.add([]byte{98, 1, 0x93, 42}) || a.add([]byte{98, 1, 0x54, 42}) {
		t.Fatal("FU type mismatch")
	}
	a.reset()
	for i := range 3 {
		p := packet(i)
		if i == 2 {
			p.Payload = []byte{38, 1, 3}
			p.Marker = true
			if frames, lost := a.push(p, now); len(frames) > 0 || lost == 0 {
				t.Fatal("accepted IDR without PPS")
			}
		} else {
			a.push(p, now)
		}
	}
}
