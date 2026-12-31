package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"simdeck/internal/core"
)

func TestCommandLine(t *testing.T) {
	for _, tc := range []struct {
		args string
		fail bool
		want string
	}{
		{"", false, "simdeck studio"}, {"--help", false, "127.0.0.1"}, {"--version", false, core.Version},
		{"studio --help", false, "no-open"}, {"desktop", true, ""}, {"studio --port 65536", true, ""},
		{"studio --port=-1", true, ""}, {"studio --host 0.0.0.0", true, ""}, {"studio unexpected", true, ""},
	} {
		var out bytes.Buffer
		err := run(context.Background(), strings.Fields(tc.args), strings.NewReader(""), &out)
		if (err != nil) != tc.fail || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%q: %v %q", tc.args, err, out.String())
		}
	}
}

func TestHelpLocalePrecedence(t *testing.T) {
	for _, tc := range []struct{ all, messages, lang, want string }{
		{"", "", "", "Standalone browser workspace"},
		{"", "", "zh_CN.UTF-8", "独立浏览器工作台"},
		{"", "fr_FR", "zh_CN.UTF-8", "Standalone browser workspace"},
		{"", "zh-Hans", "en_US.UTF-8", "独立浏览器工作台"},
		{"C", "zh_CN", "zh_CN", "Standalone browser workspace"},
		{"zh_TW", "en", "en", "独立浏览器工作台"},
	} {
		t.Setenv("LC_ALL", tc.all)
		t.Setenv("LC_MESSAGES", tc.messages)
		t.Setenv("LANG", tc.lang)
		if !strings.Contains(usage(), tc.want) {
			t.Errorf("unexpected help locale for %+v", tc)
		}
	}
}
