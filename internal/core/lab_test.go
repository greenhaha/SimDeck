package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func liveLab(t *testing.T, write bool) (*deck, *grant, target) {
	t.Helper()
	a := newDeck(tools{}, t.TempDir())
	t.Cleanup(a.shutdown)
	p := target{"A", "gen"}
	a.devices[p.ID] = device{ID: p.ID, Name: "alpha", OS: "iOS", State: "on", Session: p.Session, Serial: "sim-A"}
	a.devices["B"] = device{ID: "B", Name: "not_granted", OS: "Android", State: "on", Session: "other", Serial: "emulator-8888", Transport: "4"}
	_, e := a.authorize(labRequest{Op: "grant", Scopes: []string{"screen", "inspect"}, Targets: []target{p}, Write: write})
	if e != nil {
		t.Fatal(e)
	}
	return a, a.lab.grant, p
}
func TestMCPBoundary(t *testing.T) {
	t.Setenv("SIMDECK_IDB", "")
	a, g, _ := liveLab(t, false)
	const host = "127.0.0.1:3999"
	h := a.handler(host, "desktop")
	request := func(path, auth, origin, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "http://"+host+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+auth)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status %v, want %v", path, w.Code, want)
		}
		return w.Body.String()
	}
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`
	request("/api/lab", g.token, "", `{"op":"revoke"}`, 403)
	request("/mcp", "desktop", "", init, 401)
	request("/mcp", g.token, "null", init, 403)
	request("/mcp", g.token, "https://example.org", init, 403)
	if !strings.Contains(request("/mcp", g.token, "http://"+host, init, 200), "2025-11-25") {
		t.Fatal("handshake")
	}
	request("/mcp", g.token, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202)
	if strings.Contains(request("/mcp", g.token, "", `{"jsonrpc":"2.0","id":"1","method":"tools/list"}`, 200), "tap_and_observe") {
		t.Fatal("write exposed")
	}
	call := func(name, args string) string {
		b := request("/mcp", g.token, "", `{"jsonrpc":"2.0","method":"tools/call","id":2,"params":{"name":"`+name+`","arguments":`+args+`}}`, 200)
		if !json.Valid([]byte(b)) {
			t.Fatal("invalid json")
		}
		return b
	}
	if v := call("list_sessions", "{}"); !strings.Contains(v, "alpha") || strings.Contains(v, "not_granted") || strings.Contains(v, g.token) {
		t.Fatal("bad scope")
	}
	if v := call("inspect", `{"id":"A","session":"gen"}`); !strings.Contains(v, "idb") {
		t.Fatal("session decoding", v)
	}
	for _, args := range []string{`{"id":"B","session":"other"}`, `{"id":"A","session":"expired"}`, `{"id":"A"}`} {
		if v := call("screenshot", args); !strings.Contains(v, `"isError":true`) {
			t.Fatal("allowed invalid session")
		}
	}
	if v := call("tap_and_observe", `{"id":"A","session":"gen","x":0,"y":0}`); !strings.Contains(v, "点击授权") {
		t.Fatal("read-only bypass")
	}
	g.expires = time.Now().Add(-time.Second)
	request("/mcp", g.token, "", init, 401)
}
func TestGrantInvalidation(t *testing.T) {
	a, g, p := liveLab(t, true)
	if a.remember(g, p, sample{tag: "tag"}) == "" {
		t.Fatal("no cursor")
	}
	if _, e := a.authorize(labRequest{Op: "lock"}); e != nil || a.lab.grant != nil {
		t.Fatal("lock")
	}
	q := labRequest{Op: "grant", Scopes: []string{"screen", "inspect"}, Write: true, Targets: []target{p}}
	if _, e := a.authorize(q); e == nil {
		t.Fatal("write while locked")
	}
	a.authorize(labRequest{Op: "unlock"})
	if _, e := a.authorize(q); e != nil {
		t.Fatal(e)
	}
	if a.validLocked(g, p) {
		t.Fatal("old grant survived")
	}
	g = a.lab.grant
	next := map[string]device{"A": a.devices["A"]}
	a.assignSessionsLocked(next)
	if next["A"].Session != p.Session {
		t.Fatal("session churn")
	}
	d := next["A"]
	d.Transport = "new"
	next["A"] = d
	a.assignSessionsLocked(next)
	a.devices = next
	if next["A"].Session == p.Session || a.validLocked(g, p) || a.validLocked(g, target{"A", next["A"].Session}) {
		t.Fatal("authority followed new transport")
	}
}
func TestLaneTakeover(t *testing.T) {
	a, g, p := liveLab(t, true)
	started := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan error, 2)
	go func() { done <- a.task(t.Context(), g, p, func(device) error { close(started); <-resume; return nil }) }()
	<-started
	go func() {
		done <- a.task(t.Context(), g, p, func(device) error { t.Error("stale task ran"); return nil })
	}()
	var queued bool
	for i := 0; i < 200; i++ {
		l := &a.lab.jobs
		l.mu.Lock()
		queued = len(l.waiting) == 1
		l.mu.Unlock()
		if queued {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !queued {
		t.Error("second job not queued")
	}
	if e := a.task(t.Context(), nil, target{"B", "other"}, func(device) error { return nil }); e != nil {
		t.Error(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := a.task(ctx, g, p, func(device) error { t.Error("cancelled task ran"); return nil }); !errors.Is(e, context.Canceled) {
		t.Error(e)
	}
	a.authorize(labRequest{Op: "take", Targets: []target{p}})
	close(resume)
	for range 2 {
		if !errors.Is(<-done, stale) {
			t.Error("result after takeover")
		}
	}
	if len(a.lab.jobs.waiting)+len(a.lab.jobs.running) != 0 {
		t.Error("queue leak")
	}
}
func TestTapNoReplay(t *testing.T) {
	a, g, p := liveLab(t, true)
	cursor := a.remember(g, p, sample{tag: "old"})
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if a.tap(ctx, g, p, cursor, 1, 2) == nil {
		t.Fatal("tap after cancellation")
	}
	if e := a.tap(t.Context(), g, p, cursor, 1, 2); e == nil || !strings.Contains(e.Error(), "不要重发") {
		t.Fatal("cursor reused")
	}
}
func TestNodeRedaction(t *testing.T) {
	rows, e := parseNodes([]byte(`<?xml version="1.0"?><hierarchy><node text="abc" content-desc="123" password="true" resource-id="pwd"/><node clickable="true" text="Allow" bounds="[1,1][9,9]"/></hierarchy>UI hierarchy dumped`))
	if e != nil || len(rows) != 2 || findNode(rows, "abc") || findNode(rows, "123") || !findNode(rows, "pwd") || !findNode(rows, "Allow") || !rows[1].Clickable {
		t.Fatal(rows, e)
	}
	if _, e := parseNodes([]byte("<hierarchy><node></hierarchy>")); e == nil {
		t.Fatal("malformed tree accepted")
	}
}
func TestSharedFrameCursors(t *testing.T) {
	a, _, p := liveLab(t, false)
	var data bytes.Buffer
	if e := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 6))); e != nil {
		t.Fatal(e)
	}
	f := a.sourceLocked(a.devices["A"])
	for _, tc := range []struct {
		query string
		want  int
	}{{"&after=tag", 204}, {"&after=old", 200}, {"&after=tag&force=1", 200}, {"&session=old", 409}} {
		f.latest = sample{edge: 480, data: data.Bytes(), checked: time.Now().Add(time.Second), mode: "surface", tag: "tag"}
		w := httptest.NewRecorder()
		a.frame(w, httptest.NewRequest("GET", "/api/frame?id="+p.ID+"&edge=480"+tc.query+"&session="+p.Session, nil))
		if w.Code != tc.want || w.Header().Values("X-Panel") != nil || tc.want == 200 && !bytes.Equal(w.Body.Bytes(), data.Bytes()) {
			t.Fatal(tc, w.Code)
		}
	}
	now := time.Now()
	if !a.claimWallLocked(now) || a.claimWallLocked(now.Add(124*time.Millisecond)) || !a.claimWallLocked(now.Add(125*time.Millisecond)) || a.claimWallLocked(now.Add(time.Second)) {
		t.Fatal("wall limits")
	}
	a.releaseWall()
	a.releaseWall()
}

func TestInvalidAssertionsAndInputLock(t *testing.T) {
	a, g, p := liveLab(t, true)
	for _, args := range []string{`null`, `{"text":null}`, `{"text":" "}`, `{"text":""}`, `{"txt":"Fail"}`, `{"id":"A"}`} {
		if _, e := a.callTool(t.Context(), g, "run_matrix", []byte(args)); e == nil {
			t.Fatal("invalid matrix", args)
		}
	}
	if _, e := a.callTool(t.Context(), g, "wait_for", []byte(`{"id":"A","session":"gen"}`)); e == nil || !strings.Contains(e.Error(), "text") {
		t.Fatal(e)
	}
	if _, e := a.matrix(t.Context(), nil, []target{p}, "   "); e == nil {
		t.Fatal("blank assertion")
	}
	a.authorize(labRequest{Op: "lock"})
	if e := a.control(action{ID: p.ID, Session: p.Session, Serial: "sim-A", Op: "down"}); e == nil || !strings.Contains(e.Error(), "已锁定") {
		t.Fatal(e)
	}
}

func TestSlowSampleMustNotMaskNextRefresh(t *testing.T) {
	start := time.Now()
	s := sample{edge: 480, data: []byte("jpeg"), checked: start}
	if !s.reusable(480, start.Add(8*time.Millisecond)) || s.reusable(480, start.Add(9*time.Millisecond)) || s.reusable(480, start.Add(time.Second/60)) || s.reusable(192, start) {
		t.Fatal("reuse crossed frame or size boundary")
	}
}
