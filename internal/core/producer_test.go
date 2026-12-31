package core

import (
	"context"
	"encoding/binary"
	"io"
	"testing"
	"time"
)

// Exercise the actual native helper wire format without starting a simulator.
func pipeSource(t *testing.T) (*feed, io.Reader, func(byte)) {
	reqIn, reqOut := io.Pipe()
	dataIn, dataOut := io.Pipe()
	f := &feed{fast: &frameProcess{req: reqOut, data: dataIn}}
	t.Cleanup(func() { reqIn.Close(); dataOut.Close() })
	return f, reqIn, func(v byte) {
		var packet [44]byte
		binary.LittleEndian.PutUint32(packet[:], 40)
		copy(packet[4:], []byte{255, 216, 255, v})
		if _, err := dataOut.Write(packet[:]); err != nil {
			t.Fatal(err)
		}
	}
}
func TestProducerCancellation(t *testing.T) {
	f, req, reply := pipeSource(t)
	d := device{OS: "iOS"}
	done := make(chan error, 1)
	go func() { _, err := f.sample(t.Context(), tools{}, d, 480, false); done <- err }()
	if _, err := io.ReadFull(req, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	early := make(chan error, 1)
	go func() { _, err := f.sample(ctx, tools{}, d, 480, false); early <- err }()
	select {
	case err := <-early:
		if err != context.DeadlineExceeded {
			t.Error("expected cancellation", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("canceled reader blocked by another capture")
	}
	reply(1)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func awaitFlight(t *testing.T, f *feed, readers, waiting int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		f.mu.Lock()
		ok := f.running != nil && f.running.readers == readers && f.running.waiting == waiting
		f.mu.Unlock()
		if ok {
			return
		}
	}
	t.Fatal("capture reader count did not converge")
}

func TestProducerFanout(t *testing.T) {
	d := device{OS: "iOS"}
	for _, n := range []int{1, 2, 4, 8, 12, 16, 24, 32} {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		type src struct {
			f    *feed
			r    io.Reader
			send func(byte)
		}
		feeds := make([]src, n)
		var stats captureStats
		for i := range feeds {
			f, r, send := pipeSource(t)
			f.stats = &stats
			feeds[i] = src{f, r, send}
		}
		const clients = 4
		out := make(chan sample, n*clients)
		for _, s := range feeds {
			for j := 0; j < clients; j++ {
				go func() { frame, _ := s.f.sample(ctx, tools{}, d, 480, false); out <- frame }()
			}
		}
		for i, s := range feeds {
			awaitFlight(t, s.f, clients, 0)
			if _, err := io.ReadFull(s.r, make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
			s.send(byte(i))
		}
		seen := map[string]int{}
		for range n * clients {
			select {
			case frame := <-out:
				if frame.tag == "" {
					t.Fatal("no sample")
				}
				seen[frame.tag]++
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		cancel()
		if len(seen) != n || stats.reads.Load() != uint64(n) || stats.joined.Load() != uint64(n*(clients-1)) {
			t.Fatal(stats.snapshot())
		}
		for _, count := range seen {
			if count != clients {
				t.Fatal("cross-feed mixup")
			}
		}
		t.Logf("synthetic sources=%d requests=%d captures=%d shared=%d", n, n*clients, stats.reads.Load(), stats.joined.Load())
	}
}

func TestProducerFreshBarrierAndPeerCancel(t *testing.T) {
	f, req, send := pipeSource(t)
	d := device{OS: "iOS"}
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { _, err := f.sample(ctx, tools{}, d, 480, false); first <- err }()
	if _, err := io.ReadFull(req, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	second := make(chan sample, 1)
	go func() { s, _ := f.sample(t.Context(), tools{}, d, 480, false); second <- s }()
	guarded := make(chan sample, 1)
	go func() { s, _ := f.sample(t.Context(), tools{}, d, 0, true); guarded <- s }()
	awaitFlight(t, f, 2, 1)
	cancel()
	if <-first != context.Canceled {
		t.Fatal("canceled leader did not return")
	}
	send(1)
	s := <-second
	if len(s.data) < 4 || s.data[3] != 1 {
		t.Fatal("canceled another reader")
	}
	if _, err := io.ReadFull(req, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	send(2)
	g := <-guarded
	if len(g.data) < 4 || g.data[3] != 2 || g.tag == s.tag {
		t.Fatal("observation not refreshed")
	}
}

// On cancellation of the last reader, an unresponsive helper must not block
// subsequent frames until the four-second watchdog or poison the fast path.
func TestProducerAbandonedDriver(t *testing.T) {
	f, req, finish := pipeSource(t)
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := f.sample(ctx, tools{}, device{OS: "iOS"}, 480, false); result <- err }()
	if _, err := io.ReadFull(req, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	job := f.running
	f.mu.Unlock()
	cancel()
	if <-result != context.Canceled {
		t.Fatal("abandoned reader")
	}
	select {
	case <-job.done:
		if f.fast != nil || !f.retry.IsZero() {
			t.Fatal("aborted helper kept or fallback penalty")
		}
	case <-time.After(time.Second):
		finish(9)
		<-job.done
		t.Fatal("abandoned helper blocks next frames")
	}
}
