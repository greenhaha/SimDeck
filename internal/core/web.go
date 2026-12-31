package core

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// All browser windows share these slots, separate from the desktop's own wall.
// A missed slot is never queued. Mouse/touch and checks use the existing lanes.
type webLimits struct {
	focus, wall wallBudget
	checking    bool
}

func (l *webLimits) claim(now time.Time, focus, pressure, android bool) *wallBudget {
	b, n, period := &l.wall, 2, 125*time.Millisecond
	if focus {
		b, n, period = &l.focus, 1, time.Second/30
		// Android boot identity checks are external I/O. Don't run them at display Hz.
		if android {
			period = 125 * time.Millisecond
		}
	}
	if pressure {
		n = 1
		period *= 2
	}
	if b.inflight >= n || b.next.After(now) {
		return nil
	}
	b.inflight++
	b.next = now.Add(period)
	return b
}

// A second window following the same focus can reuse the already authorized
// bytes until the next capture slot. One bounded reference per grant, never
// shared across revisions. Slow clients cannot create an unbounded fan-out.
type webBroadcast struct {
	source  *feed
	target  target
	frame   sample
	until   time.Time
	readers int
}

func (b *webBroadcast) follow(q webRequest, now time.Time) (sample, bool) {
	if !q.Focus || q.target != b.target || b.readers >= 2 || !now.Before(b.until) || b.frame.tag == q.After {
		return sample{}, false
	}
	b.readers++
	return b.frame, true
}

type webRequest struct {
	target
	Focus   bool     `json:"focus"`
	After   string   `json:"after"`
	Cursor  string   `json:"cursor"`
	Points  []int    `json:"points"`
	Targets []target `json:"targets"`
	Text    string   `json:"text"`
}

func (a *deck) web(w http.ResponseWriter, r *http.Request) {
	g := a.bearer(r)
	if g == nil || g.agent != nil {
		w.WriteHeader(401)
		return
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	var q webRequest
	if !readJSON(w, r, 16384, &q) {
		w.WriteHeader(400)
		return
	}
	a.mu.Lock()
	rev, pressure := g.revision, a.conserve
	a.mu.Unlock()
	switch r.URL.Path {
	case "/web/sessions":
		_, list := a.sessions(g)
		sort.Slice(list, func(i, j int) bool { return list[i]["id"].(string) < list[j]["id"].(string) })
		if a.webCurrent(w, g, rev, nil, nil) {
			respond(w, object{"devices": list, "conserve": pressure, "expires": g.expires.UnixMilli(), "swipe": g.webSwipe}, nil)
		}
	case "/web/check":
		a.webCheck(w, r, g, q, rev)
	default:
		if !g.screen || (r.URL.Path != "/web/frame" && !g.write) {
			w.WriteHeader(403)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if r.URL.Path == "/web/frame" {
			a.webFrame(w, ctx, g, q, rev)
			return
		}
		a.webInput(w, ctx, g, q, rev, r.URL.Path == "/web/arm")
	}
}

// Recheck at the response boundary. A stale request must never follow a new
// grant, a new guest with the same serial, or an evicted capture source.
func (a *deck) webCurrent(w http.ResponseWriter, g *grant, rev uint64, targets []target, f *feed) bool {
	a.mu.Lock()
	status := 0
	if a.closing || !a.clientLocked(g) || !time.Now().Before(g.expires) {
		status = 401
	} else if rev != g.revision {
		status = 409
	} else {
		for _, p := range targets {
			if !a.validLocked(g, p) || (f != nil && a.feeds[p.ID] != f) {
				status = 409
				break
			}
		}
	}
	a.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		return false
	}
	return true
}

func (a *deck) webCheck(w http.ResponseWriter, r *http.Request, g *grant, q webRequest, rev uint64) {
	if len(q.Targets) < 1 || len(q.Targets) > 32 || len(q.Text) > 512 {
		w.WriteHeader(400)
		return
	}
	if q.Text != "" && !g.tree || q.Text == "" && !g.screen {
		w.WriteHeader(403)
		return
	}
	seen := map[string]bool{}
	for _, p := range q.Targets {
		if seen[p.ID] {
			w.WriteHeader(400)
			return
		}
		seen[p.ID] = true
	}
	if !a.webCurrent(w, g, rev, q.Targets, nil) {
		return
	}
	a.mu.Lock()
	if a.webLimits.checking || a.closing {
		a.mu.Unlock()
		w.WriteHeader(429)
		return
	}
	a.webLimits.checking = true
	a.jobs.Add(1)
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.webLimits.checking = false; a.mu.Unlock(); a.jobs.Done() }()
	rows, e := a.matrix(r.Context(), g, q.Targets, q.Text)
	if !a.webCurrent(w, g, rev, q.Targets, nil) {
		return
	}
	if e != nil {
		w.WriteHeader(503)
		return
	}
	// Do not forward driver errors, file paths or node contents to a browser.
	for i := range rows {
		if !rows[i].OK {
			rows[i].Detail = "无法读取画面"
			if q.Text != "" {
				rows[i].Detail = "未匹配或控件不可读"
			}
		}
	}
	respond(w, rows, nil)
}

func webSkip(w http.ResponseWriter) {
	w.Header().Set("X-Skipped", "1")
	w.WriteHeader(204)
}

func webImage(w http.ResponseWriter, s sample) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Second))
	defer rc.SetWriteDeadline(time.Time{})
	w.Header().Set("X-Preview", s.mode)
	w.Header().Set("X-Frame-Tag", s.tag)
	w.Header().Set("Content-Type", http.DetectContentType(s.data))
	w.Header().Set("Content-Length", strconv.Itoa(len(s.data)))
	w.Write(s.data)
}

func (a *deck) webFrame(w http.ResponseWriter, ctx context.Context, g *grant, q webRequest, rev uint64) {
	a.mu.Lock()
	if !a.validLocked(g, q.target) {
		a.mu.Unlock()
		w.WriteHeader(409)
		return
	}
	d, t := a.devices[q.ID], a.tools
	now := time.Now()
	slot := a.webLimits.claim(now, q.Focus, a.conserve, d.tracked)
	if slot == nil {
		s, shared := g.webHead.follow(q, now)
		source := g.webHead.source
		a.mu.Unlock()
		if shared {
			if a.webCurrent(w, g, rev, []target{q.target}, source) {
				w.Header().Set("X-Shared", "1")
				webImage(w, s)
			}
			return
		}
		webSkip(w)
		return
	}
	a.jobs.Add(1)
	f := a.sourceLocked(d)
	a.mu.Unlock()
	defer func() { a.mu.Lock(); slot.inflight--; a.mu.Unlock(); a.jobs.Done() }()
	s, e := f.webSample(ctx, t, d, q.Focus)
	if e != nil || ctx.Err() != nil {
		w.WriteHeader(503)
		return
	}
	// Validate boot identity after capture, before releasing any image bytes.
	if s.tag != "" && s.tag != q.After && !t.sameGuest(ctx, d) {
		w.WriteHeader(409)
		return
	}
	if !a.webCurrent(w, g, rev, []target{q.target}, f) {
		return
	}
	if s.tag == "" {
		webSkip(w)
		return
	}
	if s.tag == q.After {
		w.Header().Set("X-Frame-Tag", s.tag)
		w.Header().Set("X-Preview", s.mode)
		w.WriteHeader(204)
		return
	}
	if q.Focus && cap(s.data) <= 1<<20 {
		a.mu.Lock()
		if a.validLocked(g, q.target) && g.revision == rev && a.feeds[q.ID] == f {
			g.webHead = webBroadcast{source: f, target: q.target, frame: s, until: slot.next}
		} else {
			a.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		a.mu.Unlock()
	}
	webImage(w, s)
}

func (a *deck) webInput(w http.ResponseWriter, ctx context.Context, g *grant, q webRequest, rev uint64, arm bool) {
	var s sample
	var cursor string
	var drag *swipeEnd
	if !arm {
		if len(q.Points) == 5 {
			if !g.webSwipe {
				w.WriteHeader(403)
				return
			}
			drag = &swipeEnd{q.Points[2], q.Points[3], q.Points[4]}
		} else if len(q.Points) != 2 {
			w.WriteHeader(400)
			return
		}
	}
	err := a.task(ctx, g, q.target, func(d device) error {
		if !arm {
			return a.dispatchGesture(ctx, g, q.target, q.Cursor, q.Points[0], q.Points[1], drag, true)
		}
		var e error
		s, e = a.observe(ctx, g, q.target)
		if e != nil {
			return e
		}
		if !a.getTools().sameGuest(ctx, d) {
			return stale
		}
		cursor = a.issueCursor(g, q.target, s, true)
		if cursor == "" {
			return stale
		}
		return nil
	})
	if !a.webCurrent(w, g, rev, []target{q.target}, nil) {
		return
	}
	if err != nil {
		w.WriteHeader(409)
		return
	}
	if arm {
		w.Header().Set("X-Cursor", cursor)
		webImage(w, s)
		return
	}
	respond(w, true, nil)
}
