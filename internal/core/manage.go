package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

type manageRequest struct {
	Op, OS, Name, Image, Model, Source string
	Pool                               bool
}
type scanReport struct {
	Added    int      `json:"added"`
	IOS      int      `json:"ios"`
	Android  int      `json:"android"`
	Warnings []string `json:"warnings"`
	Created  string   `json:"created,omitempty"`
	Tablet   bool     `json:"tablet,omitempty"`
}

func respond(w http.ResponseWriter, v any, e error) {
	if e != nil {
		http.Error(w, short(e.Error()), 409)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func (a *deck) manage(w http.ResponseWriter, r *http.Request) {
	var q manageRequest
	if !readJSON(w, r, 4096, &q) {
		http.Error(w, "无效请求", 400)
		return
	}
	if !a.manager.TryLock() {
		http.Error(w, "正在处理上一个设备请求，请稍后再试", 409)
		return
	}
	defer a.manager.Unlock()
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		http.Error(w, "正在退出", 409)
		return
	}
	a.jobs.Add(1)
	a.mu.Unlock()
	defer a.jobs.Done()
	switch q.Op {
	case "replica":
		report, e := a.replica(q)
		respond(w, report, e)
	case "catalog":
		images, e := a.getTools().catalog(q.OS)
		respond(w, images, e)
	case "scan", "create":
		report, e := a.syncInventory(q)
		respond(w, report, e)
	default:
		http.Error(w, "未知操作", 400)
	}
}

var iosName = regexp.MustCompile(`^[\pL\pN][\pL\pN _.-]*$`)
var androidName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)

func (q manageRequest) validate(ds map[string]device) error {
	if q.Pool && q.OS != "Android" {
		return errors.New("测试池仅支持 Android")
	}
	n := q.Name
	if utf8.RuneCountInString(n) > 48 || strings.HasSuffix(n, ".") || strings.TrimSpace(n) != n {
		return errors.New("名称限 1–48 个字符，末尾不能是空格或句点")
	}
	switch q.OS {
	case "iOS":
		if !iosName.MatchString(n) {
			return errors.New("名称请以文字或数字开头，可包含空格、点、横线和下划线")
		}
	case "Android":
		if !androidName.MatchString(n) || reserved.MatchString(n) {
			return errors.New("AVD 名称须以英文字母或数字开头，仅可用英文、数字、点、横线和下划线，不能使用系统保留名")
		}
	default:
		return errors.New("不支持该平台")
	}
	for _, d := range ds {
		if d.OS == q.OS && (strings.EqualFold(d.Name, n) || strings.EqualFold(d.AVD, n)) {
			return errors.New("此名称已存在，请换一个名称。已有设备不会被覆盖")
		}
	}
	return nil
}
func (q manageRequest) allowed(images []systemImage) bool {
	for _, i := range images {
		if i.ID == q.Image {
			for _, m := range i.Models {
				if q.Model == m.ID {
					return true
				}
			}
		}
	}
	return false
}
func (t tools) create(q manageRequest) (string, error) {
	images, err := t.catalog(q.OS)
	if err != nil {
		return "", err
	}
	if !q.allowed(images) {
		return "", errors.New("系统或机型已不可用，请重新加载可用配置")
	}
	if q.OS == "iOS" {
		b, err := run(60, t.Sim, "create", q.Name, q.Model, q.Image)
		if err != nil {
			return "", err
		}
		return "ios:" + strings.TrimSpace(string(b)), nil
	}
	if q.Pool {
		c, e := locateAVD(t)
		if e != nil {
			return "", e
		}
		return t.createSlot(c, q)
	}
	for _, suffix := range []string{".ini", ".avd"} {
		if _, e := os.Lstat(filepath.Join(avdHome(), q.Name+suffix)); !os.IsNotExist(e) {
			return "", errors.New("同名 AVD 文件已存在或目录不可访问，不会覆盖")
		}
	}
	c, err := locateAVD(t)
	if err != nil {
		return "", err
	}
	_, err = c.run(75, "create", "avd", "--name", q.Name, "--package", q.Image, "--device", q.Model)
	if err != nil {
		return "", err
	}
	return "android:" + q.Name, nil
}

func (a *deck) syncInventory(q manageRequest) (scanReport, error) {
	var report scanReport
	if q.Op == "scan" {
		// Re-detect missing tools on explicit import; never switch tools under live sessions.
		t := paths()
		a.mu.Lock()
		if a.tools.Sim == "" {
			a.tools.Sim = t.Sim
			a.tools.developer = t.developer
		}
		if a.tools.ADB == "" {
			a.tools.ADB = t.ADB
		}
		if a.tools.Emulator == "" {
			a.tools.Emulator = t.Emulator
		}
		a.mu.Unlock()
	}
	a.mu.Lock()
	before := a.devices
	a.mu.Unlock()
	iosErr, androidErr := a.rescan()
	if q.Op == "create" {
		if q.OS == "iOS" && iosErr != nil || q.OS == "Android" && androidErr != nil {
			return report, errors.New("无法确认已有设备，请检查开发工具并重新扫描后再创建")
		}
		a.mu.Lock()
		err := q.validate(a.devices)
		closing := a.closing
		a.mu.Unlock()
		if err != nil {
			return report, err
		}
		if closing {
			return report, errors.New("正在退出")
		}
		report.Created, err = a.getTools().create(q)
		if err != nil {
			return report, err
		}
		a.rescan()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	report.Warnings = a.warnings
	for id, d := range a.devices {
		if _, ok := before[id]; !ok {
			report.Added++
		}
		if d.OS == "iOS" {
			report.IOS++
		} else {
			report.Android++
		}
		if id == report.Created {
			report.Tablet = d.Tablet
		}
	}
	return report, nil
}
