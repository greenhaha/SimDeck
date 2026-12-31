package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"simdeck/internal/scenario"
	"sync"
	"time"
)

type testCase struct {
	ID    string          `json:"id"`
	Steps json.RawMessage `json:"steps"`
}
type result struct {
	ID               string `json:"id"`
	Node             string `json:"node"`
	OK               bool   `json:"ok"`
	Cached           bool   `json:"cached,omitempty"`
	SessionsVerified bool   `json:"sessionsVerified,omitempty"`
	Attempts         int    `json:"attempts"`
	Error            string `json:"error,omitempty"`
}

// Indexes and fingerprints only. Never persist case names, scripts or device results.
type checkpoint struct {
	Plan     string   `json:"plan"`
	Sessions []string `json:"sessions"`
	Passed   []bool   `json:"passed"`
}
type progress struct {
	sync.Mutex
	path   string
	state  checkpoint
	failed bool
}

var caseRE = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")
var digestRE = regexp.MustCompile("^[0-9a-f]{64}$")
var invalid = errors.New("expected 1..256 unique read-only {id,steps} cases, total <=1 MiB")
var mismatch = errors.New("checkpoint invalid, not private or for a different plan; choose a new path")

func readCases(path string) ([]testCase, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, invalid
	}
	var cases []testCase
	if json.Unmarshal(data, &cases) != nil || len(cases) == 0 || len(cases) > 256 {
		return nil, invalid
	}
	// Reject unknown, repeated and case-insensitive aliases, including an overridden steps array.
	d := json.NewDecoder(bytes.NewReader(data))
	d.Token()
	seen := map[string]bool{}
	for i, c := range cases {
		if !caseRE.MatchString(c.ID) || seen[c.ID] {
			return nil, invalid
		}
		seen[c.ID] = true
		d.Token()
		keys := map[string]bool{}
		for d.More() {
			k, _ := d.Token()
			name, _ := k.(string)
			if name != "id" && name != "steps" || keys[name] {
				return nil, invalid
			}
			keys[name] = true
			var unused json.RawMessage
			if d.Decode(&unused) != nil {
				return nil, invalid
			}
		}
		d.Token()
		if _, write, e := scenario.Plan(c.Steps); e != nil || write {
			return nil, fmt.Errorf("case %d: %w", i+1, invalid)
		}
	}
	return cases, nil
}

func (p *progress) save() bool {
	if p.failed {
		return false
	}
	data, err := json.Marshal(p.state)
	if err == nil {
		var f *os.File
		f, err = os.CreateTemp(filepath.Dir(p.path), ".fleet-*")
		if err == nil {
			defer os.Remove(f.Name())
			if _, err = f.Write(data); err == nil {
				err = f.Sync()
			}
			if e := f.Close(); err == nil {
				err = e
			}
			if err == nil {
				err = os.Rename(f.Name(), p.path)
			}
		}
	}
	p.failed = err != nil
	return !p.failed
}
func (p *progress) init(ns fleet, cases []testCase) error {
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.Encode("simfleet-suite-v1")
	for _, n := range ns {
		enc.Encode([]string{n.name, n.local, n.remote})
	}
	enc.Encode(cases)
	plan := fmt.Sprintf("%x", h.Sum(nil))
	st, err := os.Lstat(p.path)
	if os.IsNotExist(err) {
		p.state = checkpoint{plan, make([]string, len(ns)), make([]bool, len(cases))}
		if !p.save() {
			return errors.New("cannot create checkpoint")
		}
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return mismatch
	}
	data, err := os.ReadFile(p.path)
	v := &p.state
	if err != nil || json.Unmarshal(data, v) != nil || v.Plan != plan || len(v.Sessions) != len(ns) || len(v.Passed) != len(cases) {
		return mismatch
	}
	for _, x := range v.Sessions {
		if x != "" && !digestRE.MatchString(x) {
			return mismatch
		}
	}
	for i, yes := range v.Passed {
		if yes && v.Sessions[i%len(ns)] == "" {
			return mismatch
		}
	}
	return nil
}
func (p *progress) pin(i int, id string) string {
	p.Lock()
	defer p.Unlock()
	if p.failed {
		return "checkpoint write failed"
	}
	old := p.state.Sessions[i]
	if old == id {
		return ""
	}
	if old != "" {
		return "authorized sessions changed; use a new checkpoint"
	}
	p.state.Sessions[i] = id
	if !p.save() {
		return "checkpoint write failed"
	}
	return ""
}
func (p *progress) pass(i int) bool {
	p.Lock()
	defer p.Unlock()
	p.state.Passed[i] = true
	return p.save()
}

func (n node) members(ctx context.Context, client *http.Client, plan json.RawMessage) (map[string]string, string, bool) {
	b, _ := payload("list_sessions", "")
	r := n.call(ctx, client, "list_sessions", b)
	if !r.OK {
		return nil, r.Error, r.transient
	}
	if plan != nil {
		if msg := preflight(r.Data, plan); msg != "" {
			return nil, msg, false
		}
	}
	var sessions []struct{ ID, Session string }
	if json.Unmarshal(r.Data, &sessions) != nil {
		return nil, "invalid sessions", false
	}
	ids := map[string]string{}
	for _, v := range sessions {
		if v.Session == "" || ids[v.ID] != "" {
			return nil, "invalid sessions", false
		}
		ids[v.ID] = v.Session
	}
	return ids, "", false
}

func (n node) attempt(ctx context.Context, client *http.Client, c testCase, p *progress, slot int, check bool) (string, bool) {
	var plan json.RawMessage
	if check {
		plan = c.Steps
	}
	ids, msg, temporary := n.members(ctx, client, plan)
	if msg != "" {
		return msg, temporary
	}
	guard := scenario.Membership(ids)
	if msg := p.pin(slot, guard); msg != "" {
		return msg, false
	}
	args := map[string]any{"steps": c.Steps, "if_sessions": guard}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_scenario", "arguments": args}})
	r := n.call(ctx, client, "run_scenario", b)
	if !r.OK {
		return r.Error, r.transient
	}
	var report struct{ Results []struct{ ID string } }
	if json.Unmarshal(r.Data, &report) != nil || len(report.Results) != len(ids) {
		return "incomplete report", false
	}
	for _, v := range report.Results {
		if ids[v.ID] == "" {
			return "unexpected report membership", false
		}
		delete(ids, v.ID)
	}
	return "", false
}

type suiteOptions struct {
	retry, parallel         int
	verifyCached, preflight bool
}

func runSuite(ctx context.Context, ns fleet, file, path string, opts suiteOptions) ([]result, error) {
	if len(ns) == 0 || opts.parallel < 1 || opts.parallel > 4 {
		return nil, errors.New("a suite requires nodes and parallelism 1..4")
	}
	cases, e := readCases(file)
	if e != nil {
		return nil, e
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, errors.New("cannot lock checkpoint; check directory and ensure no other runner is active")
	}
	lock.Close()
	defer os.Remove(path + ".lock")
	p := &progress{path: path}
	if err = p.init(ns, cases); err != nil {
		return nil, err
	}
	client := localClient()
	defer client.CloseIdleConnections()
	out := make([]result, len(cases))
	for i, c := range cases {
		done := p.state.Passed[i]
		out[i] = result{ID: c.ID, Node: ns[i%len(ns)].name, OK: done, Cached: done}
	}
	slots := make(chan struct{}, opts.parallel)
	var wg sync.WaitGroup
	for slot, n := range ns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			var checked bool
			var checkErr string
			for i := slot; i < len(cases); i += len(ns) {
				row := &out[i]
				if row.Cached {
					// Probe at most once per cached shard; never re-run a successful
					// case or replace its checkpoint on an unavailable/stale session.
					if opts.verifyCached {
						if !checked {
							ids, msg, _ := n.members(ctx, client, nil)
							if msg == "" {
								msg = p.pin(slot, scenario.Membership(ids))
							}
							checked, checkErr = true, msg
						}
						row.OK = checkErr == ""
						row.SessionsVerified = row.OK
						row.Error = checkErr
					}
					continue
				}
				for {
					if ctx.Err() != nil {
						row.Error = "canceled"
						break
					}
					row.Attempts++
					msg, temporary := n.attempt(ctx, client, cases[i], p, slot, opts.preflight)
					row.Error = msg
					if msg == "" {
						row.OK = p.pass(i)
						if !row.OK {
							row.Error = "checkpoint write failed"
						}
						break
					}
					if !temporary || row.Attempts > opts.retry {
						break
					}
					select {
					case <-ctx.Done():
					case <-time.After(time.Duration(row.Attempts) * 300 * time.Millisecond):
					}
				}
			}
		}()
	}
	wg.Wait()
	return out, nil
}
