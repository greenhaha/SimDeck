package core

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func competingDeck(t *testing.T, dir string) *deck {
	t.Helper()
	a := newDeck(tools{}, dir)
	t.Cleanup(a.shutdown)
	a.devices["A"] = device{ID: "A", Serial: "sim-A", OS: "iOS", State: "on", Session: "gen"}
	return a
}

func requestWrite(ids ...string) labRequest {
	q := labRequest{Op: "grant", Scopes: []string{"screen"}, Write: true}
	for _, id := range ids {
		q.Targets = append(q.Targets, target{id, "gen"})
	}
	return q
}

func TestCompetingWriters(t *testing.T) {
	dir := t.TempDir()
	a, b := competingDeck(t, dir), competingDeck(t, dir)
	q := requestWrite("A")
	if _, e := a.authorize(q); e != nil {
		t.Fatal(e)
	}
	if _, e := b.authorize(q); e == nil {
		t.Fatal("double admission: second writer granted for same device")
	}
	q.Write = false
	if _, e := b.authorize(q); e != nil {
		t.Fatal(e)
	}
	if _, e := a.authorize(labRequest{Op: "revoke"}); e != nil {
		t.Fatal(e)
	}
	q.Write = true
	if _, e := b.authorize(q); e != nil {
		t.Fatal(e)
	}
}

func TestWriterProcessDeath(t *testing.T) {
	if dir := os.Getenv("SIMDECK_TEST_OWNER_DIR"); dir != "" {
		a := competingDeck(t, dir)
		if _, err := a.authorize(requestWrite("A")); err != nil {
			t.Fatal(err)
		}
		fmt.Println("locked")
		io.Copy(io.Discard, os.Stdin)
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWriterProcessDeath$")
	cmd.Env = append(os.Environ(), "SIMDECK_TEST_OWNER_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "locked\n" {
		t.Fatalf("child did not lock: %q", line)
	}
	b := competingDeck(t, dir)
	q := requestWrite("A")
	if _, err = b.authorize(q); !errors.Is(err, writerBusy) {
		t.Fatalf("second process got %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if _, err = b.authorize(q); err != nil {
		t.Fatalf("stale lock after kill: %v", err)
	}
}

func TestWriterBoundariesAndRollback(t *testing.T) {
	dir := t.TempDir()
	a, b, c := competingDeck(t, dir), competingDeck(t, dir), competingDeck(t, dir)
	for _, d := range []*deck{b, c} {
		d.devices["B"] = device{ID: "B", Serial: "sim-B", OS: "iOS", State: "on", Session: "gen"}
	}
	if _, err := a.authorize(requestWrite("A")); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"home", "key", "tap", "swipe", "down", "record", "stop"} {
		if _, err := b.act(action{ID: "A", Serial: "sim-A", Session: "gen", Op: op}); !errors.Is(err, writerBusy) {
			t.Fatalf("%s: %v", op, err)
		}
	}
	if _, err := b.reserveReplay(requestWrite("A").Targets); !errors.Is(err, writerBusy) {
		t.Fatalf("replay: %v", err)
	}
	read := requestWrite("B")
	read.Write = false
	if _, err := b.authorize(read); err != nil {
		t.Fatal(err)
	}
	prev := b.lab.grant
	if _, err := b.authorize(requestWrite("A", "B")); !errors.Is(err, writerBusy) || b.lab.grant != prev {
		t.Fatalf("replacement not atomic: %v", err)
	}
	if _, err := c.authorize(requestWrite("B")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.authorize(requestWrite("A")); err != nil {
		t.Fatal(err)
	}
	release, err := a.writers.claim(a.devices["A"])
	if err != nil {
		t.Fatal(err)
	}
	a.authorize(labRequest{Op: "lock"})
	if _, err := b.authorize(requestWrite("A")); !errors.Is(err, writerBusy) {
		t.Fatal("early unlock during I/O")
	}
	release()
	release()
	if _, err = b.authorize(requestWrite("A")); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.assignSessionsLocked(map[string]device{})
	b.mu.Unlock()
	if _, err = c.authorize(requestWrite("A", "B")); err != nil {
		t.Fatal(err)
	}
}

func TestWriterKeysAndFailClosed(t *testing.T) {
	p, q := writerPool{root: t.TempDir()}, writerPool{}
	q.root = p.root
	d := device{OS: "Android", AVD: "pixel_A", Serial: "emulator-5554"}
	release, err := p.claim(d)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, other := range []device{{OS: "Android", AVD: "Pixel_A", Serial: "emulator-5560"}, {OS: "Android", AVD: "other", Serial: d.Serial}} {
		if _, err = q.claim(other); !errors.Is(err, writerBusy) || len(q.holds) > 0 {
			t.Fatal("alias or rollback", err)
		}
	}
	q.root = filepath.Join(q.root, "bad")
	if err := os.WriteFile(q.root, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = q.claim(d); err == nil {
		t.Fatal("unavailable storage accepted")
	}
}

func TestWriterExpiryNoBrowser(t *testing.T) {
	dir := t.TempDir()
	a, b := competingDeck(t, dir), competingDeck(t, dir)
	for _, minutes := range []int{-1, 1, 5, 10, 15, 16} {
		q := requestWrite("A")
		q.Minutes = minutes
		_, err := a.authorize(q)
		expected := minutes == 1 || minutes == 5 || minutes == 15
		if (err == nil) != expected {
			t.Fatalf("minutes=%d: %v", minutes, err)
		}
		if expected && time.Until(a.lab.grant.expires).Round(time.Minute) != time.Duration(minutes)*time.Minute {
			t.Fatal("incorrect TTL")
		}
	}
	a.authorize(labRequest{Op: "revoke"})
	a.mu.Lock()
	g := &grant{write: true, targets: map[string]string{"A": "gen"}, expires: time.Now().Add(30 * time.Millisecond)}
	err := a.reserveLocked(g)
	a.lab.grant = g
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if _, err = b.authorize(requestWrite("A")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timer leaked lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWriterHumanInterruptsBusyChannel(t *testing.T) {
	dir := t.TempDir()
	a, b := competingDeck(t, dir), competingDeck(t, dir)
	if _, err := a.authorize(requestWrite("A")); err != nil {
		t.Fatal(err)
	}
	d := a.devices["A"]
	release, err := a.writers.claim(d)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	c := a.controllerLocked(d)
	c.mu.Lock()
	actionErr := a.control(action{ID: d.ID, Session: d.Session, Serial: d.Serial, Op: "down"})
	c.mu.Unlock()
	if actionErr == nil || a.lab.grant != nil {
		t.Fatal("manual input must stop subsequent Agent actions even when dispatch is busy")
	}
	if _, err := b.authorize(requestWrite("A")); !errors.Is(err, writerBusy) {
		t.Fatal("interrupted in-flight dispatch released too early", err)
	}
	release()
	if _, err := b.authorize(requestWrite("A")); err != nil {
		t.Fatal(err)
	}
}
