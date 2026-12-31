package core

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nodeFixture(t *testing.T) (*deck, NodeOptions) {
	a := competingDeck(t, t.TempDir())
	a.devices["B"] = device{ID: "B", OS: "Android", State: "on", Session: "other", Transport: "4", Name: "second_guest"}
	return a, NodeOptions{Devices: []string{"A", "B"}, Minutes: 5}
}

func TestNodeSurfaceAndAgentIsolation(t *testing.T) {
	a, o := nodeFixture(t)
	readers, err := a.nodeReaders(o)
	if err != nil || len(readers) != 2 || readers[0].token == readers[1].token {
		t.Fatal("bad issuance")
	}
	h := a.nodeHandler("127.0.0.1:4040")
	call := func(token, path, body, origin string, want int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "http://127.0.0.1:4040"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d, want %d", path, w.Code, want)
		}
		return w.Body.String()
	}
	x, y := readers[0].token, readers[1].token
	for _, path := range []string{"/", "/studio/", "/app.js", "/studio/session", "/api/list", "/api/lab", "/web/arm", "/web/gesture"} {
		call(x, path, "{}", "", 404)
	}
	for _, path := range []string{"/watch.html", "/icons.js", "/watch.js", "/watch-scheduler.js", "/watch.css"} {
		call("", path, "", "", 200)
	}
	call(x, "/web/sessions", "{}", "null", 403)
	call("wrong", "/web/sessions", "{}", "", 401)
	first := call(x, "/web/sessions", "{}", "", 200)
	second := call(y, "/web/sessions", "{}", "", 200)
	if !strings.Contains(first, `"id":"A"`) || strings.Contains(first, "second_guest") || !strings.Contains(second, "second_guest") || strings.Contains(second, `"id":"A"`) {
		t.Fatal("cross-device viewer")
	}
	tools := call(x, "/mcp", `{"jsonrpc":"2.0","method":"tools/list","id":1}`, "", 200)
	if !strings.Contains(tools, "screenshot") || strings.Contains(tools, "tap_and_observe") || strings.Contains(tools, `"name":"inspect"`) {
		t.Fatal("wrong MCP tools")
	}
	list := call(x, "/mcp", `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"list_sessions","arguments":{}},"id":1}`, "", 200)
	if strings.Contains(list, "second_guest") || !strings.Contains(list, "gen") {
		t.Fatal("cross-device MCP")
	}
	if _, err = a.callTool(context.Background(), readers[0], "screenshot", []byte(`{"id":"B","session":"other"}`)); err == nil {
		t.Fatal("cross-device screenshot accepted")
	}
	if _, err = a.callTool(context.Background(), readers[0], "run_scenario", []byte(`{"steps":[{"op":"tap","x":1,"y":2}]}`)); err == nil {
		t.Fatal("write scenario accepted")
	}
	a.mu.Lock()
	a.takeLocked("A")
	a.mu.Unlock()
	call(x, "/web/sessions", "{}", "", 401)
	call(y, "/web/sessions", "{}", "", 200)
	a.mu.Lock()
	readers[1].expires = time.Now().Add(-time.Second)
	a.mu.Unlock()
	call(y, "/web/sessions", "{}", "", 401)
	call(y, "/mcp", `{"jsonrpc":"2.0","method":"tools/list","id":2}`, "", 401)
}

func TestNodeGroupAndRotation(t *testing.T) {
	a, o := nodeFixture(t)
	o.Group = true
	readers, err := a.nodeReaders(o)
	if err != nil || len(readers) != 1 {
		t.Fatal("group mode")
	}
	g := readers[0]
	if ps, _ := a.sessions(g); len(ps) != 2 {
		t.Fatal("bad membership")
	}
	a.mu.Lock()
	a.takeLocked("A")
	a.mu.Unlock()
	w := httptest.NewRecorder()
	if a.webCurrent(w, g, 0, nil, nil) || w.Code != 409 {
		t.Fatal("stale response not blocked")
	}
	if ps, _ := a.sessions(g); len(ps) != 1 || ps[0].ID != "B" {
		t.Fatal("wrong remainder")
	}
	o.Devices = append(o.Devices, "gone")
	if _, e := a.nodeReaders(o); e == nil || len(a.lab.readers) != 1 {
		t.Fatal("partial issuance")
	}
	o.Devices = []string{"B"}
	next, err := a.nodeReaders(o)
	if err != nil || len(next) != 1 || next[0].token == g.token {
		t.Fatal("reader not rotated")
	}
	if _, err = a.callTool(context.Background(), g, "list_sessions", []byte("{}")); err == nil {
		t.Fatal("retired reader still authorized")
	}
}

func TestNodeLoopback(t *testing.T) {
	a, o := nodeFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() { err := a.serveNode(ctx, o, w); w.Close(); done <- err }()
	defer func() {
		cancel()
		r.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	scanner := bufio.NewScanner(r)
	var address, key string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "http://127.0.0.1:") {
			address = strings.TrimSuffix(line, "/watch.html")
		}
		if strings.HasPrefix(line, "A\t") {
			key = strings.TrimPrefix(line, "A\t")
		}
		if strings.HasPrefix(line, "B\t") {
			break
		}
	}
	if key == "" || address == "" {
		t.Fatal("missing access data")
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", address+"/web/sessions", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(data), `"id":"A"`) || strings.Contains(string(data), "second_guest") {
		t.Fatal("invalid loopback view")
	}
}
