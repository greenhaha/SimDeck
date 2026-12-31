package core

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Scopes never change after issuance. A tap always consumes a screen
// observation. No operation implicitly grants tree or screen access.
type permissions struct{ screen, tree bool }

var denied = errors.New("当前密钥没有该权限，请在桌面重新选择授权范围")

func parseScopes(list []string, write bool) (permissions, error) {
	var p permissions
	for _, s := range list {
		switch {
		case s == "screen" && !p.screen:
			p.screen = true
		case s == "inspect" && !p.tree:
			p.tree = true
		default:
			return permissions{}, denied
		}
	}
	if !p.screen && (write || !p.tree) {
		return permissions{}, denied
	}
	return p, nil
}

// An unidentified launcher can still use manual compatibility mode, but a
// positively identified launcher must never be followed across a restart.
func (d device) retired() bool {
	return d.server != nil && d.server.dead.Load() || d.boot.pid > 0 && !d.boot.alive()
}

func (d device) automationReady() bool {
	if d.needsBootID {
		return d.boot.alive()
	}
	if d.tracked {
		return d.server != nil && !d.retired() && transportID.MatchString(d.Transport) && bootUUID.MatchString(d.guest)
	}
	return d.OS != "Android" || d.Transport != ""
}

type probeState struct {
	session string
	checked time.Time
	count   int
	ok      bool
}

// Only cache capability metadata. Never keep labels, coordinates, errors
// containing device output, or the tree itself.
func (a *deck) inspect(ctx context.Context, d device) ([]node, error) {
	nodes, err := a.readNodes(ctx, d)
	if err == nil && len(nodes) == 0 {
		err = errors.New("当前页面未返回可用控件，请切换到普通页面重试")
	}
	if ctx.Err() == nil {
		a.mu.Lock()
		if a.validLocked(nil, target{d.ID, d.Session}) {
			if a.lab.probes == nil {
				a.lab.probes = map[string]probeState{}
			}
			a.lab.probes[d.ID] = probeState{d.Session, time.Now(), len(nodes), err == nil}
		}
		a.mu.Unlock()
	}
	return nodes, err
}
func (a *deck) treeStatusLocked(d device, configured bool) string {
	if !configured {
		return "unconfigured"
	}
	s, ok := a.lab.probes[d.ID]
	if !ok || d.Session != s.session || time.Since(s.checked) > time.Minute {
		return "unknown"
	}
	if !s.ok {
		return "unavailable"
	}
	return "verified"
}
func (a *deck) probe(ctx context.Context, targets []target) ([]checkResult, error) {
	return a.batch(ctx, nil, targets, func(ctx context.Context, p target, d device) (string, error) {
		nodes, e := a.inspect(ctx, d)
		if e != nil {
			return "", e
		}
		return fmt.Sprintf("控件可读 · %d 个节点 · 仅缓存状态 60 秒", len(nodes)), nil
	})
}

// A retry is always read-only, bounded by the caller's deadline. Recheck
// takeover, generation and cancellation before every external command.
func (a *deck) awaitNode(parent context.Context, g *grant, p target, d device, text string, limit time.Duration) error {
	if g != nil && !g.tree {
		return denied
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	for {
		a.mu.Lock()
		ok := a.validLocked(g, p)
		a.mu.Unlock()
		if !ok {
			return stale
		}
		if ctx.Err() != nil {
			break
		}
		nodes, err := a.inspect(ctx, d)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			return err
		}
		if findNode(nodes, text) {
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(350 * time.Millisecond):
		}
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	return errors.New("未在限时内匹配目标")
}
