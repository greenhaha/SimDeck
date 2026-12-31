package core

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocationsAndCaptureTargets(t *testing.T) {
	base := t.TempDir()
	a := newDeck(tools{}, filepath.Join(base, "default"))
	s := &a.storage
	s.file = filepath.Join(base, "prefs", "locations.json")
	shot, video := filepath.Join(base, "图片 A"), filepath.Join(base, "视频 B")
	for _, dir := range []string{shot, video} {
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	s.pick = func(title, start string) (string, error) {
		if strings.Contains(title, "截屏") {
			return shot, nil
		}
		return video, nil
	}
	edit := func(op, kind, group string) {
		t.Helper()
		v, e := a.configureStorage(storageRequest{op, kind, group})
		if e != nil {
			t.Fatal(e)
		}
		var restored storage
		if e = restored.load(s.file); e != nil || restored.get() != v || s.get() != v {
			t.Fatalf("persist: %v %v", restored.get(), e)
		}
	}
	edit("pick", "shot", "")
	edit("pick", "video", "")
	edit("group", "", "device")
	d := device{Name: "../手机 A", OS: "iOS"}
	paths := map[string]bool{}
	for _, ext := range []string{"png", "mov", "mp4", "png"} {
		path, e := a.destination(d, ext)
		root := video
		if ext == "png" {
			root = shot
		}
		if e != nil || paths[path] || filepath.Dir(path) != filepath.Join(root, "iOS-手机-A") || filepath.Ext(path) != "."+ext {
			t.Fatalf("target %q: %v", path, e)
		}
		paths[path] = true
	}
	edit("same", "video", "")
	if s.get().Video != shot {
		t.Error("copy")
	}
	edit("reset", "shot", "")
	edit("group", "", "date")
	path, e := a.destination(d, "png")
	if e != nil || filepath.Dir(filepath.Dir(path)) != a.outDir {
		t.Fatalf("default %s: %v", path, e)
	}
	if _, e = time.Parse("2006-01-02", filepath.Base(filepath.Dir(path))); e != nil {
		t.Fatal(e)
	}
	if s.get().Video != shot {
		t.Fatal("copy must not link future changes")
	}
	edit("reset", "video", "")
}

func TestLocationsFailClosed(t *testing.T) {
	base := t.TempDir()
	a := newDeck(tools{}, base)
	s := &a.storage
	s.file = filepath.Join(base, "locations.json")
	if e := os.WriteFile(s.file, []byte(`{"shot":"relative"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if s.load(s.file) == nil || s.get() != (locations{}) {
		t.Fatal("invalid file")
	}
	missing := filepath.Join(base, "unmounted")
	if e := s.save(locations{Video: missing}); e != nil {
		t.Fatal(e)
	}
	if _, e := a.destination(device{}, "mp4"); e == nil {
		t.Fatal("used unavailable folder")
	}
	if _, e := os.Stat(missing); !os.IsNotExist(e) {
		t.Fatal("recreated missing disk")
	}
	before := s.get()
	s.pick = func(string, string) (string, error) { return "", nil }
	if _, e := a.configureStorage(storageRequest{Op: "pick", Kind: "video"}); e != nil {
		t.Fatal(e)
	}
	s.pick = func(string, string) (string, error) { return s.file, nil }
	for _, q := range []storageRequest{{Op: "pick", Kind: "shot"}, {Op: "same", Kind: "shot"}, {Op: "move", Kind: "video"}, {Op: "reset", Kind: "x"}, {Op: "group", Group: "../../other"}} {
		if _, e := a.configureStorage(q); e == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	s.edit.Lock()
	_, e := a.configureStorage(storageRequest{Op: "reset", Kind: "video"})
	s.edit.Unlock()
	if e == nil {
		t.Fatal("overlapping picker")
	}
	s.file = filepath.Join(s.file, "child")
	if s.save(locations{}) == nil || s.get() != before {
		t.Fatal("save failure changed committed preferences")
	}
}
func TestSymlinkGroupRejected(t *testing.T) {
	base := t.TempDir()
	a := newDeck(tools{}, base)
	a.storage.value.Group = "device"
	if e := os.Symlink(t.TempDir(), filepath.Join(base, "iOS-Test")); e != nil {
		t.Skip(e)
	}
	if _, e := a.destination(device{Name: "Test", OS: "iOS"}, "png"); e == nil {
		t.Fatal("followed linked group")
	}
}

func TestConcurrentLocationChanges(t *testing.T) {
	base := t.TempDir()
	a := newDeck(tools{}, base)
	a.storage.file = filepath.Join(base, "config.json")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 12; j++ {
				if _, e := a.destination(device{Name: "Demo", OS: "Android"}, "mp4"); e != nil {
					t.Error(e)
				}
				a.snapshot()
			}
		}()
	}
	for i := 0; i < 12; i++ {
		if e := a.storage.save(locations{Group: []string{"date", "device", ""}[i%3]}); e != nil {
			t.Fatal(e)
		}
	}
	wg.Wait()
}

func TestNewRoutesRequireLocalSession(t *testing.T) {
	a := newDeck(tools{}, t.TempDir())
	const host = "127.0.0.1:41234"
	h := a.handler(host, "session")
	for _, route := range []string{"manage", "storage"} {
		for _, tc := range []struct {
			token, origin, body string
			status              int
		}{
			{"", "", "{}", 403}, {"session", "https://example.com", "{}", 403},
			{"session", "", "{", 400}, {"session", "", `{"op":"unknown","path":"/tmp"}`, 400},
			{"session", "", strings.Repeat("a", 5000), 400},
		} {
			r := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/"+route, strings.NewReader(tc.body))
			r.Header.Set("X-SimDeck", tc.token)
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			expected := tc.status
			if route == "storage" && strings.Contains(tc.body, "unknown") {
				expected = 409
			}
			if w.Code != expected {
				t.Errorf("%s got %d wanted %d", route, w.Code, expected)
			}
		}
	}
	a.manager.Lock()
	defer a.manager.Unlock()
	w := httptest.NewRecorder()
	a.manage(w, httptest.NewRequest("POST", "/api/manage", strings.NewReader(`{"op":"create"}`)))
	if w.Code != 409 {
		t.Fatal("parallel creation")
	}
}

func TestCreateValidationAndCatalogBinding(t *testing.T) {
	ds := map[string]device{"a": {Name: "旧设备", OS: "iOS"}, "b": {Name: "Pixel 1", AVD: "Pixel_1", OS: "Android"}}
	for _, tc := range []struct {
		platform, name string
		ok             bool
	}{
		{"iOS", "真机 1.0-测试", true}, {"Android", "abc_12-3.0", true}, {"Android", "Pixel_1", false}, {"Android", "pixel_1", false},
		{"iOS", "旧设备", false}, {"Android", "中文", false}, {"Android", "aux.ini", false}, {"iOS", "-abc", false}, {"Android", "bad.", false},
		{"Android", "", false}, {"iOS", "../dir", false}, {"Android", "a;exit", false}, {"Android", "a b", false}, {"other", "valid", false}, {"iOS", strings.Repeat("A", 49), false},
	} {
		e := (manageRequest{OS: tc.platform, Name: tc.name}).validate(ds)
		if (e == nil) != tc.ok {
			t.Errorf("%s %q: %v", tc.platform, tc.name, e)
		}
	}
	b := []byte(`{"runtimes":[
      {"identifier":"com.apple.CoreSimulator.SimRuntime.iOS-26-5","isAvailable":true,"name":"iOS 26.5","supportedDeviceTypes":[
         {"identifier":"com.apple.CoreSimulator.SimDeviceType.iPad","productFamily":"iPad","name":"Pad"},
         {"identifier":"com.apple.CoreSimulator.SimDeviceType.watch","productFamily":"Watch","name":"Watch"}]},
      {"identifier":"com.apple.CoreSimulator.SimRuntime.iOS-27-0","isAvailable":false,"supportedDeviceTypes":[{"identifier":"com.apple.CoreSimulator.SimDeviceType.phone","productFamily":"iPhone"}]}
    ]}`)
	images, e := iosImages(b)
	if e != nil || len(images) != 1 || len(images[0].Models) != 1 || !images[0].Models[0].Tablet {
		t.Fatalf("%v %v", images, e)
	}
	q := manageRequest{Image: images[0].ID, Model: images[0].Models[0].ID}
	if !q.allowed(images) {
		t.Fatal("missing profile")
	}
	q.Model = "--unknown"
	if q.allowed(images) {
		t.Error("arbitrary model")
	}
	for _, v := range []string{"{", "{}", `{"runtimes":[]}`} {
		if _, e := iosImages([]byte(v)); e == nil {
			t.Error("invalid catalog")
		}
	}
}

func TestAndroidImageSelection(t *testing.T) {
	models := androidModels([]byte("id: 0 or \"pixel_9\"\r\n    Name: Pixel 9\r\nid: 1 or \"pixel_watch\"\n Name: Watch\nid: 2 or \"pixel_tablet\"\n Name: Tablet\n"))
	if len(models) != 2 || !models[1].Tablet {
		t.Fatal(models)
	}
	root := t.TempDir()
	for _, row := range []string{"android-36/google_apis/arm64-v8a", "android-36/google_apis_playstore/x86_64", "android-34/android-tv/arm64-v8a", "android-33/default/arm64-v8a", "android-next/default/arm64-v8a"} {
		dir := filepath.Join(root, "system-images", row)
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		for _, file := range []string{"source.properties", "system.img"} {
			if strings.Contains(row, "android-33") && file == "system.img" {
				continue
			}
			if e := os.WriteFile(filepath.Join(dir, file), nil, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	for arch, abi := range map[string]string{"arm64": "arm64-v8a", "amd64": "x86_64"} {
		list := androidImages(root, arch, models)
		if len(list) != 1 || !strings.HasSuffix(list[0].ID, ";"+abi) {
			t.Fatal(list)
		}
	}
}
func TestBoundedAndroidDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake POSIX tools")
	}
	root := t.TempDir()
	t.Setenv("ANDROID_AVD_HOME", root)
	t.Setenv("RESULT", filepath.Join(t.TempDir(), "calls"))
	script := filepath.Join(root, "sdk")
	code := `#!/bin/sh
echo "$*" >> "$RESULT"
case "$1" in
-list-avds) printf 'Cold\nLive\nLive\n' ;;
devices) printf 'physical device transport_id:2\nemulator-5554 device transport_id:3\nemulator-5554 device transport_id:3\n192.168.0.2:5555 device\nemulator-5556 device transport_id:4\n' ;;
-s) if [ "$2" = emulator-5554 ]; then echo Live; else echo Second; fi ;;
-t) echo 16 ;;
esac
`
	if e := os.WriteFile(script, []byte(code), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "Live.ini"), []byte("target=android-36\n"), 0600); e != nil {
		t.Fatal(e)
	}
	tk := tools{ADB: script, Emulator: script}
	idx := &avdIndex{}
	cache := map[string]androidInfo{}
	for i := 0; i < 2; i++ {
		ds, e := tk.android(cache, idx)
		if e != nil || len(ds) != 3 || ds[0].AVD != "Live" || ds[0].Version != "Android 16 · API 36" || ds[1].AVD != "Second" || ds[2].State != "off" {
			t.Fatalf("scan %v: %v", ds, e)
		}
	}
	b, e := os.ReadFile(os.Getenv("RESULT"))
	if e != nil || bytes.Count(b, []byte("-list-avds")) != 1 || bytes.Count(b, []byte("devices -l")) != 2 || bytes.Count(b, []byte("emu avd name")) != 2 {
		t.Fatalf("hot scan: %s", b)
	}
}

func TestIdleReapAndCompatibilityDedup(t *testing.T) {
	now := time.Now()
	a := newDeck(tools{}, t.TempDir())
	f := &feed{lastUse: now.Add(-21 * time.Second)}
	b := append([]byte{255, 216, 255}, make([]byte, 100)...)
	for i, force := range []bool{false, false, true} {
		got, err := f.compatFrame(bytes.Clone(b), nil, force)
		if err != nil || (got == nil) != (i == 1) {
			t.Fatal("identical frame suppression", i)
		}
	}
	a.feeds["old"] = f
	a.feeds["busy"] = &feed{lastUse: now}
	a.recordings["old"] = &recording{}
	a.reapIdleLocked(now)
	if len(a.feeds) != 1 || a.feeds["busy"] == nil || a.recordings["old"] == nil {
		t.Fatal("wrong cleanup")
	}
	for deadline := time.Now().Add(2 * time.Second); ; {
		f.mu.Lock()
		ok := f.closed && f.lastCompat == nil
		f.mu.Unlock()
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker not released")
		}
		time.Sleep(time.Millisecond)
	}
}
