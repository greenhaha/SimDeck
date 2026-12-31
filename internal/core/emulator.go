package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	wire "google.golang.org/protobuf/encoding/protowire"
)

// Optional local Android Emulator fast path. The SDK supplies discovery files
// and emulator/lib/emulator_controller.proto. Never enable an insecure server,
// accept endpoints from the UI, follow redirects or expose discovery credentials.
type emulator struct {
	client            *http.Client
	url, bearer, path string
	info              os.FileInfo
	width, height     int
	failed            atomic.Bool
	// Only the frame reader touches these two alternating buffers.
	scratch, previous, backing []byte
	region                     *pixelRegion
	inlineOnly                 bool
}

var errRPC = errors.New("本地模拟器快速通道不可用")

func discoveryFile(path string, d device) *emulator {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	cfg := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			cfg[k] = strings.TrimSpace(v)
		}
	}
	port, e := strconv.ParseUint(cfg["grpc.port"], 10, 16)
	if e != nil || port < 1024 || cfg["grpc.token"] == "" || !validAVD(d.AVD) || cfg["avd.id"] != d.AVD || !serialRE.MatchString(d.Serial) || "emulator-"+cfg["port.serial"] != d.Serial {
		return nil
	}
	protocols := &http.Protocols{}
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols, IdleConnTimeout: 15 * time.Second, DisableCompression: true}
	// Keep the proven inline path as default: faster raw capture did not
	// consistently improve presentation cadence in a two-device WebKit view.
	return &emulator{path: path, info: info, inlineOnly: os.Getenv("SIMDECK_MMAP") != "1", client: &http.Client{Transport: transport, Timeout: 1200 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		url: "http://127.0.0.1:" + strconv.Itoa(int(port)) + "/android.emulation.control.EmulatorController/", bearer: "Bearer " + cfg["grpc.token"]}
}
func discover(ctx context.Context, d device) *emulator {
	root := os.TempDir()
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		root = filepath.Join(home, "Library", "Caches", "TemporaryItems")
	}
	paths, _ := filepath.Glob(filepath.Join(root, "avd", "running", "pid_*.ini"))
	for _, path := range paths {
		e := discoveryFile(path, d)
		if e == nil {
			continue
		}
		data, err := e.call(ctx, "getDisplayConfigurations", nil, nil, 65536)
		if err == nil {
			config, ok := fields(data)
			screen, valid := fields(config.b[1])
			w, h := screen.n[1], screen.n[2]
			if ok && valid && screen.n[5] == 0 && w >= 100 && h >= 100 && w <= 16384 && h <= 16384 {
				e.width, e.height = int(w), int(h)
				return e
			}
		}
		e.client.CloseIdleConnections()
	}
	return nil
}
func (e *emulator) current() bool {
	info, err := os.Lstat(e.path)
	return err == nil && os.SameFile(info, e.info) && info.ModTime() == e.info.ModTime()
}

// Three unary methods, no streaming backlog. The HTTP/2 connection multiplexes
// touch with capture; the latter never holds the controller lock.
func (e *emulator) call(ctx context.Context, method string, payload, buf []byte, limit int) ([]byte, error) {
	msg := make([]byte, 5, len(payload)+5)
	binary.BigEndian.PutUint32(msg[1:], uint32(len(payload)))
	req, err := http.NewRequestWithContext(ctx, "POST", e.url+method, bytes.NewReader(append(msg, payload...)))
	if err != nil {
		return nil, errRPC
	}
	req.Header.Set("Authorization", e.bearer)
	req.Header.Set("Te", "trailers")
	req.Header.Set("Content-Type", "application/grpc")
	r, err := e.client.Do(req)
	if err != nil {
		return nil, errRPC
	}
	defer r.Body.Close()
	var header [5]byte
	if r.StatusCode != 200 || r.ProtoMajor != 2 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
		return nil, errRPC
	}
	if _, err = io.ReadFull(r.Body, header[:]); err != nil || header[0] != 0 {
		return nil, errRPC
	}
	n := int(binary.BigEndian.Uint32(header[1:]))
	if n < 0 || n > limit {
		return nil, errRPC
	}
	if cap(buf) < n {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	if _, err = io.ReadFull(r.Body, buf); err != nil {
		return nil, errRPC
	}
	// Require exactly one response AND a successful gRPC status in trailers.
	if n, err := io.ReadFull(r.Body, header[:1]); n != 0 || err != io.EOF || r.Trailer.Get("Grpc-Status") != "0" {
		return nil, errRPC
	}
	return buf, nil
}

// Only the first eight fields of the SDK messages are relevant. Check wire
// framing even for unknown fields. Slices borrow the unary response buffer.
type messageFields struct {
	n [9]uint64
	b [9][]byte
}

func fields(data []byte) (m messageFields, ok bool) {
	for len(data) > 0 {
		num, typ, size := wire.ConsumeField(data)
		if size < 0 {
			return m, false
		}
		if num > 0 && num < 9 {
			_, _, offset := wire.ConsumeTag(data)
			switch typ {
			case wire.VarintType:
				m.n[num], _ = wire.ConsumeVarint(data[offset:size])
			case wire.BytesType:
				if m.b[num] == nil {
					m.b[num], _ = wire.ConsumeBytes(data[offset:size])
				}
			}
		}
		data = data[size:]
	}
	return m, true
}
func number(b []byte, key wire.Number, v int) []byte {
	return wire.AppendVarint(wire.AppendTag(b, key, wire.VarintType), uint64(v))
}

func (e *emulator) screenshot(ctx context.Context, edge int, force bool) ([]byte, error) {
	if e.failed.Load() || !e.current() {
		return nil, errRPC
	}
	short := min(e.width, e.height)
	edge = min(edge, short)
	w, h := e.width*edge/short, e.height*edge/short
	if w*h > 4000000 {
		return nil, errRPC
	}
	format := number(number(number(nil, 1, 1), 3, w), 4, h) // RGBA8888
	// One synchronous writer per feed. The next RPC is not issued until
	// comparison and JPEG encoding are complete. Never publish borrowed pixels.
	n := w * h * 4
	if !e.inlineOnly && (e.region == nil || len(e.region.buf) < n) {
		e.unmap()
		e.region = newPixels(n)
		e.inlineOnly = e.region == nil
	}
	request := format
	if p := e.region; p != nil {
		tr := wire.AppendString(wire.AppendTag(number(nil, 1, 1), 2, wire.BytesType), p.name)
		request = wire.AppendBytes(wire.AppendTag(append([]byte(nil), format...), 6, wire.BytesType), tr)
	}
	data, err := e.call(ctx, "getScreenshot", request, e.scratch, n+4096)
	if err != nil && e.region != nil {
		e.unmap()
		e.inlineOnly = true
		if ctx.Err() == nil {
			data, err = e.call(ctx, "getScreenshot", format, e.scratch, n+4096)
		}
	}
	if err != nil {
		return nil, err
	}
	img, ok := fields(data)
	f, valid := fields(img.b[1])
	rotation, rotOK := fields(f.b[2])
	pixels := img.b[4]
	// sendTouch expects the natural panel. For rotated, folded or resizable
	// displays use the full-resolution ADB pair rather than guessing coordinates.
	if !ok || !valid || !rotOK || rotation.n[1] != 0 || f.b[7] != nil || f.n[8] != 0 || f.n[1] != 1 || f.n[3] < 1 || f.n[4] < 1 || f.n[3] > uint64(w) || f.n[4] > uint64(h) {
		return nil, errRPC
	}
	x, y := int(f.n[3]), int(f.n[4])
	if x < w-2 || y < h-2 {
		return nil, errRPC
	}
	if p := e.region; p != nil {
		tr, ok := fields(f.b[6])
		if len(pixels) == 0 && ok && tr.n[1] == 1 && string(tr.b[2]) == p.name {
			rgba := p.buf[:4*x*y]
			if !force && bytes.Equal(rgba, e.previous) {
				return nil, nil
			}
			frame, err := encodePreview(rgba, x, y)
			if err == nil {
				e.previous = append(e.previous[:0], rgba...)
			}
			return frame, err
		}
		e.unmap()
		e.inlineOnly = true
		if len(pixels) == 0 {
			return e.screenshot(ctx, edge, true)
		}
	}
	if len(pixels) != 4*x*y {
		return nil, errRPC
	}
	if !force && bytes.Equal(pixels, e.previous) {
		e.scratch = data
		return nil, nil
	}
	// Keep a view of the pixels and re-use the prior frame's backing store.
	e.scratch, e.previous, e.backing = e.backing, pixels, data
	return encodePreview(pixels, x, y)
}

func (e *emulator) touch(x, y, pressure int) error {
	if !e.current() {
		return errRPC
	}
	point := number(number(number(number(nil, 1, x), 2, y), 3, 73), 4, pressure)
	payload := wire.AppendBytes(wire.AppendTag(nil, 1, wire.BytesType), point)
	ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
	defer cancel()
	_, err := e.call(ctx, "sendTouch", payload, nil, 4096)
	if err != nil {
		e.failed.Store(true)
	}
	return err
}

func (e *emulator) unmap() {
	if e.region != nil {
		e.region.release()
		e.region = nil
	}
}

type pixelRegion struct {
	name    string
	buf     []byte
	release func()
}
