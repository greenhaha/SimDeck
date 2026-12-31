package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

type grant struct {
	agent   *agentTask
	writers map[string]func()
	timer   *time.Timer
	permissions
	revision        uint64
	token           string
	expires         time.Time
	write           bool
	webSwipe        bool
	webHead         webBroadcast
	webObservations map[string]observation
	targets         map[string]string // device -> generation; never follows a reboot
	observations    map[string]observation
}
type observation struct {
	tag, cursor string
	expires     time.Time
}
type lab struct {
	tasks   map[string]*grant
	audit   []taskEvent
	readers map[string]*grant
	probes  map[string]probeState
	history archive
	replay  *grant
	locked  bool
	grant   *grant
	jobs    lanes
}
type target struct {
	ID      string `json:"id"`
	Session string `json:"session"`
}
type labRequest struct {
	Isolated bool            `json:"isolated"`
	Key      string          `json:"key"`
	Deadline int64           `json:"deadline"`
	Source   *string         `json:"source"`
	Scopes   []string        `json:"scopes"`
	Steps    json.RawMessage `json:"steps"`
	Evidence bool            `json:"evidence"`
	Minutes  int             `json:"minutes"`
	Op       string          `json:"op"`
	Targets  []target        `json:"targets"`
	WebSwipe bool            `json:"webSwipe"`
	Write    bool            `json:"write"`
	Text     string          `json:"text"`
}

var stale = errors.New("授权已失效、设备已切换或人工已接管，请重新选择设备")

func (a *deck) validLocked(g *grant, p target) bool {
	d := a.devices[p.ID]
	_, changing := a.changes[p.ID]
	if a.closing || changing || a.ticket(p.ID) != nil || d.State != "on" || d.Session == "" || d.Session != p.Session {
		return false
	}
	if g == nil {
		return !d.retired()
	}
	return d.automationReady() && (a.clientLocked(g) || a.lab.replay == g) && time.Now().Before(g.expires) && g.targets[p.ID] == d.Session
}
func (a *deck) takeLocked(id string) {
	if g := a.taskForLocked(id); g != nil {
		a.endTaskLocked(g, "接管或设备变更")
	}
	for key, g := range a.lab.readers {
		if _, ok := g.targets[id]; !ok {
			continue
		}
		g.revision++
		g.webHead = webBroadcast{}
		g.drop(id)
		if len(g.targets) == 0 {
			delete(a.lab.readers, key)
		}
	}
	if g := a.lab.replay; g != nil {
		g.drop(id)
	}
	if g := a.lab.grant; g != nil {
		if _, ok := g.targets[id]; ok {
			g.revision++
			g.webHead = webBroadcast{}
		}
		g.drop(id)
		if len(g.targets) == 0 {
			a.lab.grant.clear()
			a.lab.grant = nil
		}
	}
}
func (a *deck) authorize(q labRequest) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireTasksLocked()
	if g := a.lab.grant; g != nil && !time.Now().Before(g.expires) {
		g.clear()
		a.lab.grant = nil
	}
	switch q.Op {
	case "taskAudit":
		return append([]taskEvent{}, a.lab.audit...), nil
	case "revokeTask":
		for _, g := range a.lab.tasks {
			if g.agent.id == q.Key {
				a.endTaskLocked(g, "撤销")
				return true, nil
			}
		}
		return nil, stale
	case "lock", "unlock":
		a.lab.locked = q.Op == "lock"
		if a.lab.locked {
			a.stopTasksLocked(true, "锁定输入")
			a.lab.replay.clear()
			a.lab.replay = nil
		}
		if a.lab.locked && a.lab.grant != nil && a.lab.grant.write {
			a.lab.grant.clear()
			a.lab.grant = nil
		}
		return true, nil
	case "revoke":
		a.stopTasksLocked(false, "全部撤销")
		a.lab.replay.clear()
		a.lab.replay = nil
		a.lab.grant.clear()
		a.lab.grant = nil
		return true, nil
	case "take":
		if len(q.Targets) != 1 || !a.validLocked(nil, q.Targets[0]) {
			return nil, stale
		}
		a.takeLocked(q.Targets[0].ID)
		return true, nil
	case "grant":
		if !q.Isolated && len(a.lab.tasks) != 0 {
			return nil, errors.New("请先撤销独立任务，再生成普通密钥")
		}
		if q.Isolated && q.Minutes == 0 {
			q.Minutes = 1
		}
		if a.lab.replay != nil && q.Write {
			return nil, errors.New("桌面脚本正在回放")
		}
		if a.lab.locked && q.Write {
			return nil, errors.New("设备输入已锁定")
		}
		if len(q.Targets) < 1 || len(q.Targets) > 32 {
			return nil, errors.New("请选择 1–32 台运行中的设备")
		}
		if q.WebSwipe && !q.Write {
			return nil, denied
		}
		scope, err := parseScopes(q.Scopes, q.Write)
		if err != nil {
			return nil, err
		}
		if q.Minutes == 0 {
			q.Minutes = 15
		}
		if q.Minutes != 1 && q.Minutes != 5 && q.Minutes != 15 {
			return nil, errors.New("密钥有效期只支持 1、5 或 15 分钟")
		}
		g := &grant{permissions: scope, token: nonce(32), expires: time.Now().Add(time.Duration(q.Minutes) * time.Minute), write: q.Write, webSwipe: q.WebSwipe, webObservations: map[string]observation{}, targets: map[string]string{}, observations: map[string]observation{}}
		for _, p := range q.Targets {
			if !a.validLocked(nil, p) {
				return nil, stale
			}
			if !a.devices[p.ID].automationReady() {
				return nil, errors.New("无法确认模拟器启动实例，请刷新设备后重新授权")
			}
			if _, dup := g.targets[p.ID]; dup {
				return nil, stale
			}
			g.targets[p.ID] = p.Session
		}
		if q.Isolated {
			return a.startTaskLocked(g, q)
		}
		if err := a.reserveLocked(g); err != nil {
			return nil, err
		}
		a.lab.grant.clear()
		a.lab.grant = g
		return map[string]any{"token": g.token, "expires": g.expires.UnixMilli()}, nil
	}
	return nil, errors.New("不支持的操作")
}
func (a *deck) labAPI(w http.ResponseWriter, r *http.Request) {
	var q labRequest
	if !readJSON(w, r, 32768, &q) {
		http.Error(w, "请求格式错误", 400)
		return
	}
	switch q.Op {
	case "history", "enableHistory", "eraseHistory", "resumeCheck", "resumeLease", "forgetLease":
		v, e := a.recoverAction(r.Context(), q)
		respond(w, v, e)
		return
	case "benchmark":
		rows, e := a.benchmark(r.Context(), q.Targets)
		if e == nil {
			a.lab.history.add("采集压测 · 最慢耗时", benchmarkRounds, rows, nil)
		}
		respond(w, rows, e)
		return
	case "probe":
		result, e := a.probe(r.Context(), q.Targets)
		respond(w, result, e)
		return
	case "script":
		// Preserve duplicate keys and exact numerals from the editor. Validation
		// must run on the original source, not a JS parse/stringify round trip.
		if q.Source != nil {
			if len(q.Steps) > 0 {
				http.Error(w, "脚本来源重复", 400)
				return
			}
			q.Steps = json.RawMessage(*q.Source)
		}
		report, e := a.scenario(r.Context(), nil, q)
		respond(w, report, e)
		return
	case "reports", "clearReports":
		respond(w, a.lab.history.list(q.Op == "clearReports"), nil)
		return
	}
	if q.Op == "lease" {
		respond(w, true, a.setLease(q.Targets, q.Minutes))
		return
	}
	if q.Op == "capacity" {
		estimate, e := a.capacity(q.Targets)
		respond(w, estimate, e)
		return
	}
	if q.Op == "run" {
		result, e := a.matrix(r.Context(), nil, q.Targets, q.Text)
		if e == nil {
			a.lab.history.add("批量检查", 1, result, nil)
		}
		respond(w, result, e)
		return
	}
	v, e := a.authorize(q)
	respond(w, v, e)
}

// FIFO per target; an unrelated device may pass a blocked lane. Waiting
// never holds a worker slot. Cancellation drops pending actions, not a tap
// already handed to the simulator.
type lane struct {
	id     string
	start  chan struct{}
	active bool
}
type lanes struct {
	mu      sync.Mutex
	limit   int
	running map[string]bool
	waiting []*lane
}

func (l *lanes) schedule() {
	limit := l.limit
	if limit == 0 {
		limit = 4
	}
	for i := 0; i < len(l.waiting) && len(l.running) < limit; {
		job := l.waiting[i]
		if l.running[job.id] {
			i++
			continue
		}
		l.waiting = append(l.waiting[:i], l.waiting[i+1:]...)
		l.running[job.id] = true
		job.active = true
		close(job.start)
	}
}
func (l *lanes) done(job *lane) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if job.active {
		delete(l.running, job.id)
	} else {
		for i, j := range l.waiting {
			if j == job {
				l.waiting = append(l.waiting[:i], l.waiting[i+1:]...)
				break
			}
		}
	}
	l.schedule()
}
func (a *deck) task(ctx context.Context, g *grant, p target, fn func(device) error) error {
	a.mu.Lock()
	if !a.validLocked(g, p) {
		a.mu.Unlock()
		return stale
	}
	a.jobs.Add(1)
	a.mu.Unlock()
	defer a.jobs.Done()
	l := &a.lab.jobs
	l.mu.Lock()
	if len(l.running)+len(l.waiting) >= 32 {
		l.mu.Unlock()
		return errors.New("任务队列已满（32）")
	}
	if l.running == nil {
		l.running = map[string]bool{}
	}
	job := &lane{id: p.ID, start: make(chan struct{})}
	l.waiting = append(l.waiting, job)
	l.schedule()
	l.mu.Unlock()
	defer l.done(job)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-job.start:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	a.mu.Lock()
	ok := a.validLocked(g, p)
	d := a.devices[p.ID]
	a.mu.Unlock()
	if !ok {
		return stale
	}
	if g != nil && !a.getTools().sameGuest(ctx, d) {
		return stale
	}
	e := fn(d)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validLocked(g, p) {
		return stale
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return e
}
