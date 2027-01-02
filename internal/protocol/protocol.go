// Package protocol defines the wire format shared by the host and native viewer.
package protocol

import (
	"encoding/binary"
	"fmt"
	"image"
	"strconv"
	"strings"
)

type Mode struct{ Width, Height int }

var Modes = []Mode{{1280, 720}, {1440, 900}, {1600, 900}, {1920, 1080}, {1920, 1200}, {2560, 1440}, {2560, 1600}, {1080, 1920}}

type Request struct {
	Code            string
	Retina, Regions bool
	HEVC            bool   `json:",omitempty"`
	Name            string `json:",omitempty"`
	Mode
}

const (
	Desktop       = "desktop"
	Video         = "video"
	Auto          = "auto"
	DelayURI      = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"
	TileSize      = 256
	MaxTileBytes  = 300 << 10
	MaxStillBytes = 4 << 20
	MaxChunk      = 12 << 10
	Full          = -1
	ResetTiles    = "reset-tiles"
)

func TileHeader(id, length int) string { return fmt.Sprintf("tile %d %d", id, length) }

func Header(text string) (id, length int, ok bool) {
	if len(text) > 24 {
		return 0, 0, false
	}
	for _, c := range strings.TrimPrefix(text, "tile ") {
		if c != ' ' && (c < '0' || c > '9') {
			return 0, 0, false
		}
	}
	a := strings.Split(text, " ")
	if len(a) == 1 {
		n, err := strconv.Atoi(a[0])
		return Full, n, err == nil && n >= 0 && n <= MaxStillBytes
	}
	if len(a) != 3 || a[0] != "tile" {
		return 0, 0, false
	}
	i, err := strconv.Atoi(a[1])
	n, e := strconv.Atoi(a[2])
	return i, n, err == nil && e == nil && i >= 0 && i < 1024 && n >= 0 && n <= MaxTileBytes
}

func (m Mode) Count() int {
	return ((m.Width + TileSize - 1) / TileSize) * ((m.Height + TileSize - 1) / TileSize)
}
func (m Mode) Rect(id int) image.Rectangle {
	bounds := image.Rect(0, 0, m.Width, m.Height)
	if id == Full {
		return bounds
	}
	if id < 0 || id >= m.Count() {
		return image.Rectangle{}
	}
	cols := (m.Width + TileSize - 1) / TileSize
	x, y := id%cols*TileSize, id/cols*TileSize
	return image.Rect(x, y, x+TileSize, y+TileSize).Intersect(bounds)
}

type Pointer struct {
	Serial uint32
	X, Y   int
}

func (p Pointer) Bytes() []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint32(b, p.Serial)
	binary.BigEndian.PutUint16(b[4:], uint16(p.X))
	binary.BigEndian.PutUint16(b[6:], uint16(p.Y))
	return b
}
func ReadPointer(b []byte) (Pointer, bool) {
	if len(b) != 8 {
		return Pointer{}, false
	}
	return Pointer{binary.BigEndian.Uint32(b), int(int16(binary.BigEndian.Uint16(b[4:]))), int(int16(binary.BigEndian.Uint16(b[6:])))}, true
}

// Screen describes the backing pixels of one virtual display. Retina presents
// two pixels per logical point in each direction, independently of video fit.
type Screen struct {
	Mode
	Retina bool
}

type Resize struct {
	Resize Screen `json:"resize"`
}

// Bound the dimensions before multiplying. Video in 4:2:0 needs even edges and
// the native decoder limits the total surface to 16 megapixels.
const MaxEdge = 5120

func (s Screen) Valid() bool {
	w, h := s.Width, s.Height
	return w >= 480 && h >= 480 && w <= MaxEdge && h <= MaxEdge &&
		w%2 == 0 && h%2 == 0 && w*h <= 1<<24 &&
		(!s.Retina || min(w, h) >= 960)
}
