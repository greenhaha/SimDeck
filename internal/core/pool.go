package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A slot owns a private SDK home. Never infer ownership from the user's
// AVD name or allow a path, command or extra flags from the request.
type poolSlot struct {
	Name  string
	AVD   string
	Image string
}

var slotID = regexp.MustCompile("^SimDeckLab_[0-9a-f]{20}$")
var poolFlags = []string{"-read-only", "-no-snapshot", "-no-window"}

func (t tools) checkPool() error {
	help, e := run(8, t.Emulator, "-help-all")
	if e == nil && supportsPool(string(help)) {
		return nil
	}
	return errors.New("当前 Emulator 无法确认支持只读、禁用快照和无窗口模式；请先在 SDK Manager 更新，不会以普通模式启动")
}
func supportsPool(help string) bool {
	found := map[string]bool{}
	for _, line := range strings.Split(help, "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			found[f[0]] = true
		}
	}
	for _, flag := range poolFlags {
		if !found[flag] {
			return false
		}
	}
	return true
}

func regularEntry(path string, dir bool) bool {
	st, e := os.Lstat(path)
	return e == nil && st.Mode()&os.ModeSymlink == 0 && (dir && st.IsDir() || !dir && st.Mode().IsRegular())
}
func validSeed(home, id string) bool {
	if !slotID.MatchString(id) || !regularEntry(home, true) || !regularEntry(filepath.Join(home, id+".avd"), true) || !regularEntry(filepath.Join(home, id+".avd", "config.ini"), false) {
		return false
	}
	ini := filepath.Join(home, id+".ini")
	if !regularEntry(ini, false) {
		return false
	}
	data, e := os.ReadFile(ini)
	if e != nil {
		return false
	}
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == "path" {
			if found || filepath.Clean(strings.TrimSpace(v)) != filepath.Join(home, id+".avd") {
				return false
			}
			found = true
		}
	}
	return found
}
func (t tools) slot(id string) (device, bool) {
	if !slotID.MatchString(id) || !filepath.IsAbs(t.poolRoot) {
		return device{}, false
	}
	home := filepath.Join(t.poolRoot, id)
	if !regularEntry(home, true) {
		return device{}, false
	}
	path := filepath.Join(home, "slot.json")
	if !regularEntry(path, false) {
		return device{}, false
	}
	data, e := os.ReadFile(path)
	var v poolSlot
	if e != nil || json.Unmarshal(data, &v) != nil || v.AVD != id || !androidName.MatchString(v.Name) || !validSeed(home, id) {
		return device{}, false
	}
	version := "Android"
	if api := apiRE.FindStringSubmatch(v.Image); len(api) > 1 {
		version += " · API " + api[1]
	}
	return device{ID: "android:" + id, OS: "Android", Name: v.Name, State: "off", AVD: id, Version: version, Pool: true, poolHome: home}, true
}
func (t tools) addSlots(known map[string]device) error {
	if !filepath.IsAbs(t.poolRoot) {
		return nil
	}
	entries, e := os.ReadDir(t.poolRoot)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return errors.New("无法读取测试池目录")
	}
	var warning error
	for _, entry := range entries {
		id := entry.Name()
		if !slotID.MatchString(id) {
			continue
		}
		if _, exists := known[id]; exists {
			delete(known, id)
			warning = errors.New("测试池与外部 AVD 标识冲突，已阻止启动")
			continue
		}
		if d, ok := t.slot(id); ok {
			known[id] = d
		} else if _, e := os.Lstat(filepath.Join(t.poolRoot, id, "slot.json")); e == nil {
			warning = errors.New("测试模板目录或配置异常，已阻止启动")
		}
	}
	return warning
}
func (t tools) createSlot(c avdTool, q manageRequest) (string, error) {
	if !filepath.IsAbs(t.poolRoot) {
		return "", errors.New("无法定位独立测试池目录")
	}
	if e := t.checkPool(); e != nil {
		return "", e
	}
	if e := os.MkdirAll(t.poolRoot, 0700); e != nil {
		return "", e
	}
	id := "SimDeckLab_" + nonce(10)
	home := filepath.Join(t.poolRoot, id)
	if e := os.Mkdir(home, 0700); e != nil {
		return "", e
	}
	// Only a new private, unique directory can be rolled back. No
	// guest has started and no published slot is visible at this point.
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(home)
		}
	}()
	c.home = home
	_, e := c.run(75, "create", "avd", "--name", id, "--package", q.Image, "--device", q.Model)
	if e != nil {
		return "", e
	}
	if !validSeed(home, id) {
		return "", errors.New("SDK 未在指定独立目录创建模板，已取消加入测试池")
	}
	b, e := json.Marshal(poolSlot{q.Name, id, q.Image})
	if e != nil {
		return "", e
	}
	path := filepath.Join(home, "slot.json")
	if e = os.WriteFile(path+".tmp", b, 0600); e != nil {
		return "", e
	}
	if e = os.Rename(path+".tmp", path); e != nil {
		return "", e
	}
	committed = true
	return "android:" + id, nil
}
func (t tools) launchArgs(d device, headless, hostGPU bool) ([]string, error) {
	args := []string{"-avd", d.AVD}
	if d.Pool {
		v, ok := t.slot(d.AVD)
		if !ok || d.ID != v.ID || d.poolHome != v.poolHome {
			return nil, errors.New("测试模板已变化，请重新扫描")
		}
		if e := t.checkPool(); e != nil {
			return nil, e
		}
		args = append(args, poolFlags...)
	} else if headless {
		args = append(args, "-no-window")
	}
	if hostGPU {
		args = append(args, "-gpu", "host")
	}
	return args, nil
}
