//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework ScreenCaptureKit -framework CoreImage -framework CoreGraphics -framework VideoToolbox -framework CoreMedia -framework CoreVideo
void emitTile(int id, void *data, int length);
void stopDisplay(void);
void controlEncoder(int kbps, int key);
int runDisplay(int slot,int width,int height,int demo,int kbps);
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
)

// Each child owns exactly one capture. Scan synchronously while the
// CVPixelBuffer is locked. No pointer into the buffer survives this call.
var childRegions *regionTracker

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

func captureChild() bool {
	if len(os.Args) != 7 || os.Args[1] != "--display-child" {
		return false
	}
	slot, _ := strconv.Atoi(os.Args[2])
	width, _ := strconv.Atoi(os.Args[3])
	height, _ := strconv.Atoi(os.Args[4])
	demo, _ := strconv.Atoi(os.Args[5])
	kbps, _ := strconv.Atoi(os.Args[6])
	if slot < 1 || slot > maxDisplays || width < 1 || width > 4096 || height < 1 || height > 4096 || kbps < 900 || kbps > 30000 {
		os.Exit(2)
	}
	if os.Getenv("REMOTE_SCREEN_REGIONS") == "1" {
		childRegions = newRegions(mode{Width: width, Height: height}, func(id int, data []byte) {
			C.emitTile(C.int(id), unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data)))
		})
		go childRegions.run(context.Background())
	}
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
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
	os.Exit(int(C.runDisplay(C.int(slot), C.int(width), C.int(height), C.int(demo), C.int(kbps))))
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
	cmd.Env = append(os.Environ(), "REMOTE_SCREEN_DETAIL=1")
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
		for {
			select {
			case <-ctx.Done():
				return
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
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		log.Print(err)
	}
	if waitErr != nil && !errors.Is(waitErr, context.Canceled) {
		log.Print(waitErr)
	}
	return errors.New("Mac capture stopped. Check Screen Recording permission, mirroring, and the host terminal for encoder errors.")
}

// A complete access unit has one timestamp. Cursor events share the local
// helper pipe, but have their own unordered channel on the network.
func readMacStream(r io.Reader, m mode, out *streamOutput) error {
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
		case "encoder":
			encoder := "VideoToolbox (software)"
			if a == 1 {
				encoder = "VideoToolbox (hardware)"
			}
			out.info(m, encoder)
		case "cursor":
			out.cursor(int(a), int(b))
		case "tile":
			if a < 0 || a > maxTileBytes || b < 0 || b >= int64(((m.Width+tileSize-1)/tileSize)*((m.Height+tileSize-1)/tileSize)) {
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
