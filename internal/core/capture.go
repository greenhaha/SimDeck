package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

func nonce(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func safeName(s string) string {
	var out []rune
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			out = append(out, r)
		} else if len(out) > 0 && out[len(out)-1] != '-' {
			out = append(out, '-')
		}
		if len(out) >= 48 {
			break
		}
	}
	return strings.Trim(string(out), "-")
}

// Directory checks and SDK probes can take seconds. Revalidate after those
// calls, not only when the UI request first arrives.
func (a *deck) captureCurrent(d device) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.validLocked(nil, target{d.ID, d.Session})
}

func (a *deck) shot(d device) (string, error) {
	target, e := a.destination(d, "png")
	if e != nil {
		return "", e
	}
	if !a.captureCurrent(d) {
		return "", stale
	}
	if d.OS == "iOS" {
		_, e = run(15, a.getTools().Sim, "io", d.Serial, "screenshot", "--type=png", "--mask=black", target)
	} else {
		var b []byte
		b, e = run(16, a.getTools().ADB, d.adbArgs("exec-out", "screencap", "-p")...)
		if e == nil {
			if !isImage(b) || !bytes.Contains(b[len(b)-16:], []byte("IEND")) {
				return "", errors.New("Android 截屏不完整")
			}
			if !a.captureCurrent(d) {
				return "", stale
			}
			e = os.WriteFile(target, b, 0600)
		}
	}
	if e != nil {
		return "", e
	}
	if info, err := os.Stat(target); err != nil || info.Size() < 100 {
		return "", errors.New("没有生成有效截图")
	}
	if !a.captureCurrent(d) {
		return "", errors.New("设备已切换，请检查截屏目录并核对图片")
	}
	return target, nil
}

// A recorder can run for hours. Keep draining both pipes, even when the
// diagnostic prefix is full; an early close can terminate the recorder.
type recorderLog struct{ buf bytes.Buffer }

func (l *recorderLog) Write(p []byte) (int, error) {
	n := min(len(p), (64<<10)-l.buf.Len())
	l.buf.Write(p[:n])
	return len(p), nil
}
func (l *recorderLog) String() string { return l.buf.String() }

type recording struct {
	ended          time.Time
	start          time.Time
	cmd            *exec.Cmd
	device         device
	target, remote string
	pid            int
	log            recorderLog
	done           chan struct{}
	exit           error
	stopping       bool
}

func (a *deck) beginRecord(d device) error {
	a.mu.Lock()
	if a.recordings[d.ID] != nil {
		a.mu.Unlock()
		return errors.New("当前设备已经在录屏")
	}
	a.mu.Unlock()
	release, err := a.writers.claim(d)
	if err != nil {
		return err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	ext := "mp4"
	if d.OS == "iOS" {
		ext = "mov"
	}
	target, e := a.destination(d, ext)
	if e != nil {
		return e
	}
	rec := &recording{target: target, device: d, done: make(chan struct{})}
	var reader *bufio.Reader
	if d.OS == "iOS" {
		if !a.captureCurrent(d) {
			return stale
		}
		rec.cmd = exec.Command(a.getTools().Sim, "io", d.Serial, "recordVideo", "--codec=h264", "--mask=black", target)
	} else {
		rec.remote = "/data/local/tmp/simdeck-" + nonce(10) + ".mp4"
		// No user text in the remote command. An exec replaces the shell so we
		// can stop this specific recorder without touching other ADB sessions.
		limit := "180"
		help, _ := run(4, a.getTools().ADB, d.adbArgs("shell", "screenrecord", "--help")...)
		if bytes.Contains(help, []byte("remove the time limit")) {
			limit = "0"
		}
		script := "echo $$; exec screenrecord --time-limit " + limit + " " + rec.remote
		rec.cmd = exec.Command(a.getTools().ADB, d.adbArgs("shell", script)...)
		if !a.captureCurrent(d) {
			return stale
		}
		pipe, err := rec.cmd.StdoutPipe()
		if err != nil {
			return err
		}
		reader = bufio.NewReader(pipe)
	}
	rec.cmd.Stderr = &rec.log
	configure(rec.cmd)
	if e = rec.cmd.Start(); e != nil {
		return e
	}
	if reader != nil {
		deadline := time.AfterFunc(7*time.Second, func() { rec.cmd.Process.Kill() })
		first, readErr := reader.ReadSlice('\n')
		deadline.Stop()
		rec.pid, e = strconv.Atoi(strings.TrimSpace(string(first)))
		if e != nil || readErr != nil || rec.pid < 2 {
			rec.cmd.Process.Kill()
			rec.cmd.Wait()
			return errors.New("无法启动 Android 录屏：" + short(rec.log.String()))
		}
	}
	rec.start = time.Now()
	a.mu.Lock()
	a.recordings[d.ID] = rec
	a.mu.Unlock()
	handedOff = true
	go func() {
		defer release()
		var stdout recorderLog
		if reader != nil {
			io.Copy(&stdout, reader)
		}
		waitErr := rec.cmd.Wait()
		rec.log.Write(stdout.buf.Bytes())
		a.mu.Lock()
		rec.stopping = true
		elapsed := rec.ended.Sub(rec.start)
		if rec.ended.IsZero() {
			elapsed = time.Since(rec.start)
		}
		a.mu.Unlock()
		if rec.remote != "" {
			_, rec.exit = run(100, a.getTools().ADB, d.adbArgs("pull", rec.remote, rec.target)...)
		}
		st, statErr := os.Stat(rec.target)
		if statErr != nil || st.Size() < 300 || waitErr != nil && rec.remote == "" {
			rec.exit = errors.New("录屏未正常完成。" + short(rec.log.String()))
		}
		if rec.exit == nil && rec.remote != "" {
			if rec.exit = completeDuration(rec.target, elapsed); rec.exit == nil {
				run(6, a.getTools().ADB, d.adbArgs("shell", "rm", "-f", rec.remote)...)
			}
		}
		a.mu.Lock()
		delete(a.recordings, d.ID)
		if rec.exit != nil {
			msg := d.Name + "：" + rec.exit.Error()
			if rec.remote != "" {
				msg += " 设备临时路径：" + rec.remote
			}
			a.notices = append(a.notices, msg)
		} else {
			a.notices = append(a.notices, "录屏已保存："+target)
		}
		close(rec.done)
		a.mu.Unlock()
	}()
	return nil
}
func (a *deck) finishRecord(id string) error {
	a.mu.Lock()
	rec := a.recordings[id]
	if rec == nil {
		a.mu.Unlock()
		return nil
	}
	stop := !rec.stopping
	rec.stopping = true
	a.mu.Unlock()
	if stop {
		if delay := 1200*time.Millisecond - time.Since(rec.start); delay > 0 {
			time.Sleep(delay)
		}
		select {
		case <-rec.done:
			return rec.exit
		default:
		}
		a.mu.Lock()
		rec.ended = time.Now()
		a.mu.Unlock()
		var e error
		if rec.remote == "" {
			e = rec.cmd.Process.Signal(os.Interrupt)
		} else {
			pid := strconv.Itoa(rec.pid)
			args := rec.device.adbArgs("shell", "cat", "/proc/"+pid+"/cmdline")
			cmdline, _ := run(4, a.getTools().ADB, args...)
			if bytes.Contains(cmdline, []byte(rec.remote)) {
				_, e = run(6, a.getTools().ADB, rec.device.adbArgs("shell", "kill", "-2", pid)...)
			} else {
				e = errors.New("无法确认录屏进程，请检查设备连接")
			}
		}
		if e != nil {
			select {
			case <-rec.done:
				return rec.exit
			case <-time.After(900 * time.Millisecond):
			}
			a.mu.Lock()
			rec.stopping = false
			a.mu.Unlock()
			return e
		}
	}
	select {
	case <-rec.done:
		return rec.exit
	case <-time.After(115 * time.Second):
		return errors.New("文件仍在写入，请稍后检查保存目录")
	}
}
func (a *deck) shutdown() {
	a.mu.Lock()
	a.closing = true
	a.stopTasksLocked(false, "退出")
	a.lab.grant.clear()
	a.lab.replay.clear()
	if a.boot.cancel != nil {
		a.boot.cancel()
	}
	a.mu.Unlock()
	a.jobs.Wait()
	a.scanMu.Lock()
	if a.adb != nil && a.adb.conn != nil {
		a.adb.conn.Close()
	}
	a.scanMu.Unlock()
	a.journal.close()
	a.mu.Lock()
	for id := range a.changes {
		a.clearTransitionLocked(id)
	}
	var ids []string
	for id := range a.recordings {
		ids = append(ids, id)
	}
	var wg sync.WaitGroup
	for _, f := range a.feeds {
		wg.Add(1)
		go func() { defer wg.Done(); f.close() }()
	}
	for _, c := range a.controls {
		wg.Add(1)
		go func() { defer wg.Done(); c.close() }()
	}
	a.mu.Unlock()
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); a.finishRecord(id) }()
	}
	wg.Wait()
}
func (a *deck) androidInput(d device, r action) error {
	if d.OS != "Android" || !serialRE.MatchString(d.Serial) {
		return errors.New("Android 设备连接无效")
	}
	var args []string
	switch r.Op {
	case "key":
		var err error
		args, err = androidKeys(r.Points)
		if err != nil {
			return err
		}
	case "back", "home":
		if len(r.Points) != 0 {
			return errors.New("无效的导航操作")
		}
		key := "KEYCODE_HOME"
		if r.Op == "back" {
			key = "KEYCODE_BACK"
		}
		args = []string{"keyevent", key}
	case "tap", "swipe":
		n := 2
		if r.Op == "swipe" {
			n = 5
		}
		if len(r.Points) != n || n == 5 && (r.Points[4] < 1 || r.Points[4] > 3000) {
			return errors.New("坐标不完整")
		}
		args = []string{r.Op}
		for _, v := range r.Points {
			if v < 0 || v > 32768 {
				return errors.New("无效坐标")
			}
			args = append(args, strconv.Itoa(v))
		}
	default:
		return errors.New("未知操作")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	prefix := []string{"shell", "input"}
	if d.tracked {
		if d.retired() || !transportID.MatchString(d.Transport) || !bootUUID.MatchString(d.guest) {
			return stale
		}
		// Bind the identity check and input to the very same device shell.
		prefix = []string{"shell", `[ "$(cat /proc/sys/kernel/random/boot_id)" = "` + d.guest + `" ] || exit 74; input`}
	}
	_, err := output(ctx, a.getTools().ADB, d.adbArgs(append(prefix, args...)...)...)
	return err
}
