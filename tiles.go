package main

import (
	"context"
	"remote-screen/internal/protocol"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const resetTiles = -2

// At most one outstanding change per tile. Clears preempt PNG transfers,
// including transfers for other tiles, so stale pixels disappear promptly.
type tileQueue struct {
	mu           sync.Mutex
	pending      map[int][]byte
	wake         chan struct{}
	resetPending bool
}

func newTileQueue() *tileQueue {
	return &tileQueue{pending: make(map[int][]byte), wake: make(chan struct{}, 1)}
}

func (q *tileQueue) reset() {
	q.mu.Lock()
	clear(q.pending)
	q.resetPending = true
	q.mu.Unlock()
	q.notify()
}

func (q *tileQueue) publish(id int, png []byte) {
	q.mu.Lock()
	q.pending[id] = png
	q.mu.Unlock()
	q.notify()
}

func (q *tileQueue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *tileQueue) take() (int, []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.resetPending {
		q.resetPending = false
		return resetTiles, nil
	}
	id := -1
	for i, data := range q.pending {
		if data == nil {
			id = i
			break
		}
		// Send small text regions before large photographic ones.
		if id < 0 || len(data) < len(q.pending[id]) || (len(data) == len(q.pending[id]) && i < id) {
			id = i
		}
	}
	data := q.pending[id]
	delete(q.pending, id)
	return id, data
}

// A clear for another tile can be sent between chunks without restarting
// this PNG. A blinking caret should never starve an unrelated larger tile.
func (q *tileQueue) preempt(id int) (cancel bool, clear int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.pending[id]; ok || q.resetPending {
		return true, -1
	}
	for i, data := range q.pending {
		if data == nil {
			delete(q.pending, i)
			return false, i
		}
	}
	return false, -1
}

func (q *tileQueue) run(ctx context.Context, ch *webrtc.DataChannel, out *streamOutput) {
	for ch.ReadyState() != webrtc.DataChannelStateOpen {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	// On a transport error, make the receiver remove any visible tiles.
	defer ch.Close()
	var next time.Time
	for ctx.Err() == nil {
		id, png := q.take()
		// Send the boundary in order with PNG chunks. A scale-only
		// transition does not change the decoded frame dimensions.
		if id == resetTiles {
			if ch.SendText(protocol.ResetTiles) != nil {
				return
			}
			continue
		}
		if id < 0 {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
				continue
			}
		}
		if ch.SendText(protocol.TileHeader(id, len(png))) != nil {
			return
		}
		for data := png; len(data) > 0 && ctx.Err() == nil; {
			cancel, clear := q.preempt(id)
			if cancel {
				break
			}
			if clear >= 0 {
				if ch.SendText(protocol.TileHeader(clear, 0)) != nil {
					return
				}
				continue
			}
			wait := time.Until(next)
			if ch.BufferedAmount() > 32<<10 {
				wait = max(wait, 3*time.Millisecond)
			}
			if wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-q.wake:
				case <-time.After(wait):
				}
				continue
			}
			// Reserve most of the current network budget for live video.
			rate := out.kbps.Load()
			if time.Now().UnixMilli()-out.lastMotion.Load() < 250 {
				rate /= 4
			}
			n := min(len(data), 6<<10)
			if ch.Send(data[:n]) != nil {
				return
			}
			next = time.Now().Add(time.Duration(n*8) * time.Millisecond / time.Duration(max(rate, 400)))
			data = data[n:]
		}
	}
}
