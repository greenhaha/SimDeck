package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDiscardRetiredGeneration(t *testing.T) {
	a, g, p := liveLab(t, true)
	d := a.devices[p.ID]
	a.controllerLocked(d)
	a.sourceLocked(d)
	a.remember(g, p, sample{tag: "old"})
	d.State = "off"
	next := map[string]device{p.ID: d}
	a.assignSessionsLocked(next)
	if next[p.ID].Session != "" || a.feeds[p.ID] != nil || a.controls[p.ID] != nil || a.lab.grant != nil || len(g.observations) != 0 {
		t.Fatal("retired resources or grant still reachable")
	}
}
func TestNoFalsePositiveCapability(t *testing.T) {
	a, _, _ := liveLab(t, false)
	d := a.devices["B"]
	_, err := a.authorize(labRequest{Op: "grant", Scopes: []string{"screen", "inspect"}, Targets: []target{{d.ID, d.Session}}})
	if err != nil {
		t.Fatal(err)
	}
	_, list := a.sessions(a.lab.grant)
	if list[0]["inspect"] == true {
		t.Fatal("unverified tree advertised as verified")
	}
}
func TestFailedObservationIsNotPublished(t *testing.T) {
	a, g, p := liveLab(t, false)
	t.Setenv("SIMDECK_IDB", "")
	raw, _ := json.Marshal(p)
	data, e := a.callTool(t.Context(), g, "inspect", raw)
	if e == nil || data != nil || !strings.Contains(e.Error(), "idb") {
		t.Fatal("unexpected result", e)
	}
}

func TestSameUDIDRebootInvalidatesBothGrants(t *testing.T) {
	a, g, p := liveLab(t, false)
	replay, e := a.reserveReplay([]target{p})
	if e != nil {
		t.Fatal(e)
	}
	d := a.devices[p.ID]
	d.boot = instance{123, 9}
	a.devices[p.ID] = d
	a.lab.probes = map[string]probeState{p.ID: {session: p.Session}}
	a.sourceLocked(d)
	a.controllerLocked(d)
	d.boot.start++
	next := map[string]device{p.ID: d}
	a.assignSessionsLocked(next)
	if next[p.ID].Session == p.Session || len(replay.targets) != 0 || len(g.targets) != 0 || len(a.lab.probes) != 0 || len(a.controls) != 0 || len(a.feeds) != 0 {
		t.Error("generation rollover failed")
	}
}
func TestMissingIdentityFailsClosedForAutomation(t *testing.T) {
	a, _, p := liveLab(t, false)
	d := a.devices[p.ID]
	d.needsBootID = true
	a.devices[p.ID] = d
	if _, e := a.authorize(labRequest{Op: "grant", Scopes: []string{"screen"}, Targets: []target{p}}); e == nil {
		t.Error("unknown instance")
	}
	if _, e := a.reserveReplay([]target{p}); e == nil {
		t.Error("missing instance for replay")
	}
	if !a.validLocked(nil, p) {
		t.Error("lost manual preview")
	}
}
func TestPermissionBoundaries(t *testing.T) {
	a, old, p := liveLab(t, false)
	grantFor := func(scopes []string, write bool) error {
		_, e := a.authorize(labRequest{Op: "grant", Scopes: scopes, Write: write, Targets: []target{p}})
		return e
	}
	for _, scopes := range [][]string{nil, {}, {"unknown"}, {"screen", "screen"}, {"inspect", "screen", "other"}} {
		if grantFor(scopes, false) == nil {
			t.Fatalf("invalid grant %v", scopes)
		}
	}
	if grantFor([]string{"inspect"}, true) == nil || a.lab.grant != old {
		t.Fatal("escalated a grant")
	}
	for _, scope := range []string{"screen", "inspect"} {
		if e := grantFor([]string{scope}, false); e != nil {
			t.Fatal(e)
		}
		g := a.lab.grant
		if data, e := a.callTool(t.Context(), old, "list_sessions", nil); e != stale || data != nil {
			t.Fatal("retired grant returned data")
		}
		deniedCases := map[string]string{"screenshot": "{}", "tap_and_observe": "{}", "run_matrix": "{}", "run_scenario": `{"steps":[{"op":"wait","ms":50},{"op":"frame"}]}`}
		if scope == "screen" {
			deniedCases = map[string]string{"inspect": "{}", "wait_for": `{"text":"X"}`, "run_matrix": `{"text":"X"}`, "run_scenario": `{"steps":[{"op":"wait","ms":50},{"op":"expect","text":"X"}]}`}
		}
		for name, args := range deniedCases {
			if result, err := a.callTool(t.Context(), g, name, []byte(args)); err == nil || result != nil || !strings.Contains(err.Error(), "权限") {
				t.Errorf("%s leaked: %v", name, err)
			}
		}
		if len(a.lab.history.list(false)) != 0 {
			t.Error("unauthorized script started")
		}
		for _, tool := range toolList(g) {
			name := tool["name"].(string)
			if _, bad := deniedCases[name]; bad && name != "run_scenario" && name != "run_matrix" {
				t.Error("advertised", name)
			}
		}
		if data, e := a.callTool(t.Context(), g, "run_scenario", []byte(`{"steps":[{"op":"wait","ms":50}]}`)); e != nil || data == nil {
			t.Error("allowed scenario", e)
		}
		a.lab.history.list(true)
		old = g
	}
}
func TestPartialRevocationDropsRunningReport(t *testing.T) {
	a, _, p := liveLab(t, false)
	_, e := a.authorize(labRequest{Op: "grant", Scopes: []string{"screen"}, Targets: []target{p, {"B", "other"}}})
	if e != nil {
		t.Fatal(e)
	}
	g := a.lab.grant
	done := make(chan error, 1)
	go func() {
		v, e := a.callTool(t.Context(), g, "run_scenario", []byte(`{"steps":[{"op":"wait","ms":400}]}`))
		if v != nil {
			t.Error("published result after takeover")
		}
		done <- e
	}()
	until := time.Now().Add(time.Second)
	for {
		l := &a.lab.jobs
		l.mu.Lock()
		n := len(l.running)
		l.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("scenario not started")
		}
		time.Sleep(time.Millisecond)
	}
	a.authorize(labRequest{Op: "take", Targets: []target{p}})
	if e := <-done; e != stale {
		t.Fatal(e)
	}
	if targets, _ := a.sessions(g); len(targets) != 1 || targets[0].ID != "B" {
		t.Error("unrelated device lost")
	}
}
func TestCapabilityTTL(t *testing.T) {
	a, _, _ := liveLab(t, false)
	d := a.devices["B"]
	for _, tc := range []struct {
		s    probeState
		want string
	}{
		{probeState{session: d.Session, checked: time.Now(), ok: true}, "verified"},
		{probeState{session: d.Session, checked: time.Now()}, "unavailable"},
		{probeState{session: "previous", checked: time.Now(), ok: true}, "unknown"},
		{probeState{session: d.Session, checked: time.Now().Add(-61 * time.Second), ok: true}, "unknown"},
	} {
		a.lab.probes = map[string]probeState{d.ID: tc.s}
		if v := a.treeStatusLocked(d, true); v != tc.want {
			t.Error(v)
		}
		if v := a.treeStatusLocked(d, false); v != "unconfigured" {
			t.Error(v)
		}
	}
}
