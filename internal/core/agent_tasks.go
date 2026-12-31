package core

import (
	"context"
	"errors"
	"slices"
	"time"
)

// A task owns a single generation. Its public receipt and its bearer are
// independent. All membership, lane accounting and audit changes hold deck.mu.
type agentTask struct {
	id       string
	ctx      context.Context
	stop     context.CancelFunc
	inFlight int
}
type taskEvent struct {
	At    int64  `json:"at"`
	Task  string `json:"task"`
	Event string `json:"event"`
}

func (a *deck) noteLocked(g *grant, event string) {
	log := a.lab.audit
	if len(log) >= 32 {
		copy(log, log[1:])
		log = log[:31]
	}
	a.lab.audit = append(log, taskEvent{time.Now().UnixMilli(), g.agent.id, event})
}
func (a *deck) endTaskLocked(g *grant, reason string) {
	if g.agent == nil || a.lab.tasks[g.token] != g {
		return
	}
	delete(a.lab.tasks, g.token)
	g.revision++
	g.agent.stop()
	for id := range g.targets {
		g.drop(id)
	}
	g.clear()
	a.noteLocked(g, reason)
}
func (a *deck) stopTasksLocked(writersOnly bool, reason string) {
	for _, g := range a.lab.tasks {
		if !writersOnly || g.write {
			a.endTaskLocked(g, reason)
		}
	}
}
func (a *deck) expireTasksLocked() {
	now := time.Now()
	for _, g := range a.lab.tasks {
		if !now.Before(g.expires) {
			a.endTaskLocked(g, "到期")
		}
	}
}
func (a *deck) taskForLocked(id string) *grant {
	for _, g := range a.lab.tasks {
		if _, ok := g.targets[id]; ok {
			return g
		}
	}
	return nil
}

func (a *deck) startTaskLocked(g *grant, q labRequest) (any, error) {
	if len(q.Targets) != 1 || q.WebSwipe || q.Minutes != 1 && (q.Minutes != 5 || q.Write) {
		return nil, errors.New("独立任务仅支持单台 MCP；只读 1 或 5 分钟，点按仅 1 分钟")
	}
	if a.lab.grant != nil || a.lab.replay != nil || a.lab.readers != nil {
		return nil, errors.New("请先撤销普通授权或结束脚本回放，再创建独立任务")
	}
	if len(a.lab.tasks) >= 8 {
		return nil, errors.New("最多同时运行 8 个独立任务")
	}
	keys := writerKeys(a.devices[q.Targets[0].ID])
	for _, other := range a.lab.tasks {
		for id := range other.targets {
			if id == q.Targets[0].ID || slices.ContainsFunc(writerKeys(a.devices[id]), func(k string) bool { return slices.Contains(keys, k) }) {
				return nil, errors.New("该设备已分配，请先撤销原任务或选择其他设备")
			}
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	g.agent = &agentTask{id: nonce(6), ctx: ctx, stop: stop}
	if err := a.reserveLocked(g); err != nil {
		stop()
		return nil, err
	}
	if a.lab.tasks == nil {
		a.lab.tasks = map[string]*grant{}
	}
	a.lab.tasks[g.token] = g
	if g.write {
		a.noteLocked(g, "签发点按")
	} else {
		a.noteLocked(g, "签发只读")
	}
	return map[string]any{"token": g.token, "task": g.agent.id, "expires": g.expires.UnixMilli()}, nil
}

// Never echo client-provided method names, arguments, underlying errors or
// device identifiers into the activity log. A reply is not proof of delivery.
func (a *deck) finishTaskCallLocked(g *grant, name string, ok bool) {
	g.agent.inFlight--
	if a.lab.tasks[g.token] != g {
		return
	}
	action := "读取"
	switch name {
	case "tap_and_observe":
		action = "点按"
	case "run_matrix", "run_scenario":
		action = "检查"
	case "inspect", "screenshot", "list_sessions", "wait_for":
	default:
		action = "未知请求"
	}
	if ok {
		a.noteLocked(g, action+" · 已返回")
	} else {
		a.noteLocked(g, action+" · 未完成")
	}
}
