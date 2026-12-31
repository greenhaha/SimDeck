package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func createTask(t *testing.T, a *deck, p target, write bool) *grant {
	t.Helper()
	r, e := a.authorize(labRequest{Op: "grant", Isolated: true, Scopes: []string{"screen"}, Targets: []target{p}, Write: write})
	if e != nil {
		t.Fatal(e)
	}
	result := r.(map[string]any)
	a.mu.Lock()
	defer a.mu.Unlock()
	g := a.lab.tasks[result["token"].(string)]
	if g == nil || g.agent.id != result["task"] || g.token == g.agent.id || g.timer == nil {
		t.Fatal("bad task identity")
	}
	return g
}
func TestIsolatedTasks(t *testing.T) {
	a, original, p := liveLab(t, false)
	q := labRequest{Op: "grant", Targets: []target{p}, Scopes: []string{"screen"}, Isolated: true}
	if _, err := a.authorize(q); err == nil || a.lab.grant != original {
		t.Fatal("replaced shared grant")
	}
	a.authorize(labRequest{Op: "revoke"})
	b := target{"B", "other"}
	for _, bad := range []labRequest{
		{Op: "grant", Isolated: true, Scopes: q.Scopes, Targets: []target{p, b}},
		{Op: "grant", Isolated: true, Scopes: q.Scopes, Targets: q.Targets, Write: true, Minutes: 5},
		{Op: "grant", Isolated: true, Scopes: q.Scopes, Targets: q.Targets, Minutes: 15},
		{Op: "grant", Isolated: true, Scopes: q.Scopes, Targets: q.Targets, Write: true, WebSwipe: true},
	} {
		if _, err := a.authorize(bad); err == nil {
			t.Fatal("unsafe grant")
		}
	}
	g := createTask(t, a, p, true)
	h := createTask(t, a, b, true)
	if _, err := a.authorize(q); err == nil {
		t.Fatal("duplicate task")
	}
	q.Isolated = false
	if _, err := a.authorize(q); err == nil {
		t.Fatal("shared grant replaced tasks")
	}
	if _, err := a.reserveReplay([]target{p}); err == nil {
		t.Fatal("replay overlap")
	}
	for other, v := range map[string]*grant{"not_granted": g, "alpha": h} {
		r := httptest.NewRequest("POST", "http://localhost/web/list", nil)
		r.Header.Set("Authorization", "Bearer "+v.token)
		if a.bearer(r) != v {
			t.Fatal("wrong task")
		}
		w := httptest.NewRecorder()
		a.web(w, r)
		if w.Code != 401 {
			t.Fatal("task authorized viewer")
		}
		list, err := a.callTool(t.Context(), v, "list_sessions", []byte("{}"))
		if err != nil || strings.Contains(fmt.Sprint(list), other) {
			t.Fatal("cross-task membership", err)
		}
	}
	if _, err := a.callTool(t.Context(), g, "screenshot", []byte(`{"id":"B","session":"other"}`)); !errors.Is(err, stale) {
		t.Fatal("wrong device", err)
	}
	if _, err := a.authorize(labRequest{Op: "revokeTask", Key: g.token}); err == nil {
		t.Fatal("secret accepted as receipt")
	}
	if _, err := a.authorize(labRequest{Op: "revokeTask", Key: g.agent.id}); err != nil {
		t.Fatal(err)
	}
	newer := createTask(t, a, p, true)
	if g.agent.ctx.Err() == nil || len(g.writers) > 0 || len(g.targets) > 0 || newer.agent.id == g.agent.id {
		t.Fatal("stale generation")
	}
	if err := a.tap(t.Context(), g, p, "old", 0, 0); !errors.Is(err, stale) {
		t.Fatal("stale write", err)
	}
	a.mu.Lock()
	a.interruptAutomationLocked(p.ID)
	valid := a.validLocked(h, b) && !a.validLocked(newer, p)
	a.mu.Unlock()
	if !valid {
		t.Fatal("human takeover crossed tasks")
	}
	read := createTask(t, a, p, false)
	a.authorize(labRequest{Op: "lock"})
	if h.agent.ctx.Err() == nil || read.agent.ctx.Err() != nil {
		t.Fatal("lock must stop writers only")
	}
	for i := 0; i < 40; i++ {
		_, _ = a.callTool(t.Context(), read, "private-argument", []byte(`{"text":"private-value"}`))
	}
	log, _ := a.authorize(labRequest{Op: "taskAudit"})
	data, _ := json.Marshal(log)
	if len(log.([]taskEvent)) != 32 {
		t.Fatal("unbounded audit")
	}
	state, _ := json.Marshal(a.snapshot())
	for _, s := range []string{g.token, h.token, read.token, "private-", "alpha", "not_granted", "gen", "other"} {
		if strings.Contains(string(data), s) || len(s) > 45 && strings.Contains(string(state), s) {
			t.Fatal("private fields escaped")
		}
	}
	a.authorize(labRequest{Op: "revoke"})
	if read.agent.ctx.Err() == nil {
		t.Fatal("revoke-all")
	}
}
func TestTaskTimerAndCapacity(t *testing.T) {
	a, _, p := liveLab(t, false)
	a.authorize(labRequest{Op: "revoke"})
	g := createTask(t, a, p, false)
	a.mu.Lock()
	g.expires = time.Now().Add(25 * time.Millisecond)
	g.timer.Reset(25 * time.Millisecond)
	a.mu.Unlock()
	select {
	case <-g.agent.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("read-only expiry failed")
	}
	if _, err := a.callTool(t.Context(), g, "list_sessions", nil); !errors.Is(err, stale) {
		t.Fatal("expired task")
	}
	for i := 1; i <= 8; i++ {
		id := fmt.Sprint(i)
		a.mu.Lock()
		a.devices[id] = device{ID: id, OS: "iOS", State: "on", Serial: "isolated-" + id, Session: "test"}
		a.mu.Unlock()
		createTask(t, a, target{id, "test"}, false)
	}
	if _, e := a.authorize(labRequest{Op: "grant", Isolated: true, Targets: []target{p}, Scopes: []string{"screen"}}); e == nil {
		t.Fatal("capacity")
	}
}
func TestTaskRevokeWhileQueued(t *testing.T) {
	a, _, p := liveLab(t, false)
	a.authorize(labRequest{Op: "revoke"})
	g := createTask(t, a, p, true)
	cursor := a.remember(g, p, sample{tag: "before"})
	l := &a.lab.jobs
	l.running = map[string]bool{p.ID: true}
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := a.callTool(t.Context(), g, "screenshot", []byte(`{"id":"A","session":"gen"}`))
			done <- err
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		l.mu.Lock()
		n := len(l.waiting)
		l.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not queued")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := a.callTool(t.Context(), g, "list_sessions", nil); err == nil {
		t.Fatal("task concurrency cap")
	}
	if _, err := a.authorize(labRequest{Op: "take", Targets: []target{p}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		select {
		case e := <-done:
			if !errors.Is(e, stale) {
				t.Fatal("queued call survived revocation")
			}
		case <-time.After(time.Second):
			t.Fatal("queued request not canceled")
		}
	}
	g2 := createTask(t, a, p, true)
	if cursor == "" || a.tap(t.Context(), g2, p, cursor, 0, 0) == nil {
		t.Fatal("old cursor reused")
	}
}
