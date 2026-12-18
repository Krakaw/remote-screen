package main

import "time"

// Spread a frame over part of a 60 Hz interval. Use absolute deadlines so
// timer overshoot never compounds. A late frame or large IDR cannot build
// an unbounded send queue. RTCP backoff tightens the peak sending rate.
func pacingWindow(bytes int, kbps int32, video, congested bool) time.Duration {
	if bytes <= 4*1160 || kbps <= 0 {
		return 0
	}
	multiple, limit := 4, 3*time.Millisecond
	if video {
		multiple, limit = 3, 4*time.Millisecond
	}
	if congested {
		multiple, limit = 2, 8*time.Millisecond
	}
	return min(limit, time.Duration(bytes)*8*time.Millisecond/(time.Duration(kbps)*time.Duration(multiple)))
}

func packetDeadline(window time.Duration, i, count int) time.Duration {
	// Group datagrams to avoid sub-millisecond per-packet sleeps.
	if i == 0 || i%4 != 0 || window == 0 {
		return 0
	}
	return window * time.Duration(i) / time.Duration(count)
}
