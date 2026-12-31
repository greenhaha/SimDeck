package core

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"
)

// One encoder per device generation. A consumer carries its own cursor;
// a still 204 from the driver must not hide a change from a slower reader.
type sample struct {
	data             []byte
	tag, mode, panel string
	edge             int
	checked          time.Time
}

// Reuse requests starting in the same short sampling window. Timestamp
// BEFORE capture: counting from completion would hide the next display
// refresh whenever a slow round trip leaves less than 9ms until v-sync.
func (s sample) reusable(edge int, at time.Time) bool {
	return s.edge == edge && s.data != nil && at.Sub(s.checked) < 9*time.Millisecond
}

// One on-demand producer per generation. The short mutex never covers driver
// I/O. Readers hold a ticket, not a frame queue. The last departing reader
// cancels the driver, but one disappearing tab cannot abort its peers.
type captureFlight struct {
	done                   chan struct{}
	cancel                 context.CancelFunc
	edge, readers, waiting int
	frame                  sample
	err                    error
}
type captureStats struct {
	reads, cached, joined, skipped, canceled, failed atomic.Uint64
}

func (s *captureStats) snapshot() object {
	return object{"reads": s.reads.Load(), "cached": s.cached.Load(), "joined": s.joined.Load(), "skipped": s.skipped.Load(), "canceled": s.canceled.Load(), "failed": s.failed.Load()}
}

func (f *feed) sample(ctx context.Context, t tools, d device, edge int, fresh bool) (sample, error) {
	return f.pull(ctx, t, d, edge, fresh, false)
}
func (f *feed) webSample(ctx context.Context, t tools, d device, focus bool) (sample, error) {
	edge := 192
	if focus {
		edge = 640
	}
	return f.pull(ctx, t, d, edge, false, true)
}
func (f *feed) pull(ctx context.Context, t tools, d device, want int, fresh, web bool) (sample, error) {
	arrived := time.Now()
	for {
		if web {
			if !f.mu.TryLock() {
				return sample{}, nil
			}
		} else {
			f.mu.Lock()
		}
		if f.stopping || f.closed {
			f.mu.Unlock()
			return sample{}, stale
		}
		if err := ctx.Err(); err != nil {
			f.mu.Unlock()
			return sample{}, err
		}
		if f.stats == nil {
			f.stats = &captureStats{}
		}
		stats := f.stats
		prev, job := f.latest, f.running
		now := time.Now()
		edge := want
		if edge > 192 {
			if web {
				f.webFocusUntil = now.Add(2 * time.Second)
			} else {
				f.desktopUntil = now.Add(2 * time.Second)
			}
		}
		// Thumbnails follow an interactive source. A Viewer never forces a
		// desktop to alternate resolution with it, or waits on a busy driver.
		if prev.edge > 192 && ((web || edge == 192) && now.Before(f.desktopUntil) || edge == 192 && now.Before(f.webFocusUntil)) {
			edge = prev.edge
		}
		age := 30 * time.Millisecond
		if want == 192 {
			age = 110 * time.Millisecond
		}
		hit := prev.reusable(edge, arrived)
		if web || want == 192 {
			hit = prev.data != nil && prev.edge >= edge && now.Sub(prev.checked) < age
		}
		if (!fresh && hit) || (fresh && prev.data != nil && !prev.checked.Before(arrived)) {
			stats.cached.Add(1)
			f.mu.Unlock()
			return prev, nil
		}
		if job != nil {
			if web || job.readers+job.waiting >= 32 {
				stats.skipped.Add(1)
				f.mu.Unlock()
				if web {
					return sample{}, nil
				}
				return sample{}, errors.New("画面请求过多，请稍后重试")
			}
			// A gesture guard or assertion must never borrow a capture that
			// began before the observation. Only reuse captures started later.
			if job.readers == 0 || fresh || job.edge < edge {
				job.waiting++
				f.mu.Unlock()
				select {
				case <-ctx.Done():
					f.mu.Lock()
					job.waiting--
					f.mu.Unlock()
					stats.canceled.Add(1)
					return sample{}, ctx.Err()
				case <-job.done:
					if fresh && job.err == nil && !job.frame.checked.Before(arrived) {
						if err := ctx.Err(); err != nil {
							return sample{}, err
						}
						stats.joined.Add(1)
						return job.frame, nil
					}
					continue
				}
			}
			stats.joined.Add(1)
		} else {
			if edge == 0 {
				edge = f.edge
				if edge == 0 {
					edge = 480
				}
			}
			run, cancel := context.WithTimeout(context.WithoutCancel(ctx), 9*time.Second)
			job = &captureFlight{done: make(chan struct{}), cancel: cancel, edge: edge}
			f.running = job
			stats.reads.Add(1)
			go f.produce(run, job, t, d, prev)
		}
		job.readers++
		f.mu.Unlock()
		select {
		case <-job.done:
			if err := ctx.Err(); err != nil {
				return sample{}, err
			}
			return job.frame, job.err
		case <-ctx.Done():
			f.mu.Lock()
			job.readers--
			if job.readers == 0 {
				job.cancel()
			}
			f.mu.Unlock()
			stats.canceled.Add(1)
			return sample{}, ctx.Err()
		}
	}
}

func (f *feed) produce(ctx context.Context, job *captureFlight, t tools, d device, prev sample) {
	frame, err := f.capture(ctx, t, d, job.edge, prev)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopping {
		err = stale
	}
	if err == nil {
		err = ctx.Err()
	}
	// A discarded capture may have advanced the driver's change cursor.
	// Invalidate the cache so the next request forces a full frame.
	f.latest = sample{}
	if err != nil {
		frame = sample{}
		if ctx.Err() == nil && !f.stopping {
			f.stats.failed.Add(1)
		}
	} else if cap(frame.data) <= 6<<20 {
		f.latest = frame
	}
	job.frame, job.err = frame, err
	job.cancel()
	f.running = nil
	close(job.done)
}

func (f *feed) capture(ctx context.Context, t tools, d device, edge int, prev sample) (sample, error) {
	started := time.Now()
	h := http.Header{}
	b, e := f.readSource(ctx, t, d, prev.data == nil || prev.edge != edge, edge, h)
	if e != nil {
		return sample{}, e
	}
	s := sample{data: b, edge: edge, mode: h.Get("X-Preview"), panel: h.Get("X-Panel"), checked: started}
	if len(b) == 0 {
		if prev.mode != s.mode || prev.edge != edge || prev.panel != s.panel {
			return sample{}, errors.New("画面来源已切换，等待新帧")
		}
		s.data = prev.data
	}
	if !isImage(s.data) {
		return sample{}, errors.New("未能获取有效画面")
	}
	if prev.mode == s.mode && prev.edge == edge && prev.panel == s.panel && (len(b) == 0 || bytes.Equal(b, prev.data)) {
		s.tag = prev.tag
		s.data = prev.data
	} else {
		s.tag = nonce(12)
	}
	return s, nil
}

func (a *deck) sourceLocked(d device) *feed {
	f := a.feeds[d.ID]
	if f == nil {
		f = &feed{stats: &a.captureStats, serial: d.Serial, transport: d.Transport}
		a.feeds[d.ID] = f
	}
	f.lastUse = time.Now()
	return f
}

func (a *deck) assignSessionsLocked(next map[string]device) {
	for id, d := range next {
		if d.State != "on" {
			d.Session = ""
		} else {
			old := a.devices[id]
			if old.State == "on" && old.Serial == d.Serial && old.Transport == d.Transport && old.AVD == d.AVD && old.server == d.server && old.guest == d.guest && old.boot == d.boot && old.OS == d.OS && old.Session != "" {
				d.Session = old.Session
			} else {
				d.Session = nonce(12)
			}
		}
		next[id] = d
	}
	// Invalidate *all* per-generation state together, even on same-serial
	// restarts between polls. Never block the global lock on driver close.
	for id, old := range a.devices {
		if next[id].Session != "" && next[id].Session == old.Session {
			continue
		}
		a.takeLocked(id)
		delete(a.lab.probes, id)
		if c := a.controls[id]; c != nil {
			delete(a.controls, id)
			go c.close()
		}
		if f := a.feeds[id]; f != nil {
			delete(a.feeds, id)
			go f.close()
		}
	}
}

type wallBudget struct {
	next     time.Time
	inflight int
}

// The UI already staggers its requests. Bound even multiple clients at the
// capture source. Excess requests skip rather than enqueue a stale frame.
func (a *deck) claimWallLocked(now time.Time) bool {
	limit, interval := 2, 125*time.Millisecond
	if a.conserve {
		limit, interval = 1, 250*time.Millisecond
	}
	if a.wall.inflight >= limit || a.wall.next.After(now) {
		return false
	}
	a.wall.inflight++
	a.wall.next = now.Add(interval)
	return true
}
func (a *deck) releaseWall() {
	a.mu.Lock()
	a.wall.inflight--
	a.mu.Unlock()
}
