package core

import (
	"context"
	"simdeck/internal/scenario"

	"errors"
	"fmt"
	"net/http"
	"slices"

	"sync"
	"time"
)

type report struct {
	Key     string        `json:"key"`
	Time    int64         `json:"time"`
	Origin  string        `json:"origin"`
	Steps   int           `json:"steps"`
	Results []checkResult `json:"results"`
}
type archive struct {
	sync.Mutex
	items  []report
	photos map[string][]byte
	size   int
}

const reportLimit = 12 << 20

func (h *archive) add(origin string, count int, rows []checkResult, photos map[string][]byte) report {
	h.Lock()
	defer h.Unlock()
	if h.photos == nil {
		h.photos = map[string][]byte{}
	}
	r := report{nonce(8), time.Now().UnixMilli(), origin, count, slices.Clone(rows)}
	for i := range r.Results {
		row := &r.Results[i]
		b := photos[row.ID]
		if len(b) > 0 && h.size+len(b) > reportLimit {
			row.Detail += " · 截图空间已满，可清空历史"
		} else if len(b) > 0 {
			key := nonce(12)
			row.Photo = key
			h.photos[key] = b
			h.size += len(b)
		}
	}
	h.items = append([]report{r}, h.items...)
	if len(h.items) > 12 {
		for _, v := range h.items[12].Results {
			h.size -= len(h.photos[v.Photo])
			delete(h.photos, v.Photo)
		}
		h.items = h.items[:12]
	}
	return r
}
func (h *archive) list(clear bool) []report {
	h.Lock()
	defer h.Unlock()
	if clear {
		h.items = nil
		h.photos = nil
		h.size = 0
	}
	return append([]report{}, h.items...)
}
func (a *deck) evidence(w http.ResponseWriter, r *http.Request) {
	h := &a.lab.history
	h.Lock()
	b := h.photos[r.URL.Query().Get("key")]
	h.Unlock()
	if len(b) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Write(b)
}

func (a *deck) executeStep(ctx context.Context, g *grant, p target, d device, s scenario.Step) error {
	a.mu.Lock()
	valid := a.validLocked(g, p)
	a.mu.Unlock()
	if !valid || ctx.Err() != nil {
		return stale
	}
	switch s.Op {
	case "wait":
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(s.MS) * time.Millisecond):
			return nil
		}
	case "wait_for":
		return a.awaitNode(ctx, g, p, d, s.Text, time.Duration(s.MS)*time.Millisecond)
	case "expect":
		nodes, e := a.inspect(ctx, d)
		if e != nil {
			return e
		}
		if !findNode(nodes, s.Text) {
			return errors.New("未找到指定控件")
		}
		return nil
	case "frame", "tap", "tap_element", "swipe":
		if s.Op != "frame" && (g == nil || !g.write) {
			return stale
		}
		img, e := a.observe(ctx, g, p)
		if e != nil {
			return e
		}
		w, h, e := img.dimensions()
		if e != nil || s.Op == "frame" {
			return e
		}
		var x, y int
		if s.Page != "" {
			if !g.tree {
				return denied
			}
			nodes, err := a.inspect(ctx, d)
			if err != nil {
				return err
			}
			if _, err = uniqueNode(nodes, s.Page); err != nil {
				return fmt.Errorf("页面前置检查：%w", err)
			}
			if s.Op == "tap_element" {
				x, y, err = elementCenter(nodes, s.Text, d.OS, img.panel, w, h)
				if err != nil {
					return err
				}
			}
		}
		if s.Op != "tap_element" {
			x, y = s.Point[0]*w/10000, s.Point[1]*h/10000
		}
		var drag *swipeEnd
		if s.Op == "swipe" {
			drag = &swipeEnd{s.Point[2] * w / 10000, s.Point[3] * h / 10000, s.MS}
		}
		return a.gesture(ctx, g, p, a.remember(g, p, img), x, y, drag)
	}
	return stale
}

// Reserve every requested generation together. A private grant is never
// exposed over MCP and does not silently replace a user's Agent key.
func (a *deck) reserveReplay(ps []target) (*grant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireTasksLocked()
	if len(a.lab.tasks) > 0 || a.lab.locked || a.lab.replay != nil || a.lab.grant != nil && a.lab.grant.write && time.Now().Before(a.lab.grant.expires) {
		return nil, errors.New("请先解锁输入、撤销点按授权或等上一次回放完成")
	}
	g := &grant{permissions: permissions{screen: true, tree: true}, write: true, targets: map[string]string{}, observations: map[string]observation{}, expires: time.Now().Add(90 * time.Second)}
	for _, p := range ps {
		if !a.validLocked(nil, p) || !a.devices[p.ID].automationReady() {
			return nil, stale
		}
		g.targets[p.ID] = p.Session
	}
	if err := a.reserveLocked(g); err != nil {
		return nil, err
	}
	a.lab.replay = g
	return g, nil
}
func (a *deck) scenario(parent context.Context, g *grant, q labRequest) (report, error) {
	steps, writes, err := scenario.Plan(q.Steps)
	if err != nil {
		return report{}, err
	}
	if len(q.Targets) < 1 || len(q.Targets) > 32 {
		return report{}, errors.New("请选择 1–32 台设备")
	}
	seen := map[string]bool{}
	for _, p := range q.Targets {
		if seen[p.ID] || p.ID == "" || p.Session == "" {
			return report{}, stale
		}
		seen[p.ID] = true
	}
	origin := "桌面脚本"
	if g != nil {
		for _, s := range steps {
			if (s.Op == "frame" && !g.screen) || ((s.Op == "expect" || s.Op == "wait_for") && !g.tree) {
				return report{}, denied
			}
		}
		origin = "Agent 脚本"
		q.Evidence = false
	}
	if writes {
		if g != nil || !q.Write {
			return report{}, errors.New("脚本点击和滑动仅允许在桌面逐次确认后运行")
		}
		g, err = a.reserveReplay(q.Targets)
		if err != nil {
			return report{}, err
		}
		defer func() {
			a.mu.Lock()
			if a.lab.replay == g {
				g.clear()
				a.lab.replay = nil
			}
			a.mu.Unlock()
		}()
	}
	receiptKind := origin
	if writes {
		receiptKind = "桌面操作"
	}
	receiptID, err := a.journal.start(receiptKind, len(steps), len(q.Targets), "")
	if err != nil {
		return report{}, err
	}
	began := time.Now()
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	rows := make([]checkResult, len(q.Targets))
	photos := map[string][]byte{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	size := 0
	for i, p := range q.Targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			r := checkResult{ID: p.ID}
			e := a.task(ctx, g, p, func(d device) error {
				r.Name = d.Name
				for j, s := range steps {
					r.Step = j + 1
					if e := a.executeStep(ctx, g, p, d, s); e != nil {
						extra := ""
						if q.Evidence && ctx.Err() == nil {
							extra = "（未能保留失败画面）"
							if img, err := a.observe(ctx, g, p); err == nil {
								a.mu.Lock()
								current := a.validLocked(g, p)
								a.mu.Unlock()
								mu.Lock()
								if current && size+len(img.data) <= reportLimit {
									photos[p.ID] = img.data
									extra = ""
									size += len(img.data)
								}
								mu.Unlock()
							}
						}
						return fmt.Errorf("第 %d 步 · %s：%w%s", j+1, s.Op, e, extra)
					}
				}
				return nil
			})
			r.OK = e == nil
			r.Detail = fmt.Sprintf("%d 步全部通过", len(steps))
			if e != nil {
				r.Detail = short(e.Error())
				if writes {
					r.Detail += " · 勿自动重试"
				}
			}
			r.Elapsed = time.Since(start).Milliseconds()
			rows[i] = r
		}()
	}
	wg.Wait()
	a.complete(receiptID, rows, began)
	if g != nil && g.agent != nil {
		return report{nonce(8), time.Now().UnixMilli(), origin, len(steps), rows}, nil
	}
	return a.lab.history.add(origin, len(steps), rows, photos), nil
}
