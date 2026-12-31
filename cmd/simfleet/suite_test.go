package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"simdeck/internal/scenario"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSuiteStrict(t *testing.T) {
	file := filepath.Join(t.TempDir(), "suite")
	for _, s := range []string{"[]", `[{"id":"x","steps":[{"op":"frame"}]},{"id":"x","steps":[{"op":"wait","ms":100}]}]`, `[{"id":"x","steps":[{"op":"swipe","point":[0,0,1,1],"ms":300}]}]`, `[{"id":"x","id":"y","steps":[{"op":"frame"}]}]`, `[{"id":"x","steps":[{"op":"frame"}],"Steps":[{"op":"frame"}]}]`, `[{"id":"x","steps":[{"op":"wait","ms":100,"ms":50}]}]`, `[{"id":"x","steps":[{"op":"tap_element","page":"Home","text":"Secret"}]}]`} {
		if os.WriteFile(file, []byte(s), 0600) != nil {
			t.Fatal("fixture")
		}
		if _, e := readCases(file); e == nil {
			t.Fatal(s)
		}
	}
}
func TestShardRecoveryAndIsolation(t *testing.T) {
	var ns fleet
	var hits, checks [2]atomic.Int32
	var mode atomic.Int32
	for i, name := range []string{"APPLE", "DROID"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Params struct {
					Name      string
					Arguments struct {
						Guard string `json:"if_sessions"`
					}
				}
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || r.Header.Get("Authorization") != "Bearer private-"+name {
				t.Error("wrong auth")
				return
			}
			session := "unlogged-session"
			if i == 1 && mode.Load() == 1 {
				session = "replaced"
			}
			body := fmt.Sprintf(`[{"id":"device","session":%q}]`, session)
			if req.Params.Name == "list_sessions" {
				checks[i].Add(1)
			}
			if req.Params.Name == "run_scenario" {
				if req.Params.Arguments.Guard != scenario.Membership(map[string]string{"device": session}) {
					t.Error("bad session guard")
				}
				hits[i].Add(1)
				if i == 1 && mode.Load() == 0 {
					w.WriteHeader(503)
					return
				}
				body = `{"results":[{"id":"device","ok":true}]}`
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":%q}]}}`, body)
		}))
		defer srv.Close()
		if ns.Set(name+"="+strings.TrimPrefix(srv.URL, "http://127.0.0.1:")) != nil {
			t.Fatal("node")
		}
		t.Setenv("SIMFLEET_"+name, "private-"+name)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "suite.json")
	path := filepath.Join(dir, "checkpoint")
	cases := `[{"id":"one","steps":[{"op":"frame"}]},{"id":"two","steps":[{"op":"expect","text":"private-label"}]},{"id":"three","steps":[{"op":"frame"}]}]`
	if os.WriteFile(file, []byte(cases), 0600) != nil {
		t.Fatal("cases")
	}
	run := func(retry int) []result {
		v, e := runSuite(context.Background(), ns, file, path, suiteOptions{retry: retry, parallel: 4})
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	v := run(1)
	if len(v) != 3 || !v[0].OK || v[1].OK || !v[2].OK || v[1].Attempts != 2 || hits[0].Load() != 2 || hits[1].Load() != 2 {
		t.Fatal(v)
	}
	mode.Store(1)
	v = run(2)
	if !v[0].Cached || !v[2].Cached || v[1].OK || v[1].Attempts != 1 || hits[1].Load() != 2 {
		t.Fatal("ran changed sessions", v)
	}
	mode.Store(2)
	v = run(0)
	if !v[1].OK || v[1].Cached || hits[1].Load() != 3 || hits[0].Load() != 2 {
		t.Fatal(v)
	}
	for _, r := range run(0) {
		if !r.Cached || r.Attempts != 0 {
			t.Fatal(r)
		}
	}
	// Checking historical successes must not replay scenarios or rewrite history.
	before, _ := os.ReadFile(path)
	for _, parallel := range []int{0, 5} {
		if _, err := runSuite(context.Background(), ns, file, path, suiteOptions{parallel: parallel}); err == nil {
			t.Fatal("accepted invalid parallelism", parallel)
		}
	}
	for _, m := range []int32{1, 2} {
		mode.Store(m)
		checks[0].Store(0)
		checks[1].Store(0)
		rows, err := runSuite(context.Background(), ns, file, path, suiteOptions{parallel: 1, verifyCached: true})
		if err != nil || len(rows) != 3 {
			t.Fatal(err, rows)
		}
		for j, row := range rows {
			want := j != 1 || m == 2
			if !row.Cached || row.OK != want || row.SessionsVerified != want || row.Attempts != 0 || (row.Error == "") != want {
				t.Fatal(rows)
			}
		}
		if hits[0].Load() != 2 || hits[1].Load() != 3 || checks[0].Load() != 1 || checks[1].Load() != 1 {
			t.Fatal("replayed or over-polled a shard")
		}
	}
	data, e := os.ReadFile(path)
	if string(before) != string(data) {
		t.Fatal("rewrote historical results")
	}
	if e != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "unlogged") || strings.Contains(string(data), "device") || strings.Contains(string(data), "one") {
		t.Fatal("secret in checkpoint")
	}
	if _, e := runSuite(context.Background(), fleet{ns[1], ns[0]}, file, path, suiteOptions{parallel: 4}); e == nil {
		t.Fatal("accepted swapped node order")
	}
	if os.WriteFile(path+".lock", nil, 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e := runSuite(context.Background(), ns, file, path, suiteOptions{parallel: 4}); e == nil {
		t.Fatal("concurrent runner")
	}
	os.Remove(path + ".lock")
	if os.WriteFile(path, []byte("bad"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e := runSuite(context.Background(), ns, file, path, suiteOptions{parallel: 4}); e == nil {
		t.Fatal("corrupt state")
	}
}
func TestSuiteCanceled(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cases")
	if os.WriteFile(file, []byte(`[{"id":"one","steps":[{"op":"frame"}]}]`), 0600) != nil {
		t.Fatal("fixture")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rows, e := runSuite(ctx, fleet{{"TEST", "9999", "9999"}}, file, file+".cp", suiteOptions{retry: 2, parallel: 4})
	if e != nil || len(rows) != 1 || rows[0].Attempts != 0 || rows[0].OK {
		t.Fatal(e, rows)
	}
}
