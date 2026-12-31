package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type instance struct {
	pid   int
	start uint64
}
type device struct {
	server        *adbEpoch
	tracked       bool
	guest         string
	boot          instance
	dataPath      string
	needsBootID   bool
	Lease         int64 `json:"lease,omitempty"`
	Pool          bool  `json:"pool,omitempty"`
	poolHome      string
	Agent         string `json:"agent,omitempty"`
	Session       string `json:"session,omitempty"`
	Queue         int    `json:"queue,omitempty"`
	Wait          string `json:"wait,omitempty"`
	ID            string `json:"id"`
	OS            string `json:"os"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	State         string `json:"state"`
	Tablet        bool   `json:"tablet,omitempty"`
	Serial        string `json:"serial,omitempty"`
	AVD           string `json:"avd,omitempty"`
	Transport     string `json:"transport,omitempty"`
	RecordSession string `json:"recordSession,omitempty"`
	Recording     int64  `json:"recording,omitempty"`
	Busy          bool   `json:"saving,omitempty"`
}
type tools struct {
	Sim                         string `json:"sim"`
	ADB                         string `json:"adb"`
	Emulator                    string `json:"emulator"`
	developer, helper, poolRoot string
}

func paths() tools {
	var t tools
	if runtime.GOOS == "darwin" {
		if out, err := run(8, "/usr/bin/xcrun", "--find", "simctl"); err == nil {
			t.Sim = strings.TrimSpace(string(out))
			t.developer = filepath.Dir(filepath.Dir(filepath.Dir(t.Sim)))
		}
		exe, _ := os.Executable()
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		t.helper = filepath.Join(filepath.Dir(exe), "Frames")
	}
	home, _ := os.UserHomeDir()
	roots := []string{os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT")}
	if runtime.GOOS == "windows" {
		roots = append(roots, filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk"))
	} else {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"))
	}
	find := func(sub, name string) string {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		for _, r := range roots {
			if !filepath.IsAbs(r) {
				continue
			}
			f := filepath.Join(r, sub, name)
			if st, e := os.Stat(f); e == nil && !st.IsDir() {
				return f
			}
		}
		p, _ := exec.LookPath(name)
		if filepath.IsAbs(p) {
			return p
		}
		return ""
	}
	t.ADB = find("platform-tools", "adb")
	t.Emulator = find("emulator", "emulator")
	return t
}

func command(ctx context.Context, path string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, path, args...)
	c.WaitDelay = time.Second
	configure(c)
	return c
}
func run(seconds int, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*time.Duration(seconds))
	defer cancel()
	return output(ctx, path, args...)
}

type limitedOutput struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (o *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > o.limit-o.buf.Len() {
		o.overflow = true
		return 0, errors.New("工具输出过大")
	}
	return o.buf.Write(p)
}
func output(ctx context.Context, path string, args ...string) ([]byte, error) {
	return outputBound(ctx, 64<<20, path, args...)
}
func outputBound(ctx context.Context, limit int, path string, args ...string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("找不到所需的开发工具")
	}
	c := command(ctx, path, args...)
	stderr := limitedOutput{limit: 64 << 10}
	stdout := limitedOutput{limit: limit}
	c.Stderr, c.Stdout = &stderr, &stdout
	err := c.Run()
	if stderr.overflow || stdout.overflow {
		return nil, errors.New("开发工具返回内容过大")
	}
	b := stdout.buf.Bytes()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s 响应超时或已取消", filepath.Base(path))
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.buf.String())
		if msg == "" && len(b) < 512 {
			msg = strings.TrimSpace(string(b))
		}
		if msg != "" {
			return nil, errors.New(short(msg))
		}
	}
	return b, err
}
func short(s string) string {
	rs := []rune(strings.Join(strings.Fields(s), " "))
	if len(rs) > 220 {
		return string(rs[:220]) + "…"
	}
	return string(rs)
}
func (t tools) ios() ([]device, error) {
	if t.Sim == "" {
		return nil, errors.New("未找到 simctl，请安装并选择 Xcode")
	}
	b, e := run(12, t.Sim, "list", "devices", "available", "-j")
	if e != nil {
		return nil, e
	}
	ds, err := parseIOS(b)
	if err == nil {
		identifyIOS(ds)
	}
	return ds, err
}
func parseIOS(b []byte) ([]device, error) {
	var list struct {
		Devices map[string][]struct{ Name, UDID, State, DeviceTypeIdentifier, DataPath string }
	}
	if e := json.Unmarshal(b, &list); e != nil {
		return nil, e
	}
	var ds []device
	for key, items := range list.Devices {
		_, v, ok := strings.Cut(key, ".iOS-")
		if !ok {
			continue
		}
		v = strings.ReplaceAll(strings.SplitN(v, "-i", 2)[0], "-", ".")
		for _, d := range items {
			if d.UDID == "" {
				continue
			}
			state := map[string]string{"Booted": "on", "Booting": "starting", "Shutting Down": "stopping", "Shutdown": "off"}[d.State]
			if state == "" {
				continue
			}
			ds = append(ds, device{dataPath: d.DataPath, needsBootID: true, ID: "ios:" + d.UDID, OS: "iOS", Name: d.Name, Version: "iOS " + v, State: state, Serial: d.UDID, Tablet: strings.Contains(d.DeviceTypeIdentifier, "iPad")})
		}
	}
	return ds, nil
}

var avdRE = regexp.MustCompile("^[a-zA-Z0-9_.-]+$")
var serialRE = regexp.MustCompile("^emulator-[0-9]+$")
var apiRE = regexp.MustCompile("android-([0-9]+)")

func validAVD(name string) bool {
	return avdRE.MatchString(name) && name != "." && name != ".." && !strings.HasPrefix(name, "-")
}
func avdHome() string {
	home, _ := os.UserHomeDir()
	base := os.Getenv("ANDROID_AVD_HOME")
	if base == "" {
		parent := os.Getenv("ANDROID_USER_HOME")
		if parent == "" {
			parent = filepath.Join(home, ".android")
		}
		base = filepath.Join(parent, "avd")
	}
	return base
}
func avdVersion(name string) string {
	b, _ := os.ReadFile(filepath.Join(avdHome(), name+".ini"))
	if r := apiRE.FindSubmatch(b); len(r) > 1 {
		return "Android · API " + string(r[1])
	}
	return "Android"
}
func (t tools) avdName(serial string) string {
	b, _ := run(3, t.ADB, "-s", serial, "emu", "avd", "name")
	if n, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n"); validAVD(strings.TrimSpace(n)) && strings.TrimSpace(n) != "OK" {
		return strings.TrimSpace(n)
	}
	b, _ = run(3, t.ADB, "-s", serial, "shell", "getprop", "ro.boot.qemu.avd_name")
	if n := strings.TrimSpace(string(b)); validAVD(n) {
		return n
	}
	return ""
}

type androidInfo struct{ name, version, guest string }

// The AVD directory changes much less frequently than boot state. Never cache adb devices.
type avdIndex struct {
	list           []byte
	expires, mtime time.Time
	emulator       string
	versions       map[string]string
}

func (idx *avdIndex) listAVDs(t tools) ([]byte, error) {
	st, e := os.Stat(avdHome())
	if e == nil && idx.emulator == t.Emulator && time.Now().Before(idx.expires) && idx.mtime.Equal(st.ModTime()) {
		return idx.list, nil
	}
	b, err := run(6, t.Emulator, "-list-avds")
	if err != nil {
		return idx.list, err
	}
	idx.list = b
	idx.versions = make(map[string]string)
	for _, line := range strings.Split(string(b), "\n") {
		if name := strings.TrimSpace(line); validAVD(name) {
			idx.versions[name] = avdVersion(name)
		}
	}
	if e == nil {
		idx.emulator = t.Emulator
		idx.expires = time.Now().Add(30 * time.Second)
		idx.mtime = st.ModTime()
	}
	return b, nil
}
func (t tools) android(cache map[string]androidInfo, idx *avdIndex) ([]device, error) {
	if t.ADB == "" {
		return nil, errors.New("未找到 adb，请安装 Android SDK Platform-Tools")
	}
	var b []byte
	var listErr error
	if t.Emulator != "" {
		b, listErr = idx.listAVDs(t)
	} else {
		listErr = errors.New("未找到 Android Emulator，无法启动新设备")
	}
	known := map[string]device{}
	for _, line := range strings.Split(string(b), "\n") {
		n := strings.TrimSpace(line)
		if !validAVD(n) {
			continue
		}
		known[n] = device{ID: "android:" + n, OS: "Android", AVD: n, Name: strings.ReplaceAll(n, "_", " "), Version: idx.versions[n], State: "off"}
	}
	if e := t.addSlots(known); e != nil && listErr == nil {
		listErr = e
	}
	out, e := run(8, t.ADB, "devices", "-l")
	if e != nil {
		return nil, e
	}
	var active []device
	type instance struct {
		key, serial, transport, state string
		info                          androidInfo
	}
	var instances []*instance
	used := map[string]bool{}
	// Probe cold devices concurrently, bounded so a large batch boot doesn't
	// flood adb. Cache writes and ID assignment stay ordered on this goroutine.
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !serialRE.MatchString(f[0]) || used[f[0]] {
			continue
		}
		serial := f[0]
		used[serial] = true
		transport := ""
		for _, field := range f[2:] {
			if id, ok := strings.CutPrefix(field, "transport_id:"); ok {
				transport = id
			}
		}
		key := serial + "#" + transport
		used[key] = true
		item := &instance{key, serial, transport, "starting", cache[key]}
		if f[1] == "device" {
			item.state = "on"
		}
		instances = append(instances, item)
		if transport == "" {
			item.info = androidInfo{}
		}
		if item.info.name != "" && item.state != "on" {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if item.state == "on" {
				guest := t.guestID(context.Background(), device{Serial: item.serial, Transport: item.transport})
				if item.info.guest != guest {
					item.info = androidInfo{guest: guest}
				}
			}
			if item.info.name == "" {
				item.info.name = t.avdName(item.serial)
			}
			if item.state == "on" && item.info.version == "" {
				target := device{Serial: item.serial, Transport: item.transport}
				if val, err := run(3, t.ADB, target.adbArgs("shell", "getprop", "ro.build.version.release")...); err == nil {
					item.info.version = short(string(val))
				}
			}
		}()
	}
	wg.Wait()
	for _, item := range instances {
		serial, transport, state, info := item.serial, item.transport, item.state, item.info
		cache[item.key] = info
		n := info.name
		d, ok := known[n]
		if !ok {
			label := strings.ReplaceAll(n, "_", " ")
			if label == "" {
				label = "Android"
			}
			d = device{ID: "android:port:" + serial, OS: "Android", AVD: n, Name: label + " (" + strings.TrimPrefix(serial, "emulator-") + ")", Version: "Android"}
		}
		if info.version != "" {
			d.Version = strings.Replace(d.Version, "Android", "Android "+info.version, 1)
		}
		d.Serial = serial
		d.Transport = transport
		d.guest = info.guest
		d.State = state
		active = append(active, d)
		delete(known, n)
	}
	for k := range cache {
		if !used[k] {
			delete(cache, k)
		}
	}
	for _, d := range known {
		active = append(active, d)
	}
	return active, listErr
}
func sortDevices(ds []device) {
	order := map[string]int{"on": 0, "starting": 1, "stopping": 2, "off": 3}
	sort.Slice(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.State != b.State {
			return order[a.State] < order[b.State]
		}
		if a.OS != b.OS {
			if a.State == "off" {
				return a.OS == "Android"
			}
			return a.OS == "iOS"
		}
		if a.Tablet != b.Tablet {
			return !a.Tablet
		}
		if a.Version != b.Version {
			return a.Version > b.Version
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
}

type transition struct {
	release func()
	want    string
	until   time.Time
	started time.Time
}
type deck struct {
	writers     writerPool
	adb         *adbEpoch
	journal     journal
	leases      map[string]lease
	conserve    bool
	stableScans int
	lab         lab
	wall        wallBudget
	webLimits   webLimits
	bursting    bool
	lastBurst   burstStats
	benchRound  int // 0 when no benchmark is running
	boot        bootQueue
	storage     storage
	manager     sync.Mutex
	scanMu      sync.Mutex
	index       avdIndex

	tools        tools
	outDir       string
	mu           sync.Mutex
	devices      map[string]device
	changes      map[string]transition
	locks        map[string]bool
	recordings   map[string]*recording
	controls     map[string]*controller
	feeds        map[string]*feed
	captureStats captureStats
	warnings     []string
	notices      []string
	loaded       bool
	closing      bool
	wake         chan struct{}
	limit        chan struct{}
	jobs         sync.WaitGroup
	androidCache map[string]androidInfo
}

func newDeck(t tools, dir string) *deck {
	a := &deck{tools: t, outDir: dir, devices: map[string]device{}, changes: map[string]transition{}, locks: map[string]bool{}, recordings: map[string]*recording{}, feeds: map[string]*feed{}, controls: map[string]*controller{}, wake: make(chan struct{}, 1), limit: make(chan struct{}, 4), androidCache: map[string]androidInfo{}}
	a.writers.root = filepath.Join(dir, "writers-v1")
	a.boot = bootQueue{pressure: a.bootPressure, launch: a.launchReady}
	return a
}
func (a *deck) requestScan() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}
func (a *deck) watch(ctx context.Context) {
	a.scan()
	a.monitor(ctx)
}
func (a *deck) monitor(ctx context.Context) {
	for {
		a.mu.Lock()
		delay := 4 * time.Second
		if len(a.changes) > 0 || len(a.boot.list) > 0 && a.boot.list[0].running {
			delay = 1200 * time.Millisecond
		}
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		case <-a.wake:
		}
		a.scan()
	}
}
func (a *deck) getTools() tools {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tools
}
func (a *deck) scan() {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	a.scanLocked()
}

// No lock is held during an external SDK create operation. The regular
// watcher and preview cleanup keep running while the SDK builds a new device.
func (a *deck) rescan() (error, error) {
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	a.index.expires = time.Time{}
	a.androidCache = make(map[string]androidInfo)
	return a.scanLocked()
}
func (a *deck) scanLocked() (error, error) {
	t := a.getTools()

	var ios, android []device
	var e1, e2 error
	started := time.Now()
	var wg sync.WaitGroup
	if runtime.GOOS == "darwin" {
		wg.Add(1)
		go func() { defer wg.Done(); ios, e1 = t.ios() }()
	}
	if a.adb != nil && a.adb.dead.Load() {
		clear(a.androidCache)
	}
	android, e2 = t.android(a.androidCache, &a.index)
	a.bindADB(android)
	wg.Wait()
	list := append(ios, android...)
	free, pressure := memoryBudget()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loaded = true
	a.warnings = nil
	for _, e := range []error{e1, e2} {
		if e != nil {
			a.warnings = append(a.warnings, short(e.Error()))
		}
	}
	next := map[string]device{}
	for _, d := range list {
		next[d.ID] = d
	}
	for id, old := range a.devices {
		// A transient tool failure must not take running devices out of the monitor.
		if (old.OS == "iOS" && e1 != nil) || (old.OS == "Android" && e2 != nil && android == nil) {
			next[id] = old
		}
	}
	for id, tr := range a.changes {
		d, ok := next[id]
		if (ok && tr.want == d.State || !ok && tr.want == "off") && !started.Before(tr.started) {
			a.clearTransitionLocked(id)
		} else if time.Now().After(tr.until) {
			a.clearTransitionLocked(id)
			a.notices = append(a.notices, a.devices[id].Name+"：操作超时，请检查模拟器状态")
		} else if !ok && tr.want == "on" {
			next[id] = a.devices[id]
		}
	}
	if a.closing {
		return e1, e2
	}
	a.assignSessionsLocked(next)
	a.devices = next
	a.updateBudgetLocked(free, pressure)
	if e2 == nil {
		a.reapLeasesLocked(time.Now())
	}
	a.reapIdleLocked(time.Now())
	return e1, e2
}
func (a *deck) snapshot() any {
	a.mu.Lock()
	defer a.mu.Unlock()
	ds := []device{}
	a.expireTasksLocked()
	tasks := []object{}
	var expires int64
	if g := a.lab.grant; g != nil {
		if time.Now().Before(g.expires) {
			expires = g.expires.UnixMilli()
		} else {
			a.lab.grant.clear()
			a.lab.grant = nil
		}
	}
	for id, d := range a.devices {
		if l, ok := a.leases[id]; ok && l.p.Session == d.Session {
			d.Lease = l.until.UnixMilli()
		}
		g := a.lab.grant
		if task := a.taskForLocked(id); task != nil {
			g = task
			tasks = append(tasks, object{"task": task.agent.id, "device": id, "expires": task.expires.UnixMilli(), "write": task.write})
		}
		if g != nil && d.Session != "" && g.targets[id] == d.Session {
			d.Agent = "画面、控件"
			if !g.screen {
				d.Agent = "仅控件"
			} else if !g.tree {
				d.Agent = "仅画面"
			}
			if g.write {
				d.Agent = "画面、点按"
				if g.tree {
					d.Agent = "画面、控件、点按"
				}
				if g.webSwipe {
					d.Agent += "、网页滑动"
				}
			}
		}
		if tr, ok := a.changes[id]; ok {
			if tr.want == "on" {
				d.State = "starting"
			} else {
				d.State = "stopping"
			}
		}
		for i, b := range a.boot.list {
			if id != b.req.ID {
				continue
			}
			if b.running {
				d.State = "starting"
			} else {
				d.Queue = i + 1
				d.Wait = b.reason
			}
			break
		}
		if rec := a.recordings[id]; rec != nil {
			d.RecordSession = rec.device.Session
			d.Recording = rec.start.UnixMilli()
			d.Busy = rec.stopping
		}
		ds = append(ds, d)
	}
	sortDevices(ds)
	sort.Slice(tasks, func(i, j int) bool { return tasks[i]["task"].(string) < tasks[j]["task"].(string) })
	events := a.notices
	a.notices = nil
	return map[string]any{"conserve": a.conserve, "expires": expires, "tasks": tasks, "devices": ds, "ready": a.loaded, "warnings": a.warnings, "tools": a.tools, "folder": a.outDir, "storage": a.storage.get(), "host": runtime.GOOS, "notices": events}
}

func (a *deck) power(d device, on, headless, hostGPU bool) error {
	want := "off"
	if on {
		want = "on"
	}
	if d.State == want {
		return nil
	}
	if d.State != "on" && d.State != "off" {
		return errors.New("正在切换电源状态")
	}
	a.mu.Lock()
	if _, ok := a.changes[d.ID]; ok || a.closing || (!on && d.retired()) || a.devices[d.ID].State != d.State || a.devices[d.ID].Session != d.Session {
		a.mu.Unlock()
		return errors.New("请等待上一次操作完成")
	}
	if a.recordings[d.ID] != nil {
		a.mu.Unlock()
		return errors.New("请先停止录屏并等待文件保存")
	}
	ttl := 100 * time.Second
	if on {
		ttl = 230 * time.Second
	}
	release, lockErr := a.writers.claim(d)
	if lockErr != nil {
		a.mu.Unlock()
		return lockErr
	}
	tr := transition{release, want, time.Now().Add(ttl), time.Now()}
	a.changes[d.ID] = tr
	a.takeLocked(d.ID)
	c := a.controls[d.ID]
	delete(a.controls, d.ID)
	a.mu.Unlock()
	if c != nil {
		c.close()
	}
	var err error
	t := a.getTools()
	if d.OS == "iOS" {
		op := "shutdown"
		if on {
			op = "boot"
		}
		_, err = run(65, t.Sim, op, d.Serial)
	} else if on {
		if t.Emulator == "" || !validAVD(d.AVD) {
			err = errors.New("未找到 Android Emulator 或 AVD")
		} else {
			args, e := t.launchArgs(d, headless, hostGPU)
			if e != nil {
				err = e
			} else {
				c := exec.Command(t.Emulator, args...)
				configureEmulator(c)
				c.Dir = filepath.Dir(t.Emulator)
				if os.Getenv("ANDROID_HOME") == "" && os.Getenv("ANDROID_SDK_ROOT") == "" && strings.EqualFold(filepath.Base(c.Dir), "emulator") {
					c.Env = append(os.Environ(), "ANDROID_HOME="+filepath.Dir(c.Dir))
				}
				if d.Pool {
					c.Env = append(c.Environ(), "ANDROID_AVD_HOME="+d.poolHome)
				}
				if err = c.Start(); err == nil {
					go func() {
						exit := c.Wait()
						a.mu.Lock()
						if a.changes[d.ID].started == tr.started && exit != nil {
							a.clearTransitionLocked(d.ID)
							a.notices = append(a.notices, d.Name+" 启动失败："+exit.Error()+"，请检查 AVD 配置和资源；如已启用主机 GPU，可关闭后重试")
						}
						a.mu.Unlock()
						a.requestScan()
					}()
				}
			}
		}
	} else {
		if !serialRE.MatchString(d.Serial) || d.AVD == "" || t.avdName(d.Serial) != d.AVD || !t.sameGuest(context.Background(), d) {
			err = errors.New("设备标识已变化，请刷新后重试")
		} else {
			var b []byte
			b, err = run(12, t.ADB, "-s", d.Serial, "emu", "kill")
			if err == nil && strings.Contains(string(b), "KO:") {
				err = errors.New(short(string(b)))
			}
		}
	}
	if err != nil {
		a.mu.Lock()
		if a.changes[d.ID].started == tr.started {
			a.clearTransitionLocked(d.ID)
		}
		a.mu.Unlock()
	}
	a.requestScan()
	return err
}
