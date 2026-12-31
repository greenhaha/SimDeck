package core

import (
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"

	"simdeck/internal/config"
)

const studioIdle = time.Hour

// A launch ticket never authorizes an API call. A new successful exchange
// takes over the console, but merely printing a link does not log anyone out.
type studioSession struct {
	mu            sync.Mutex
	ticket, admin string
	expires       time.Time
	idleUntil     time.Time

	prefMu sync.Mutex
	file   string
}

func (s *studioSession) issue() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ticket = nonce(24)
	s.expires = time.Now().Add(2 * time.Minute)
	return s.ticket
}

func (s *studioSession) exchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Origin") != "http://"+r.Host {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	s.mu.Lock()
	if s.ticket == "" || r.Header.Get("X-SimDeck-Ticket") != s.ticket || !time.Now().Before(s.expires) {
		s.mu.Unlock()
		http.Error(w, "Invalid or expired ticket", http.StatusUnauthorized)
		return
	}
	key := nonce(32)
	s.ticket = ""
	s.admin = key
	s.idleUntil = time.Now().Add(studioIdle)
	s.mu.Unlock()
	respond(w, map[string]string{"key": key}, nil)
}

func (s *studioSession) valid(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkLocked(key, time.Now())
}

func (s *studioSession) checkLocked(key string, now time.Time) bool {
	if key == "" || s.admin != key {
		return false
	}
	if !now.Before(s.idleUntil) {
		s.admin = ""
		return false
	}
	return true
}

// Polls, frames and background tasks must not extend the management session.
// Re-check under the same lock as rotation, including delayed activity posts.
func (s *studioSession) activity(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	now := time.Now()
	ok := s.checkLocked(r.Header.Get("X-SimDeck"), now)
	if ok {
		s.idleUntil = now.Add(studioIdle)
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *studioSession) logout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	// A delayed request must not revoke a newer browser session.
	if s.admin == r.Header.Get("X-SimDeck") {
		s.admin = ""
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// Persist only known UI preferences, not arbitrary browser data or credentials.
// Port changes should not reset settings.
func (s *studioSession) preferences(w http.ResponseWriter, r *http.Request) {
	s.prefMu.Lock()
	defer s.prefMu.Unlock()
	var p config.Preferences
	if r.Method == http.MethodGet {
		b, e := os.ReadFile(s.file)
		if e != nil && !os.IsNotExist(e) || e == nil && json.Unmarshal(b, &p) != nil {
			http.Error(w, "无法读取偏好设置，暂用默认值", 409)
			return
		}
		respond(w, p, nil)
		return
	}
	if !readJSON(w, r, 2048, &p) {
		http.Error(w, "无效偏好设置", 400)
		return
	}
	b, e := json.Marshal(p)
	if e == nil {
		e = config.Save(s.file, b)
	}
	respond(w, true, e)
}
