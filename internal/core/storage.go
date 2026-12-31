package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"simdeck/internal/config"
	"strings"
	"sync"
	"time"
)

type locations struct {
	Shot  string `json:"shot"`
	Video string `json:"video"`
	Group string `json:"group"`
}
type storage struct {
	edit  sync.Mutex // Only one native picker or settings transaction at a time.
	mu    sync.RWMutex
	file  string
	value locations
	pick  func(string, string) (string, error)
}

func (s *storage) get() locations {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value
}
func (s *storage) load(file string) error {
	s.file = file
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	var v locations
	if err != nil || json.Unmarshal(b, &v) != nil || !v.valid() {
		return errors.New("保存位置配置无法读取，暂用默认目录，请在偏好设置中核对")
	}
	s.value = v
	return nil
}
func (v locations) valid() bool {
	for _, p := range []string{v.Shot, v.Video} {
		if p != "" && (!filepath.IsAbs(p) || strings.ContainsRune(p, 0)) {
			return false
		}
	}
	return v.Group == "" || v.Group == "date" || v.Group == "device"
}
func (s *storage) save(v locations) error {
	if !v.valid() || s.file == "" {
		return errors.New("无法保存目录设置")
	}
	dir := filepath.Dir(s.file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = config.Save(s.file, data); err != nil {
		return err
	}
	s.mu.Lock()
	s.value = v
	s.mu.Unlock()
	return nil
}
func (v locations) root(kind, fallback string) string {
	p := v.Shot
	if kind == "video" {
		p = v.Video
	}
	if p == "" {
		return fallback
	}
	return p
}
func ensureFolder(p, fallback string, write bool) error {
	if p == fallback {
		if e := os.MkdirAll(p, 0700); e != nil {
			return e
		}
	}
	if st, e := os.Stat(p); e != nil || !st.IsDir() {
		return errors.New("保存目录不可用，请连接磁盘或重新选择文件夹：" + p)
	}
	if write {
		f, e := os.CreateTemp(p, ".simdeck-probe-*")
		if e != nil {
			return fmt.Errorf("目录不可写，请检查权限或磁盘空间：%w", e)
		}
		e = f.Close()
		if err := os.Remove(f.Name()); err != nil {
			return err
		}
		return e
	}
	return nil
}

type storageRequest struct{ Op, Kind, Group string }

func (a *deck) configureStorage(req storageRequest) (locations, error) {
	s := &a.storage
	if !s.edit.TryLock() {
		return locations{}, errors.New("请先完成上一次目录设置")
	}
	defer s.edit.Unlock()
	v := s.get()
	if req.Op == "group" {
		v.Group = req.Group
		return v, s.save(v)
	}
	var dst *string
	var title string
	switch req.Kind {
	case "shot":
		dst = &v.Shot
		title = "选择截屏文件夹"
	case "video":
		dst = &v.Video
		title = "选择录屏文件夹"
	default:
		return v, errors.New("未知文件类型")
	}
	path := v.root(req.Kind, a.outDir)
	switch req.Op {
	case "open":
		if err := ensureFolder(path, a.outDir, false); err != nil {
			return v, err
		}
		return v, openFolder(path)
	case "reset":
		*dst = ""
	case "same":
		if req.Kind != "video" {
			return v, errors.New("无效操作")
		}
		*dst = v.Shot
	case "pick":
		if s.pick == nil {
			return v, errors.New("目录选择器未就绪")
		}
		p, e := s.pick(title, path)
		if e != nil || p == "" {
			return v, e
		}
		if !filepath.IsAbs(p) {
			return v, errors.New("请选择本机文件夹")
		}
		*dst = filepath.Clean(p)
	default:
		return v, errors.New("未知的目录操作")
	}
	if e := ensureFolder(v.root(req.Kind, a.outDir), a.outDir, true); e != nil {
		return v, e
	}
	return v, s.save(v)
}

// Resolve once at capture start. A later preference change cannot redirect a pull.
func (a *deck) destination(d device, ext string) (string, error) {
	kind := "video"
	if ext == "png" {
		kind = "shot"
	}
	v := a.storage.get()
	dir := v.root(kind, a.outDir)
	if e := ensureFolder(dir, a.outDir, false); e != nil {
		return "", e
	}
	now := time.Now()
	name := safeName(d.Name)
	if name == "" {
		name = "Device"
	}
	if v.Group != "" {
		sub := now.Format("2006-01-02")
		if v.Group == "device" {
			sub = safeName(d.OS) + "-" + name
		}
		dir = filepath.Join(dir, sub)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
			return "", errors.New("分组路径不是有效文件夹：" + dir)
		}
	}
	if err := ensureFolder(dir, a.outDir, true); err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s_%s.%s", name, now.Format("2006-01-02_15-04-05"), nonce(5), ext)), nil
}
