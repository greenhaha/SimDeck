package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Explicit local opt-in only. Never resolve an executable from the working
// directory or from arguments supplied by a desktop/MCP client.
func idbPath() string {
	path := os.Getenv("SIMDECK_IDB")
	if runtime.GOOS != "darwin" || !filepath.IsAbs(path) {
		return ""
	}
	if st, e := os.Stat(path); e != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return ""
	}
	return path
}
func inspectIOS(ctx context.Context, d device) ([]node, error) {
	path := idbPath()
	if path == "" {
		return nil, errors.New("iOS 控件树需要本机 idb：请设置 SIMDECK_IDB 为可信可执行文件的绝对路径，或使用画面检查")
	}
	b, err := outputBound(ctx, 4<<20, path, "ui", "describe-all", "--udid", d.Serial, "--json")
	if err != nil {
		return nil, errors.New("读取 iOS 控件超时或失败，请检查 idb 和本机 companion 连接")
	}
	return iosNodes(b)
}

var badAX = errors.New("idb 控件数据为空、过大或格式不受支持")

func iosNodes(b []byte) ([]node, error) {
	var data any
	if len(b) > 4<<20 || json.Unmarshal(b, &data) != nil {
		return nil, badAX
	}
	var result []node
	count := 0
	var walk func(any, int) error
	walk = func(v any, depth int) error {
		if depth > 48 {
			return badAX
		}
		switch entry := v.(type) {
		case []any:
			for _, item := range entry {
				if e := walk(item, depth+1); e != nil {
					return e
				}
			}
		case map[string]any:
			count++
			if count > 1500 {
				return badAX
			}
			str := func(keys ...string) string {
				for _, k := range keys {
					if s, ok := entry[k].(string); ok && s != "" {
						return s
					}
				}
				return ""
			}
			for _, k := range []string{"type", "role", "subrole", "role_description", "AXRole", "AXSubrole", "AXRoleDescription", "class", "AXTraits", "AXSecure", "isSecure", "secure", "password", "isSecureTextEntry"} {
				if x, ok := entry[k]; ok {
					label := strings.ToLower(fmt.Sprint(x))
					if strings.Contains(label, "secure") || strings.Contains(label, "password") || strings.Contains(label, "密码") || label == "true" || label == "1" {
						return nil
					}
				}
			}
			n := node{Text: str("AXValue", "value"), Label: str("AXLabel", "label"), Resource: str("AXUniqueId", "identifier", "accessibilityIdentifier")}
			role := strings.ToLower(str("type", "role", "AXRole"))
			n.viewport = role == "application" || role == "axapplication" || role == "window" || role == "axwindow"
			n.blocked = entry["enabled"] == false || entry["isEnabled"] == false || entry["hidden"] == true || entry["visible"] == false
			if f, ok := entry["frame"].(map[string]any); ok {
				x, a := f["x"].(float64)
				y, c := f["y"].(float64)
				w, d := f["width"].(float64)
				h, e := f["height"].(float64)
				if a && c && d && e && w >= 0 && h >= 0 {
					n.Bounds = fmt.Sprintf("[%.2f,%.2f][%.2f,%.2f]", x, y, x+w, y+h)
				}
			}
			if n.viewport || n.Text != "" || n.Resource != "" || n.Label != "" {
				result = append(result, n)
			}
			for _, k := range []string{"children", "AXChildren"} {
				if c := entry[k]; c != nil {
					if e := walk(c, depth+1); e != nil {
						return e
					}
				}
			}
		default:
			return badAX
		}
		return nil
	}
	if walk(data, 0) != nil || len(result) == 0 {
		return nil, badAX
	}
	return result, nil
}
