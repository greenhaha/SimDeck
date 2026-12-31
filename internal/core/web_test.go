package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const webA = `{"id":"A","session":"gen"}`

func webCall(t *testing.T, a *deck, token, path, body, origin string, want int) *httptest.ResponseRecorder {
	t.Helper()
	const host = "127.0.0.1:4100"
	r := httptest.NewRequest(http.MethodPost, "http://"+host+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	a.handler(host, "desktop").ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s status=%d want=%d", path, w.Code, want)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable Web reply")
	}
	return w
}

func TestWebAuthority(t *testing.T) {
	a, g, _ := liveLab(t, false)
	for _, path := range []string{"/web/sessions", "/web/check", "/web/frame", "/web/arm", "/web/gesture"} {
		webCall(t, a, "", path, "{}", "", 401)
		webCall(t, a, "desktop", path, "{}", "", 401)
		webCall(t, a, g.token, path, "{}", "null", 403)
		webCall(t, a, g.token, path, "{}", "https://external.invalid", 403)
		webCall(t, a, g.token, path, strings.Repeat(" ", 16385)+"{}", "", 400)
	}
	for _, path := range []string{"/api/list", "/api/action", "/api/lab", "/api/open-web", "/api/manage", "/api/frame"} {
		webCall(t, a, g.token, path, "{}", "", 403)
	}
	w := webCall(t, a, g.token, "/web/sessions", "{}", "http://127.0.0.1:4100", 200)
	s := w.Body.String()
	if !strings.Contains(s, "alpha") || strings.Contains(s, "not_granted") || strings.Contains(s, g.token) || strings.Contains(s, "sim-A") || strings.Contains(s, `"tap":true`) {
		t.Fatal("session scope")
	}
	webCall(t, a, g.token, "/web/frame", `{"id":"B","session":"other"}`, "", 409)
	webCall(t, a, g.token, "/web/frame", `{"id":"A","session":"old"}`, "", 409)
	webCall(t, a, g.token, "/web/arm", webA, "", 403)
	webCall(t, a, g.token, "/web/gesture", webA, "", 403)
	g.expires = time.Now().Add(-time.Second)
	webCall(t, a, g.token, "/web/sessions", "{}", "", 401)
}

func TestWebInputScopesAndIsolation(t *testing.T) {
	a, g, p := liveLab(t, true)
	if _, err := a.authorize(labRequest{Op: "grant", Scopes: []string{"screen"}, Targets: []target{p}, WebSwipe: true}); err == nil {
		t.Fatal("swipe without explicit write")
	}
	webCall(t, a, g.token, "/web/gesture", `{"id":"A","session":"gen","points":[1,2,3,4,80]}`, "", 403)
	webCall(t, a, g.token, "/web/gesture", `{"id":"A","session":"gen","points":[1]}`, "", 400)
	s := sample{tag: "verified"}
	agent := a.remember(g, p, s)
	browser := a.issueCursor(g, p, s, true)
	if browser == "" || agent == "" || browser == agent {
		t.Fatal("cursor separation")
	}
	if err := a.tap(context.Background(), g, p, browser, 1, 1); err == nil {
		t.Fatal("browser cursor used over MCP")
	}
	webCall(t, a, g.token, "/web/gesture", `{"id":"A","session":"gen","cursor":"`+agent+`","points":[1,1]}`, "", 409)
	if g.observations["A"].cursor != agent || g.webObservations["A"].cursor != browser {
		t.Fatal("another consumer lost its cursor")
	}
	// Simulate an interrupted observation without talking to any simulator.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if a.dispatchGesture(ctx, g, p, browser, 1, 1, nil, true) == nil || g.webObservations["A"].cursor != "" || g.observations["A"].cursor != agent {
		t.Fatal("ambiguous gesture was replayable")
	}
	webCall(t, a, g.token, "/web/gesture", `{"id":"A","session":"gen","cursor":"`+browser+`","points":[1,1]}`, "", 409)
	a.authorize(labRequest{Op: "lock"})
	webCall(t, a, g.token, "/web/arm", webA, "", 401)
}

func TestWebBatchPreflight(t *testing.T) {
	a, g, p := liveLab(t, false)
	webCall(t, a, g.token, "/web/check", `{"targets":[]}`, "", 400)
	webCall(t, a, g.token, "/web/check", `{"targets":[`+webA+`,`+webA+`]}`, "", 400)
	webCall(t, a, g.token, "/web/check", `{"targets":[`+webA+`,{"id":"B","session":"other"}]}`, "", 409)
	if len(a.feeds) != 0 {
		t.Fatal("started work before verifying entire batch")
	}
	_, err := a.authorize(labRequest{Op: "grant", Scopes: []string{"inspect"}, Targets: []target{p}})
	if err != nil {
		t.Fatal(err)
	}
	webCall(t, a, g.token, "/web/sessions", "{}", "", 401)
	g = a.lab.grant
	webCall(t, a, g.token, "/web/frame", webA, "", 403)
	webCall(t, a, g.token, "/web/check", `{"targets":[`+webA+`]}`, "", 403)
	a.webLimits.checking = true
	webCall(t, a, g.token, "/web/check", `{"targets":[`+webA+`],"text":"login"}`, "", 429)
}

func TestWebBinaryCacheAndStill(t *testing.T) {
	a, g, p := liveLab(t, false)
	data := []byte("\xff\xd8\xff" + strings.Repeat("z", 52))
	f := a.sourceLocked(a.devices[p.ID])
	f.latest = sample{data: data, tag: "current", mode: "surface", edge: 640, checked: time.Now().Add(time.Second)}
	q := `{"id":"A","session":"gen","focus":true}`
	w := webCall(t, a, g.token, "/web/frame", q, "", 200)
	if w.Body.String() != string(data) || w.Header().Get("X-Frame-Tag") != "current" || w.Header().Get("Content-Type") != "image/jpeg" || len(g.webObservations) > 0 {
		t.Fatal("not a passive binary response")
	}
	a.webLimits.focus.next = time.Now().Add(time.Second)
	g.webHead.until = a.webLimits.focus.next
	for i := 0; i < 2; i++ {
		w = webCall(t, a, g.token, "/web/frame", q, "", 200)
		if w.Header().Get("X-Shared") != "1" || w.Body.String() != string(data) {
			t.Fatal("expected shared verified frame")
		}
	}
	if webCall(t, a, g.token, "/web/frame", q, "", 204).Header().Get("X-Skipped") != "1" {
		t.Fatal("unbounded sharing")
	}
	w = webCall(t, a, g.token, "/web/frame", `{"id":"A","session":"gen","after":"current"}`, "", 204)
	if w.Body.Len() != 0 || w.Header().Get("X-Skipped") != "" || w.Header().Get("X-Frame-Tag") != "current" {
		t.Fatal("unexpected 204")
	}
	g.webHead.readers = 0
	a.feeds[p.ID] = &feed{}
	webCall(t, a, g.token, "/web/frame", q, "", 409)
	a.feeds[p.ID] = f
	if len(a.feeds) != 1 || a.feeds["A"] != f {
		t.Fatal("extra source")
	}
}

func TestWebRecheckOnResponse(t *testing.T) {
	a, g, p := liveLab(t, false)
	f := a.sourceLocked(a.devices[p.ID])
	verify := func(status int) {
		w := httptest.NewRecorder()
		if a.webCurrent(w, g, 0, []target{p}, f) || w.Code != status || w.Body.Len() != 0 {
			t.Fatal("late data accepted")
		}
	}
	a.feeds[p.ID] = &feed{}
	verify(409)
	a.feeds[p.ID] = f
	g.revision++
	verify(409)
	g.revision = 0
	d := a.devices[p.ID]
	d.Session = "new"
	a.devices[p.ID] = d
	verify(409)
	a.authorize(labRequest{Op: "revoke"})
	verify(401)
}

func TestWebBudgets(t *testing.T) {
	now := time.Now()
	for _, pressure := range []bool{false, true} {
		for _, android := range []bool{false, true} {
			var l webLimits
			slot := l.claim(now, true, pressure, android)
			gap := time.Second / 30
			if android {
				gap = 125 * time.Millisecond
			}
			if pressure {
				gap *= 2
			}
			if slot == nil || slot.next.Sub(now) != gap || l.claim(slot.next, true, pressure, android) != nil {
				t.Fatal("focus slots")
			}
			slot.inflight--
			if l.claim(now, true, pressure, android) != nil || l.claim(slot.next, true, pressure, android) == nil {
				t.Fatal("focus cadence")
			}
			wall := l.claim(now, false, pressure, android)
			if wall == nil || l.claim(now, false, pressure, android) != nil {
				t.Fatal("wall rate")
			}
			if (l.claim(wall.next, false, pressure, android) == nil) != pressure {
				t.Fatal("wall pressure")
			}
		}
	}
}

func TestWebNeverQueuesBehindDesktop(t *testing.T) {
	f := &feed{}
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, e := f.webSample(context.Background(), tools{}, device{}, true); s.tag != "" || e != nil {
		t.Fatal("queued on active capture")
	}
}
