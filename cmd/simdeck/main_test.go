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
