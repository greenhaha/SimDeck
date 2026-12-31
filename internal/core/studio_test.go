package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testHost = "127.0.0.1:3443"
const testOrigin = "http://" + testHost

func studioRequest(h http.Handler, method, path, origin, ticket, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, testOrigin+path, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("X-SimDeck-Ticket", ticket)
	r.Header.Set("X-SimDeck", key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStudioTicketRaceAndRotation(t *testing.T) {
	s := new(studioSession)
	h := newDeck(tools{}, t.TempDir()).routes(testHost, "", s)
	redeem := func(ticket string) *httptest.ResponseRecorder {
		return studioRequest(h, "POST", "/studio/session", testOrigin, ticket, "", "")
	}
	first := s.issue()
	ticket := s.issue()
	if redeem(first).Code != 401 || studioRequest(h, "GET", "/api/list", "", "", ticket, "").Code != 403 {
		t.Fatal("superseded or unredeemed ticket accepted")
	}
	results := make(chan *httptest.ResponseRecorder, 32)
	for i := 0; i < cap(results); i++ {
		go func() { results <- redeem(ticket) }()
	}
	var key string
	for i := 0; i < cap(results); i++ {
		w := <-results
		switch w.Code {
		case 200:
			var session struct{ Key string }
			if key != "" || json.Unmarshal(w.Body.Bytes(), &session) != nil || len(session.Key) != 64 {
				t.Fatal("duplicate or invalid session")
			}
			key = session.Key
		case 401:
		default:
			t.Fatalf("unexpected status %d", w.Code)
		}
	}
	if !s.valid(key) || s.valid(ticket) || redeem(ticket).Code != 401 {
		t.Fatal("one-use link did not yield exactly one key")
	}
	next := s.issue()
	if !s.valid(key) || redeem(next).Code != 200 || s.valid(key) {
		t.Fatal("incorrect takeover")
	}
	current := s.admin
	staleLogout := httptest.NewRequest("POST", "/api/logout", nil)
	staleLogout.Header.Set("X-SimDeck", key)
	s.logout(httptest.NewRecorder(), staleLogout)
	if !s.valid(current) || studioRequest(h, "POST", "/api/logout", testOrigin, "", current, "{}").Code != 204 || s.valid(current) {
		t.Fatal("logout did not revoke only the current session")
	}
}

func TestStudioHostOriginAndExpiry(t *testing.T) {
	s := new(studioSession)
	d := newDeck(tools{}, t.TempDir())
	h := d.routes(testHost, "", s)
	ticket := s.issue()
	for _, tc := range []struct {
		method, origin, ticket string
		code                   int
	}{
		{"POST", "", ticket, 403}, {"POST", "null", ticket, 403}, {"POST", "http://127.0.0.1:3456", ticket, 403},
		{"GET", testOrigin, ticket, 403}, {"POST", testOrigin, "", 401},
	} {
		if got := studioRequest(h, tc.method, "/studio/session", tc.origin, tc.ticket, "", "").Code; got != tc.code {
			t.Errorf("origin %q got %d", tc.origin, got)
		}
	}
	if studioRequest(d.routes("localhost:3443", "", s), "POST", "/studio/session", testOrigin, ticket, "", "").Code != 403 {
		t.Fatal("foreign host accepted")
	}
	if studioRequest(d.handler(testHost, "desktop"), "POST", "/studio/session", testOrigin, ticket, "", "").Code != 403 {
		t.Fatal("desktop exposed exchange")
	}
	if studioRequest(h, "GET", "/api/list", "", "", "", "").Code != 403 || s.ticket != ticket {
		t.Fatal("unauthorized access or consumed ticket")
	}
	s.expires = time.Now().Add(-time.Second)
	if studioRequest(h, "POST", "/studio/session", testOrigin, ticket, "", "").Code != 401 || s.valid("") {
		t.Fatal("expired link accepted")
	}
}

func TestStudioPreferences(t *testing.T) {
	s := &studioSession{file: filepath.Join(t.TempDir(), "preferences.json"), admin: "session", idleUntil: time.Now().Add(studioIdle)}
	h := newDeck(tools{}, t.TempDir()).routes(testHost, "", s)
	req := func(method, body string) *httptest.ResponseRecorder {
		return studioRequest(h, method, "/api/preferences", testOrigin, "", s.admin, body)
	}
	if got := req("GET", ""); got.Code != 200 || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("first run")
	}
	if req("POST", `{"fps":30,"language":"en","key":"secret","session":"private","locked":true}`).Code != 200 {
		t.Fatal("save failed")
	}
	for _, body := range []string{`{"fps":"bad"}`, `{"language":true}`, `{} {}`, strings.Repeat(" ", 2049) + "{}"} {
		if req("POST", body).Code != 400 {
			t.Fatal("accepted invalid preferences")
		}
	}
	b, err := os.ReadFile(s.file)
	if err != nil || strings.Contains(string(b), "secret") || strings.Contains(string(b), "private") || !strings.Contains(string(b), `"fps":30`) || !strings.Contains(req("GET", "").Body.String(), `"locked":true`) {
		t.Fatal("bad persisted preferences")
	}
	if !strings.Contains(req("GET", "").Body.String(), `"language":"en"`) {
		t.Fatal("language not restored")
	}
	if req("POST", `{"language":"unsupported"}`).Code != 200 || !strings.Contains(req("GET", "").Body.String(), `"language":"auto"`) {
		t.Fatal("unknown language should use automatic selection")
	}
	if os.WriteFile(s.file, []byte("{"), 0600) != nil || req("GET", "").Code != 409 {
		t.Fatal("corrupt file not detected")
	}
}

func TestStudioIdleSessionCannotBeResurrected(t *testing.T) {
	s := new(studioSession)
	h := newDeck(tools{}, t.TempDir()).routes(testHost, "", s)
	login := func() string {
		if studioRequest(h, "POST", "/studio/session", testOrigin, s.issue(), "", "").Code != 200 {
			t.Fatal("exchange")
		}
		return s.admin
	}
	key := login()
	before := time.Now().Add(time.Minute)
	s.idleUntil = before
	if studioRequest(h, "GET", "/api/list", "", "", key, "").Code != 200 || !s.idleUntil.Equal(before) {
		t.Fatal("poll extended idle session")
	}
	activity := func(key string) int { return studioRequest(h, "POST", "/api/activity", testOrigin, "", key, "{}").Code }
	if activity("") != 403 || activity(key) != 204 || !s.idleUntil.After(before) {
		t.Fatal("activity renewal")
	}
	next := login()
	deadline := s.idleUntil
	stale := httptest.NewRequest("POST", "/api/activity", nil)
	stale.Header.Set("X-SimDeck", key)
	w := httptest.NewRecorder()
	s.activity(w, stale)
	if w.Code != 403 || !s.idleUntil.Equal(deadline) || !s.valid(next) {
		t.Fatal("stale post affected another session")
	}
	s.idleUntil = time.Now().Add(-time.Second)
	if activity(next) != 403 || s.valid(next) || studioRequest(h, "GET", "/api/list", "", "", next, "").Code != 403 || s.admin != "" {
		t.Fatal("expired session resurrected")
	}
}
