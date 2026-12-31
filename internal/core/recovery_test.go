package core

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournalCrashRecovery(t *testing.T) {
	if path := os.Getenv("SIMDECK_TEST_CRASH_DB"); path != "" {
		j := journal{file: path}
		if j.open(true) != nil {
			os.Exit(3)
		}
		if _, err := j.start("桌面操作", 3, 1, ""); err != nil {
			os.Exit(4)
		}
		os.Exit(0) // No Close or finish: simulate abrupt process loss.
	}
	file := filepath.Join(t.TempDir(), "recovery-v1.sqlite")
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalCrashRecovery$")
	cmd.Env = append(os.Environ(), "SIMDECK_TEST_CRASH_DB="+file)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	a, _, p := liveLab(t, false)
	j := &a.journal
	j.file = file
	if e := j.open(false); e != nil {
		t.Fatal(e)
	}
	v, e := j.list()
	if e != nil || !v.Enabled || len(v.Jobs) != 1 || v.Jobs[0].State != "interrupted" {
		t.Fatal(v, e)
	}
	q := labRequest{Op: "resumeCheck", Targets: []target{p}, Key: v.Jobs[0].Key}
	if _, err := a.recoverAction(context.Background(), q); err == nil {
		t.Fatal("replayed write")
	}
	if a.lab.replay != nil || len(a.lab.history.list(false)) != 0 {
		t.Fatal("implicit authority")
	}
	other := &journal{file: file}
	if other.open(false) == nil {
		other.close()
		t.Fatal("second writer")
	}
}
func TestJournalPrivateAndBounded(t *testing.T) {
	a, g, p := liveLab(t, false)
	j := &a.journal
	j.file = filepath.Join(t.TempDir(), "recovery-v1.sqlite")
	if e := j.open(false); e != nil {
		t.Fatal(e)
	}
	if _, err := os.Stat(j.file); !os.IsNotExist(err) {
		t.Fatal("not opt-in")
	}
	if e := j.open(true); e != nil {
		t.Fatal(e)
	}
	secret := "private.login-123456"
	for i := 0; i < 105; i++ {
		id, e := j.start("Agent 检查", 1, 2, "")
		if e != nil {
			t.Fatal(e)
		}
		if e = j.finish(id, []checkResult{{OK: true, Detail: secret, ID: p.ID, Name: g.token}, {OK: false}}, time.Millisecond*33); e != nil {
			t.Fatal(e)
		}
	}
	v, e := j.list()
	if e != nil || len(v.Jobs) != 100 || v.Jobs[0].State != "done" || v.Jobs[0].Passed != 1 || v.Jobs[0].Elapsed != 33 {
		t.Fatal(len(v.Jobs), e)
	}
	j.close()
	data, e := os.ReadFile(j.file)
	if e != nil || strings.Contains(string(data), secret) || strings.Contains(string(data), g.token) {
		t.Fatal("secret in journal", e)
	}
	if j.open(false) != nil || j.erase() != nil {
		t.Fatal("erase failed")
	}
	if _, e = os.Stat(j.file); !os.IsNotExist(e) {
		t.Fatal("still on disk")
	}
}
func TestJournalRefusesDamage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "recovery-v1.sqlite")
	orig := strings.Repeat("corrupt", 60)
	if os.WriteFile(file, []byte(orig), 0600) != nil {
		t.Fatal("fixture")
	}
	j := journal{file: file}
	if j.open(false) == nil || j.open(true) == nil || j.erase() == nil || !j.unavailable {
		t.Fatal("accepted damaged DB")
	}
	if got, e := os.ReadFile(file); e != nil || string(got) != orig {
		t.Fatal("destroyed original")
	}
}
func TestHintRequiresOriginalBootAndFreshConfirmation(t *testing.T) {
	a, _, _ := liveLab(t, false)
	j := &a.journal
	j.file = filepath.Join(t.TempDir(), "recovery-v1.sqlite")
	if e := j.open(true); e != nil {
		t.Fatal(e)
	}
	const avd = "SimDeckLab_1234567890abcdefabcd"
	p := target{"android:" + avd, "first"}
	d := device{ID: p.ID, Name: "private-name", OS: "Android", State: "on", Transport: "4", AVD: avd, Session: p.Session, Pool: true, guest: "original"}
	a.devices[d.ID] = d
	if e := a.setLease([]target{p}, 15); e != nil {
		t.Fatal(e)
	}
	deadline := a.leases[p.ID].until.UnixMilli()
	j.close()
	a.leases = nil
	d.Session = "second"
	p.Session = d.Session
	d.guest = "other"
	a.devices[d.ID] = d
	if j.open(false) != nil {
		t.Fatal("reopen")
	}
	state := func() leaseHint {
		t.Helper()
		v, e := a.recoveryState()
		if e != nil || len(v.Hints) != 1 {
			t.Fatal(v, e)
		}
		return v.Hints[0]
	}
	if state().Match != nil || len(a.leases) != 0 {
		t.Fatal("rebound to different boot")
	}
	q := labRequest{Op: "resumeLease", Targets: []target{p}, Key: avd, Deadline: deadline}
	if _, err := a.recoverAction(context.Background(), q); err == nil {
		t.Fatal("wrong guest")
	}
	d.guest = "original"
	a.devices[d.ID] = d
	a.recordings[p.ID] = &recording{}
	if state().Match != nil {
		t.Fatal("recording")
	}
	delete(a.recordings, p.ID)
	if state().Match == nil {
		t.Fatal("no matching hint")
	}
	if _, err := a.recoverAction(context.Background(), q); err != nil || a.leases[p.ID].until.UnixMilli() != deadline {
		t.Fatal(err)
	}
	if _, err := a.recoverAction(context.Background(), q); err == nil {
		t.Fatal("double resume")
	}
	a.leases = nil
	q.Op = "forgetLease"
	if _, err := a.recoverAction(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if a.applyLease(q.Targets, time.UnixMilli(deadline), true) == nil {
		t.Fatal("stale consent")
	}
	if err := j.saveHints([]leaseHint{{Slot: avd, Until: time.Now().Add(-time.Minute).UnixMilli(), guest: fingerprint(d.guest)}}); err != nil {
		t.Fatal(err)
	}
	if state().Match != nil {
		t.Fatal("sleep past deadline")
	}
	j.close()
	raw, _ := os.ReadFile(j.file)
	if strings.Contains(string(raw), "private-name") || strings.Contains(string(raw), "original") {
		t.Fatal("sensitive hint")
	}
}
func TestRecoveryActionsRequireDesktop(t *testing.T) {
	a, g, _ := liveLab(t, false)
	a.journal.file = filepath.Join(t.TempDir(), "file")
	for _, op := range []string{"history", "enableHistory", "eraseHistory", "resumeCheck", "resumeLease", "forgetLease"} {
		b, _ := json.Marshal(labRequest{Op: op})
		if _, e := a.callTool(context.Background(), g, op, b); e == nil {
			t.Fatal(op)
		}
	}
}

func TestJournalPrunesInterruptedJobsAtStartup(t *testing.T) {
	j := &journal{file: filepath.Join(t.TempDir(), "recovery-v1.sqlite")}
	defer j.close()
	if j.open(true) != nil {
		t.Fatal("create")
	}
	var latest string
	for i := 0; i < 104; i++ {
		var e error
		if latest, e = j.start("画面检查", 1, 1, ""); e != nil {
			t.Fatal(e)
		}
	}
	j.close()
	if j.open(false) != nil {
		t.Fatal("reopen")
	}
	var n int
	if err := j.db.QueryRow("SELECT COUNT(*) FROM jobs").Scan(&n); err != nil || n != 100 {
		t.Fatal(n, err)
	}
	v, err := j.list()
	if err != nil || len(v.Jobs) != 100 || v.Jobs[0].Key != latest || v.Jobs[0].State != "interrupted" {
		t.Fatal("wrong retained jobs", err)
	}
}
