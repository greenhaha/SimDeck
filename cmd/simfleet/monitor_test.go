package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func probeNode(t *testing.T, name string, next func(int) (int, string)) (node, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	t.Setenv("SIMFLEET_"+name, "private-value")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct{ Params struct{ Name string } }
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.Params.Name != "list_sessions" {
			t.Error("unexpected probe")
		}
		status, id := next(int(calls.Add(1)))
		w.WriteHeader(status)
		if status == 200 {
			data := fmt.Sprintf(`[{"id":"private-id","session":%q,"screen":true,"inspect_allowed":false,"inspect":false,"tap":false}]`, id)
			fmt.Fprintf(w, `{"id":1,"jsonrpc":"2.0","result":{"content":[{"type":"text","text":%q}]}}`, data)
		}
	}))
	t.Cleanup(s.Close)
	port := strings.TrimPrefix(s.URL, "http://127.0.0.1:")
	return node{name, port, port}, calls
}

func TestMonitorRevocationRecoveryAndDrift(t *testing.T) {
	a, ca := probeNode(t, "A", func(i int) (int, string) {
		if i == 2 || i == 4 {
			return 503, ""
		}
		if i >= 5 {
			return 200, "private-replacement"
		}
		return 200, "private-original"
	})
	b, cb := probeNode(t, "B", func(i int) (int, string) { return 403, "" })
	c, cc := probeNode(t, "C", func(i int) (int, string) { return 200, "private-other" })
	var out bytes.Buffer
	if monitor(context.Background(), fleet{a, b, c}, time.Millisecond, 6, &out) != 1 || ca.Load() != 5 || cb.Load() != 1 || cc.Load() != 6 {
		t.Fatal("attempts, isolation or exit code")
	}
	if strings.Contains(out.String(), "private") || strings.Contains(out.String(), "membership") {
		t.Fatal("private metadata in output")
	}
	for i, state := range []string{"ok", "unavailable", "recovered", "unavailable", "blocked", "blocked"} {
		var row struct {
			Round int
			Nodes []observation
		}
		if json.Unmarshal(out.Next(bytes.IndexByte(out.Bytes(), '\n')+1), &row) != nil || row.Round != i+1 || len(row.Nodes) != 3 || row.Nodes[0].State != state || row.Nodes[1].State != "blocked" || !row.Nodes[2].OK {
			t.Fatalf("bad round %d", i+1)
		}
	}
}
func TestMonitorBoundedAndCanceled(t *testing.T) {
	n, calls := probeNode(t, "A", func(i int) (int, string) { return 200, "private-session" })
	var out bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if monitor(ctx, fleet{n}, time.Millisecond, 2, &out) != 0 || calls.Load() != 2 {
		t.Fatal("round limit")
	}
	cancel()
	if monitor(ctx, fleet{n}, time.Minute, 10, &out) != 1 || calls.Load() != 2 {
		t.Fatal("unexpected request after cancel")
	}
}
func TestStableGrantFingerprint(t *testing.T) {
	a := `{"id":"1","session":"s","screen":true,"inspect_allowed":true,"inspect":false,"tap":false}`
	b := strings.Replace(a, `"1"`, `"2"`, 1)
	key := func(x, y string) [32]byte {
		_, k, ok := readCapabilities([]byte("[" + x + "," + y + "]"))
		if !ok {
			t.Fatal("invalid fixture")
		}
		return k
	}
	if key(a, b) != key(b, strings.Replace(a, "false", "true", 1)) || key(a, b) == key(strings.Replace(a, `"tap":false`, `"tap":true`, 1), b) {
		t.Fatal("grant identity")
	}
}
