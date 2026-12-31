package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The slot belongs to the guest until the OS is ready, not to the launcher
// process. One cold boot per host, independent of interactive/control slots.
type bootTicket struct {
	waitingSince time.Time
	req          action
	reason       string
	running      bool
}
type bootQueue struct {
	list     []*bootTicket // guarded by deck.mu, including the active head
	cancel   context.CancelFunc
	pressure func(device) string
	launch   func(context.Context, device, action) error
}

func (a *deck) ticket(id string) *bootTicket {
	for _, b := range a.boot.list {
		if b.req.ID == id {
			return b
		}
	}
	return nil
}
func (a *deck) enqueue(q action) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := q.IDs
	if len(ids) == 0 {
		ids = []string{q.ID}
	}
	if a.closing || len(a.boot.list)+len(ids) > 64 {
		return errors.New("启动队列不可用或已满（最多 64 台）")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		d, ok := a.devices[id]
		_, changing := a.changes[id]
		if !ok || seen[id] || a.ticket(id) != nil || d.State != "off" || a.locks[id] || changing || a.recordings[id] != nil {
			return errors.New("设备状态已变化，请刷新后重新选择")
		}
		seen[id] = true
	}
	q.IDs = nil
	for _, id := range ids {
		q.ID = id
		a.boot.list = append(a.boot.list, &bootTicket{req: q})
	}
	if a.boot.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		a.boot.cancel = cancel
		a.jobs.Add(1)
		go a.dispatch(ctx)
	}
	return nil
}
func (a *deck) unqueue(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, b := range a.boot.list {
		if b.req.ID != id {
			continue
		}
		if b.running {
			return errors.New("已经开始启动，不会强制终止模拟器")
		}
		a.boot.list = append(a.boot.list[:i], a.boot.list[i+1:]...)
		return nil
	}
	return errors.New("该设备不在队列中")
}

var errReady = errors.New("未能确认系统就绪，已取消后续排队；请检查设备，勿重复启动")

func (a *deck) dispatch(ctx context.Context) {
	defer a.jobs.Done()
	for {
		a.mu.Lock()
		if a.closing || len(a.boot.list) == 0 {
			a.boot.cancel()
			a.boot.cancel = nil
			a.boot.list = nil
			a.mu.Unlock()
			return
		}
		b := a.boot.list[0]
		d, ok := a.devices[b.req.ID]
		_, changing := a.changes[d.ID]
		if !ok || changing || d.State != "off" || a.locks[d.ID] {
			a.boot.list = a.boot.list[1:]
			a.notices = append(a.notices, b.req.ID+"：设备状态变化，已跳过")
			a.mu.Unlock()
			continue
		}
		a.mu.Unlock()
		reason := a.boot.pressure(d)
		a.mu.Lock()
		if a.closing || len(a.boot.list) == 0 || a.boot.list[0] != b || a.devices[d.ID] != d {
			a.mu.Unlock()
			continue
		}
		if reason != "" {
			if b.waitingSince.IsZero() {
				b.waitingSince = time.Now()
			}
			if time.Since(b.waitingSince) >= 3*time.Minute {
				a.boot.list = nil
				a.notices = append(a.notices, "连续等待资源超过 3 分钟，已取消剩余启动任务")
				a.mu.Unlock()
				continue
			}
			b.reason = reason
			a.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
			continue
		}
		b.running = true
		b.reason = ""
		a.mu.Unlock()
		err := a.boot.launch(ctx, d, b.req)
		a.mu.Lock()
		a.boot.list = a.boot.list[1:]
		if err != nil && !a.closing {
			a.notices = append(a.notices, d.Name+"："+short(err.Error()))
			if errors.Is(err, errReady) {
				a.boot.list = nil
			}
		}
		a.mu.Unlock()
	}
}

func (a *deck) launchReady(parent context.Context, d device, q action) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	release, err := a.writers.claim(d)
	if err != nil {
		return err
	}
	defer release()
	if err := a.power(d, true, q.Headless, q.HostGPU); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 150*time.Second)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			a.mu.Lock()
			if a.changes[d.ID].want == "on" {
				a.clearTransitionLocked(d.ID)
			}
			a.mu.Unlock()
			return errReady
		case <-time.After(time.Second):
		}
		a.mu.Lock()
		current := a.devices[d.ID]
		_, changing := a.changes[d.ID]
		t := a.tools
		a.mu.Unlock()
		if changing {
			continue
		}
		if current.State != "on" || current.Serial == "" {
			return errReady
		}
		if current.OS == "Android" {
			probe, stop := context.WithTimeout(ctx, 4*time.Second)
			out, e := output(probe, t.ADB, current.adbArgs("shell", "getprop", "sys.boot_completed")...)
			stop()
			if e != nil || strings.TrimSpace(string(out)) != "1" {
				continue
			}
		} else if _, e := output(ctx, t.Sim, "bootstatus", current.Serial); e != nil {
			return errReady
		}
		a.mu.Lock()
		latest := a.devices[d.ID]
		a.mu.Unlock()
		if latest.Serial != current.Serial || latest.Transport != current.Transport || latest.State != "on" {
			return errReady
		}
		return nil
	}
}

// AVD config.ini occurs in both plain MiB and Android size suffix formats.
func ramMiB(raw string) uint64 {
	v := strings.ToUpper(strings.TrimSpace(raw))
	v = strings.TrimSuffix(strings.TrimSuffix(v, "IB"), "B")
	unit := uint64(1)
	switch {
	case strings.HasSuffix(v, "G"):
		v = strings.TrimSuffix(v, "G")
		unit = 1024
	case strings.HasSuffix(v, "M"):
		v = strings.TrimSuffix(v, "M")
	}
	n, e := strconv.ParseUint(strings.TrimSpace(v), 10, 32)
	if e != nil || n == 0 || n*unit > 1<<20 {
		return 0
	}
	return n * unit
}
func bootMiB(d device) uint64 {
	if d.OS == "Android" && validAVD(d.AVD) {
		home := avdHome()
		if d.Pool {
			home = d.poolHome
		}
		path := filepath.Join(home, d.AVD+".avd", "config.ini")
		if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() && st.Size() <= 1<<20 {
			data, _ := os.ReadFile(path)
			for _, line := range strings.Split(string(data), "\n") {
				k, v, _ := strings.Cut(line, "=")
				if strings.TrimSpace(k) == "hw.ramSize" {
					if n := ramMiB(v); n != 0 {
						return n
					}
				}
			}
		}
	}
	return 2048
}

// More guests also consume graphics, ADB and window-server memory.
func reserveMiB(count int) uint64 { return 1024 + uint64(min(12, max(0, count-2)))*256 }
func (a *deck) runningLocked() int {
	n := 0
	for _, d := range a.devices {
		if d.State != "off" {
			n++
		}
	}
	return n
}

// Conservative admission guard, not a claim about actual per-VM RSS.
func (a *deck) bootPressure(d device) string {
	a.mu.Lock()
	count := a.runningLocked() + 1
	conserving := a.conserve
	a.mu.Unlock()
	free, warning := memoryBudget()
	if warning || conserving {
		return "系统内存压力较高，等待恢复"
	}
	need := bootMiB(d) + reserveMiB(count)
	if free > 0 && free < need {
		return fmt.Sprintf("等待内存 · 需约 %.1f GiB", float64(need)/1024)
	}
	return ""
}

// Snapshot the request under the deck lock; never read SDK files under it.
func (a *deck) capacity(targets []target) (any, error) {
	if len(targets) == 0 || len(targets) > 64 {
		return nil, errors.New("一次请选择 1–64 台设备")
	}
	group := make([]device, 0, len(targets))
	seen := map[string]bool{}
	a.mu.Lock()
	for _, p := range targets {
		d, ok := a.devices[p.ID]
		if !ok || seen[p.ID] || d.State != "off" || a.ticket(p.ID) != nil {
			a.mu.Unlock()
			return nil, errors.New("设备状态变化，请重新选择")
		}
		seen[p.ID] = true
		group = append(group, d)
	}
	queued := len(a.boot.list)
	count := a.runningLocked() + len(group) + queued
	conserving := a.conserve
	a.mu.Unlock()
	need := reserveMiB(count)
	for _, d := range group {
		need += bootMiB(d)
	}
	free, warning := memoryBudget()
	return map[string]any{"need": need, "reserve": reserveMiB(count), "free": free, "warning": warning || conserving, "queued": queued}, nil
}

// Hysteresis prevents a burst of queued work as soon as a single good
// measurement appears. Never interrupt a gesture or an in-flight job.
func (a *deck) updateBudgetLocked(free uint64, high bool) {
	if high || free != 0 && free < reserveMiB(a.runningLocked()) {
		a.stableScans = 0
		a.conserve = true
	} else if a.conserve && free > reserveMiB(a.runningLocked())+512 {
		a.stableScans++
		if a.stableScans >= 3 {
			a.conserve = false
		}
	} else {
		a.stableScans = 0
	}
	l := &a.lab.jobs
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = 4
	if a.conserve {
		l.limit = 2
	}
	l.schedule()
}
