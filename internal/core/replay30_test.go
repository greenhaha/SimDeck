package core

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"simdeck/internal/scenario"
	"strings"
	"testing"
	"time"
)

const guestA = "12345678-1234-1234-1234-123456789abc"

func TestADBEpochReusedTransport(t *testing.T) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	bye := make(chan struct{})
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		var req [22]byte
		if _, e = io.ReadFull(c, req[:]); e != nil || string(req[:]) != "0012host:track-devices" {
			return
		}
		io.WriteString(c, "OKAY0000")
		<-bye
	}()
	wake := make(chan struct{}, 1)
	ep := trackADB(ln.Addr().String(), func() { wake <- struct{}{} })
	if ep == nil {
		close(bye)
		t.Fatal("bad ADB handshake")
	}
	a, _, _ := liveLab(t, false)
	d := a.devices["B"]
	d.tracked = true
	d.guest = guestA
	d.server = ep
	a.devices["B"] = d
	p := target{d.ID, d.Session}
	if _, e = a.authorize(labRequest{Op: "grant", Scopes: []string{"screen"}, Targets: []target{p}}); e != nil {
		t.Fatal(e)
	}
	g := a.lab.grant
	close(bye)
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("EOF not noticed")
	}
	if a.validLocked(g, p) || d.automationReady() {
		t.Fatal("accepted dead ADB connection")
	}
	d.server = &adbEpoch{}
	next := map[string]device{"B": d}
	a.assignSessionsLocked(next)
	if next["B"].Session == p.Session || a.lab.grant != nil {
		t.Fatal("reused authorization after server restart")
	}
	a.devices = next
	d.guest = "12345678-1234-1234-1234-123456789abd"
	newer := map[string]device{"B": d}
	a.assignSessionsLocked(newer)
	if newer["B"].Session == next["B"].Session {
		t.Fatal("reused authorization after guest restart")
	}
	d.server = nil
	if d.automationReady() {
		t.Fatal("untracked transport")
	}
}
func TestElementTargetGuards(t *testing.T) {
	n := node{Text: "display", Resource: "r", Bounds: "[20,30][80,90]", Clickable: true}
	x, y, e := elementCenter([]node{n}, "r", "Android", "100x200", 50, 100)
	if e != nil || x != 25 || y != 30 {
		t.Fatal(x, y, e)
	}
	for _, bad := range [][]node{{n, n}, {}, {{Text: "display", Bounds: n.Bounds, blocked: true, Clickable: true}}, {{Text: "display", Bounds: n.Bounds}}, {{Text: "display", Clickable: true, Bounds: "[1,1][101,201]"}}} {
		if _, _, e = elementCenter(bad, "display", "Android", "", 100, 200); e == nil {
			t.Fatal(bad)
		}
	}
	if _, _, e = elementCenter([]node{n}, "r", "iOS", "", 200, 400); e == nil {
		t.Fatal("missing viewport")
	}
	ios := []byte(`[{"type":"Application","frame":{"x":0,"y":0,"width":100,"height":200},"children":[{"type":"Button","label":"confirm","frame":{"x":20,"y":30,"width":60,"height":60}}]}]`)
	nodes, e := iosNodes(ios)
	if e != nil {
		t.Fatal(e)
	}
	if x, y, e = elementCenter(nodes, "confirm", "iOS", "", 200, 400); e != nil || x != 100 || y != 120 {
		t.Fatal(x, y, e)
	}
	if _, _, e = elementCenter(nodes, "confirm", "iOS", "", 400, 200); e == nil {
		t.Fatal("orientation mismatch")
	}
}
func fakeAndroid30(t *testing.T) (*deck, target, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mock ADB")
	}
	dir := t.TempDir()
	t.Setenv("SD_FIXTURE", dir)
	f, e := os.Create(filepath.Join(dir, "screen"))
	if e != nil {
		t.Fatal(e)
	}
	e = png.Encode(f, image.NewGray(image.Rect(0, 0, 100, 200)))
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	script := `#!/bin/sh
[ "$1 $2" = "-t 4" ] || exit 2
shift 2
case "$*" in
"shell cat /proc/sys/kernel/random/boot_id") echo 12345678-1234-1234-1234-123456789abc;;
"exec-out screencap "*) cat "$SD_FIXTURE/screen";;
"exec-out uiautomator "*) echo '<hierarchy><node text="Page"/><node clickable="true" bounds="[20,30][80,90]" resource-id="Go"/></hierarchy>';;
"shell "*"input "*) echo "$*" >>"$SD_FIXTURE/log";;
*) exit 1;;
esac
`
	a, _, _ := liveLab(t, false)
	a.tools.ADB = filepath.Join(dir, "adb")
	if os.WriteFile(a.tools.ADB, []byte(script), 0700) != nil {
		t.Fatal("fixture")
	}
	d := a.devices["B"]
	d.server = &adbEpoch{}
	d.tracked = true
	d.guest = guestA
	a.devices["B"] = d
	a.sourceLocked(d).adbOnly = true
	return a, target{d.ID, d.Session}, dir
}
func TestScenarioDispatchMockTransport(t *testing.T) {
	a, p, dir := fakeAndroid30(t)
	steps := json.RawMessage(`[{"op":"tap_element","text":"Go","page":"Page"},{"op":"swipe","point":[5000,8000,5000,2000],"ms":280,"page":"Page"}]`)
	q := labRequest{Targets: []target{p}, Steps: steps}
	if _, e := a.scenario(context.Background(), nil, q); e == nil {
		t.Fatal("missing consent")
	}
	q.Write = true
	if _, e := a.scenario(context.Background(), a.lab.grant, q); e == nil {
		t.Fatal("agent replay")
	}
	r, e := a.scenario(context.Background(), nil, q)
	if e != nil || len(r.Results) != 1 || !r.Results[0].OK {
		t.Fatal(r, e)
	}
	q.Steps = []byte(strings.ReplaceAll(string(steps), "Page", "other"))
	r, e = a.scenario(context.Background(), nil, q)
	if e != nil || r.Results[0].OK || r.Results[0].Step != 1 {
		t.Fatal(r, e)
	}
	data, e := os.ReadFile(filepath.Join(dir, "log"))
	if e != nil || strings.Count(string(data), guestA) != 2 || !strings.Contains(string(data), "input tap 50 60\n") || !strings.Contains(string(data), "input swipe 50 160 50 40 280\n") {
		t.Fatal(e, string(data))
	}
}
func TestResumeFrameCheckOnce(t *testing.T) {
	a, p, dir := fakeAndroid30(t)
	j := &a.journal
	j.file = filepath.Join(dir, "journal.sqlite")
	if e := j.open(true); e != nil {
		t.Fatal(e)
	}
	ps := []target{p}
	id, e := j.start("画面检查", 1, 1, a.binding(ps))
	if e != nil {
		t.Fatal(e)
	}
	j.close()
	if e = j.open(false); e != nil {
		t.Fatal(e)
	}
	q := labRequest{Op: "resumeCheck", Key: id, Targets: []target{{"A", "gen"}}}
	if _, e = a.recoverAction(context.Background(), q); e == nil {
		t.Fatal("target changed")
	}
	q.Targets = ps
	if _, e = a.recoverAction(context.Background(), q); e != nil {
		t.Fatal(e)
	}
	v, e := j.list()
	if e != nil || len(v.Jobs) != 2 || v.Jobs[0].Passed != 1 || v.Jobs[1].State != "replaced" {
		t.Fatal(v, e)
	}
	if _, e = a.recoverAction(context.Background(), q); e == nil {
		t.Fatal("duplicate resume")
	}
}
func TestGuardedAgentBatch(t *testing.T) {
	a, g, p := liveLab(t, true)
	for _, guard := range []string{"", scenario.Membership(map[string]string{"A": "prior"}), scenario.Membership(map[string]string{p.ID: p.Session})} {
		args := fmt.Sprintf(`{"steps":[{"op":"wait","ms":50}],"if_sessions":%q}`, guard)
		_, e := a.callTool(context.Background(), g, "run_scenario", []byte(args))
		if (e == nil) != (guard == scenario.Membership(map[string]string{p.ID: p.Session})) {
			t.Fatal(e)
		}
	}
	for _, b := range []string{`{"steps":[{"op":"tap_element","text":"Go","page":"Page"}]}`, `{"steps":[{"op":"swipe","point":[0,0,1,1],"ms":75}]}`} {
		if _, e := a.callTool(context.Background(), g, "run_scenario", []byte(b)); e == nil {
			t.Fatal("accepted write via MCP")
		}
	}
}
