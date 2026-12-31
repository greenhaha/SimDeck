package core

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Host-local exclusion between SimDeck processes, not a distributed lease.
// Never unlink the files: another opener could otherwise lock a different inode.
// The mutex only protects handles; no code here calls back into deck or controller.
type writerPool struct {
	root  string
	mu    sync.Mutex
	holds map[string]*writerHandle
}
type writerHandle struct {
	file *os.File
	refs int
}

var writerBusy = errors.New("另一 SimDeck 进程正在控制该设备，或设备锁不可用。请先在原窗口结束操作或撤销授权，再重试")

func writerKeys(d device) []string {
	var keys []string
	if d.OS == "Android" {
		if d.AVD != "" {
			keys = append(keys, "avd:"+strings.ToLower(d.AVD))
		}
		if d.Serial != "" {
			keys = append(keys, "adb:"+strings.ToLower(d.Serial))
		}
	} else if d.Serial != "" {
		keys = append(keys, "ios:"+strings.ToLower(d.Serial))
	}
	if len(keys) == 0 {
		keys = append(keys, "id:"+strings.ToLower(d.ID))
	}
	return keys
}
func (p *writerPool) drop(keys []string) {
	for _, k := range keys {
		h := p.holds[k]
		h.refs--
		if h.refs == 0 {
			h.file.Close()
			delete(p.holds, k)
		}
	}
}
func (p *writerPool) claim(d device) (func(), error) {
	keys := writerKeys(d)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.holds == nil {
		p.holds = make(map[string]*writerHandle)
	}
	for i, k := range keys {
		if h := p.holds[k]; h != nil {
			h.refs++
			continue
		}
		if p.root == "" || os.MkdirAll(p.root, 0700) != nil {
			p.drop(keys[:i])
			return nil, errors.New("无法创建设备锁目录，请检查当前用户的写入权限")
		}
		path := filepath.Join(p.root, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(k))))
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil || tryFileLock(f) != nil {
			if f != nil {
				f.Close()
			}
			p.drop(keys[:i])
			return nil, writerBusy
		}
		p.holds[k] = &writerHandle{f, 1}
	}
	return sync.OnceFunc(func() { p.mu.Lock(); defer p.mu.Unlock(); p.drop(keys) }), nil
}

// Under deck.mu. A replacement acquires its entire set before retiring the
// previous one. In-flight I/O keeps its own reference until dispatch returns.
func (a *deck) reserveLocked(g *grant) error {
	if !g.write && g.agent == nil {
		return nil
	}
	if g.write {
		g.writers = map[string]func(){}
		for id := range g.targets {
			release, err := a.writers.claim(a.devices[id])
			if err != nil {
				g.clear()
				return err
			}
			g.writers[id] = release
		}
	}
	g.timer = time.AfterFunc(time.Until(g.expires), func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if g.agent != nil {
			a.endTaskLocked(g, "到期")
			return
		}
		if a.lab.grant == g {
			a.lab.grant = nil
		}
		if a.lab.replay == g {
			a.lab.replay = nil
		}
		g.clear()
	})
	return nil
}
func (g *grant) drop(id string) {
	if release := g.writers[id]; release != nil {
		release()
		delete(g.writers, id)
	}
	delete(g.targets, id)
	delete(g.observations, id)
	delete(g.webObservations, id)
	if len(g.targets) == 0 && g.timer != nil {
		g.timer.Stop()
	}
}
func (g *grant) clear() {
	if g == nil {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	for id := range g.writers {
		g.drop(id)
	}
}
func (a *deck) clearTransitionLocked(id string) {
	if release := a.changes[id].release; release != nil {
		release()
	}
	delete(a.changes, id)
}
