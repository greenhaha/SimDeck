package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// This database is a receipt book, NOT a command queue. No serialized
// requests, scripts, device output, attachment keys or credentials belong here.
type journal struct {
	mu          sync.Mutex
	file        string
	db          *sql.DB
	unavailable bool
}
type receipt struct {
	Key     string `json:"key"`
	Started int64  `json:"started"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Steps   int    `json:"steps"`
	Total   int    `json:"total"`
	Passed  int    `json:"passed"`
	Elapsed int64  `json:"ms"`
}
type leaseHint struct {
	Slot  string  `json:"slot"`
	Until int64   `json:"until"`
	Match *target `json:"match,omitempty"`
	Name  string  `json:"name,omitempty"`
	guest string
}
type recovery struct {
	Enabled     bool        `json:"enabled"`
	Unavailable bool        `json:"unavailable"`
	Jobs        []receipt   `json:"jobs"`
	Hints       []leaseHint `json:"leases"`
}

var journalError = errors.New("本机恢复库不可用。请退出其他 SimDeck；如仍失败，退出后备份并移走 recovery-v1.sqlite 及同名附属文件。未自动覆盖原库")

const schema = `CREATE TABLE jobs(
 id TEXT PRIMARY KEY, started INTEGER NOT NULL, kind TEXT NOT NULL,
 state TEXT NOT NULL, steps INTEGER NOT NULL, total INTEGER NOT NULL,
 passed INTEGER NOT NULL DEFAULT 0, elapsed INTEGER NOT NULL DEFAULT 0,
 binding TEXT NOT NULL DEFAULT '');
 CREATE TABLE hints(slot TEXT PRIMARY KEY, guest TEXT NOT NULL, deadline INTEGER NOT NULL);
 PRAGMA user_version=1;`

const pruneJobs = "DELETE FROM jobs WHERE state!='running' AND rowid NOT IN (SELECT rowid FROM jobs WHERE state!='running' ORDER BY rowid DESC LIMIT 100)"

// Only a private, valid database constitutes opt-in. An exclusive connection
// prevents a second window from marking an active window's work interrupted.
func (j *journal) open(create bool) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db != nil {
		return nil
	}
	if j.file == "" {
		return journalError
	}
	st, err := os.Lstat(j.file)
	fresh := os.IsNotExist(err)
	if fresh && !create {
		return nil
	}
	j.unavailable = true
	if fresh {
		if os.MkdirAll(filepath.Dir(j.file), 0700) != nil {
			return journalError
		}
		f, e := os.OpenFile(j.file, os.O_EXCL|os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			return journalError
		}
		f.Close()
	} else if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 && runtime.GOOS != "windows" || st.Size() < 100 || st.Size() > 8<<20 {
		return journalError
	}
	db, e := sql.Open("sqlite", j.file)
	if e != nil {
		return journalError
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if j.db == nil {
			db.Close()
		}
	}()
	if _, e = db.Exec("PRAGMA trusted_schema=OFF; PRAGMA busy_timeout=200; PRAGMA locking_mode=EXCLUSIVE; PRAGMA secure_delete=ON; PRAGMA synchronous=FULL;"); e != nil {
		return journalError
	}
	tx, e := db.Begin()
	if e != nil {
		return journalError
	}
	defer tx.Rollback()
	if fresh {
		if _, e = tx.Exec(schema); e != nil {
			return journalError
		}
	}
	var version int
	var ok string
	if tx.QueryRow("PRAGMA user_version").Scan(&version) != nil || version != 1 ||
		tx.QueryRow("PRAGMA quick_check(1)").Scan(&ok) != nil || ok != "ok" {
		return journalError
	}
	if _, e = tx.Exec("UPDATE jobs SET state='interrupted' WHERE state='running'; DELETE FROM hints WHERE deadline < ?", time.Now().Add(-24*time.Hour).UnixMilli()); e != nil {
		return journalError
	}
	// A process that repeatedly exits before finish must not defeat retention.
	if _, e = tx.Exec(pruneJobs); e != nil {
		return journalError
	}
	if tx.Commit() != nil {
		return journalError
	}
	j.db = db
	j.unavailable = false
	return nil
}
func (j *journal) close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db != nil {
		j.db.Close()
		j.db = nil
	}
}
func (j *journal) erase() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db == nil {
		return journalError
	}
	if _, e := j.db.Exec("DELETE FROM jobs;DELETE FROM hints;"); e != nil {
		return journalError
	}
	j.db.Close()
	j.db = nil
	if os.Remove(j.file) != nil {
		j.unavailable = true
		return journalError
	}
	return nil
}
func (j *journal) list() (recovery, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := recovery{Enabled: j.db != nil, Unavailable: j.unavailable, Jobs: []receipt{}, Hints: []leaseHint{}}
	if j.db == nil {
		return v, nil
	}
	rows, e := j.db.Query("SELECT id,started,kind,state,steps,total,passed,elapsed FROM jobs ORDER BY rowid DESC LIMIT 100")
	if e != nil {
		return v, journalError
	}
	defer rows.Close()
	for rows.Next() {
		var r receipt
		if rows.Scan(&r.Key, &r.Started, &r.Kind, &r.State, &r.Steps, &r.Total, &r.Passed, &r.Elapsed) != nil {
			return v, journalError
		}
		v.Jobs = append(v.Jobs, r)
	}
	if rows.Err() != nil {
		return v, journalError
	}
	hints, e := j.db.Query("SELECT slot,guest,deadline FROM hints ORDER BY deadline LIMIT 128")
	if e != nil {
		return v, journalError
	}
	defer hints.Close()
	for hints.Next() {
		var h leaseHint
		if hints.Scan(&h.Slot, &h.guest, &h.Until) != nil {
			return v, journalError
		}
		if slotID.MatchString(h.Slot) {
			v.Hints = append(v.Hints, h)
		}
	}
	if hints.Err() != nil {
		return v, journalError
	}
	return v, nil
}
func fingerprint(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (a *deck) binding(ps []target) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var ids []string
	for _, p := range ps {
		d := a.devices[p.ID]
		if !a.validLocked(nil, p) || !d.automationReady() {
			return ""
		}
		ids = append(ids, fingerprint(fmt.Sprintf("%s:%v:%s", d.ID, d.boot, d.guest)))
	}
	slices.Sort(ids)
	return strings.Join(ids, "")
}
func (j *journal) start(kind string, steps, total int, binding string) (string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db == nil {
		return "", nil
	}
	id := nonce(12)
	_, e := j.db.Exec("INSERT INTO jobs(id,started,kind,state,steps,total,binding) VALUES(?,?,?,'running',?,?,?)", id, time.Now().UnixMilli(), kind, steps, total, binding)
	if e != nil {
		return "", journalError
	}
	return id, nil
}
func (j *journal) finish(id string, rows []checkResult, elapsed time.Duration) error {
	if id == "" {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db == nil {
		return nil
	}
	passed := 0
	for _, r := range rows {
		if r.OK {
			passed++
		}
	}
	_, e := j.db.Exec(`UPDATE jobs SET state='done',passed=?,elapsed=?,binding='' WHERE id=?;`+pruneJobs, passed, elapsed.Milliseconds(), id)
	if e != nil {
		return journalError
	}
	return nil
}
func (a *deck) complete(id string, rows []checkResult, start time.Time) {
	if a.journal.finish(id, rows, time.Since(start)) != nil {
		a.mu.Lock()
		a.notices = append(a.notices, "本次结果未能写入恢复库，请核对内存报告，不要重复操作")
		a.mu.Unlock()
	}
}

// Caller holds deck.mu. Serializes stale UI actions with forget, erase and lease updates.
func (j *journal) matches(h leaseHint) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	var one int
	return j.db != nil && j.db.QueryRow("SELECT 1 FROM hints WHERE slot=? AND guest=? AND deadline=?", h.Slot, h.guest, h.Until).Scan(&one) == nil
}
func (j *journal) saveHints(hints []leaseHint) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.db == nil {
		return nil
	}
	tx, e := j.db.Begin()
	if e != nil {
		return journalError
	}
	defer tx.Rollback()
	for _, h := range hints {
		if h.Until == 0 {
			_, e = tx.Exec("DELETE FROM hints WHERE slot=?", h.Slot)
		} else {
			_, e = tx.Exec("INSERT OR REPLACE INTO hints(slot,guest,deadline) VALUES(?,?,?)", h.Slot, h.guest, h.Until)
		}
		if e != nil {
			return journalError
		}
	}
	if tx.Commit() != nil {
		return journalError
	}
	return nil
}
func (a *deck) recoveryState() (recovery, error) {
	v, e := a.journal.list()
	if e != nil {
		return v, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, h := range v.Hints {
		d := a.devices["android:"+h.Slot]
		if _, ok := a.leases[d.ID]; ok {
			continue
		}
		if d.Pool && d.AVD == h.Slot {
			h.Name = d.Name
			if d.automationReady() && d.State == "on" && fingerprint(d.guest) == h.guest && a.recordings[d.ID] == nil && h.Until > time.Now().UnixMilli() {
				h.Match = &target{d.ID, d.Session}
			}
		}
		v.Hints[n] = h
		n++
	}
	v.Hints = v.Hints[:n]
	return v, nil
}
func (a *deck) recoverAction(ctx context.Context, q labRequest) (any, error) {
	j := &a.journal
	switch q.Op {
	case "enableHistory":
		if e := j.open(true); e != nil {
			return nil, e
		}
	case "eraseHistory":
		a.mu.Lock()
		err := j.erase()
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
	case "resumeCheck":
		// An interrupted, plain desktop frame check is the sole resumable task.
		bind := a.binding(q.Targets)
		if bind == "" || len(q.Targets) > 32 {
			return nil, stale
		}
		j.mu.Lock()
		if j.db == nil {
			j.mu.Unlock()
			return nil, journalError
		}
		r, e := j.db.Exec("UPDATE jobs SET state='replaced',binding='' WHERE id=? AND kind='画面检查' AND state='interrupted' AND binding=?", q.Key, bind)
		j.mu.Unlock()
		if e != nil {
			return nil, journalError
		}
		if count, _ := r.RowsAffected(); count != 1 {
			return nil, errors.New("请在批量检查页勾选原设备，启动实例须与中断时一致")
		}
		rows, e := a.matrix(ctx, nil, q.Targets, "")
		if e != nil {
			return nil, e
		}
		a.lab.history.add("恢复检查", 1, rows, nil)
	case "resumeLease", "forgetLease":
		v, e := a.recoveryState()
		if e != nil {
			return nil, e
		}
		for _, h := range v.Hints {
			if h.Slot != q.Key || h.Until != q.Deadline {
				continue
			}
			if q.Op == "forgetLease" {
				a.mu.Lock()
				_, active := a.leases["android:"+h.Slot]
				if !active && j.matches(h) {
					e = j.saveHints([]leaseHint{{Slot: h.Slot}})
				} else {
					e = stale
				}
				a.mu.Unlock()
				if active {
					return nil, stale
				}
			} else {
				if h.Match == nil || len(q.Targets) != 1 || *h.Match != q.Targets[0] {
					return nil, stale
				}
				e = a.applyLease(q.Targets, time.UnixMilli(h.Until), true)
			}
			if e != nil {
				return nil, e
			}
			return a.recoveryState()
		}
		return nil, stale
	}
	return a.recoveryState()
}
