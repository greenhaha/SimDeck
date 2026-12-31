package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNodeConstraints(t *testing.T) {
	var ns fleet
	if ns.Set("ONE=13000:6000") != nil || ns[0].remote != "6000" {
		t.Fatal(ns)
	}
	for _, arg := range []string{"ONE=5000", "TWO=13000", "TWO=01", "a=5000", "A=65536", "A=0", "A=123:0", "A=http://host", "A=90:80:70"} {
		if ns.Set(arg) == nil {
			t.Fatal(arg)
		}
	}
	for i := 1; i < 32; i++ {
		if err := ns.Set(fmt.Sprintf("N%d=%d", i, i)); err != nil {
			t.Fatal(err)
		}
	}
	if ns.Set("EXTRA=65535") == nil {
		t.Fatal("unbounded nodes")
	}
}

func TestReadOnlyFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "steps.json")
	for _, s := range []string{`[{"op":"tap","point":[0,9]}]`, `[{"op":"wait"}]`, `[{"op":"wait","ms":500}]`, "[]", strings.Repeat(" ", 12289) + `[{"op":"frame"}]`} {
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		_, e := payload("run_scenario", file)
		if (e == nil) != (s == `[{"op":"wait","ms":500}]`) {
			t.Fatal("CLI filter", e)
		}
	}
	if _, e := payload("tap_and_observe", ""); e == nil {
		t.Fatal("accepted mutation")
	}
	if _, e := payload("list_sessions", file); e == nil {
		t.Fatal("unused steps accepted")
	}
}

func TestFanOutIsolation(t *testing.T) {
	var redirects atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer dest.Close()
	var ns fleet
	for i, mode := range []string{"PASS", "FAIL", "REDIRECT", "REFLECT", "EXPIRED", "NO_KEY"} {
		port := fmt.Sprint(4100 + i)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "127.0.0.1:"+port || r.URL.Path != "/mcp" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer token-"+mode {
				t.Error("incorrect node binding")
			}
			value := `[{"id":"test","ok":true}]`
			switch mode {
			case "FAIL":
				value = `[{"id":"test","ok":false}]`
			case "REFLECT":
				value = `[{"id":"token-REFLECT","ok":true}]`
			case "REDIRECT":
				http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
				return
			case "EXPIRED":
				w.WriteHeader(401)
				return
			case "NO_KEY":
				t.Error("sent unauthenticated request")
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":%q}]}}`, value)
		}))
		defer srv.Close()
		if err := ns.Set(mode + "=" + strings.TrimPrefix(srv.URL, "http://127.0.0.1:") + ":" + port); err != nil {
			t.Fatal(err)
		}
		key := "token-" + mode
		if mode == "NO_KEY" {
			key = ""
		}
		t.Setenv("SIMFLEET_"+mode, key)
	}
	body, _ := payload("run_matrix", "")
	results := dispatch(context.Background(), ns, "run_matrix", body)
	for i, r := range results {
		if r.OK != (i == 0) || r.Node != ns[i].name {
			t.Fatal(results)
		}
	}
	data, _ := json.Marshal(results)
	if strings.Contains(string(data), "token-") || redirects.Load() != 0 || len(results[1].Data) == 0 || results[4].Error != "HTTP 401" {
		t.Fatal("unsafe or lost result")
	}
}

func TestHealthAndPreflight(t *testing.T) {
	const row = `{"id":"private-id","session":"private-session","name":"private-name","screen":true,"inspect_allowed":false,"inspect":false,"tap":false}`
	raw := "[" + row + "]"
	for _, v := range []string{"[]", "null", "[{}]", "[" + row + "," + row + "]", strings.Replace(raw, "false", "null", 1), strings.Replace(raw, `"inspect":false`, `"inspect":true`, 1)} {
		if _, ok := capabilities([]byte(v)); ok {
			t.Error("invalid capabilities accepted", v)
		}
	}
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Params struct{ Name string } }
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Params.Name != "list_sessions" {
			t.Error("probe attempted another operation")
		}
		calls.Add(1)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":%q}]}}`, raw)
	}))
	defer s.Close()
	t.Setenv("SIMFLEET_TEST", "secret-key")
	port := strings.TrimPrefix(s.URL, "http://127.0.0.1:")
	n := node{"TEST", port, port}
	b, err := payload("health", "")
	if err != nil {
		t.Fatal(err)
	}
	r := dispatch(t.Context(), fleet{n}, "health", b)[0]
	var h health
	if !r.OK || strings.Contains(string(r.Data), "private") || json.Unmarshal(r.Data, &h) != nil || h.Screen != 1 || h.InspectAllowed != 0 {
		t.Fatalf("%+v", r)
	}
	if preflight([]byte(raw), []byte(`[{"op":"frame"}]`)) != "" {
		t.Fatal("valid plan rejected")
	}
	file := filepath.Join(t.TempDir(), "cases")
	if err := os.WriteFile(file, []byte(`[{"id":"T","steps":[{"op":"expect","text":"sample"}]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runSuite(t.Context(), fleet{n}, file, file+".state", suiteOptions{preflight: true, retry: 2, parallel: 1})
	if err != nil || len(out) != 1 || out[0].OK || !strings.Contains(out[0].Error, "inspect permission") || calls.Load() != 2 {
		t.Fatal(out, err, calls.Load())
	}
}
