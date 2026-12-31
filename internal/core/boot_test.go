package core

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func bootTest(t *testing.T) *deck {
	a := newDeck(tools{}, t.TempDir())
	for i := 0; i < 32; i++ {
		id := fmt.Sprint(i)
		a.devices[id] = device{ID: id, Name: id, State: "off"}
	}
	a.boot.pressure = func(device) string { return "" }
	t.Cleanup(a.shutdown)
	return a
}
func TestBootQueueLifetime(t *testing.T) {
	a := bootTest(t)
	started := make(chan string, 4)
	allow := make(chan struct{}, 3)
	a.boot.launch = func(ctx context.Context, d device, q action) error {
		if !q.Headless || q.ID != d.ID {
			t.Error("options lost")
		}
		started <- d.ID
		select {
		case <-allow:
		case <-ctx.Done():
		}
		return nil
	}
	if a.enqueue(action{IDs: []string{"1", "1"}}) == nil || a.enqueue(action{IDs: []string{"1", "bad"}}) == nil {
		t.Fatal("partial batch")
	}
	if e := a.enqueue(action{IDs: []string{"1", "2", "3"}, Headless: true}); e != nil {
		t.Fatal(e)
	}
	if got := <-started; got != "1" {
		t.Fatal(got)
	}
	if a.unqueue("1") == nil || a.unqueue("2") != nil || a.enqueue(action{ID: "3"}) == nil {
		t.Fatal("invalid cancellation or duplicate")
	}
	select {
	case <-started:
		t.Fatal("overlapping boots")
	case <-time.After(25 * time.Millisecond):
	}
	allow <- struct{}{}
	if got := <-started; got != "3" {
		t.Fatal(got)
	}
	allow <- struct{}{}
	a.jobs.Wait()
	if len(a.boot.list) != 0 || a.boot.cancel != nil {
		t.Fatal("leak")
	}
}
func TestBootPressureAndExit(t *testing.T) {
	a := bootTest(t)
	blocked := make(chan struct{}, 1)
	a.boot.pressure = func(device) string {
		select {
		case blocked <- struct{}{}:
		default:
		}
		return "waiting"
	}
	a.boot.launch = func(context.Context, device, action) error { t.Error("started under pressure"); return nil }
	if e := a.enqueue(action{IDs: []string{"1", "2"}}); e != nil {
		t.Fatal(e)
	}
	<-blocked
	deadline := time.Now().Add(2 * time.Second)
	for {
		waiting := false
		for _, d := range a.snapshot().(map[string]any)["devices"].([]device) {
			if d.ID == "1" && d.Queue == 1 && d.Wait == "waiting" {
				waiting = true
			}
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing pressure status")
		}
		time.Sleep(time.Millisecond)
	}
	if e := a.unqueue("1"); e != nil {
		t.Fatal(e)
	}
	a.shutdown()
	if a.enqueue(action{ID: "1"}) == nil {
		t.Fatal("admission after shutdown")
	}
}
func TestBootUnknownDoesNotCascade(t *testing.T) {
	a := bootTest(t)
	var n atomic.Int32
	a.boot.launch = func(context.Context, device, action) error { n.Add(1); return errReady }
	if e := a.enqueue(action{IDs: []string{"1", "2", "3"}}); e != nil {
		t.Fatal(e)
	}
	a.jobs.Wait()
	if n.Load() != 1 || len(a.notices) != 1 {
		t.Fatal(n.Load(), a.notices)
	}
}

func TestBootMemory(t *testing.T) {
	for raw, want := range map[string]uint64{"2048": 2048, " 2g ": 2048, "2GiB": 2048, "3072M": 3072, "512MB": 512, "3072MiB": 3072, "": 0, "-1": 0, "0": 0, "2T": 0, "999999999999999G": 0} {
		if got := ramMiB(raw); got != want {
			t.Errorf("%q: %d != %d", raw, got, want)
		}
	}
	a := bootTest(t)
	targets := []target{{ID: "1"}, {ID: "2"}}
	v, e := a.capacity(targets)
	if e != nil || v.(map[string]any)["need"] != uint64(5120) {
		t.Fatal(v, e)
	}
	if _, e = a.capacity(append(targets, targets[0])); e == nil {
		t.Error("duplicate")
	}
}
