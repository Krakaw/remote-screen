package platform

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestRoomyDPB(t *testing.T) {
	// SPS from a VideoToolbox 1080p stream with four references and a DPB of four.
	sps, _ := hex.DecodeString("2742c02a898a280f0044fcb3502020207840212c")
	want, _ := hex.DecodeString("2742c02a898a280f0044fcb35020202078402134")
	unit := func(sps []byte) []byte {
		return bytes.Join([][]byte{{9, 0x10}, sps, {0x28, 0xce}, {0x25, 0x88, 0, 0, 3, 1}}, []byte{0, 0, 0, 1})
	}
	au := append([]byte{0, 0, 0, 1}, unit(sps)...)
	original := bytes.Clone(au)
	fixed := roomyDPB(au)
	if !bytes.Equal(fixed, append([]byte{0, 0, 0, 1}, unit(want)...)) {
		t.Fatalf("got %x", fixed)
	}
	if !bytes.Equal(au, original) {
		t.Fatal("input modified")
	}
	if again := roomyDPB(fixed); !bytes.Equal(again, fixed) {
		t.Fatalf("second pass changed %x", again)
	}
	for n := range sps {
		cut := append([]byte{0, 0, 1}, sps[:n]...)
		if got := roomyDPB(cut); !bytes.Equal(got, cut) {
			t.Fatalf("truncated SPS changed: %x", got)
		}
	}
	slice := []byte{0, 0, 0, 1, 0x21, 1, 2, 3}
	if got := roomyDPB(slice); !bytes.Equal(got, slice) {
		t.Fatalf("slice changed: %x", got)
	}
}
