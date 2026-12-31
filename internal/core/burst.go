package core

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Only the interacting screen may request a short burst. Same source,
// generation, encoder and cursor as /frame. No background producer or
// unbounded frame queue: every flush must finish before sampling again.
const burstLimit = 1 << 20
const samplePeriod = time.Second / 60

// These are outgoing packets, not display FPS. Publish once per interaction.
type burstStats struct {
	Frames    int `json:"frames"`
	Bytes     int `json:"bytes"`
	Unchanged int `json:"unchanged"`
	Late      int `json:"late"`
}

// Base the next capture on the actual start, never on a past target. A slow
// sample/flush can consume its own period but cannot build up sampling debt.
func (s *burstStats) pace(planned, actual time.Time) time.Time {
	if actual.Sub(planned) >= samplePeriod {
		s.Late++
	}
	return actual.Add(samplePeriod)
}

func writePacket(w io.Writer, s sample, elapsed time.Duration) error {
	if len(s.tag) != 24 || len(s.data) == 0 || len(s.data) > burstLimit {
		return io.ErrShortBuffer
	}
	var h [32]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(s.data)))
	binary.BigEndian.PutUint32(h[4:], uint32(elapsed.Milliseconds()))
	copy(h[8:], s.tag)
	if _, e := w.Write(h[:]); e != nil {
		return e
	}
	_, e := w.Write(s.data)
	return e
}

func (a *deck) burst(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := target{q.Get("id"), q.Get("session")}
	edge, _ := strconv.Atoi(q.Get("edge"))
	if edge < 384 || edge > 768 || edge%16 != 0 || r.Method != "GET" {
		w.WriteHeader(400)
		return
	}
	a.mu.Lock()
	f := a.feeds[p.ID]
	if !a.validLocked(nil, p) || f == nil {
		a.mu.Unlock()
		w.WriteHeader(409)
		return
	}
	if a.bursting || a.conserve {
		a.mu.Unlock()
		w.WriteHeader(204)
		return
	}
	a.bursting = true
	f.lastUse = time.Now()
	d, t := a.devices[p.ID], a.tools
	a.mu.Unlock()
	var stats burstStats
	defer func() { a.mu.Lock(); a.lastBurst = stats; a.bursting = false; a.mu.Unlock() }()

	// Keep cancellation separate from the pacing window. An arbitrary
	// deadline in the middle of an Android capture can flip it to ADB.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	started := time.Now()
	next := started
	prev := q.Get("after")
	var mode, panel string
	idle := 0
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	current := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return ctx.Err() == nil && !a.conserve && a.feeds[p.ID] == f && a.validLocked(nil, p)
	}
	for i := 0; i < 30; i++ {
		if wait := time.Until(next); wait > 0 {
			if timer == nil {
				timer = time.NewTimer(wait)
			} else {
				timer.Reset(wait)
			}
			select {
			case <-timer.C:
			case <-ctx.Done():
				return
			}
		}
		if time.Since(started) >= 500*time.Millisecond || !current() {
			break
		}
		next = stats.pace(next, time.Now())
		s, e := f.sample(ctx, t, d, edge, false)
		if e != nil || (s.mode != "surface" && s.mode != "emulator") || !current() {
			break
		}
		if mode == "" {
			mode, panel = s.mode, s.panel
		} else if mode != s.mode || panel != s.panel {
			break
		}
		if s.tag == prev {
			idle++
			stats.Unchanged++
			if idle >= 5 {
				break
			}
		} else {
			if len(s.data) > burstLimit || stats.Bytes+len(s.data) > 8<<20 {
				break
			}
			if stats.Bytes == 0 {
				w.Header().Set("Content-Type", "application/octet-stream")
				w.Header().Set("X-Preview", mode)
				if panel != "" {
					w.Header().Set("X-Panel", panel)
				}
			}
			idle = 0

			prev = s.tag
			_ = rc.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
			if writePacket(w, s, max(0, s.checked.Sub(started))) != nil || rc.Flush() != nil {
				return
			}
			stats.Frames++
			stats.Bytes += len(s.data)
			_ = rc.SetWriteDeadline(time.Time{})
		}
	}
	if stats.Bytes == 0 {
		w.WriteHeader(204)
	}
}
