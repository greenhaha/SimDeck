package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// Polled only by the performance panel or during a benchmark. Do not mix volatile
// counters into /list: that would invalidate the whole desktop every poll.
func (a *deck) diagnostics(w http.ResponseWriter, _ *http.Request) {
	free, warning := memoryBudget()
	a.mu.Lock()
	l := &a.lab.jobs
	l.mu.Lock()
	limit := l.limit
	if limit == 0 {
		limit = 4
	}
	v := object{
		"capture": a.captureStats.snapshot(), "freeMiB": free, "warning": warning || a.conserve, "feeds": len(a.feeds),
		"wall": a.wall.inflight, "burst": a.bursting, "lastBurst": a.lastBurst, "boot": len(a.boot.list),
		"active": len(l.running), "limit": limit, "waiting": len(l.waiting),
		"benchmark": a.benchRound > 0, "round": a.benchRound, "rounds": benchmarkRounds,
	}
	l.mu.Unlock()
	a.mu.Unlock()
	processStats(v)
	respond(w, v, nil)
}

const benchmarkRounds = 10

var benchmarkStopped = errors.New("内存压力较高或有设备正在启动，已中止压测")

func (a *deck) benchmarkReadyLocked() bool {
	return !a.closing && !a.conserve && len(a.boot.list) == 0
}

// Ten synchronised *rounds*, not a new producer per card. Rejoin the normal
// FIFO between rounds. No implicit boot, input, files or captured bytes in
// the report. Include time spent waiting for the automated worker.
func (a *deck) benchmark(parent context.Context, ps []target) ([]checkResult, error) {
	a.mu.Lock()
	if len(ps) < 1 || len(ps) > 12 || a.benchRound != 0 {
		a.mu.Unlock()
		return nil, errors.New("一次仅能运行一组压测，请选择 1–12 台已就绪设备")
	}
	seen := map[string]bool{}
	for _, p := range ps {
		if seen[p.ID] || !a.validLocked(nil, p) {
			a.mu.Unlock()
			return nil, stale
		}
		seen[p.ID] = true
	}
	a.benchRound = 1
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.benchRound = 0; a.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	const rounds = benchmarkRounds
	times := make([][]int64, len(ps))
	out := make([]checkResult, len(ps))
	for i := 0; i < rounds; i++ {
		start := time.Now()
		a.mu.Lock()
		a.benchRound = i + 1
		ready := a.benchmarkReadyLocked()
		a.mu.Unlock()
		if !ready {
			return nil, benchmarkStopped
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rows, e := a.batch(ctx, nil, ps, func(ctx context.Context, p target, d device) (string, error) {
			a.mu.Lock()
			ready := a.benchmarkReadyLocked()
			a.mu.Unlock()
			if !ready {
				return "", benchmarkStopped
			}
			s, e := a.observe(ctx, nil, p)
			if e != nil {
				return "", e
			}
			w, h, e := s.dimensions()
			return fmt.Sprintf("%s · %d×%d", s.mode, w, h), e
		})
		if e != nil {
			return nil, e
		}
		a.mu.Lock()
		ready = a.benchmarkReadyLocked()
		a.mu.Unlock()
		if !ready {
			return nil, benchmarkStopped
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for j, r := range rows {
			if !r.OK {
				return nil, fmt.Errorf("第 %d 轮 · %s · %s", i+1, r.Name, r.Detail)
			}
			times[j] = append(times[j], r.Elapsed)
			out[j] = r
		}
		if wait := time.Until(start.Add(500 * time.Millisecond)); wait > 0 && i+1 < rounds {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
	}
	for j, r := range out {
		slices.Sort(times[j])
		r.Elapsed = times[j][rounds-1]
		r.Detail = fmt.Sprintf("%s · %d 次 · P50 %d ms · 最慢 %d ms", r.Detail, rounds, times[j][rounds/2-1], r.Elapsed)
		out[j] = r
	}
	return out, nil
}
