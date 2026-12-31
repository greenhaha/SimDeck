package core

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// A cursor is one-use, grant-local and bound to an observed frame. Consume
// before I/O, including the ambiguous case where a reply gets lost.
func (a *deck) remember(g *grant, p target, s sample) string {
	return a.issueCursor(g, p, s, false)
}
func (a *deck) issueCursor(g *grant, p target, s sample, web bool) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validLocked(g, p) || !g.write {
		return ""
	}
	cursor := nonce(16)
	observations := g.observations
	if web {
		observations = g.webObservations
	}
	observations[p.ID] = observation{s.tag, cursor, time.Now().Add(15 * time.Second)}
	return cursor
}
func (a *deck) tap(ctx context.Context, g *grant, p target, cursor string, x, y int) error {
	return a.gesture(ctx, g, p, cursor, x, y, nil)
}

type swipeEnd struct{ x, y, ms int }

func (a *deck) gesture(ctx context.Context, g *grant, p target, cursor string, x, y int, drag *swipeEnd) error {
	return a.dispatchGesture(ctx, g, p, cursor, x, y, drag, false)
}
func (a *deck) dispatchGesture(ctx context.Context, g *grant, p target, cursor string, x, y int, drag *swipeEnd, web bool) error {
	a.mu.Lock()
	if g == nil || !a.validLocked(g, p) || !g.write {
		a.mu.Unlock()
		return stale
	}
	observations := g.observations
	if web {
		observations = g.webObservations
	}
	seen := observations[p.ID]
	if cursor == "" || cursor != seen.cursor || time.Now().After(seen.expires) {
		a.mu.Unlock()
		return errors.New("请重新观察，不要重发点击")
	}
	delete(observations, p.ID)
	a.mu.Unlock()
	s, e := a.observe(ctx, g, p)
	if e != nil {
		return e
	}
	if seen.tag != s.tag {
		return errors.New("画面已变化，未点击；请重新观察")
	}
	w, h, e := s.dimensions()
	if e != nil || x < 0 || x >= w || y < 0 || y >= h {
		return errors.New("超出截图坐标范围")
	}
	if drag != nil && (drag.x < 0 || drag.x >= w || drag.y < 0 || drag.y >= h || drag.ms < 75 || drag.ms > 3000 || x == drag.x && y == drag.y) {
		return errors.New("滑动距离过短或超过画面范围")
	}
	a.mu.Lock()
	if !a.validLocked(g, p) || ctx.Err() != nil || time.Now().After(seen.expires) {
		a.mu.Unlock()
		return stale
	}
	d := a.devices[p.ID]
	c := a.controllerLocked(d)
	t := a.tools
	a.mu.Unlock()
	if !c.mu.TryLock() {
		return errors.New("设备正在被操作")
	}
	defer c.mu.Unlock()
	if c.closed || c.down || c.finger != nil {
		return errors.New("设备正在被操作或已离线")
	}
	if d.OS == "iOS" && c.worker == nil {
		if e := c.ios(t, action{Op: "connect"}); e != nil {
			return e
		}
		current, err := a.observe(ctx, g, p)
		if err != nil || seen.tag != current.tag {
			return errors.New("连接期间画面变化，未点击")
		}
	}
	release, err := a.writers.claim(d)
	if err != nil {
		return err
	}
	defer release()
	// This is the final dispatch boundary: a human action withdraws the grant.
	a.mu.Lock()
	ok := a.validLocked(g, p)
	a.mu.Unlock()
	if !ok || ctx.Err() != nil || time.Now().After(seen.expires) {
		return stale
	}
	if d.OS == "Android" {
		if d.Transport == "" {
			return errors.New("缺少稳定的 ADB transport，拒绝自动点击")
		}
		pw, ph := w, h
		if s.panel != "" {

			if _, e := fmt.Sscanf(s.panel, "%dx%d", &pw, &ph); e != nil || pw < 1 || ph < 1 {
				return stale
			}
			x, y = x*pw/w, y*ph/h
		}
		if drag != nil {
			return a.androidInput(d, action{Op: "swipe", Points: []int{x, y, drag.x * pw / w, drag.y * ph / h, drag.ms}})
		}
		return a.androidInput(d, action{Op: "tap", Points: []int{x, y}})
	}
	if d.OS != "iOS" {
		return stale
	}
	points := []int{x * 1000000 / w, y * 1000000 / h}
	if e := c.ios(t, action{Op: "down", Points: points}); e != nil {
		return e
	}
	if drag == nil {
		time.Sleep(55 * time.Millisecond)
	} else {
		// Acknowledged moves only. Do not queue stale positions on a slow worker.
		start := time.Now()
		duration := time.Duration(drag.ms) * time.Millisecond
		tick := time.NewTicker(time.Second / 60)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				c.ios(t, action{Op: "release"})
				return ctx.Err()
			case <-tick.C:
			}
			a.mu.Lock()
			ok := a.validLocked(g, p)
			a.mu.Unlock()
			if !ok {
				c.ios(t, action{Op: "release"})
				return stale
			}
			u := min(time.Since(start), duration).Microseconds()
			interpolate := func(first, last, size int) int {
				return int((int64(first)*1000000 + int64(last-first)*1000000*u/duration.Microseconds()) / int64(size))
			}
			points = []int{interpolate(x, drag.x, w), interpolate(y, drag.y, h)}
			if u == duration.Microseconds() {
				break
			}
			if err := c.ios(t, action{Op: "move", Points: points}); err != nil {
				return err
			}
		}
	}
	return c.ios(t, action{Op: "up", Points: points})
}
