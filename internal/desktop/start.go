package desktop

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"remote-screen/internal/input"
	"remote-screen/internal/protocol"
	"remote-screen/internal/viewer"
	"remote-screen/internal/viewer/platform"
)

type options struct {
	detectSize, detectScale, swapCommand        bool
	startMinimized                              bool
	host, mode, pin, code, side                 string
	index                                       int
	retina, software, fullscreen, stats, native bool
	duration                                    time.Duration
}

// Run opens the role picker by default or goes directly to the viewer
// when called with the viewer subcommand.
func Run(ctx context.Context, args []string, chooseRole bool, start StartHost) error {
	flags := flag.NewFlagSet("remote-screen viewer", flag.ContinueOnError)
	var o options
	var size string
	var headless, stdin bool
	if chooseRole && systemLogin != nil {
		flags.BoolVar(&o.startMinimized, MinimizedArg[1:], false, "start the desktop app minimized")
	}
	flags.StringVar(&o.host, "host", "", "host address (paste complete pairing links only into the window)")
	if runtime.GOOS == "linux" {
		flags.StringVar(&o.side, "input", "", "preselect Mac input sharing (right, left, above, below or shortcut)")
	}
	flags.StringVar(&o.pin, "fingerprint", "", "verified SHA-256 of the host certificate")
	flags.StringVar(&size, "size", "auto", "display resolution, e.g. 1920x1080")
	flags.StringVar(&o.mode, "playback", savedMode(), "auto, desktop or video")
	flags.BoolVar(&o.retina, "retina", false, "2x rendering on a supported Mac display")
	flags.BoolVar(&o.native, "native-size", false, "use one physical pixel per source pixel")
	flags.BoolVar(&o.fullscreen, "fullscreen", false, "start in full screen")
	flags.BoolVar(&o.stats, "stats", false, "show diagnostics")
	flags.BoolVar(&o.software, "software", false, "request software H.264 decoding")
	flags.BoolVar(&headless, "headless", false, "run decoder and presentation checks without a window")
	flags.BoolVar(&stdin, "code-stdin", false, "read pairing code from standard input and connect")
	flags.DurationVar(&o.duration, "duration", 0, "stop after this duration, e.g. 30s")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("Use viewer -host ADDRESS to specify the host")
	}
	if o.side != "" && (headless || !input.ValidSide(o.side)) {
		return errors.New("Input sharing requires a desktop window and a valid position")
	}
	o.detectScale = true
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "retina" {
			o.detectScale = false
		}
	})
	if o.mode != "auto" && o.mode != "video" && o.mode != "desktop" {
		return errors.New("Unknown playback mode")
	}
	o.index = -1
	if size == "auto" {
		o.detectSize = true
		size = "1920x1080"
	}
	for i, m := range protocol.Modes {
		if size == fmt.Sprintf("%dx%d", m.Width, m.Height) {
			o.index = i
		}
	}
	if o.index < 0 {
		return errors.New("Unsupported resolution")
	}
	if strings.Contains(o.host, "#") {
		return errors.New("Keep pairing codes out of command arguments. Paste the link into the viewer or use -code-stdin")
	}
	if stdin || headless {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		o.code = strings.ReplaceAll(strings.TrimSpace(line), " ", "")
		if !viewer.ValidCode(o.code) {
			return errors.New("Expected an eight-digit code on standard input")
		}
	}
	if o.duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.duration)
		defer cancel()
	}
	if headless {
		return check(ctx, o)
	}
	return window(ctx, o, chooseRole, start)
}

func run(ctx context.Context, o options, e viewer.Endpoint, d *viewer.Display) error {
	dec, err := platform.NewDecoder(o.software)
	if err != nil {
		return err
	}
	return viewer.Run(ctx, e, o.pin, protocol.Request{Code: o.code, Mode: protocol.Modes[o.index], Retina: o.retina, Regions: true}, dec, d)
}

func check(ctx context.Context, o options) error {
	host, _, err := viewer.ParseAddress(o.host)
	if err != nil {
		return err
	}
	e, err := viewer.Probe(ctx, host)
	if err != nil {
		return err
	}
	if !e.Trusted && o.pin == "" {
		return fmt.Errorf("Verify this SHA-256 on the host, then supply -fingerprint %s", e.Fingerprint)
	}
	d := viewer.NewDisplay(o.mode)
	defer d.Close()
	result := make(chan error, 1)
	go func() { result <- run(ctx, o, e, d) }()
	tick := time.NewTicker(3 * time.Millisecond)
	defer tick.Stop()
	report := time.NewTicker(time.Second)
	defer report.Stop()
	frames := 0
	var previous time.Time
	warm := time.Now().Add(3 * time.Second)
	var delays []time.Duration
	var over25, over45, n int
	defer func() {
		if len(delays) == 0 {
			return
		}
		slices.Sort(delays)
		fmt.Printf("Headless after warmup: %d submissions, %d gaps over 25ms, %d over 45ms, receive-to-submit median %.1f ms p95 %.1f ms\n", n, over25, over45, delays[len(delays)/2].Seconds()*1e3, delays[len(delays)*95/100].Seconds()*1e3)
	}()
	for {
		select {
		case err := <-result:
			if ctx.Err() != nil && frames > 0 {
				return nil
			}
			return err
		case <-tick.C:
			now := time.Now()
			u := d.Poll(now)
			if u.Frame != nil {
				frames++
				if !now.Before(warm) {
					if !previous.IsZero() {
						gap := now.Sub(previous)
						if gap > 25*time.Millisecond {
							over25++
						}
						if gap > 45*time.Millisecond {
							over45++
						}
					}
					previous = now
					if len(delays) < 36000 {
						delays = append(delays, d.Stats().Latency)
					} else {
						delays[n%len(delays)] = d.Stats().Latency
					}
					n++
				}
				u.Frame.Close()
			}
		case <-report.C:
			s := d.Stats()
			fmt.Printf("%s %dx%d %s %d fps %.2f Mbps %d decoded %d lost %d dropped %d/%d tiles %d queued %.1f ms decode %.1f ms receive to submit\n", s.Decoder, s.Size.Width, s.Size.Height, s.Mode, s.FPS, s.Mbps, s.Decoded, s.Lost, s.Dropped, s.Tiles, s.Size.Count(), s.Depth, s.Decode.Seconds()*1e3, s.Latency.Seconds()*1e3)
		}
	}
}
