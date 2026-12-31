package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Rebuild from the SDK profile, never copy a running guest, writable disk,
// keys, snapshots or arbitrary emulator flags from the source.
func (a *deck) replica(q manageRequest) (scanReport, error) {
	t := a.getTools()
	d, ok := t.slot(strings.TrimPrefix(q.Source, "android:"))
	if !ok || q.Source != d.ID {
		return scanReport{}, errors.New("只能复用本机独立池模板")
	}
	cfg := filepath.Join(d.poolHome, d.AVD+".avd", "config.ini")
	if st, e := os.Stat(cfg); e != nil || st.Size() > 1<<20 {
		return scanReport{}, stale
	}
	data, e := os.ReadFile(cfg)
	if e != nil {
		return scanReport{}, stale
	}
	var model string
	for _, line := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(line, "=")
		if strings.TrimSpace(k) == "hw.device.name" {
			model = strings.TrimSpace(v)
		}
	}
	meta, e := os.ReadFile(filepath.Join(d.poolHome, "slot.json"))
	var v poolSlot
	if e != nil || json.Unmarshal(meta, &v) != nil || v.AVD != d.AVD || model == "" {
		return scanReport{}, errors.New("模板缺少系统或硬件信息，请新建模板")
	}
	return a.syncInventory(manageRequest{Op: "create", OS: "Android", Name: q.Name, Pool: true, Model: model, Image: v.Image})
}

type lease struct {
	p     target
	until time.Time
}

// Opt in per running generation. Only shut down, never delete a slot. This
// persists only a non-authoritative hint. Restart always requires consent.
func (a *deck) setLease(ps []target, minutes int) error {
	if len(ps) == 0 || len(ps) > 32 || minutes != 0 && minutes != 15 && minutes != 30 && minutes != 60 {
		return errors.New("租期无效")
	}
	var until time.Time
	if minutes > 0 {
		until = time.Now().Add(time.Duration(minutes) * time.Minute)
	}
	return a.applyLease(ps, until, false)
}
func (a *deck) applyLease(ps []target, until time.Time, resuming bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var hints []leaseHint
	for _, p := range ps {
		d := a.devices[p.ID]
		if !d.Pool || d.OS != "Android" || !slotID.MatchString(d.AVD) || d.ID != "android:"+d.AVD || !d.automationReady() || !a.validLocked(nil, p) || a.locks[p.ID] {
			return errors.New("请选择在线的独立 Android 测试池实例")
		}
		if resuming {
			_, active := a.leases[p.ID]
			if active || a.recordings[p.ID] != nil || time.Until(until) < time.Second || time.Until(until) > time.Hour {
				return stale
			}
		}
		h := leaseHint{Slot: d.AVD, guest: fingerprint(d.guest)}
		if !until.IsZero() {
			h.Until = until.UnixMilli()
		}
		hints = append(hints, h)
	}
	if resuming {
		if len(hints) != 1 || !a.journal.matches(hints[0]) {
			return stale
		}
	} else if e := a.journal.saveHints(hints); e != nil {
		return e
	}
	if a.leases == nil {
		a.leases = map[string]lease{}
	}

	for _, p := range ps {
		if until.IsZero() {
			delete(a.leases, p.ID)
		} else {
			a.leases[p.ID] = lease{p, until}
		}
	}
	return nil
}
func (a *deck) reapLeasesLocked(now time.Time) {
	for id, l := range a.leases {
		d := a.devices[id]
		if a.closing || !d.Pool || !d.automationReady() || !a.validLocked(nil, l.p) {
			delete(a.leases, id)
			continue
		}
		if now.Before(l.until) || a.locks[id] {
			continue
		}
		delete(a.leases, id)
		if a.journal.saveHints([]leaseHint{{Slot: d.AVD}}) != nil {
			a.notices = append(a.notices, "租约记录无法更新，已取消自动关机")
			continue
		}
		if a.recordings[id] != nil {
			a.notices = append(a.notices, d.Name+" 正在录屏，已取消到期关机")
			continue
		}
		a.locks[id] = true
		a.jobs.Add(1)
		go func() {
			defer a.jobs.Done()
			a.limit <- struct{}{}
			defer func() { <-a.limit }()
			err := a.power(d, false, false, false)
			a.mu.Lock()
			defer a.mu.Unlock()
			delete(a.locks, id)
			if err != nil {
				a.notices = append(a.notices, d.Name+" 到期关机失败："+short(err.Error()))
			} else {
				a.notices = append(a.notices, d.Name+" 租期结束，已提交关机")
			}
		}()
	}
}
