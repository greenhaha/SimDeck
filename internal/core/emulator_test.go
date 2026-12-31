package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	wire "google.golang.org/protobuf/encoding/protowire"
)

const discoveryData = "port.serial=5554\r\navd.id=Test_1\r\ngrpc.port=8554\r\ngrpc.token=test-only==\r\n"

func localEmulator(t *testing.T) *emulator {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pid_1.ini")
	if err := os.WriteFile(path, []byte(discoveryData), 0600); err != nil {
		t.Fatal(err)
	}
	e := discoveryFile(path, device{AVD: "Test_1", Serial: "emulator-5554"})
	if e == nil {
		t.Fatal("missing emulator")
	}
	e.width, e.height = 100, 200
	return e
}

func TestDiscoveryRequiresMatchingDevice(t *testing.T) {
	e := localEmulator(t)
	if !e.current() || !strings.HasPrefix(e.url, "http://127.0.0.1:8554/") || e.bearer != "Bearer test-only==" {
		t.Fatal("discovery")
	}
	tr := e.client.Transport.(*http.Transport)
	if tr.Proxy != nil || !tr.Protocols.UnencryptedHTTP2() || e.client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("transport policy")
	}
	d := device{AVD: "Test_1", Serial: "emulator-5554"}
	for _, pair := range [][2]string{{"5554", "5556"}, {"Test_1", "Test_2"}, {"8554", "0"}, {"8554", "65536"}, {"8554", "5001/abc"}, {"test-only==", ""}} {
		if err := os.WriteFile(e.path, []byte(strings.ReplaceAll(discoveryData, pair[0], pair[1])), 0600); err != nil {
			t.Fatal(err)
		}
		if discoveryFile(e.path, d) != nil {
			t.Fatal("accepted invalid discovery", pair[0])
		}
	}
	if err := os.Remove(e.path); err != nil {
		t.Fatal(err)
	}
	if e.current() || e.touch(1, 1, 1) == nil {
		t.Fatal("stale endpoint")
	}
}

type fakeRPC func(r *http.Request) *http.Response

func (f fakeRPC) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func rpcReply(data []byte) *http.Response {
	b := make([]byte, 5)
	binary.BigEndian.PutUint32(b[1:], uint32(len(data)))
	return &http.Response{ProtoMajor: 2, StatusCode: 200, Header: http.Header{"Content-Type": {"application/grpc"}}, Trailer: http.Header{"Grpc-Status": {"0"}}, Body: io.NopCloser(bytes.NewReader(append(b, data...)))}
}

func TestRPCRejectBadReplies(t *testing.T) {
	e := localEmulator(t)
	for _, mutate := range []func(*http.Response){
		func(r *http.Response) { r.StatusCode = 403 },
		func(r *http.Response) { r.ProtoMajor = 1 },
		func(r *http.Response) { r.Header = nil },
		func(r *http.Response) { r.Trailer = nil },
		func(r *http.Response) { r.Trailer.Set("Grpc-Status", "7") },
		func(r *http.Response) { r.Body = io.NopCloser(bytes.NewReader([]byte{0, 0, 0, 0, 3, 0})) },
		func(r *http.Response) { r.Body = io.NopCloser(bytes.NewReader([]byte{1, 0, 0, 0, 0})) },
		func(r *http.Response) { r.Body = io.NopCloser(bytes.NewReader([]byte{0, 0, 0, 0, 0, 1})) },
		func(r *http.Response) { r.Body = io.NopCloser(bytes.NewReader([]byte{0, 255, 255, 255, 255})) },
	} {
		e.client.Transport = fakeRPC(func(r *http.Request) *http.Response { resp := rpcReply(nil); mutate(resp); return resp })
		if _, err := e.call(context.Background(), "getScreenshot", nil, nil, 8); err != errRPC {
			t.Fatal("accepted bad reply", err)
		}
	}
	if _, ok := fields([]byte{0x0a, 5, 0}); ok {
		t.Fatal("truncated protobuf")
	}
}

func fieldBytes(b []byte, key wire.Number, data []byte) []byte {
	return wire.AppendBytes(wire.AppendTag(b, key, wire.BytesType), data)
}

func TestEmulatorPreview(t *testing.T) {
	e := localEmulator(t)
	pixels := make([]byte, 100*200*4)
	format := number(number(number(nil, 1, 1), 3, 100), 4, 200)
	e.client.Transport = fakeRPC(func(r *http.Request) *http.Response {
		if !strings.HasSuffix(r.URL.Path, "/getScreenshot") || r.Header.Get("Authorization") != e.bearer {
			t.Error("request metadata")
		}
		return rpcReply(fieldBytes(fieldBytes(nil, 1, format), 4, pixels))
	})
	shot := func(force bool, wantFrame bool) {
		t.Helper()
		data, err := e.screenshot(context.Background(), 320, force)
		if err != nil || (data != nil) != wantFrame {
			t.Fatalf("shot %d, %v", len(data), err)
		}
		if wantFrame {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != 100 || cfg.Height != 200 {
				t.Fatal(cfg, err)
			}
		}
	}
	shot(false, true)
	shot(false, false)
	shot(true, true)
	shot(false, false)
	pixels[len(pixels)-1] = 255
	shot(false, true)
	shot(false, false)
	valid := format
	for _, bad := range [][]byte{fieldBytes(nil, 2, number(nil, 1, 1)), fieldBytes(nil, 7, []byte{8, 1}), number(nil, 3, 9000), number(nil, 8, 1)} {
		format = append(bytes.Clone(valid), bad...)
		if _, err := e.screenshot(context.Background(), 320, true); err == nil {
			t.Fatal("unexpected panel accepted")
		}
	}
	format = valid
	pixels = pixels[1:]
	if _, err := e.screenshot(context.Background(), 320, true); err == nil {
		t.Fatal("truncated pixels")
	}
}

func TestAndroidTouchOwnership(t *testing.T) {
	e := localEmulator(t)
	var got [][3]int
	e.client.Transport = fakeRPC(func(r *http.Request) *http.Response {
		b, err := io.ReadAll(r.Body)
		if err != nil || len(b) < 5 || !strings.HasSuffix(r.URL.Path, "/sendTouch") {
			t.Error("bad touch")
			return rpcReply(nil)
		}
		event, ok := fields(b[5:])
		p, valid := fields(event.b[1])
		if !ok || !valid || p.n[3] != 73 {
			t.Error("bad point")
		}
		got = append(got, [3]int{int(p.n[1]), int(p.n[2]), int(p.n[4])})
		return rpcReply(nil)
	})
	f, c := &feed{}, &controller{}
	defer c.close()
	f.channel.Store(e)
	send := func(op string, ok bool, points ...int) {
		t.Helper()
		if err := c.androidTouch(f, action{Op: op, Points: points}); (err == nil) != ok {
			t.Fatal(op, err)
		}
	}
	send("move", false, 20, 30)
	send("down", false, 100, 20)
	send("down", true, 1, 2)
	send("move", true, 3, 4)
	send("up", true, 5, 6)
	send("release", true)
	send("down", true, 7, 8)
	f.channel.Store(localEmulator(t))
	send("move", false, 9, 10)
	send("release", true)
	want := [][3]int{{1, 2, 512}, {3, 4, 512}, {5, 6, 0}, {7, 8, 512}, {7, 8, 0}}
	if !reflect.DeepEqual(got, want) || c.lift != nil || c.finger != nil {
		t.Fatal(got)
	}
	f.channel.Store(e)
	e.client.Transport = fakeRPC(func(*http.Request) *http.Response { r := rpcReply(nil); r.Trailer.Set("Grpc-Status", "7"); return r })
	send("down", false, 10, 20)
	if !e.failed.Load() || c.finger != nil {
		t.Fatal("input failure was ignored")
	}
}

func TestSharedPixelHandleAndFallback(t *testing.T) {
	t.Setenv("SIMDECK_MMAP", "0")
	if !localEmulator(t).inlineOnly {
		t.Fatal("MMAP must be opt in")
	}
	t.Setenv("SIMDECK_MMAP", "1")
	e := localEmulator(t)
	if e.inlineOnly {
		t.Fatal("MMAP opt in ignored")
	}
	const name = "/sd-test"
	buf := make([]byte, 100*200*4)
	released, calls := 0, 0
	e.region = &pixelRegion{name: name, buf: buf, release: func() { released++ }}
	e.client.Transport = fakeRPC(func(r *http.Request) *http.Response {
		calls++
		b, _ := io.ReadAll(r.Body)
		req, _ := fields(b[5:])
		format := number(number(number(nil, 1, 1), 3, 100), 4, 200)
		if calls <= 3 {
			tr, _ := fields(req.b[6])
			if string(tr.b[2]) != name || tr.n[1] != 1 {
				t.Error("wrong transport")
			}
			reply := req.b[6]
			if calls == 3 {
				reply = fieldBytes(number(nil, 1, 1), 2, []byte("other"))
			}
			return rpcReply(fieldBytes(nil, 1, fieldBytes(format, 6, reply)))
		}
		if len(req.b[6]) != 0 {
			t.Error("should use inline now")
		}
		return rpcReply(fieldBytes(fieldBytes(nil, 1, format), 4, buf))
	})
	for i, want := range []bool{true, false, true, false} {
		frame, err := e.screenshot(context.Background(), 100, false)
		if err != nil || (len(frame) > 0) != want {
			t.Fatal(i, err, len(frame))
		}
	}
	e.unmap()
	if !e.inlineOnly || released != 1 || calls != 5 {
		t.Fatal(e.inlineOnly, released, calls)
	}
}
