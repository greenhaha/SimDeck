package core

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// One ordered stream per device. Frame and capture locks never delay a finger-up.
type controller struct {
	releaseWrite      func()
	mu                sync.Mutex
	serial, transport string
	closed, down      bool
	worker            *inputWorker
	finger            *emulator
	lift              *time.Timer
	x, y              int
}
type inputWorker struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func (a *deck) control(r action) error {
	a.mu.Lock()
	d, ok := a.devices[r.ID]
	_, changing := a.changes[r.ID]
	if !ok || d.retired() || a.closing || changing || a.ticket(d.ID) != nil || r.Session == "" || d.Session != r.Session || d.State != "on" || d.Serial == "" || d.Serial != r.Serial || d.Transport != r.Transport {
		a.mu.Unlock()
		return errors.New("设备连接已变化，请等待画面恢复")
	}
	if a.lab.locked && r.Op != "connect" && r.Op != "release" && r.Op != "up" {
		a.mu.Unlock()
		return errors.New("设备输入已锁定")
	}
	c := a.controllerLocked(d)
	// A manual gesture cancels subsequent automated events, even if the
	// in-flight event cannot be interrupted. Never queue stale human input.
	manual := r.Op != "connect" && r.Op != "release"
	if !c.mu.TryLock() {
		if manual {
			a.interruptAutomationLocked(d.ID)
		}
		a.mu.Unlock()
		return errors.New("输入通道繁忙，请稍后重试")
	}
	defer c.mu.Unlock()
	if c.closed {
		a.mu.Unlock()
		return errors.New("设备已断开")
	}
	if manual {
		if c.releaseWrite == nil {
			release, e := a.writers.claim(d)
			if e != nil {
				a.mu.Unlock()
				return e
			}
			c.releaseWrite = release
		}
		a.interruptAutomationLocked(d.ID)
	}
	f := a.feeds[d.ID]
	a.jobs.Add(1)
	a.mu.Unlock()
	defer a.jobs.Done()
	defer c.releaseIdle()
	if d.OS == "Android" {
		switch r.Op {
		case "down", "move", "up", "release":
			return c.androidTouch(f, r)
		}
		if c.finger != nil && r.Op != "key" {
			c.releaseAndroid()
		}
		return a.androidInput(d, r)
	}
	if d.OS != "iOS" {
		return errors.New("不支持的设备")
	}
	t := a.getTools()
	err := c.ios(t, r)
	if err == nil && c.down && (r.Op == "down" || r.Op == "move") {
		c.watchLift(func() { _ = c.ios(t, action{Op: "release"}) })
	}
	return err
}

func (a *deck) interruptAutomationLocked(id string) {
	if g := a.taskForLocked(id); g != nil && g.write {
		a.endTaskLocked(g, "人工接管")
	}
	if a.lab.grant != nil && a.lab.grant.write {
		a.takeLocked(id)
	} else if g := a.lab.replay; g != nil {
		g.drop(id)
	}
}

func (c *controller) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.stop()
	c.releaseIdle()
}
func (c *controller) stop() {
	c.releaseAndroid()
	c.down = false
	if p := c.worker; p != nil {
		c.worker = nil
		p.in.Close() // Let Controls release any contact on EOF.
		kill := time.AfterFunc(time.Second, func() { p.cmd.Process.Kill() })
		p.cmd.Wait()
		kill.Stop()
	}
}
func (p *inputWorker) exchange(line string, timeout time.Duration) bool {
	kill := time.AfterFunc(timeout, func() { p.cmd.Process.Kill() })
	defer kill.Stop()
	if line != "" {
		if _, e := io.WriteString(p.in, line+"\n"); e != nil {
			return false
		}
	}
	reply, err := p.out.ReadSlice('\n')
	return err == nil && string(reply) == "ok\n"
}
func (c *controller) start(t tools) error {
	missing := errors.New("缺少 iOS 输入组件，请保留完整的 Studio 解压目录或桌面应用，并确认已配置 Xcode")
	if !filepath.IsAbs(t.helper) || t.developer == "" {
		return missing
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(t.helper), "Controls"), t.developer, c.serial)
	w, e := cmd.StdinPipe()
	if e != nil {
		return missing
	}
	r, e := cmd.StdoutPipe()
	if e != nil {
		w.Close()
		return missing
	}
	if e = cmd.Start(); e != nil {
		w.Close()
		r.Close()
		return missing
	}
	p := &inputWorker{cmd, w, bufio.NewReaderSize(r, 128)}
	c.worker = p
	if !p.exchange("", 6*time.Second) {
		c.stop()
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 2 {
			return errors.New("当前 Xcode 缺少输入接口，请改用 Apple Simulator 操作")
		}
		return errors.New("iOS 输入未就绪，请在启动完成后重试；仍失败可用 Apple Simulator 操作")
	}
	return nil
}
func validKey(p []int) bool {
	if len(p) != 2 {
		return false
	}
	code, mod := p[0], p[1]
	if mod == 227 {
		return code == 25
	} // Paste from the device clipboard only.
	if mod != 0 && mod != 225 {
		return false
	}
	return (code >= 4 && code <= 56 && code != 41 && code != 50) || code == 76 || (code >= 79 && code <= 82)
}
func iosLine(r action) (string, error) {
	p := r.Points
	if len(p) == 0 {
		switch r.Op {
		case "connect":
			return "P", nil
		case "release":
			return "R", nil
		case "home":
			return "H", nil
		}
	}
	switch r.Op {
	case "down", "move", "up":
		if len(p) == 2 && p[0] >= 0 && p[1] >= 0 && p[0] <= 1000000 && p[1] <= 1000000 {
			code := "M"
			if r.Op == "down" {
				code = "D"
			} else if r.Op == "up" {
				code = "U"
			}
			return fmt.Sprintf("%s %d %d", code, p[0], p[1]), nil
		}
	case "key":
		if validKey(p) {
			return fmt.Sprintf("K %d %d", p[0], p[1]), nil
		}
	}
	return "", errors.New("无效的 iOS 输入")
}
func (c *controller) ios(t tools, r action) error {
	line, err := iosLine(r)
	if err != nil {
		return err
	}
	if (r.Op == "move" || r.Op == "up") && !c.down {
		return errors.New("触控已结束，请重新操作")
	}
	if r.Op == "release" && !c.down {
		return nil
	}
	if c.worker == nil {
		if err := c.start(t); err != nil {
			return err
		}
		if r.Op == "connect" {
			return nil
		}
	}
	if !c.worker.exchange(line, 2*time.Second) {
		c.stop()
		return errors.New("iOS 输入连接中断，未重放操作，请重试连接")
	}
	switch r.Op {
	case "down":
		c.down = true
	case "release", "up", "home":
		c.down = false
	}
	return nil
}

// Translate USB usages to a fixed alphabet, never forward user strings to a shell.
// adb shell joins arguments on the device: quote punctuation including apostrophes.
func androidKeys(p []int) ([]string, error) {
	const lower = "abcdefghijklmnopqrstuvwxyz1234567890"
	const upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()"
	const symbols = " -=[]\\ ;'`,./"
	const shifted = " _+{}| :\"~<>?"
	var b strings.Builder
	if len(p) == 0 || len(p) > 64 || len(p)%2 != 0 {
		return nil, errors.New("无效按键序列")
	}
	for i := 0; i < len(p); i += 2 {
		pair := p[i : i+2]
		if !validKey(pair) || pair[1] == 227 {
			return nil, errors.New("不支持该按键")
		}
		code, shift := pair[0], pair[1] == 225
		if key := map[int]string{40: "ENTER", 42: "DEL", 43: "TAB", 76: "FORWARD_DEL", 79: "DPAD_RIGHT", 80: "DPAD_LEFT", 81: "DPAD_DOWN", 82: "DPAD_UP"}[code]; key != "" {
			if len(p) != 2 {
				return nil, errors.New("特殊按键不可组合")
			}
			return []string{"keyevent", "KEYCODE_" + key}, nil
		}
		var ch byte
		switch {
		case code <= 39:
			if shift {
				ch = upper[code-4]
			} else {
				ch = lower[code-4]
			}
		case code >= 44 && code <= 56:
			if shift {
				ch = shifted[code-44]
			} else {
				ch = symbols[code-44]
			}
		default:
			return nil, errors.New("不支持该按键")
		}
		if ch == ' ' {
			b.WriteString("%s")
		} else if ch == '\'' {
			b.WriteString("'\\''")
		} else {
			b.WriteByte(ch)
		}
	}
	return []string{"text", "'" + b.String() + "'"}, nil
}

// The original transport owns the entire gesture, even if the next preview
// has fallen back to ADB. Never replay a touch over a different transport.
func (c *controller) releaseAndroid() error {
	if c.lift != nil {
		c.lift.Stop()
		c.lift = nil
	}
	e := c.finger
	c.finger = nil
	if e != nil {
		return e.touch(c.x, c.y, 0)
	}
	return nil
}
func (c *controller) androidTouch(f *feed, r action) error {
	if r.Op == "release" && len(r.Points) == 0 {
		return c.releaseAndroid()
	}
	if f == nil || len(r.Points) != 2 {
		return errRPC
	}
	e := f.channel.Load()
	x, y := r.Points[0], r.Points[1]
	if e == nil || e.failed.Load() || x < 0 || y < 0 || x >= e.width || y >= e.height || (r.Op != "down" && e != c.finger) {
		c.releaseAndroid()
		return errRPC
	}
	if r.Op == "down" {
		if err := c.releaseAndroid(); err != nil || !e.current() {
			return errRPC
		}
		c.finger = e
	}
	c.x, c.y = x, y
	if r.Op == "up" {
		return c.releaseAndroid()
	}
	if err := e.touch(x, y, 512); err != nil {
		c.releaseAndroid()
		return err
	}
	c.watchLift(func() { c.releaseAndroid() })
	return nil
}
func (c *controller) releaseIdle() {
	if c.down || c.finger != nil {
		return
	}
	if c.lift != nil {
		c.lift.Stop()
		c.lift = nil
	}
	if c.releaseWrite != nil {
		c.releaseWrite()
		c.releaseWrite = nil
	}
}
func (c *controller) watchLift(lift func()) {
	if c.lift != nil {
		c.lift.Stop()
	}
	// A closed or stalled WebView must not leave a finger on the panel.
	var timer *time.Timer
	timer = time.AfterFunc(4*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.lift == timer {
			lift()
			c.releaseIdle()
		}
	})
	c.lift = timer
}

func (a *deck) controllerLocked(d device) *controller {
	c := a.controls[d.ID]
	if c == nil {
		c = &controller{serial: d.Serial, transport: d.Transport}
		a.controls[d.ID] = c
	}
	return c
}
