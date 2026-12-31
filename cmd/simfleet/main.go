// simfleet fans out read-only checks to trusted, user-provisioned loopback
// endpoints. Remote nodes require a separately authenticated SSH forward.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"simdeck/internal/scenario"
	"strconv"
	"strings"
	"sync"
	"time"
)

type node struct{ name, local, remote string }
type fleet []node

var nameRE = regexp.MustCompile("^[A-Z][A-Z0-9_]{0,30}$")
var badNode = errors.New("expected unique NAME=localPort[:remotePort], uppercase name and ports 1-65535")

func (ns *fleet) String() string { return "" }
func (ns *fleet) Set(v string) error {
	name, ports, ok := strings.Cut(v, "=")
	local, remote, override := strings.Cut(ports, ":")
	if !override {
		remote = local
	}
	if !ok || !nameRE.MatchString(name) || len(*ns) >= 32 {
		return badNode
	}
	for _, s := range []string{local, remote} {
		n, e := strconv.Atoi(s)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s {
			return badNode
		}
	}
	for _, n := range *ns {
		if n.name == name || n.local == local {
			return badNode
		}
	}
	*ns = append(*ns, node{name, local, remote})
	return nil
}

type outcome struct {
	transient  bool
	membership [32]byte
	Node       string          `json:"node"`
	OK         bool            `json:"ok"`
	Error      string          `json:"error,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

func payload(tool, file string) ([]byte, error) {
	args := map[string]any{}
	switch tool {
	case "health", "list_sessions", "run_matrix":
		if tool == "health" {
			tool = "list_sessions"
		}
		if file != "" {
			return nil, errors.New("-steps requires run_scenario")
		}
	case "run_scenario":
		f, e := os.Open(file)
		if e != nil {
			return nil, errors.New("cannot open step file")
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 12289))
		if e != nil {
			return nil, errors.New("cannot read step file")
		}
		steps, writes, err := scenario.Plan(b)
		if err != nil {
			return nil, err
		}
		if writes {
			return nil, errors.New("read-only steps only: frame, expect, wait, wait_for")
		}
		args["steps"] = steps
	default:
		return nil, errors.New("unsupported tool")
	}
	return json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
}

func (n node) call(parent context.Context, c *http.Client, tool string, b []byte) outcome {
	r := outcome{Node: n.name}
	fail := func(msg string) outcome { r.Error = msg; return r }
	token := os.Getenv("SIMFLEET_" + n.name)
	if token == "" {
		return fail("missing SIMFLEET_" + n.name)
	}
	started := time.Now()
	timeout := 100 * time.Second
	if tool == "health" {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:"+n.local+"/mcp", bytes.NewReader(b))
	if e != nil {
		return fail("invalid endpoint")
	}
	req.Host = "127.0.0.1:" + n.remote
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, e := c.Do(req)
	if e != nil {
		r.transient = ctx.Err() == nil
		return fail("node unreachable, canceled or timed out")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		r.transient = res.StatusCode == 502 || res.StatusCode == 503 || res.StatusCode == 504
		return fail(fmt.Sprintf("HTTP %d", res.StatusCode))
	}
	var reply struct {
		ID      int
		JSONRPC string
		Error   json.RawMessage
		Result  struct {
			Content []struct{ Type, Text string }
			IsError bool
		}
	}
	body, e := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if e != nil && ctx.Err() == nil {
		r.transient = true
	}
	if e != nil || len(body) > 1<<20 || json.Unmarshal(body, &reply) != nil || reply.ID != 1 || reply.JSONRPC != "2.0" || reply.Error != nil || reply.Result.IsError || len(reply.Result.Content) != 1 || reply.Result.Content[0].Type != "text" {
		return fail("node rejected request or invalid reply")
	}
	raw := []byte(reply.Result.Content[0].Text)
	if bytes.Contains(raw, []byte(token)) {
		return fail("unexpected secret in reply")
	}
	if tool == "health" {
		h, membership, ok := readCapabilities(raw)
		if !ok {
			return fail("missing or invalid node capabilities")
		}
		h.LatencyMS = time.Since(started).Milliseconds()
		r.membership = membership
		r.Data, _ = json.Marshal(h)
		r.OK = true
		return r
	}
	var rows []struct {
		ID string
		OK bool
	}
	if tool == "run_scenario" {
		var report struct{ Results json.RawMessage }
		if json.Unmarshal(raw, &report) != nil {
			return fail("invalid report")
		}
		raw = report.Results
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) < 1 || len(rows) > 32 {
		return fail("missing or invalid device results")
	}
	r.Data = json.RawMessage(reply.Result.Content[0].Text)
	for _, row := range rows {
		if row.ID == "" || tool != "list_sessions" && !row.OK {
			return fail("one or more checks failed")
		}
	}
	r.OK = true
	return r
}
func localClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func dispatch(ctx context.Context, ns fleet, tool string, b []byte) []outcome {
	c := localClient()
	defer c.CloseIdleConnections()
	slots := make(chan struct{}, 4)
	out := make([]outcome, len(ns))
	var wg sync.WaitGroup
	for i, n := range ns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i] = n.call(ctx, c, tool, b)
		}()
	}
	wg.Wait()
	return out
}
func run() int {
	var ns fleet
	flag.Var(&ns, "node", "NAME=localPort[:remotePort] (repeatable); key from SIMFLEET_NAME")
	tool := flag.String("tool", "list_sessions", "health | list_sessions | run_matrix | run_scenario")
	watch := flag.Duration("watch", 0, "pause between health checks (1s..1m; health only)")
	count := flag.Int("count", 12, "number of health rounds with -watch (1..3600)")
	steps := flag.String("steps", "", "read-only scenario file (JSON array)")
	suite := flag.String("suite", "", "shard read-only cases; requires -checkpoint")
	checkpoint := flag.String("checkpoint", "", "private state file (new or resume)")
	retry := flag.Int("retry", 0, "extra connection attempts per case (0..2, suite only)")
	parallel := flag.Int("parallel", 4, "maximum concurrent suite nodes (1..4)")
	check := flag.Bool("preflight", false, "require declared permissions before each pending suite case")
	verifyCached := flag.Bool("verify-cached", false, "validate session membership once per cached suite node without rerunning cases")
	flag.Parse()
	suiteOnly := false
	watching := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "watch", "count":
			watching = true
		case "preflight", "verify-cached", "parallel", "retry", "suite", "checkpoint":
			suiteOnly = true
		}
	})
	if len(ns) == 0 || flag.NArg() != 0 || watching && (suiteOnly || *tool != "health" || *watch < time.Second || *watch > time.Minute || *count < 1 || *count > 3600) {
		flag.Usage()
		return 2
	}
	if suiteOnly {
		if *suite == "" || *checkpoint == "" || *steps != "" || *tool != "list_sessions" || *retry < 0 || *retry > 2 {
			flag.Usage()
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		rows, err := runSuite(ctx, ns, *suite, *checkpoint, suiteOptions{preflight: *check, parallel: *parallel, retry: *retry, verifyCached: *verifyCached})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if json.NewEncoder(os.Stdout).Encode(rows) != nil {
			return 1
		}
		for _, row := range rows {
			if !row.OK {
				return 1
			}
		}
		return 0
	}
	b, e := payload(*tool, *steps)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if watching {
		return monitor(ctx, ns, *watch, *count, os.Stdout)
	}
	results := dispatch(ctx, ns, *tool, b)
	if json.NewEncoder(os.Stdout).Encode(results) != nil {
		return 1
	}
	for _, r := range results {
		if !r.OK {
			return 1
		}
	}
	return 0
}
func main() { os.Exit(run()) }
