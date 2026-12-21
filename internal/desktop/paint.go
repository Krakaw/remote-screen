package desktop

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"remote-screen/internal/protocol"
)

//go:generate rsvg-convert -w 900 ../../web/landscape.svg -o landscape.png
//go:generate rsvg-convert -w 128 ../../web/icon.svg -o icon.png
//go:embed landscape.png
var scene []byte

//go:embed icon.png
var logo []byte

const (
	paper    = 0xf8f7f4
	ink      = 0x232421
	muted    = 0x676963
	border   = 0xdadbd7
	white    = 0xffffff
	orange   = 0xbd411f
	charcoal = 0x1e2223
)

type painter struct {
	*app
	img           *image.RGBA
	regular, bold *opentype.Font
	faces         map[int]font.Face
	scene, logo   image.Image
}

func newPainter() *painter {
	p := &painter{faces: map[int]font.Face{}}
	p.regular, _ = opentype.Parse(goregular.TTF)
	p.bold, _ = opentype.Parse(gobold.TTF)
	p.scene, _ = png.Decode(bytes.NewReader(scene))
	p.logo, _ = png.Decode(bytes.NewReader(logo))
	return p
}
func (p *painter) px(x int) int { return int(math.Round(float64(x) * p.scale)) }
func (p *painter) rect(x, y, w, h int) image.Rectangle {
	return image.Rect(p.px(x), p.px(y), p.px(x+w), p.px(y+h))
}
func paintColor(c int) *image.Uniform {
	return image.NewUniform(color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255})
}
func (p *painter) box(x, y, w, h, r, c int) {
	b := p.rect(x, y, w, h)
	src := paintColor(c)
	r = min(p.px(r), b.Dx()/2, b.Dy()/2)
	draw.Draw(p.img, image.Rect(b.Min.X, b.Min.Y+r, b.Max.X, b.Max.Y-r), src, image.Point{}, draw.Src)
	for row := 0; row < r; row++ {
		dy := float64(r-row) - 0.5
		gap := r - int(math.Round(math.Sqrt(float64(r*r)-dy*dy)))
		for _, yy := range []int{b.Min.Y + row, b.Max.Y - row - 1} {
			draw.Draw(p.img, image.Rect(b.Min.X+gap, yy, b.Max.X-gap, yy+1), src, image.Point{}, draw.Src)
		}
	}
}
func (p *painter) face(size int) font.Face {
	k := p.px(size)
	if k == 0 {
		k = 1
	}
	if f := p.faces[k]; f != nil {
		return f
	}
	ft := p.regular
	if k < 0 {
		ft = p.bold
	}
	f, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: math.Abs(float64(k)), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	p.faces[k] = f
	return f
}
func (p *painter) text(x, y, size, c int, s string) {
	d := font.Drawer{Dst: p.img, Src: paintColor(c), Face: p.face(size), Dot: fixed.P(p.px(x), p.px(y))}
	d.DrawString(s)
}
func (p *painter) measure(size int, s string) int {
	return int(float64(font.MeasureString(p.face(size), s).Ceil()) / p.scale)
}
func (p *painter) clip(s string, size, width int) string {
	if p.measure(size, s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && p.measure(size, string(r)+"…") > width {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
func (p *painter) button(id string, x, y, w, h int, label string, fg, bg int) {
	b := p.rect(x, y, w, h)
	p.boxes[id] = b
	if p.mouse.In(b) {
		switch bg {
		case orange:
			bg = 0xa73514
		case 0x383e40:
			bg = 0x51595b
		default:
			bg = 0xdedfdc
		}
	}
	p.box(x, y, w, h, 8, bg)
	p.text(x+(w-p.measure(-14, label))/2, y+h/2+5, -14, fg, label)
}
func (p *painter) field(id string, x, y, w int, label, s, placeholder string) {
	p.text(x, y, 14, ink, label)
	c := border
	fg := ink
	if p.focus == id {
		c = orange
	}
	p.box(x, y+10, w, 45, 9, c)
	p.box(x+1, y+11, w-2, 43, 8, white)
	if s == "" {
		s = placeholder
		fg = 0x82847f
	}
	if p.focus == id && p.selected && fg == ink {
		p.box(x+11, y+22, min(w-24, p.measure(16, s)+6), 22, 2, 0xffe2ce)
	}
	p.text(x+14, y+38, 16, fg, p.clip(s, 16, w-29))
	if p.focus == id && !p.selected {
		length := 0
		if fg == ink {
			length = min(p.measure(16, s), w-30)
		}
		p.box(x+14+length, y+23, 1, 19, 0, orange)
	}
	p.boxes[id] = p.rect(x, y+8, w, 48)
}

func (a *app) paint() *image.RGBA {
	p := a.painter
	p.app = a
	a.boxes = map[string]image.Rectangle{}
	w, h := int(float64(a.screen.X)/a.scale), int(float64(a.screen.Y)/a.scale)
	if a.phase == watching {
		if a.quiet && !a.stats {
			p.img = nil
			return nil
		}
		r := image.Rectangle{}
		if !a.quiet {
			r = p.rect((w-516)/2, h-76, 516, 54)
		}
		if a.stats {
			r = r.Union(p.rect(w-322, 16, 306, 414))
		}
		p.img = image.NewRGBA(r)
		p.stream(w, h)
		return p.img
	}
	p.img = image.NewRGBA(image.Rectangle{Max: a.screen})
	draw.Draw(p.img, p.img.Rect, paintColor(paper), image.Point{}, draw.Src)
	cardW := min(w-60, 890)
	if w < 820 {
		cardW = 460
	}
	x, y := (w-cardW)/2, (h-468)/2
	xdraw.CatmullRom.Scale(p.img, p.rect(x, y+2, 32, 32), p.logo, p.logo.Bounds(), draw.Over, nil)
	p.text(x+42, y+26, -19, ink, "Remote Screen")
	if a.phase == setup {
		p.button("back", x+cardW-130, y, 130, 34, "‹  Switch role", ink, 0xeceae4)
	} else if a.phase == hosting || a.phase == confirmStop {
		label := fmt.Sprintf("%d of 4 displays connected", a.info.Connected)
		p.text(x+cardW-p.measure(14, label), y+24, 14, muted, label)
	}
	y += 54
	p.box(x, y+4, cardW, 416, 21, 0xefede7)
	p.box(x, y, cardW, 416, 21, border)
	p.box(x+1, y+1, cardW-2, 414, 20, white)
	if w >= 820 {
		left := cardW - 444
		artW := left - 50
		xdraw.CatmullRom.Scale(p.img, p.rect(x+25, y+80, artW, artW*274/500), p.scene, p.scene.Bounds(), draw.Over, nil)
		p.text(x+30, y+315, -17, ink, "Extend your desktop")
		first, second := "Paste the viewer link from the host dashboard.", "Use the host’s mouse and keyboard."
		if a.phase == choose {
			first, second = "Use up to four computers as extra monitors.", "Connect them on a trusted local network."
		} else if a.phase >= hosting {
			first, second = "Choose Viewer on the other computer.", "Compare the fingerprints before pairing."
		}
		p.text(x+30, y+341, 14, muted, first)
		p.text(x+30, y+362, 14, muted, second)
		p.box(x+left, y+30, 1, 356, 0, 0xe6e4df)
		x += left
	} else {
		x += (cardW - 444) / 2
	}
	p.form(x+30, y+46, 384)
	return p.img
}

func (p *painter) form(x, y, w int) {
	switch p.phase {
	case choose:
		if p.installed {
			p.text(x, y+65, -25, ink, "Update installed")
			p.text(x, y+110, 15, muted, "Reopen Remote Screen after quitting to use "+p.release.Tag+".")
			p.button("quitUpdated", x, y+155, w, 50, "Quit Remote Screen", white, charcoal)
			return
		}
		if p.installing != nil {
			p.text(x, y+110, -25, ink, "Installing "+p.release.Tag+"…")
			p.text(x, y+155, 15, muted, "Downloading and verifying the update.")
			return
		}
		p.text(x, y+13, -25, ink, "Choose a role")
		p.text(x, y+51, 15, muted, "Which computer is this?")
		p.button("startHost", x, y+82, w, 50, "Host", white, orange)
		p.text(x, y+157, 14, ink, "Extend this desktop onto other computers.")
		p.button("viewer", x, y+191, w, 50, "Viewer", white, charcoal)
		p.text(x, y+266, 14, ink, "Use this screen as an extra monitor.")
		if p.release.Tag != "" {
			p.button("update", x, y+284, w, 38, "Install update "+p.release.Tag, ink, paper)
			p.message(x, y+342, w)
		} else if p.status != "" {
			p.message(x, y+306, w)
		} else {
			p.text(x, y+322, 13, muted, "You can switch roles later.")
		}
	case hosting:
		p.text(x, y, -25, ink, "Hosting this desktop")
		p.text(x, y+35, 14, muted, "Viewer address")
		addr := p.info.Addresses[p.address]
		if len(p.info.Addresses) > 1 {
			p.button("nextAddress", x+w-74, y+39, 74, 31, "Next  ›", ink, paper)
		}
		p.text(x, y+61, -17, ink, p.clip(addr, -17, w-80))
		p.text(x, y+99, 14, muted, "Pairing code")
		p.text(x+118, y+101, -22, ink, p.info.Code[:4]+" "+p.info.Code[4:])
		p.text(x, y+138, 14, muted, "Host certificate · SHA-256")
		p.fingerprint(x, y+150, w, p.info.Fingerprint)
		p.button("dashboard", x, y+266, 202, 43, "Open dashboard", white, orange)
		p.button("stopHost", x+214, y+266, w-214, 43, "Stop hosting", ink, paper)
		if p.status != "" {
			p.message(x, y+331, w)
		}
	case confirmStop:
		p.text(x, y+45, -25, ink, "Stop hosting?")
		p.text(x, y+93, 15, ink, "This will disconnect all connected displays.")
		p.button("keepHost", x, y+146, 180, 45, "Keep hosting", ink, paper)
		p.button("stopHost", x+192, y+146, w-192, 45, "Stop hosting", white, orange)
	case stoppingHost:
		p.text(x, y+88, -25, ink, "Stopping host…")
	case setup:
		p.text(x, y, -25, ink, "Connect a display")
		p.field("host", x, y+38, w, "Viewer address", p.host, "https://192.168.1.20:8484")
		code := p.code
		if len(code) > 4 {
			code = code[:4] + " " + code[4:]
		}
		p.field("code", x, y+118, 146, "Pairing code", code, "0000 0000")
		p.text(x+166, y+118, 14, ink, "Display resolution")
		p.box(x+166, y+128, w-166, 45, 9, border)
		p.box(x+167, y+129, w-168, 43, 8, white)
		p.button("left", x+171, y+133, 34, 35, "‹", ink, paper)
		p.button("right", x+w-39, y+133, 34, 35, "›", ink, paper)
		label := resolution(protocol.Modes[p.index])
		p.text(x+275-p.measure(15, label)/2, y+156, 15, ink, label)
		enabled := protocol.Modes[p.index].Width >= 2560
		if enabled {
			p.boxes["retina"] = p.rect(x, y+187, w, 30)
			p.box(x, y+193, 18, 18, 4, border)
			p.box(x+1, y+194, 16, 16, 3, white)
			if p.retina {
				p.box(x+3, y+196, 12, 12, 2, orange)
			}
			p.text(x+27, y+207, 14, ink, "Larger Mac text and controls (2×)")
		} else {
			p.text(x, y+207, 13, muted, "Full screen adjusts automatically with a Mac host.")
		}
		p.button("connect", x, y+231, w, 47, "Connect display", white, orange)
		if p.release.Tag != "" {
			p.button("update", x, y+284, w, 38, "Install update "+p.release.Tag, ink, paper)
			p.message(x, y+342, w)
		} else if p.status != "" {
			p.message(x, y+306, w)
		} else {
			p.text(x, y+307, 13, muted, "F   Full screen          D   Stats          M   Playback mode")
		}
	case verify:
		p.text(x, y, -24, ink, "Verify the host")
		p.text(x, y+39, 15, ink, p.clip(p.conn.Host, 15, w))
		p.text(x, y+74, 14, muted, "Compare this SHA-256 fingerprint with the one")
		p.text(x, y+94, 14, muted, "on the host before sending your code.")
		p.fingerprint(x, y+113, w, p.conn.Fingerprint)
		p.button("cancel", x, y+244, 98, 46, "Cancel", ink, paper)
		p.button("approve", x+110, y+244, w-110, 46, "Fingerprint matches", white, orange)
		p.text(x, y+324, 13, muted, "Approval only applies to this connection.")
	default:
		label := map[phase]string{probing: "Checking the host…", connecting: "Connecting display…", disconnecting: "Disconnecting…"}[p.phase]
		p.text(x, y+78, -23, ink, label)
		p.text(x, y+119, 15, muted, p.clip(p.host, 15, w))
		if p.phase != disconnecting {
			p.button("cancel", x, y+162, 112, 43, "Cancel", ink, paper)
		}
	}
}
func millis(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f ms", float64(d)/1e6)
}
func (p *painter) stream(w, h int) {
	if !p.quiet {
		x, y := (w-516)/2, h-76
		p.box(x, y, 516, 54, 12, charcoal)
		size := "1:1 pixels"
		if p.native {
			size = "Fit screen"
		}
		left := x + 7
		for i, id := range []string{"playback", "native", "stats", "full", "leave"} {
			label := []string{modeTitle(p.mode), size, "Stats", "Full screen", "Disconnect"}[i]
			width := []int{120, 86, 62, 102, 112}[i]
			bg := 0x383e40
			if id == "leave" {
				bg = orange
			}
			if id == "stats" && p.stats {
				bg = 0x346457
			}
			p.button(id, left, y+7, width, 40, label, white, bg)
			left += width + 5
		}
	}
	if p.stats {
		s := p.display.Stats()
		x, y := w-322, 16
		p.box(x, y, 306, 414, 12, charcoal)
		p.text(x+16, y+28, -16, white, "Stream diagnostics")
		p.button("statsClose", x+264, y+8, 32, 28, "×", white, 0x383e40)
		mode := modeTitle(s.Mode)
		if p.mode == "auto" {
			mode = "Auto · " + mode
		}
		loss := "—"
		if s.Loss >= 0 {
			loss = fmt.Sprintf("%.2f%%", s.Loss)
		}
		var display time.Duration
		if p.win != nil {
			display = p.win.PresentationDelay()
		}
		rows := [][2]string{
			{"Playback", mode}, {"Video size", resolution(s.Size)}, {"Decoder", s.Decoder},
			{"Submitted frames", fmt.Sprintf("%d fps", s.FPS)}, {"Video bitrate", fmt.Sprintf("%.2f Mbps", s.Mbps)},
			{"Round trip", millis(s.RTT)}, {"Network jitter", millis(s.Jitter)}, {"Target buffer", millis(s.Buffer)},
			{"Decode", millis(s.Decode)}, {"Receive to submit", millis(s.Latency)}, {"Receive to display", millis(display)}, {"Estimated loss", loss},
			{"Dropped frames", fmt.Sprint(s.Dropped)}, {"Queued frames", fmt.Sprint(s.Depth)},
			{"Lossless tiles", fmt.Sprintf("%d / %d", s.Tiles, s.Size.Count())},
		}
		for n, row := range rows {
			text := p.clip(strings.TrimSpace(row[1]), 14, 188)
			p.text(x+16, y+58+24*n, 14, 0xbfcac9, row[0])
			p.text(x+290-p.measure(14, text), y+58+24*n, 14, white, text)
		}
	}
}
