package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type frameProcess struct {
	cmd  *exec.Cmd
	req  io.WriteCloser
	data io.ReadCloser
}
type feed struct {
	latest                       sample
	running                      *captureFlight
	stats                        *captureStats
	stopping                     bool
	webFocusUntil, desktopUntil  time.Time // protected by feed.mu
	lastUse                      time.Time // guarded by deck.mu
	mu                           sync.Mutex
	serial, transport            string
	channel                      atomic.Pointer[emulator]
	edge                         int
	closed, fallbackPNG, adbOnly bool
	lastIOS, lastCompat          []byte
	retry                        time.Time
	fast                         *frameProcess
}

func (f *feed) stopFast() {
	if f.fast != nil {
		p := f.fast
		f.fast = nil
		p.req.Close()
		if p.cmd == nil {
			p.data.Close()
			return
		}
		timer := time.AfterFunc(time.Second, func() { p.cmd.Process.Kill() })
		p.cmd.Wait()
		timer.Stop()
	}
}
func (f *feed) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopping = true
	if job := f.running; job != nil {
		job.cancel()
		f.mu.Unlock()
		<-job.done
		f.mu.Lock()
	}
	if f.closed {
		return
	}
	f.closed = true
	f.latest = sample{}
	f.lastIOS, f.lastCompat = nil, nil
	f.disconnect()
	f.stopFast()
}
func (f *feed) fastFrame(ctx context.Context, t tools, force bool, edge int) (data []byte, err error) {
	if f.fast == nil {
		proc := exec.Command(t.helper, t.developer, f.serial)
		w, e := proc.StdinPipe()
		if e != nil {
			return nil, e
		}
		r, e := proc.StdoutPipe()
		if e != nil {
			w.Close()
			return nil, e
		}
		if e = proc.Start(); e != nil {
			w.Close()
			r.Close()
			return nil, e
		}
		f.fast = &frameProcess{proc, w, r}
		force = true
	}
	p := f.fast
	// Preserve a warm helper across a short tab switch. A stuck orphan
	// must release both pipes promptly. Join the cancellation callback before
	// reusing the helper, including the race with a complete packet.
	returned, stopped := make(chan struct{}), make(chan struct{})
	aborted := false
	abort := context.AfterFunc(ctx, func() {
		defer close(stopped)
		select {
		case <-returned:
		case <-time.After(120 * time.Millisecond):
			aborted = true
			p.req.Close()
			p.data.Close()
			if p.cmd != nil {
				p.cmd.Process.Kill()
			}
		}
	})
	defer func() {
		close(returned)
		if !abort() {
			<-stopped
		}
		if aborted {
			data, err = nil, ctx.Err()
		}
	}()
	timer := time.AfterFunc(4*time.Second, func() {
		if p.cmd != nil {
			p.cmd.Process.Kill()
		} else {
			p.req.Close()
			p.data.Close()
		}
	})
	defer timer.Stop()
	request := byte(edge/16) << 1
	if force {
		request |= 1
	}
	if _, e := p.req.Write([]byte{request}); e != nil {
		return nil, e
	}
	var n uint32
	if e := binary.Read(p.data, binary.LittleEndian, &n); e != nil {
		return nil, e
	}
	if n > 40<<20 {
		return nil, errors.New("预览帧过大")
	}
	b := make([]byte, n)
	_, err = io.ReadFull(p.data, b)
	return b, err
}
func (d device) adbArgs(args ...string) []string {
	target := []string{"-s", d.Serial}
	if d.Transport != "" {
		target = []string{"-t", d.Transport}
	}
	return append(target, args...)
}
func (f *feed) disconnect() {
	if e := f.channel.Swap(nil); e != nil {
		e.unmap()
		e.client.CloseIdleConnections()
	}
}
func (f *feed) readSource(ctx context.Context, t tools, d device, force bool, edge int, header http.Header) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, errors.New("预览已结束")
	}
	force = force || edge != f.edge
	f.edge = edge
	if d.OS == "iOS" {
		if time.Now().After(f.retry) {
			b, e := f.fastFrame(ctx, t, force, edge)
			if e == nil {
				f.lastCompat = nil
				header.Set("X-Preview", "surface")
				// A periodic IOSurface seed check can encode a still frame.
				// Suppress identical JPEGs without losing the last reference on 204.
				if len(b) > 0 {
					if !force && bytes.Equal(f.lastIOS, b) {
						return nil, nil
					}
					f.lastIOS = b
				}
				return b, nil
			}
			f.stopFast()
			f.lastIOS = nil
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			f.retry = time.Now().Add(30 * time.Second)
		}
		header.Set("X-Preview", "simctl")
		// Some Xcode builds interpret '-' literally, despite simctl help.
		dir, e := os.MkdirTemp("", "SimDeck-preview-*")
		if e != nil {
			return nil, e
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "frame.jpg")
		_, e = output(ctx, t.Sim, "io", d.Serial, "screenshot", "--type=jpeg", "--mask=black", path)
		if e != nil {
			return nil, e
		}
		b, err := os.ReadFile(path)
		return f.compatFrame(b, err, force)
	}
	if !f.adbOnly && time.Now().After(f.retry) {
		e := f.channel.Load()
		fresh := e == nil
		if fresh {
			e = discover(ctx, d)
		}
		if e != nil {
			b, err := e.screenshot(ctx, edge, force || fresh)
			if err == nil {
				if fresh {
					f.channel.Store(e)
				}
				f.lastCompat = nil
				header.Set("X-Preview", "emulator")
				header.Set("X-Panel", strconv.Itoa(e.width)+"x"+strconv.Itoa(e.height))
				return b, nil
			}
			// A display-only endpoint may reject touch. Keep ADB for this
			// connection instead of interrupting gestures on every rediscovery.
			f.adbOnly = e.failed.Load()
			if fresh {
				e.unmap()
				e.client.CloseIdleConnections()
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f.disconnect()
		f.retry = time.Now().Add(15 * time.Second)
	}
	header.Set("X-Preview", "adb")
	if !f.fallbackPNG {
		b, e := output(ctx, t.ADB, d.adbArgs("exec-out", "screencap", "-j")...)
		if e == nil && isImage(b) {
			return f.compatFrame(b, nil, force)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f.fallbackPNG = true
	}
	b, err := output(ctx, t.ADB, d.adbArgs("exec-out", "screencap", "-p")...)
	return f.compatFrame(b, err, force)
}

// Compatibility captures are expensive full-size subprocess screenshots. Return
// 204 for unchanged bytes so idle scheduling works without decoding every poll.
// Bound retention for unusually large tablet PNGs. Never hide an invalid image.
func (f *feed) compatFrame(b []byte, err error, force bool) ([]byte, error) {
	if err != nil || !isImage(b) || cap(b) > 6<<20 {
		f.lastCompat = nil
		return b, err
	}
	if !force && bytes.Equal(b, f.lastCompat) {
		return nil, nil
	}
	f.lastCompat = b
	return b, nil
}
func isImage(b []byte) bool {
	return len(b) > 32 && (bytes.HasPrefix(b, []byte{255, 216, 255}) || bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")))
}
func (a *deck) frame(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id := query.Get("id")
	edge, _ := strconv.Atoi(query.Get("edge"))
	if edge < 192 || edge > 1152 {
		edge = 960
	}
	a.mu.Lock()
	d := a.devices[id]
	if !a.validLocked(nil, target{id, query.Get("session")}) {
		a.mu.Unlock()
		http.Error(w, "设备尚未就绪", 409)
		return
	}
	if edge == 192 {
		if !a.claimWallLocked(time.Now()) {
			a.mu.Unlock()
			w.Header().Set("X-Skipped", "1")
			w.WriteHeader(204)
			return
		}
		defer a.releaseWall()
	}
	f := a.sourceLocked(d)
	t := a.tools
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()
	s, e := f.sample(ctx, t, d, edge/16*16, false)
	if e != nil {
		http.Error(w, short(e.Error()), 503)
		return
	}
	a.mu.Lock()
	current := a.validLocked(nil, target{id, d.Session}) && a.feeds[id] == f
	a.mu.Unlock()
	if !current {
		http.Error(w, stale.Error(), 409)
		return
	}
	w.Header().Set("X-Preview", s.mode)
	if s.panel != "" {
		w.Header().Set("X-Panel", s.panel)
	}
	w.Header().Set("X-Frame-Tag", s.tag)
	if query.Get("force") != "1" && query.Get("after") == s.tag {
		w.WriteHeader(204)
		return
	}
	b := s.data
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}

// A hidden tile stops requesting frames. Drop its worker, JPEG and RGBA buffers,
// but keep the simulator, input session and all recordings independent.
func (a *deck) reapIdleLocked(now time.Time) {
	for id, f := range a.feeds {
		if !f.lastUse.IsZero() && now.Sub(f.lastUse) > 20*time.Second {
			delete(a.feeds, id)
			go f.close()
		}
	}
}
