package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestNodeCLI(t *testing.T) {
	for _, args := range []string{"node", "node --list --device A", "node --device A --device A", "node --minutes 20 --device A", "node --device *", "node --port 70000 --device A", "node --host 0.0.0.0", "node --write"} {
		var out bytes.Buffer
		if run(context.Background(), strings.Fields(args), strings.NewReader(""), &out) == nil {
			t.Fatal(args)
		}
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"node", "--help"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), "group") {
		t.Fatal(err)
	}
}
