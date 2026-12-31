package core

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"sync"
	"time"
)

type node struct {
	blocked   bool
	viewport  bool
	Text      string `json:"text,omitempty"`
	Label     string `json:"label,omitempty"`
	Resource  string `json:"resource,omitempty"`
	Bounds    string `json:"bounds"`
	Clickable bool   `json:"clickable,omitempty"`
}

func parseNodes(data []byte) ([]node, error) {
	start := bytes.Index(data, []byte("<hierarchy"))
	end := bytes.Index(data, []byte("</hierarchy>"))
	if start < 0 || end < start || len(data) > 4<<20 {
		return nil, errors.New("无法读取 Android 控件树")
	}
	dec := xml.NewDecoder(bytes.NewReader(data[start : end+12]))
	var nodes []node
	for {
		tok, e := dec.Token()
		if e != nil {
			return nil, errors.New("Android 控件树不完整")
		}
		if t, ok := tok.(xml.EndElement); ok && t.Name.Local == "hierarchy" {
			break
		}
		t, ok := tok.(xml.StartElement)
		if !ok || t.Name.Local != "node" {
			continue
		}
		var n node
		secret := false
		for _, f := range t.Attr {
			switch f.Name.Local {
			case "text":
				n.Text = f.Value
			case "content-desc":
				n.Label = f.Value
			case "resource-id":
				n.Resource = f.Value
			case "bounds":
				n.Bounds = f.Value
			case "clickable":
				n.Clickable = f.Value == "true"
			case "enabled", "visible-to-user":
				n.blocked = n.blocked || f.Value == "false"
			case "password":
				secret = f.Value == "true"
			}
		}
		if secret {
			n.blocked = true
			n.Label = ""
			n.Text = ""
		}
		if n.Text != "" || n.Label != "" || n.Resource != "" || n.Clickable {
			nodes = append(nodes, n)
		}
		if len(nodes) > 1500 {
			return nil, errors.New("控件树过大，请缩小测试范围")
		}
	}
	return nodes, nil
}
func (a *deck) readNodes(ctx context.Context, d device) ([]node, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if d.OS == "iOS" {
		return inspectIOS(ctx, d)
	}
	data, e := outputBound(ctx, 4<<20, a.getTools().ADB, d.adbArgs("exec-out", "uiautomator", "dump", "/dev/tty")...)
	if e != nil {
		return nil, errors.New("读取控件超时或设备不支持 UI Automator")
	}
	return parseNodes(data)
}
func findNode(nodes []node, text string) bool {
	for _, n := range nodes {
		if text != "" && (n.Text == text || n.Label == text || n.Resource == text) {
			return true
		}
	}
	return false
}
func (a *deck) observe(ctx context.Context, g *grant, p target) (sample, error) {
	if g != nil && !g.screen {
		return sample{}, denied
	}
	a.mu.Lock()
	if !a.validLocked(g, p) {
		a.mu.Unlock()
		return sample{}, stale
	}
	d := a.devices[p.ID]
	f := a.sourceLocked(d)
	t := a.tools
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	return f.sample(ctx, t, d, 0, true)
}
func (s sample) dimensions() (int, int, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(s.data))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return 0, 0, errors.New("画面无法解码")
	}
	return config.Width, config.Height, nil
}

type checkResult struct {
	Step    int    `json:"step,omitempty"`
	Photo   string `json:"photo,omitempty"`
	Name    string `json:"name"`
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Elapsed int64  `json:"ms"`
	Detail  string `json:"detail"`
}

func (a *deck) matrix(parent context.Context, g *grant, targets []target, text string) ([]checkResult, error) {
	if len(targets) == 0 || len(targets) > 32 || len(text) > 512 {
		return nil, errors.New("请选择 1–32 台设备，断言最多 512 字节")
	}
	if text != "" && strings.TrimSpace(text) == "" {
		return nil, errors.New("断言不能只包含空白字符")
	}
	if g != nil && ((text != "" && !g.tree) || (text == "" && !g.screen)) {
		return nil, denied
	}
	kind, bind := "控件检查", ""
	if g != nil {
		kind = "Agent 检查"
	} else if text == "" {
		kind = "画面检查"
		bind = a.binding(targets)
	}
	rid, err := a.journal.start(kind, 1, len(targets), bind)
	if err != nil {
		return nil, err
	}
	began := time.Now()
	rows, err := a.batch(parent, g, targets, func(ctx context.Context, p target, d device) (string, error) {
		if text != "" {
			nodes, e := a.inspect(ctx, d)
			if e != nil {
				return "", e
			}
			if !findNode(nodes, text) {
				return "", errors.New("未匹配文字、无障碍标签或资源 ID")
			}
			return "找到目标控件", nil
		}
		s, e := a.observe(ctx, g, p)
		if e != nil {
			return "", e
		}
		w, h, e := s.dimensions()
		if e != nil {
			return "", e
		}
		return fmt.Sprintf("画面可读 · %d × %d · %s", w, h, s.mode), nil
	})
	a.complete(rid, rows, began)
	return rows, err
}

func (a *deck) batch(parent context.Context, g *grant, targets []target, check func(context.Context, target, device) (string, error)) ([]checkResult, error) {
	if len(targets) == 0 || len(targets) > 32 {
		return nil, errors.New("请选择 1–32 台运行中的设备")
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	out := make([]checkResult, len(targets))
	var wg sync.WaitGroup
	for i, p := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			v := checkResult{ID: p.ID}
			e := a.task(ctx, g, p, func(d device) error {
				v.Name = d.Name
				var err error
				v.Detail, err = check(ctx, p, d)
				return err
			})
			if e != nil {
				v.Detail = short(e.Error())
			}
			v.Elapsed = time.Since(start).Milliseconds()
			v.OK = e == nil
			out[i] = v
		}()
	}
	wg.Wait()
	return out, nil
}
