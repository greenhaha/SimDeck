package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"simdeck/ui"
)

const Version = "3.5.0-preview.1"

func readJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	buf, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	return err == nil && json.Unmarshal(buf, v) == nil
}

type action struct {
	Session   string   `json:"session,omitempty"`
	IDs       []string `json:"ids,omitempty"`
	Op        string   `json:"op"`
	ID        string   `json:"id"`
	Points    []int    `json:"points"`
	Serial    string   `json:"serial"`
	Transport string   `json:"transport"`
	Headless  bool     `json:"headless"`
	HostGPU   bool     `json:"hostGPU"`
}

func (a *deck) act(req action) (string, error) {
	switch req.Op {
	case "start":
		return "", a.enqueue(req)
	case "cancelStart":
		return "", a.unqueue(req.ID)
	case "down", "move", "up", "release", "connect", "key", "home", "back", "tap", "swipe":
		return "", a.control(req)
	}
	if req.Op == "refresh" {
		a.requestScan()
		return "", nil
	}
	a.mu.Lock()
	d, ok := a.devices[req.ID]
	if req.Op == "finish" && a.recordings[req.ID] != nil {
		d = a.recordings[req.ID].device
		ok = true
	}
	if !ok || a.closing {
		a.mu.Unlock()
		return "", errors.New("找不到设备，请刷新列表")
	}
	if req.Session == "" || d.Session != req.Session || (req.Op != "finish" && d.retired()) {
		a.mu.Unlock()
		return "", stale
	}
	if a.locks[d.ID] || a.ticket(d.ID) != nil {
		a.mu.Unlock()
		return "", errors.New("设备正在执行其他操作")
	}
	a.locks[d.ID] = true
	a.jobs.Add(1)
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.locks, d.ID); a.mu.Unlock(); a.jobs.Done() }()
	if req.Op == "finish" {
		return "", a.finishRecord(d.ID)
	}
	if req.Op == "stop" {
		a.limit <- struct{}{}
		defer func() { <-a.limit }()
		return "", a.power(d, false, false, false)
	}
	if d.State != "on" {
		return "", errors.New("设备未运行")
	}
	switch req.Op {
	case "record":
		return "", a.beginRecord(d)
	case "shot":
		return a.shot(d)

	}
	return "", errors.New("不支持的操作")
}
func (a *deck) handler(host, token string) http.Handler {
	return a.routes(host, token, nil)
}

// A listener is either an embedded window or a Studio instance, never both.
func (a *deck) routes(host, token string, studio *studioSession) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(ui.Assets)))
	if studio != nil {
		mux.HandleFunc("POST /api/logout", studio.logout)
		mux.HandleFunc("POST /api/activity", studio.activity)
		mux.HandleFunc("GET /api/preferences", studio.preferences)
		mux.HandleFunc("POST /api/preferences", studio.preferences)
	}
	mux.HandleFunc("GET /api/list", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.snapshot())
	})
	mux.HandleFunc("GET /api/frame", a.frame)
	mux.HandleFunc("GET /api/burst", a.burst)
	mux.HandleFunc("GET /api/diagnostics", a.diagnostics)
	mux.HandleFunc("GET /api/evidence", a.evidence)
	mux.HandleFunc("POST /api/lab", a.labAPI)
	mux.HandleFunc("POST /api/open-web", func(w http.ResponseWriter, r *http.Request) {
		respond(w, true, openFolder("http://"+host+"/watch.html"))
	})
	mux.HandleFunc("POST /api/manage", a.manage)
	mux.HandleFunc("POST /api/storage", func(w http.ResponseWriter, r *http.Request) {
		var req storageRequest
		if !readJSON(w, r, 4096, &req) {
			http.Error(w, "无效请求", 400)
			return
		}
		v, err := a.configureStorage(req)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/action", func(w http.ResponseWriter, r *http.Request) {
		var req action
		if !readJSON(w, r, 16384, &req) {
			http.Error(w, "无效请求", 400)
			return
		}
		result, e := a.act(req)
		if e != nil {
			http.Error(w, short(e.Error()), 409)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"result": result})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		origin := r.Header.Get("Origin")
		if r.Host != host || origin != "" && origin != "http://"+host {
			http.Error(w, "Forbidden", 403)
			return
		}
		if studio != nil {
			switch r.URL.Path {
			case "/":
				http.Redirect(w, r, "/studio/", http.StatusFound)
				return
			case "/studio/":
				r.URL.Path = "/"
			case "/studio/session":
				studio.exchange(w, r)
				return
			}
		}
		switch r.URL.Path {
		case "/web/sessions", "/web/frame", "/web/check", "/web/arm", "/web/gesture":
			a.web(w, r)
			return
		case "/mcp":
			a.mcp(w, r)
			return
		case "/", "/studio.js", "/manager.js", "/app.js", "/lab.js", "/style.css", "/preview.js", "/input.js", "/icons.js", "/en.js", "/i18n.js", "/watch.html", "/watch.js", "/watch.css", "/watch-scheduler.js":
		default:
			key := r.Header.Get("X-SimDeck")
			if key == "" || (studio == nil && key != token) || (studio != nil && !studio.valid(key)) {
				http.Error(w, "Forbidden", 403)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
