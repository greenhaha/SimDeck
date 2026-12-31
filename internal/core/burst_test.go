package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBurstPacket(t *testing.T) {
	tag := strings.Repeat("ab", 12)
	var w bytes.Buffer
	for _, s := range []sample{{tag: tag}, {tag: "bad", data: []byte{1}}, {tag: tag, data: make([]byte, burstLimit+1)}} {
		if e := writePacket(&w, s, time.Second); e != io.ErrShortBuffer || w.Len() != 0 {
			t.Fatal("bad packet accepted")
		}
	}
	if e := writePacket(&w, sample{tag: tag, data: []byte("jpeg")}, 87*time.Millisecond); e != nil {
		t.Fatal(e)
	}
	b := w.Bytes()
	if len(b) != 36 || binary.BigEndian.Uint32(b) != 4 || binary.BigEndian.Uint32(b[4:]) != 87 || string(b[8:]) != tag+"jpeg" {
		t.Fatal("incorrect framing")
	}
}
func getTest(t *testing.T, h http.Handler, path, key string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "http://127.0.0.1:3999/api/"+path, nil)
	r.Header.Set("X-SimDeck", key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: got %d, want %d", path, w.Code, status)
	}
	return w
}
func TestDesktopOnlyTelemetryAndBurst(t *testing.T) {
	a, g, p := liveLab(t, false)
	h := a.handler("127.0.0.1:3999", "desktop")
	const path = "burst?id=A&session=gen&edge=480"
	for _, key := range []string{"", g.token} {
		getTest(t, h, path, key, 403)
		getTest(t, h, "diagnostics", key, 403)
	}
	getTest(t, h, path, "desktop", 409)
	f := a.sourceLocked(a.devices[p.ID])
	for _, edge := range []string{"0", "192", "481", "960", "bad"} {
		getTest(t, h, "burst?id=A&session=gen&edge="+edge, "desktop", 400)
	}
	getTest(t, h, strings.Replace(path, "gen", "expired", 1), "desktop", 409)
	a.bursting = true
	getTest(t, h, path, "desktop", 204)
	a.bursting = false
	a.updateBudgetLocked(512, true)
	getTest(t, h, path, "desktop", 204)
	w := getTest(t, h, "diagnostics", "desktop", 200)
	var data object
	if json.Unmarshal(w.Body.Bytes(), &data) != nil || data["warning"] != true || data["limit"] != float64(2) || data["feeds"] != float64(1) || strings.Contains(w.Body.String(), g.token) {
		t.Fatal("invalid diagnostics")
	}
	a.conserve = false
	// Cached input only: test transport without a simulator or external commands.
	f.latest = sample{tag: strings.Repeat("a", 24), data: []byte("jpeg"), mode: "surface", edge: 480, checked: time.Now().Add(time.Second)}
	w = getTest(t, h, path, "desktop", 200)
	if a.bursting || w.Body.Len() != 36 || w.Header().Get("X-Preview") != "surface" {
		t.Fatal("frame or resource leak")
	}
	if a.lastBurst.Frames != 1 || a.lastBurst.Bytes != 4 || a.lastBurst.Unchanged != 5 {
		t.Errorf("wrong packet counters: %+v", a.lastBurst)
	}
	f.latest.mode = "adb"
	getTest(t, h, path, "desktop", 204)
	if a.bursting {
		t.Fatal("fallback leaked admission slot")
	}
}
func TestBenchmarkAdmission(t *testing.T) {
	a, _, p := liveLab(t, false)
	for _, ps := range [][]target{nil, {p, p}, {{p.ID, "unknown"}}, make([]target, 13)} {
		if rows, e := a.benchmark(t.Context(), ps); e == nil || rows != nil || a.benchRound != 0 {
			t.Fatal("invalid admission")
		}
	}
	ps := []target{p}
	a.benchRound = 2
	if _, e := a.benchmark(t.Context(), ps); e == nil || a.benchRound != 2 {
		t.Fatal("parallel benchmark")
	}
	a.benchRound = 0
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := a.benchmark(ctx, ps); !errors.Is(e, context.Canceled) || a.benchRound != 0 {
		t.Fatal("canceled run")
	}
	a.conserve = true
	if _, e := a.benchmark(t.Context(), ps); !errors.Is(e, benchmarkStopped) || a.benchRound != 0 {
		t.Fatal("pressure")
	}
	a.conserve = false
	a.boot.list = []*bootTicket{{req: action{ID: "B"}}}
	if _, e := a.benchmark(t.Context(), ps); !errors.Is(e, benchmarkStopped) || a.benchRound != 0 {
		t.Fatal("boot in progress")
	}
	a.boot.list = nil
	a.sourceLocked(a.devices[p.ID]).closed = true
	if _, e := a.benchmark(t.Context(), ps); e == nil || a.benchRound != 0 {
		t.Fatal("bad feed")
	}
}
func TestDeadLauncherBeforeNextInventory(t *testing.T) {
	a, g, p := liveLab(t, true)
	d := a.devices[p.ID]
	d.needsBootID = true
	d.boot = instance{pid: 1, start: 1}
	a.devices[p.ID] = d
	if a.validLocked(nil, p) || a.validLocked(g, p) {
		t.Fatal("known terminated launcher is still valid")
	}
	for _, op := range []string{"shot", "record", "stop"} {
		if _, e := a.act(action{Op: op, ID: p.ID, Session: p.Session}); e != stale {
			t.Fatal("action must fail closed", op, e)
		}
	}
}

// Re-enter this test as the single-device frame helper. Exercise the real
// request/response pipes, decoding, worker lanes and report, without a guest.
func TestBenchmarkTenRounds(t *testing.T) {
	if os.Getenv("SIMDECK_TEST_FRAME_CHILD") == "1" && len(os.Args) == 3 && os.Args[2] == "sim-A" {
		var img bytes.Buffer
		if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 16, 32))); err != nil {
			t.Fatal(err)
		}
		var req [1]byte
		for i := 0; i < 10; i++ {
			if _, e := io.ReadFull(os.Stdin, req[:]); e != nil {
				t.Fatal(e)
			}
			if e := binary.Write(os.Stdout, binary.LittleEndian, uint32(img.Len())); e != nil {
				t.Fatal(e)
			}
			if _, e := os.Stdout.Write(img.Bytes()); e != nil {
				t.Fatal(e)
			}
		}
		return
	}
	if testing.Short() {
		t.Skip("real pacing: 4.5s")
	}
	a, _, p := liveLab(t, false)
	t.Setenv("SIMDECK_TEST_FRAME_CHILD", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a.tools.helper = exe
	a.tools.developer = "-test.run=^TestBenchmarkTenRounds$"
	data, err := json.Marshal(labRequest{Op: "benchmark", Targets: []target{p}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/lab", bytes.NewReader(data))
	w := httptest.NewRecorder()
	a.labAPI(w, r)
	reports := a.lab.history.list(false)
	if w.Code != 200 || a.benchRound != 0 || len(reports) != 1 || len(reports[0].Results) != 1 || reports[0].Steps != 10 {
		t.Fatal(w.Code, w.Body.String())
	}
	row := reports[0].Results[0]
	if !row.OK || row.ID != p.ID || row.Photo != "" || !strings.Contains(row.Detail, "surface · 16×32 · 10 次 · P50") || !strings.Contains(row.Detail, "最慢") {
		t.Fatal(row)
	}
}

func TestBurstPacingAfterStall(t *testing.T) {
	var stats burstStats
	start := time.Now()
	next := stats.pace(start, start)
	afterStall := start.Add(41 * time.Millisecond)
	if got := stats.pace(next, afterStall); got.Sub(afterStall) != samplePeriod || stats.Late != 1 {
		t.Fatal("would replay missed sample slots")
	}
}
