//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework ScreenCaptureKit -framework CoreImage -framework CoreGraphics -framework VideoToolbox -framework CoreMedia -framework CoreVideo
int hardwareHEVCEncoder(void);
void emitTile(int id, void *data, int length);
void stopDisplay(void);
int selectDisplayMode(unsigned int id, int width, int height, int retina);
void resizeDisplay(int width, int height, int retina, int videoWidth, int videoHeight);
void controlEncoder(int kbps, int key);
int runDisplay(int slot,int width,int height,int demo,int kbps,int maxEdge,int hevc);
*/
import "C"

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"time"
	"unsafe"

	"remote-screen/internal/protocol"
)

func hasHEVCEncoder() bool { return C.hardwareHEVCEncoder() != 0 }

// Each child owns exactly one capture. Scan synchronously while the
// CVPixelBuffer is locked. No pointer into the buffer survives this call.
var childRegions *regionTracker
var stopRegions func()

// The serial video queue drains the old PNG worker before publishing a
// different tile grid to the parent.
//
//export resetRegions
func resetRegions(width, height C.int) {
	if stopRegions != nil {
		stopRegions()
	}
	childRegions = newRegions(mode{Width: int(width), Height: int(height)}, func(id int, data []byte) {
		C.emitTile(C.int(id), unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data)))
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	stopRegions = func() { cancel(); <-done }
	go func(r *regionTracker) { defer close(done); r.run(ctx) }(childRegions)
}

//export scanRegions
func scanRegions(base unsafe.Pointer, stride, height C.int) {
	if childRegions == nil {
		return
	}
	var frame []byte
	if base != nil && stride > 0 && height > 0 {
		frame = unsafe.Slice((*byte)(base), int(stride)*int(height))
	}
	childRegions.scan(frame, int(stride), time.Now())
}

// VideoToolbox can accept a wider H.264 session but fail on the first
// frame. Keep the desktop at the requested backing size and scale only
// ScreenCaptureKit's video output. Round the shorter edge to an even size.
func macVideoMode(m mode, hevc bool) mode {
	if hevc {
		return m
	}
	const limit = 4096
	if edge := max(m.Width, m.Height); edge > limit {
		m.Width = (m.Width*limit + edge) / (2 * edge) * 2
		m.Height = (m.Height*limit + edge) / (2 * edge) * 2
	}
	return m
}

// After CGVirtualDisplay.applySettings the owning process can keep the old
// mode list indefinitely. Select and verify the new backing size in a fresh
// process, without giving it access to the capture pipe or the video stream.
//
//export switchMode
func switchMode(id C.uint, width, height, retina C.int) C.int {
	path, err := os.Executable()
	if err != nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--select-mode", strconv.Itoa(int(id)), strconv.Itoa(int(width)), strconv.Itoa(int(height)), strconv.Itoa(int(retina)))
	if cmd.Run() != nil {
		return 0
	}
	return 1
}

func captureChild() bool {
	if len(os.Args) == 6 && os.Args[1] == "--select-mode" {
		id, _ := strconv.ParseUint(os.Args[2], 10, 32)
		width, _ := strconv.Atoi(os.Args[3])
		height, _ := strconv.Atoi(os.Args[4])
		retina, _ := strconv.Atoi(os.Args[5])
		screen := protocol.Screen{Mode: mode{Width: width, Height: height}, Retina: retina == 1}
		if id == 0 || !screen.Valid() || (retina != 0 && retina != 1) || C.selectDisplayMode(C.uint(id), C.int(width), C.int(height), C.int(retina)) == 0 {
			os.Exit(1)
		}
		return true
	}
	if len(os.Args) != 7 || os.Args[1] != "--display-child" {
		return false
	}
	slot, _ := strconv.Atoi(os.Args[2])
	width, _ := strconv.Atoi(os.Args[3])
	height, _ := strconv.Atoi(os.Args[4])
	demo, _ := strconv.Atoi(os.Args[5])
	kbps, _ := strconv.Atoi(os.Args[6])
	screen := protocol.Screen{Mode: mode{Width: width, Height: height}, Retina: demo == 2}
	if slot < 1 || slot > maxDisplays || max(width, height) > 4096 || !screen.Valid() || kbps < 900 || kbps > 30000 {
		os.Exit(2)
	}
	hevc := os.Getenv("REMOTE_SCREEN_HEVC") == "true"
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var next protocol.Screen
			if _, err := fmt.Sscanf(scanner.Text(), "resize %d %d %t", &next.Width, &next.Height, &next.Retina); err == nil {
				if next.Valid() {
					var retina C.int
					if next.Retina && demo != 1 {
						retina = 1
					}
					video := macVideoMode(next.Mode, hevc)
					C.resizeDisplay(C.int(next.Width), C.int(next.Height), retina, C.int(video.Width), C.int(video.Height))
				}
				continue
			}
			var rate, key int
			if _, err := fmt.Sscanf(scanner.Text(), "%d %d", &rate, &key); err != nil {
				break
			}
			C.controlEncoder(C.int(rate), C.int(key))
		}
		C.stopDisplay()
		time.Sleep(2 * time.Second)
		os.Exit(0)
	}()
	var codec C.int
	if hevc {
		codec = 1
	}
	os.Exit(int(C.runDisplay(C.int(slot), C.int(width), C.int(height), C.int(demo), C.int(kbps), protocol.MaxEdge, codec)))
	return true
}

func pattern(ctx context.Context, slot int, m mode, out *streamOutput) error {
	return macCapture(ctx, slot, m, out, "1")
}
func capture(ctx context.Context, slot int, m mode, out *streamOutput) error {
	if out.retina {
		return macCapture(ctx, slot, m, out, "2")
	}
	return macCapture(ctx, slot, m, out, "0")
}

func macCapture(ctx context.Context, slot int, m mode, out *streamOutput, demo string) error {
	path, err := os.Executable()
	if err != nil {
		return errors.New("Cannot find the host executable.")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	initial := out.kbps.Load()
	cmd := exec.CommandContext(ctx, path, "--display-child", strconv.Itoa(slot), strconv.Itoa(m.Width), strconv.Itoa(m.Height), demo, strconv.Itoa(int(initial)))
	// A host already running during an upgrade only understands video and cursor.
	cmd.Env = append(os.Environ(), "REMOTE_SCREEN_DETAIL=1", "REMOTE_SCREEN_HEVC="+strconv.FormatBool(out.hevc))
	if out.tile != nil {
		cmd.Env = append(cmd.Env, "REMOTE_SCREEN_REGIONS=1")
	}
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	cmd.Cancel = pipe.Close
	cmd.WaitDelay = 3 * time.Second
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	go func() {
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		last := initial
		// Coalesce transitions and bound reconfiguration work per viewer.
		resizeTick := time.NewTicker(500 * time.Millisecond)
		defer resizeTick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-resizeTick.C:
				select {
				case next := <-out.resize:
					if _, err := fmt.Fprintf(pipe, "resize %d %d %t\n", next.Width, next.Height, next.Retina); err != nil {
						return
					}
				default:
				}
			case <-tick.C:
				rate := out.kbps.Load()
				key := 0
				if out.key.Swap(false) {
					key = 1
				}
				if rate != last || key != 0 {
					if _, err := fmt.Fprintf(pipe, "%d %d\n", rate, key); err != nil {
						return
					}
					last = rate
				}
			}
		}
	}()
	err = readMacStream(stdout, m, out)
	cancel()
	waitErr := cmd.Wait()
	if out.hevc && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 3 {
		return errHEVC
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		log.Print(err)
	}
	if waitErr != nil && !errors.Is(waitErr, context.Canceled) {
		log.Print(waitErr)
	}
	return errors.New("Mac capture stopped. Check Screen Recording permission and display mirroring on the host.")
}

// A complete access unit has one timestamp. Cursor events share the local
// helper pipe, but have their own unordered channel on the network.
func readMacStream(r io.Reader, m mode, out *streamOutput) error {
	videoMode := macVideoMode(m, out.hevc)
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		var kind string
		var a, b int64
		if _, err = fmt.Sscanf(line, "%s %d %d", &kind, &a, &b); err != nil {
			return err
		}
		switch kind {
		case "screen", "retina":
			next := protocol.Screen{Mode: mode{Width: int(a), Height: int(b)}, Retina: kind == "retina"}
			if !next.Valid() {
				return errors.New("invalid capture geometry")
			}
			m = next.Mode
			videoMode = macVideoMode(m, out.hevc)
			if out.resized != nil {
				out.resized(next)
			}
		case "encoder":
			encoder := "VideoToolbox (software)"
			if a == 1 {
				encoder = "VideoToolbox (hardware)"
			}
			if out.hevc {
				encoder = "HEVC · " + encoder
			} else {
				encoder = "H.264 · " + encoder
			}
			out.info(m, encoder)
		case "cursor":
			out.cursor(int(a), int(b))
		case "tile":
			if a < 0 || a > maxTileBytes || b < 0 || b >= int64(videoMode.Count()) {
				return errors.New("invalid tile")
			}
			var data []byte
			if a > 0 {
				data = make([]byte, a)
				if _, err = io.ReadFull(reader, data); err != nil {
					return err
				}
			}
			if out.tile != nil {
				out.tile(int(b), data)
			}
		case "video", "repair", "still":
			if a < 5 || a > 24<<20 || kind == "still" && a > 4<<20 {
				return errors.New("invalid access unit size")
			}
			data := make([]byte, a)
			if _, err = io.ReadFull(reader, data); err != nil {
				return err
			}
			if kind == "still" {
				if out.still != nil {
					out.still(data)
				}
				continue
			}
			send := out.video
			if kind == "repair" && out.repair != nil {
				send = out.repair
			}
			if err = send(data, time.Duration(b)*time.Microsecond); err != nil {
				return err
			}
		default:
			return errors.New("unknown capture event")
		}
	}
}
