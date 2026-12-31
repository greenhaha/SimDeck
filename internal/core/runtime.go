// Package core owns one device engine, local listener and capture pipeline.
// It does not import a native window, a CLI or a browser automation runtime.
package core

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"simdeck/internal/config"
)

type runtimeServer struct {
	host, token string
	deck        *deck
	server      *http.Server
	studio      *studioSession
	lock        *os.File
	cancel      context.CancelFunc
	stopped     chan struct{}
	served      chan error
}

// RunDesktop keeps the native event loop on the calling thread.
func RunDesktop(show func(string), pick func(string, string) (string, error)) error {
	r, err := start(0, false, pick)
	if err != nil {
		return err
	}
	defer r.close()
	show("http://" + r.host + "/#" + r.token)
	return nil
}

// RunStudio is independent of the desktop lifetime. A closed browser does
// not end recordings, jobs, or authorized clients.
func RunStudio(ctx context.Context, port int, renew <-chan struct{}, launch func(link string)) error {
	r, err := start(port, true, nil)
	if err != nil {
		return err
	}
	defer r.close()
	open := func() {
		if ctx.Err() == nil {
			launch("http://" + r.host + "/studio/#" + r.studio.issue())
		}
	}
	open()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-r.served:
			return err
		case _, ok := <-renew:
			if !ok {
				renew = nil
				continue
			}
			open()
		}
	}
}

func start(port int, browser bool, pick func(string, string) (string, error)) (*runtimeServer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	folder := "Movies"
	if runtime.GOOS == "windows" {
		folder = "Videos"
	}
	profile := "SimDeck"
	if browser {
		profile = "SimDeck Studio"
	}
	cfg = filepath.Join(cfg, profile)
	dir := filepath.Join(home, folder, profile)
	if o := os.Getenv("SIMDECK_CAPTURES"); filepath.IsAbs(o) {
		dir = o
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, fmt.Errorf(config.CLIText("本机端口不可用，请更换端口或使用随机端口：%w", "Local port unavailable. Choose another port or use a random port: %w"), err)
	}
	r := &runtimeServer{host: ln.Addr().String(), served: make(chan error, 1), stopped: make(chan struct{})}
	if browser {
		if err = os.MkdirAll(cfg, 0700); err != nil {
			ln.Close()
			return nil, err
		}
		f, e := os.OpenFile(filepath.Join(cfg, "studio.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			ln.Close()
			return nil, e
		}
		if e = tryFileLock(f); e != nil {
			f.Close()
			ln.Close()
			return nil, fmt.Errorf(config.CLIText("无法独占 Studio 配置目录。如果 Studio 已运行，请在原终端按回车重新打开：%w", "Cannot lock the Studio configuration directory. If Studio is running, press Enter in its terminal to reopen: %w"), e)
		}
		r.lock = f
		r.studio = &studioSession{file: filepath.Join(cfg, "preferences.json")}
	} else {
		r.token = nonce(24)
	}
	t := paths()
	t.poolRoot = filepath.Join(cfg, "LabAVD")
	a := newDeck(t, dir)
	a.writers.root = filepath.Join(filepath.Dir(cfg), "SimDeck Shared", "writers-v1")
	r.deck = a
	a.storage.pick = pick
	a.journal.file = filepath.Join(cfg, "recovery-v1.sqlite")
	if err := a.journal.open(false); err != nil {
		a.notices = append(a.notices, err.Error())
	} else if v, e := a.journal.list(); e == nil {
		interrupted := 0
		for _, r := range v.Jobs {
			if r.State == "interrupted" {
				interrupted++
			}
		}
		if interrupted > 0 || len(v.Hints) > 0 {
			a.notices = append(a.notices, "发现中断任务或待核对的池实例，请到「测试与 Agent → 报告」查看。未自动执行任何操作")
		}
	}
	if e := a.storage.load(filepath.Join(cfg, "locations.json")); e != nil {
		a.notices = append(a.notices, e.Error())
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() { defer close(r.stopped); a.watch(ctx) }()
	r.server = localServer(a.routes(r.host, r.token, r.studio))
	go func() { r.served <- r.server.Serve(ln) }()
	return r, nil
}

func (r *runtimeServer) close() {
	r.cancel()
	// Let short requests (in particular atomic preference writes) drain before
	// releasing the profile. Bound the wait for clients holding a response.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.server.Shutdown(ctx); err != nil {
		r.server.Close()
	}
	<-r.stopped
	r.deck.shutdown()
	if r.lock != nil {
		r.lock.Close()
	}
}

func localServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadTimeout: 12 * time.Second, WriteTimeout: 180 * time.Second, ReadHeaderTimeout: 4 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
}
