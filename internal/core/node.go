package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"simdeck/internal/config"
)

// A node is not a Studio session. No admin cookie, profile, journal or input
// token is created. Each reader has separate cursors, frame cache and revision.
type NodeOptions struct {
	Port, Minutes int
	List, Group   bool
	Devices       []string
}

func (o NodeOptions) validate() error {
	if o.Port < 0 || o.Port > 65535 || (o.Minutes != 1 && o.Minutes != 5 && o.Minutes != 15) {
		return errors.New(config.CLIText("请使用端口 0–65535，有效期 1、5 或 15 分钟", "Use port 0–65535 and a duration of 1, 5 or 15 minutes"))
	}
	if o.List {
		if len(o.Devices) > 0 || o.Group || o.Port != 0 {
			return errors.New(config.CLIText("--list 仅列出可用设备，不能同时启动节点", "--list only lists available devices. Do not combine it with node options."))
		}
		return nil
	}
	if len(o.Devices) < 1 || len(o.Devices) > 32 {
		return errors.New(config.CLIText("必须用 --device 明确选择 1–32 台设备。先运行 simdeck node --list", "Select 1–32 devices with --device. Run simdeck node --list first."))
	}
	ids := map[string]bool{}
	for _, id := range o.Devices {
		if id == "" || id == "*" || id == "all" || ids[id] || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\t") {
			return errors.New(config.CLIText("--device 只接受不重复的完整设备 ID", "--device requires unique, full device IDs"))
		}
		ids[id] = true
	}
	return nil
}

func (a *deck) clientLocked(g *grant) bool {
	return g != nil && (g == a.lab.grant || a.lab.readers[g.token] == g || a.lab.tasks[g.token] == g)
}

func (a *deck) nodeReaders(o NodeOptions) ([]*grant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	expires := time.Now().Add(time.Duration(o.Minutes) * time.Minute)
	var readers []*grant
	for _, id := range o.Devices {
		d := a.devices[id]
		if !a.validLocked(nil, target{id, d.Session}) || !d.automationReady() {
			return nil, errors.New(config.CLIText("目标设备未就绪或实例已变化，未创建任何授权。请重新运行 simdeck node --list", "Device not ready or instance changed. No access granted. Run simdeck node --list again."))
		}
		if !o.Group || len(readers) == 0 {
			readers = append(readers, &grant{token: nonce(32), permissions: permissions{screen: true}, expires: expires, targets: map[string]string{}, observations: map[string]observation{}, webObservations: map[string]observation{}})
		}
		readers[len(readers)-1].targets[id] = d.Session
	}
	a.lab.readers = make(map[string]*grant, len(readers))
	for _, g := range readers {
		a.lab.readers[g.token] = g
	}
	return readers, nil
}

// Deny by default, including future Studio endpoints. The normal route layer
// still enforces the exact loopback Host/Origin, headers and bearer checks.
func (a *deck) nodeHandler(host string) http.Handler {
	next := a.routes(host, "", nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/watch.html", "/watch.js", "/watch.css", "/watch-scheduler.js", "/icons.js", "/en.js", "/i18n.js", "/favicon.ico",
			"/web/sessions", "/web/frame", "/web/check", "/mcp":
			next.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func RunNode(ctx context.Context, o NodeOptions, out io.Writer) error {
	if err := o.validate(); err != nil {
		return err
	}
	a := newDeck(paths(), "")
	defer a.shutdown()
	a.scan()
	return a.serveNode(ctx, o, out)
}

func (a *deck) serveNode(ctx context.Context, o NodeOptions, out io.Writer) error {
	if o.List {
		var ids []string
		for _, d := range a.devices {
			if a.validLocked(nil, target{d.ID, d.Session}) && d.automationReady() {
				ids = append(ids, d.ID)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			fmt.Fprintln(out, id)
		}
		if len(ids) == 0 {
			fmt.Fprintln(out, config.CLIText("暂无已就绪的模拟器。请先在 Simulator 或 Android Emulator 启动设备，再运行 simdeck node --list。", "No devices ready. Start a simulator or emulator and rerun simdeck node --list."))
		}
		return nil
	}
	readers, err := a.nodeReaders(o)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", o.Port))
	if err != nil {
		return fmt.Errorf(config.CLIText("无法打开本机节点端口：%w", "Cannot open the local Node port: %w"), err)
	}
	defer ln.Close()
	host := ln.Addr().String()
	// Print only at explicit CLI startup. Never embed secrets in URLs or logs.
	fmt.Fprintf(out, config.CLIText("SimDeck Node · 仅限只读画面 · %d 分钟后自动停止 · Ctrl+C 撤销全部\nhttp://%s/watch.html\nMCP http://%s/mcp\n请勿记录或转发终端内容。仅向获准的访客提供对应密钥：\n", "SimDeck Node · Read-only screens · Expires in %d min · Ctrl+C revokes all keys\nhttp://%s/watch.html\nMCP http://%s/mcp\nDo not log or forward this output. Give each approved viewer only their key:\n"), o.Minutes, host, host)
	for i, g := range readers {
		label := o.Devices[i]
		if o.Group {
			label = strings.Join(o.Devices, ", ")
		}
		if _, err = fmt.Fprintf(out, "%s\t%s\n", label, g.token); err != nil {
			return err
		}
	}
	server := localServer(a.nodeHandler(host))
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	expires := time.NewTimer(time.Until(readers[0].expires))
	defer expires.Stop()
	// Do not block expiry on an SDK scan. The initial scan already completed.
	watchCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() { defer close(stopped); a.monitor(watchCtx) }()
	defer func() {
		a.mu.Lock()
		a.lab.readers = nil
		a.mu.Unlock()
		cancel()
		server.Close()
		<-stopped
	}()
	select {
	case <-ctx.Done():
		return nil
	case <-expires.C:
		return nil
	case err := <-done:
		return err
	}
}
