package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"simdeck/internal/config"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
)

func showWindow(url string) {
	user := syscall.NewLazyDLL("user32.dll")
	lang, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
	chinese.Store(lang&0x3ff == 4) // LANG_CHINESE, independent of region
	missing := func() {
		title, _ := syscall.UTF16PtrFromString("SimDeck")
		message := "Cannot open SimDeck. Check that Microsoft Edge WebView2 Runtime is installed."
		if chinese.Load() {
			message = "未能启动预览窗口，请检查 Microsoft Edge WebView2 Runtime 是否已安装。"
		}
		msg, _ := syscall.UTF16PtrFromString(message)
		user.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 16)
	}
	if v, e := webviewloader.GetInstalledVersion(); e != nil || v == "" {
		missing()
		return
	}
	user.NewProc("SetProcessDPIAware").Call()
	metric := user.NewProc("GetSystemMetrics")
	sw, _, _ := metric.Call(0)
	sh, _, _ := metric.Call(1)
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	scale := func(n uint) uint { return n * max(96, uint(dpi)) / 96 }
	w := webview.NewWithOptions(webview.WebViewOptions{AutoFocus: true, WindowOptions: webview.WindowOptions{
		Title: "SimDeck", Width: min(scale(1450), uint(sw)*9/10), Height: min(scale(960), uint(sh)*9/10), Center: true, IconId: 1,
	}})
	if w == nil {
		missing()
		return
	}
	defer w.Destroy()
	w.Bind("setDeckLanguage", func(language string) {
		chinese.Store(language == "zh-CN")
	})
	w.SetSize(int(min(scale(798), uint(sw)*9/10)), int(min(scale(572), uint(sh)*9/10)), webview.HintMin)
	if cfg, err := os.UserConfigDir(); err == nil {
		dir := filepath.Join(cfg, "SimDeck")
		file := filepath.Join(dir, "preferences.json")
		w.Bind("loadDeckPreferences", func() config.Preferences {
			var p config.Preferences
			if data, e := os.ReadFile(file); e == nil {
				json.Unmarshal(data, &p)
			}
			return p
		})
		w.Bind("saveDeckPreferences", func(p config.Preferences) error {
			if e := os.MkdirAll(dir, 0700); e != nil {
				return e
			}
			data, e := json.Marshal(p)
			if e != nil {
				return e
			}
			return config.Save(file, data)
		})
	}
	windowHandle.Store(uintptr(w.Window()))
	defer windowHandle.Store(0)
	w.Navigate(url)
	w.Run()
}

// The shell picker must run in a single-threaded apartment, not on WebView2's event loop.
var windowHandle atomic.Uintptr
var chinese atomic.Bool

func chooseFolder(title, start string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	shell := syscall.NewLazyDLL("shell32.dll")
	if hr, _, _ := ole.NewProc("OleInitialize").Call(0); int32(hr) < 0 {
		return "", errors.New("无法启动文件夹选择器")
	}
	defer ole.NewProc("OleUninitialize").Call()
	if !chinese.Load() {
		switch title {
		case "选择截屏文件夹":
			title = "Choose screenshot folder"
		case "选择录屏文件夹":
			title = "Choose recording folder"
		}
	}
	text, _ := syscall.UTF16PtrFromString(title)
	type browseInfo struct {
		owner, root     uintptr
		name, title     *uint16
		flags           uint32
		callback, param uintptr
		image           int32
	}
	display := make([]uint16, 260)
	info := browseInfo{owner: windowHandle.Load(), name: &display[0], title: text, flags: 0x51}
	pidl, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&info)))
	if pidl == 0 {
		return "", nil
	}
	defer ole.NewProc("CoTaskMemFree").Call(pidl)
	path := make([]uint16, 32768)
	ok, _, _ := shell.NewProc("SHGetPathFromIDListEx").Call(pidl, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)), 0)
	if ok == 0 {
		return "", errors.New("请选取文件系统中的目录")
	}
	return syscall.UTF16ToString(path), nil
}
