package core

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIOSCommands(t *testing.T) {
	for _, tc := range []struct {
		op   string
		args []int
		line string
	}{
		{"connect", nil, "P"}, {"release", nil, "R"}, {"home", nil, "H"},
		{"down", []int{0, 1000000}, "D 0 1000000"}, {"move", []int{12, 8}, "M 12 8"},
		{"up", []int{450000, 10}, "U 450000 10"}, {"key", []int{4, 225}, "K 4 225"},
		{"key", []int{25, 227}, "K 25 227"}, {"key", []int{82, 0}, "K 82 0"},
		{"home", []int{0}, ""}, {"down", []int{0, -1}, ""}, {"move", []int{0, 1000001}, ""},
		{"up", []int{1}, ""}, {"tap", []int{34, 80}, ""}, {"key", []int{4}, ""},
		{"key", []int{4, 227}, ""}, {"key", []int{4, 224}, ""}, {"key", []int{41, 0}, ""},
		{"key", []int{50, 0}, ""}, {"key", []int{83, 0}, ""}, {"key", []int{0, 0}, ""},
	} {
		got, err := iosLine(action{Op: tc.op, Points: tc.args})
		if got != tc.line || (err != nil) != (tc.line == "") {
			t.Errorf("%s %v: %q, %v", tc.op, tc.args, got, err)
		}
	}
}

func TestAndroidKeyboard(t *testing.T) {
	for _, tc := range []struct {
		keys []int
		want []string
	}{
		{[]int{4, 0, 29, 225, 30, 0, 39, 225, 44, 0}, []string{"text", "'aZ1)%s'"}},
		{[]int{51, 0, 52, 0, 53, 0, 49, 0, 49, 225, 56, 225}, []string{"text", "';'\\''`\\|?'"}},
		{[]int{33, 225, 36, 225, 44, 0, 54, 225, 55, 225}, []string{"text", "'$&%s<>'"}},
		{[]int{40, 0}, []string{"keyevent", "KEYCODE_ENTER"}},
		{[]int{42, 0}, []string{"keyevent", "KEYCODE_DEL"}},
		{[]int{80, 0}, []string{"keyevent", "KEYCODE_DPAD_LEFT"}},
		{nil, nil}, {[]int{40, 0, 4, 0}, nil}, {[]int{4, 0, 42, 0}, nil},
		{[]int{25, 227}, nil}, {[]int{4}, nil}, {[]int{51, 1}, nil}, {[]int{-1, 0}, nil},
		{make([]int, 66), nil},
	} {
		got, err := androidKeys(tc.keys)
		if !reflect.DeepEqual(got, tc.want) || (err != nil) != (tc.want == nil) {
			t.Errorf("%v: %q %v, want %q", tc.keys, got, err, tc.want)
		}
	}
}

func TestInvalidAndroidGestures(t *testing.T) {
	a := newDeck(tools{}, t.TempDir())
	d := device{OS: "Android", Serial: "emulator-5554"}
	for _, r := range []action{
		{Op: "tap", Points: []int{-1, 1}}, {Op: "tap", Points: []int{50, 32769}},
		{Op: "swipe", Points: []int{1, 1, 1, 1, 3001}}, {Op: "swipe", Points: []int{1, 1, 1, 1, 0}},
		{Op: "swipe", Points: []int{1, 2}}, {Op: "home", Points: []int{2}}, {Op: "down", Points: []int{1, 2}},
	} {
		if e := a.androidInput(d, r); e == nil || strings.Contains(e.Error(), "开发工具") {
			t.Errorf("invalid gesture reached adb: %+v, %v", r, e)
		}
	}
}

func TestControlLifecycle(t *testing.T) {
	a := newDeck(tools{}, t.TempDir())
	d := device{ID: "ios:A", OS: "iOS", Serial: "A", Session: "gen", State: "on"}
	a.devices[d.ID] = d
	req := action{ID: d.ID, Serial: d.Serial, Session: d.Session, Op: "release"}
	// Release is idempotent and must not start a fresh worker or wait for capture.
	a.locks[d.ID] = true
	a.recordings[d.ID] = &recording{}
	if _, e := a.act(req); e != nil {
		t.Fatal(e)
	}
	c := a.controls[d.ID]
	if c == nil || c.worker != nil {
		t.Fatal("release started worker")
	}
	if e := c.ios(tools{}, action{Op: "up", Points: []int{3, 4}}); e == nil || !strings.Contains(e.Error(), "触控已结束") {
		t.Fatal("unpaired up accepted")
	}
	reject := func(r action) {
		t.Helper()
		if _, e := a.act(r); e == nil {
			t.Errorf("accepted input: %+v", r)
		}
	}
	other := req
	other.ID = "ios:B"
	reject(other)
	other = req
	other.Serial = "B"
	reject(other)
	other = req
	other.Transport = "old"
	reject(other)
	a.changes[d.ID] = transition{want: "off"}
	reject(req)
	delete(a.changes, d.ID)
	d.State = "off"
	a.devices[d.ID] = d
	reject(req)
	d.State = "on"
	a.devices[d.ID] = d
	c.mu.Lock()
	reject(req)
	c.mu.Unlock()
	c.close()
	reject(req)
	delete(a.controls, d.ID)
	a.closing = true
	reject(req)
}

// Use an isolated local helper fixture; no Xcode, emulator, or real input.
func fixture(t *testing.T, program string) tools {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("macOS worker uses POSIX pipes")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Controls"), []byte("#!/bin/sh\n"+program+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return tools{developer: dir, helper: filepath.Join(dir, "Frames")}
}
func TestWorkerOrderedStream(t *testing.T) {
	f := fixture(t, `test "$2" = QA || exit 1
echo ok
while read -r message; do
  echo "$message" >> "$1/trace"
  echo ok
done
echo EOF >> "$1/trace"`)
	c := &controller{serial: "QA"}
	defer c.close()
	for _, r := range []action{
		{Op: "connect"}, {Op: "down", Points: []int{1, 2}}, {Op: "move", Points: []int{3, 4}}, {Op: "up", Points: []int{3, 5}},
		{Op: "down", Points: []int{6, 7}}, {Op: "release"}, {Op: "release"}, {Op: "key", Points: []int{25, 227}}, {Op: "home"},
	} {
		if err := c.ios(f, r); err != nil {
			t.Fatal(err)
		}
	}
	if c.down || c.worker == nil {
		t.Fatal("unexpected worker state")
	}
	c.close()
	trace, err := os.ReadFile(filepath.Join(f.developer, "trace"))
	if err != nil || string(trace) != "D 1 2\nM 3 4\nU 3 5\nD 6 7\nR\nK 25 227\nH\nEOF\n" {
		t.Fatalf("unexpected trace %q: %v", trace, err)
	}
}
func TestWorkerFailureAndTimeout(t *testing.T) {
	c := &controller{serial: "QA"}
	defer c.close()
	if err := c.start(fixture(t, "exit 2")); err == nil || !strings.Contains(err.Error(), "Xcode") {
		t.Fatalf("startup: %v", err)
	}
	f := fixture(t, "echo ok; read -r line; echo ok; exit 5")
	if e := c.ios(f, action{Op: "down", Points: []int{0, 0}}); e != nil || !c.down {
		t.Fatal("down", e)
	}
	if err := c.ios(f, action{Op: "up", Points: []int{0, 1}}); err == nil || c.worker != nil || c.down {
		t.Fatal("lost worker must clear contact, never reconnect to replay up")
	}
	f = fixture(t, "echo ok; read -r line; exec sleep 10")
	if err := c.start(f); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if c.worker.exchange("P", 80*time.Millisecond) {
		t.Fatal("hung worker reported success")
	}
	c.stop()
	if time.Since(start) > 2*time.Second || c.worker != nil {
		t.Fatal("timeout failed to reap child")
	}
}
