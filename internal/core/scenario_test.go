package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"sync"
	"testing"
	"time"
)

func TestReplayRequiresConsentAndGeneration(t *testing.T) {
	a, g, p := liveLab(t, false)
	q := labRequest{Targets: []target{p}, Steps: json.RawMessage(`[{"op":"tap","point":[100,0]}]`)}
	if _, e := a.scenario(context.Background(), nil, q); e == nil {
		t.Fatal("missing desktop consent")
	}
	q.Write = true
	if _, e := a.scenario(context.Background(), g, q); e == nil {
		t.Fatal("agent click script")
	}
	if _, e := a.callTool(context.Background(), g, "run_scenario", json.RawMessage(`{"steps":[{"op":"tap","point":[1,1]}]}`)); e == nil {
		t.Fatal("MCP click script")
	}
	r, e := a.reserveReplay(q.Targets)
	if e != nil || !a.validLocked(g, p) || !a.validLocked(r, p) {
		t.Fatal(e)
	}
	if _, e = a.authorize(labRequest{Op: "grant", Scopes: []string{"screen", "inspect"}, Targets: q.Targets, Write: true}); e == nil {
		t.Fatal("concurrent write grant")
	}
	if _, e = a.authorize(labRequest{Op: "take", Targets: []target{{p.ID, "old"}}}); e == nil || !a.validLocked(r, p) {
		t.Fatal("stale takeover")
	}
	if _, e = a.authorize(labRequest{Op: "lock"}); e != nil || a.validLocked(r, p) || !a.validLocked(g, p) {
		t.Fatal("lock must only invalidate writes")
	}
	if _, e = a.reserveReplay(q.Targets); e == nil {
		t.Fatal("locked replay")
	}
	a.authorize(labRequest{Op: "unlock"})
	if _, e = a.authorize(labRequest{Op: "grant", Scopes: []string{"screen", "inspect"}, Targets: q.Targets, Write: true}); e != nil {
		t.Fatal(e)
	}
	if _, e = a.reserveReplay(q.Targets); e == nil {
		t.Fatal("replay while write grant active")
	}
}

func TestReplayCanceledBeforeDispatch(t *testing.T) {
	a, g, p := liveLab(t, false)
	q := labRequest{Targets: []target{p}, Steps: json.RawMessage(`[{"op":"wait","ms":9000},{"op":"tap","point":[100,0]}]`), Write: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan report, 1)
	go func() { r, _ := a.scenario(ctx, nil, q); out <- r }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		active := a.lab.replay != nil
		a.mu.Unlock()
		if active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replay never started")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case r := <-out:
		if len(r.Results) != 1 || r.Results[0].OK || r.Results[0].Step > 1 || a.lab.replay != nil || !a.validLocked(g, p) {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("failed to cancel")
	}
	q.Write = false
	q.Steps = json.RawMessage(`[{"op":"wait","ms":50}]`)
	if r, e := a.scenario(context.Background(), g, q); e != nil || !r.Results[0].OK || r.Origin != "Agent 脚本" {
		t.Fatal(r, e)
	}
}

func TestReportRetentionAndAuth(t *testing.T) {
	a, _, p := liveLab(t, false)
	h := &a.lab.history
	rows := []checkResult{{ID: p.ID, Detail: "failure"}}
	b := map[string][]byte{p.ID: {0xff, 0xd8, 0xff, 0x00}}
	r := h.add("demo", 1, rows, b)
	key := r.Results[0].Photo
	if key == "" || rows[0].Photo != "" {
		t.Fatal("bad evidence key")
	}
	const host = "127.0.0.1:9099"
	handler := a.handler(host, "ui")
	check := func(token string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://"+host+"/api/evidence?key="+key, nil)
		req.Header.Set("X-SimDeck", token)
		handler.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Header())
		}
	}
	check("", http.StatusForbidden)
	check("ui", 200)
	for i := 0; i < 12; i++ {
		h.add("demo", 1, rows, b)
	}
	if len(h.list(false)) != 12 || h.size != 48 {
		t.Fatal(h.size)
	}
	check("ui", 404)
	r = h.add("cap", 1, rows, map[string][]byte{p.ID: make([]byte, reportLimit)})
	if r.Results[0].Photo != "" || h.size > reportLimit {
		t.Fatal("over budget")
	}
	key = h.list(false)[1].Results[0].Photo
	check("ui", 200)
	if len(h.list(true)) != 0 || h.size != 0 || h.photos != nil {
		t.Fatal("clear")
	}
	check("ui", 404)
}

func TestIOSNodeFilteringAndBounds(t *testing.T) {
	raw := `[{"AXLabel":"Login","AXUniqueId":"auth","frame":{"x":1,"y":2,"width":3,"height":4},"children":[{"type":"SecureTextField","AXValue":"secret","children":[{"label":"secret"}]},{"isSecure":true,"label":"secret"},{"AXValue":"ok"}]}]`
	ns, e := iosNodes([]byte(raw))
	if e != nil || len(ns) != 2 || !findNode(ns, "auth") || !findNode(ns, "ok") || findNode(ns, "secret") || ns[0].Bounds != "[1.00,2.00][4.00,6.00]" {
		t.Fatal(ns, e)
	}
	for _, raw := range []string{"null", "[]", "{}", strings.Repeat("[", 49) + `{"label":"x"}` + strings.Repeat("]", 49), "[" + strings.Repeat(`{"label":"a"},`, 1500) + "{}]", strings.Repeat(" ", (4<<20)+1)} {
		if _, e := iosNodes([]byte(raw)); !errors.Is(e, badAX) {
			t.Fatal("unexpected iOS tree")
		}
	}
	t.Setenv("SIMDECK_IDB", "./idb")
	if idbPath() != "" {
		t.Fatal("relative tool path")
	}
}

func TestLeaseScopesAndCancellation(t *testing.T) {
	a, _, user := liveLab(t, false)
	const avd = "SimDeckLab_1234567890abcdefabcd"
	p := target{"android:" + avd, "poolgen"}
	d := device{ID: p.ID, Name: "slot", AVD: avd, State: "on", Transport: "4", OS: "Android", Pool: true, Session: p.Session}
	a.devices[p.ID] = d
	for _, ps := range [][]target{{user}, {p, user}, {{p.ID, "old"}}, {{"B", "other"}}} {
		if e := a.setLease(ps, 15); e == nil || len(a.leases) > 0 {
			t.Fatal("invalid lease")
		}
	}
	ps := []target{p}
	if a.setLease(ps, -1) == nil || a.setLease(ps, 15) != nil || len(a.leases) != 1 || a.setLease(ps, 0) != nil || len(a.leases) != 0 {
		t.Fatal("cancel")
	}
	if a.setLease(ps, 30) != nil {
		t.Fatal("set")
	}
	a.recordings[p.ID] = &recording{}
	a.reapLeasesLocked(time.Now().Add(time.Hour))
	delete(a.recordings, p.ID)
	if len(a.leases) != 0 || len(a.notices) != 1 || a.locks[p.ID] {
		t.Fatal("power while recording")
	}
	if a.setLease(ps, 60) != nil {
		t.Fatal("set")
	}
	d.Session = "new"
	a.devices[d.ID] = d
	a.reapLeasesLocked(time.Now().Add(2 * time.Hour))
	if len(a.leases) != 0 || a.locks[d.ID] {
		t.Fatal("lease retained across boot")
	}
}

func TestPressureHysteresis(t *testing.T) {
	a, _, _ := liveLab(t, false)
	if reserveMiB(0) != 1024 || reserveMiB(4) != 1536 || reserveMiB(32) != 4096 {
		t.Fatal("reserve")
	}
	a.updateBudgetLocked(100, false)
	if !a.conserve || a.lab.jobs.limit != 2 {
		t.Fatal("not limited")
	}
	for _, f := range []uint64{5000, 5000, 1500, 0, 5000, 5000} {
		a.updateBudgetLocked(f, false)
		if !a.conserve {
			t.Fatal("early recovery")
		}
	}
	a.updateBudgetLocked(5000, false)
	if a.conserve || a.lab.jobs.limit != 4 {
		t.Fatal("no recovery")
	}
}

func TestSyntheticLadder(t *testing.T) {
	for _, n := range []int{4, 8, 12} {
		for _, high := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/pressure=%t", n, high), func(t *testing.T) {
				a, _, _ := liveLab(t, false)
				ps := make([]target, n)
				for i := range ps {
					id := fmt.Sprintf("mock-%02d", i)
					a.devices[id] = device{ID: id, State: "on", Session: "gen"}
					ps[i] = target{id, "gen"}
				}
				a.updateBudgetLocked(16384, high)
				want := 4
				if high {
					want = 2
				}
				var wg sync.WaitGroup
				var mu sync.Mutex
				pending, peak := 0, 0
				barrier := make(chan struct{})
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				start := time.Now()
				for _, p := range ps {
					wg.Add(1)
					go func() {
						defer wg.Done()
						err := a.task(ctx, nil, p, func(device) error {
							mu.Lock()
							pending++
							if pending > peak {
								peak = pending
								if peak == want {
									close(barrier)
								}
							}
							mu.Unlock()
							select {
							case <-barrier:
							case <-ctx.Done():
								return ctx.Err()
							}
							time.Sleep(20 * time.Millisecond)
							mu.Lock()
							pending--
							mu.Unlock()
							return nil
						})
						if err != nil {
							t.Error(err)
						}
					}()
				}
				wg.Wait()
				t.Logf("mock 20ms workload: tasks=%d peak=%d elapsed=%v", n, peak, time.Since(start))
				if peak != want || pending != 0 || len(a.lab.jobs.running) != 0 || len(a.lab.jobs.waiting) != 0 {
					t.Fatal("scheduler not drained")
				}
			})
		}
	}
}

func TestCaptureSessionAndRecorderLimit(t *testing.T) {
	a, _, p := liveLab(t, false)
	d := a.devices[p.ID]
	if !a.captureCurrent(d) {
		t.Fatal("current device rejected")
	}
	for _, op := range []string{"shot", "record", "finish", "stop", "down", "home", "tap", "swipe"} {
		for _, session := range []string{"", "old"} {
			if _, err := a.act(action{Op: op, ID: p.ID, Serial: d.Serial, Session: session}); err == nil {
				t.Fatal(op, " stale request")
			}
		}
	}
	d.Session = "next"
	a.devices[p.ID] = d
	if a.captureCurrent(device{ID: p.ID, Session: p.Session}) {
		t.Fatal("reused generation")
	}
	var log recorderLog
	chunk := make([]byte, 40000)
	for range 128 {
		if n, e := log.Write(chunk); n != len(chunk) || e != nil {
			t.Fatal("log not drained")
		}
	}
	if len(log.String()) != 64<<10 {
		t.Fatal("log not bounded")
	}
}

func TestEditorPreservesExactSource(t *testing.T) {
	a, _, p := liveLab(t, false)
	h := a.handler("127.0.0.1:3999", "desktop")
	const wait = `[{"op":"wait","ms":50}]`
	for _, tc := range []struct {
		source, steps string
		status        int
	}{
		{wait, "", 200},
		{"", wait, 200},
		{`[{"op":"tap","op":"wait","ms":50}]`, "", 409},
		{`[{"op":"wait","ms":50.00000000000000001}]`, "", 409},
		{wait, wait, 400},
	} {
		args := object{"op": "script", "targets": []target{p}}
		if tc.source != "" {
			args["source"] = tc.source
		}
		if tc.steps != "" {
			args["steps"] = json.RawMessage(tc.steps)
		}
		raw, e := json.Marshal(args)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3999/api/lab", strings.NewReader(string(raw)))
		r.Header.Set("X-SimDeck", "desktop")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || tc.status == 200 && !strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("%s: status %d body %s", raw, w.Code, w.Body.String())
		}
	}
	if len(a.lab.history.list(false)) != 2 {
		t.Fatal("invalid script reached execution")
	}
}
