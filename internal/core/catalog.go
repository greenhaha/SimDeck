package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

type profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Tablet bool   `json:"tablet,omitempty"`
}
type systemImage struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Models []profile `json:"models"`
}

func iosImages(b []byte) ([]systemImage, error) {
	var l struct {
		Runtimes []struct {
			Identifier, Name     string
			IsAvailable          bool
			SupportedDeviceTypes []struct{ Identifier, Name, ProductFamily string }
		}
	}
	if e := json.Unmarshal(b, &l); e != nil {
		return nil, e
	}
	var rows []systemImage
	for _, r := range l.Runtimes {
		if !r.IsAvailable || !strings.Contains(r.Identifier, ".SimRuntime.iOS-") {
			continue
		}
		item := systemImage{ID: r.Identifier, Name: r.Name}
		for _, m := range r.SupportedDeviceTypes {
			if !strings.Contains(m.Identifier, ".SimDeviceType.") || !(m.ProductFamily == "iPhone" || m.ProductFamily == "iPad") {
				continue
			}
			item.Models = append(item.Models, profile{m.Identifier, m.Name, m.ProductFamily == "iPad"})
		}
		if len(item.Models) > 0 {
			if len(item.Models) == 1 {
				item.Name += " · " + item.Models[0].Name
			}
			rows = append(rows, item)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (len(rows[i].Models) == 1) != (len(rows[j].Models) == 1) {
			return len(rows[i].Models) > 1
		}
		return rows[i].Name > rows[j].Name
	})
	if len(rows) == 0 {
		return nil, errors.New("未找到可用的 iOS 系统与机型。请在 Xcode → Settings → Components 中安装 iOS Simulator 运行时")
	}
	return rows, nil
}

// Run the SDK entry point directly: names and package IDs never enter a shell
// (including cmd.exe on Windows). Resolve a JBR even when Finder omits JAVA_HOME.
type avdTool struct{ root, toolsDir, java, home string }

func locateAVD(t tools) (avdTool, error) {
	var c avdTool
	if t.Emulator == "" || t.ADB == "" {
		return c, errors.New("请在 Android Studio → SDK Manager 中安装 Android Emulator 和 Platform-Tools")
	}
	c.root = filepath.Dir(filepath.Dir(t.Emulator))
	dirs, _ := filepath.Glob(filepath.Join(c.root, "cmdline-tools", "*"))
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, p := range append([]string{filepath.Join(c.root, "cmdline-tools", "latest")}, dirs...) {
		if st, e := os.Stat(filepath.Join(p, "lib", "avdmanager-classpath.jar")); e == nil && !st.IsDir() {
			c.toolsDir = p
			break
		}
	}
	if c.toolsDir == "" {
		return c, errors.New("请在 SDK Manager → SDK Tools 中安装 Android SDK Command-line Tools (latest)")
	}
	homes := []string{os.Getenv("JAVA_HOME")}
	name := "java"
	if runtime.GOOS == "windows" {
		name += ".exe"
		homes = append(homes, filepath.Join(os.Getenv("ProgramFiles"), "Android", "Android Studio", "jbr"))
	} else {
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			homes = append(homes, filepath.Join(dir, "Android Studio.app", "Contents", "jbr", "Contents", "Home"))
		}
	}
	for _, dir := range homes {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, "bin", name)
		if fi, e := os.Stat(path); e == nil && !fi.IsDir() {
			c.java = path
			break
		}
	}
	if c.java == "" {
		c.java, _ = exec.LookPath(name)
	}
	if !filepath.IsAbs(c.java) {
		return c, errors.New("未找到 Java，请安装 Android Studio 或设置 JAVA_HOME 后重新打开 SimDeck")
	}
	return c, nil
}
func (c avdTool) run(seconds int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	base := []string{"-Dcom.android.sdkmanager.toolsdir=" + c.toolsDir, "-Duser.language=en", "-Dfile.encoding=UTF-8", "-cp", filepath.Join(c.toolsDir, "lib", "avdmanager-classpath.jar"), "com.android.sdklib.tool.AvdManagerCli"}
	cmd := command(ctx, c.java, append(base, args...)...)
	cmd.Env = append(os.Environ(), "ANDROID_HOME="+c.root, "ANDROID_SDK_ROOT="+c.root)
	if c.home != "" {
		cmd.Env = append(cmd.Env, "ANDROID_AVD_HOME="+c.home)
	}
	cmd.Stdin = strings.NewReader("no\n")
	var errlog bytes.Buffer
	cmd.Stderr = &errlog
	b, e := cmd.Output()
	if ctx.Err() != nil {
		return nil, errors.New("Android SDK 响应超时，请先重新扫描并检查设备是否已生成")
	}
	if e != nil {
		msg := strings.TrimSpace(errlog.String())
		if msg == "" {
			msg = string(b)
		}
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return nil, fmt.Errorf("avdmanager 执行失败，请检查 SDK、Java 和磁盘空间：%s", short(msg))
	}
	return b, nil
}

var modelRE = regexp.MustCompile(`(?m)^id:\s*[0-9]+\s+or\s+"([A-Za-z0-9_.-]+)"\s+Name:\s*([^\r\n]+)`)
var imageRE = regexp.MustCompile(`^android-[0-9]+(?:\.[0-9]+)?(?:-ext[0-9]+)?$`)

func androidModels(b []byte) []profile {
	var list []profile
	for _, m := range modelRE.FindAllStringSubmatch(string(b), -1) {
		id := m[1]
		if !(strings.HasPrefix(id, "pixel") || strings.HasPrefix(id, "Nexus") || strings.HasPrefix(id, "medium_phone") || strings.HasPrefix(id, "small_phone") || strings.HasPrefix(id, "resizable")) || strings.Contains(id, "watch") {
			continue
		}
		list = append(list, profile{id, strings.TrimSpace(m[2]), strings.Contains(id, "tablet")})
	}
	return list
}
func androidImages(root, arch string, models []profile) []systemImage {
	abi := "x86_64"
	if arch == "arm64" {
		abi = "arm64-v8a"
	}
	base := filepath.Join(root, "system-images")
	matches, _ := filepath.Glob(filepath.Join(base, "*", "*", abi, "source.properties"))
	var list []systemImage
	tags := map[string]string{"default": "AOSP", "google_apis": "Google APIs", "google_apis_playstore": "Google Play", "google_apis_ps16k": "Google APIs · 16 KB", "google_apis_playstore_ps16k": "Google Play · 16 KB", "google_apis_tablet": "Google APIs · 平板"}
	for _, p := range matches {
		dir := filepath.Dir(p)
		tag := filepath.Base(filepath.Dir(dir))
		api := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		if tags[tag] == "" || !imageRE.MatchString(api) {
			continue
		}
		if st, e := os.Stat(filepath.Join(dir, "system.img")); e != nil || !st.Mode().IsRegular() {
			continue
		}
		list = append(list, systemImage{strings.Join([]string{"system-images", api, tag, abi}, ";"), "API " + strings.TrimPrefix(api, "android-") + " · " + tags[tag] + " · " + abi, models})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Name > list[j].Name })
	return list
}
func (t tools) catalog(platform string) ([]systemImage, error) {
	switch platform {
	case "iOS":
		if runtime.GOOS != "darwin" || t.Sim == "" {
			return nil, errors.New("请先安装完整的 Xcode，并在 Settings → Locations 中选择 Command Line Tools")
		}
		b, e := run(15, t.Sim, "list", "runtimes", "-j")
		if e != nil {
			return nil, e
		}
		return iosImages(b)
	case "Android":
		c, e := locateAVD(t)
		if e != nil {
			return nil, e
		}
		images := androidImages(c.root, runtime.GOARCH, nil)
		if len(images) == 0 {
			return nil, errors.New("未找到与本机架构匹配的 Android 手机系统镜像，请在 SDK Manager → SDK Platforms 中展开 Show Package Details，安装 Google APIs 或 Google Play 镜像")
		}
		b, e := c.run(18, "list", "device")
		if e != nil {
			return nil, e
		}
		models := androidModels(b)
		if len(models) == 0 {
			return nil, errors.New("没有可用的 Android 手机配置，请检查 SDK Command-line Tools 版本")
		}
		for i := range images {
			images[i].Models = models
		}
		return images, nil
	}
	return nil, errors.New("不支持该平台")
}
