package core

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestIOSInventory(t *testing.T) {
	ds, err := parseIOS([]byte(`{"devices":{
        "core.iOS-26-5":[
            {"udid":"A","name":"Phone","state":"Booted"},
            {"udid":"B","name":"Tablet","state":"Shutdown","deviceTypeIdentifier":"device.iPad-Pro"},
            {"udid":"ignored","state":"Unavailable"},
            {"name":"No ID","state":"Booted"}
        ],
        "core.iOS-27-2-iPhone19-4":[{"udid":"D","state":"Booting"}],
        "core.watchOS-12-0":[{"udid":"Watch","state":"Booted"}]
    }}`))
	if err != nil || len(ds) != 3 {
		t.Fatalf("%+v, %v", ds, err)
	}
	sortDevices(ds)
	if ds[0].ID != "ios:A" || ds[0].State != "on" || ds[0].Version != "iOS 26.5" || ds[1].State != "starting" || ds[1].Version != "iOS 27.2" || !ds[2].Tablet || ds[2].State != "off" {
		t.Fatalf("%+v", ds)
	}
}

func TestAndroidTargets(t *testing.T) {
	if !serialRE.MatchString("emulator-5554") || !validAVD("Pixel_9.1-API") {
		t.Fatal("unrecognized emulator")
	}
	for _, s := range []string{"phoneABC", "127.0.0.1:5555", "emulator-55 extra", "emulator-5;"} {
		if serialRE.MatchString(s) {
			t.Errorf("unsafe device: %s", s)
		}
	}
	for _, n := range []string{"..", "../foo", "foo\\bar", "-wipe-data", "a; b", ""} {
		if validAVD(n) {
			t.Errorf("invalid AVD accepted: %q", n)
		}
	}
	d := device{Serial: "emulator-5554", Transport: "19"}
	if got := d.adbArgs("shell", "input"); !reflect.DeepEqual(got, []string{"-t", "19", "shell", "input"}) {
		t.Fatal(got)
	}
	if v := safeName("../模拟器 : A?B/*"); v != "模拟器-A-B" {
		t.Fatal(v)
	}
}

func TestLocalAPI(t *testing.T) {
	const host = "127.0.0.1:8787"
	deck := newDeck(tools{}, t.TempDir())
	h := deck.handler(host, "sample")
	for _, tc := range []struct {
		path, host, origin, token string
		expected                  int
	}{
		{"/input.js", host, "", "", 200},
		{"/", host, "", "", 200},
		{"/api/list", host, "", "", 403},
		{"/api/list", host, "", "sample", 200},
		{"/api/list", host, "http://" + host, "sample", 200},
		{"/api/list", host, "https://example.invalid", "sample", 403},
		{"/api/list", "other.invalid", "", "sample", 403},
		{"/api/frame?id=untracked", host, "", "sample", 409},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-SimDeck", tc.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.expected {
			t.Errorf("%+v : %d", tc, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Error("must not cache")
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/action", strings.NewReader(`{"op":"stop","id":"unknown"}`))
	r.Header.Set("X-SimDeck", "sample")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 409 {
		t.Error("unknown device must not be controllable")
	}
}

func TestPowerGuard(t *testing.T) {
	a := newDeck(tools{}, t.TempDir())
	d := device{ID: "abc", Session: "gen", OS: "Android", State: "on", Serial: "emulator-5554"}
	a.devices[d.ID] = d
	a.recordings[d.ID] = &recording{}
	_, err := a.act(action{Op: "stop", ID: d.ID, Session: d.Session})
	if err == nil || !strings.Contains(err.Error(), "录屏") {
		t.Fatalf("recording guard: %v", err)
	}
	delete(a.recordings, d.ID)
	a.changes[d.ID] = transition{want: "off"}
	_, err = a.act(action{Op: "stop", ID: d.ID, Session: d.Session})
	if err == nil || !strings.Contains(err.Error(), "上一次") {
		t.Fatalf("duplicate stop: %v", err)
	}
	if err = a.androidInput(d, action{Op: "tap", Points: []int{-1, 30}}); err == nil {
		t.Error("invalid tap")
	}
	if _, err = iosLine(action{Op: "back"}); err == nil {
		t.Error("iOS back is Android-only")
	}
}

func box(tag string, parts ...[]byte) []byte {
	buf := append(make([]byte, 4), tag...)
	for _, p := range parts {
		buf = append(buf, p...)
	}
	be.PutUint32(buf, uint32(len(buf)))
	return buf
}

func TestAndroidVideoDuration(t *testing.T) {
	for _, count := range []uint32{1, 4} {
		mvhd := box("mvhd", make([]byte, 24))
		mdhd := box("mdhd", make([]byte, 24))
		tkhd := box("tkhd", make([]byte, 24))
		hdlr := box("hdlr", make([]byte, 8), []byte("vide"))
		stts := box("stts", make([]byte, 16))
		be.PutUint32(mvhd[20:], 1000)
		be.PutUint32(mdhd[20:], 90000)
		be.PutUint32(stts[12:], 1)
		be.PutUint32(stts[16:], count)
		if count > 1 {
			be.PutUint32(stts[20:], 9000)
			be.PutUint32(mvhd[24:], 400)
			be.PutUint32(mdhd[24:], 36000)
		}
		moov := box("moov", mvhd, box("trak", tkhd, box("mdia", mdhd, hdlr, box("minf", box("stbl", stts)))))
		mdat := box("mdat", []byte("data must stay at the same offset"))
		original := bytes.Join([][]byte{moov, box("free", make([]byte, 48)), mdat}, nil)
		p := filepath.Join(t.TempDir(), "sample.mp4")
		if err := os.WriteFile(p, original, 0600); err != nil {
			t.Fatal(err)
		}
		if err := completeDuration(p, 3300*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		b, e := os.ReadFile(p)
		if e != nil || len(b) != len(original) || !bytes.HasSuffix(b, mdat) {
			t.Fatal("media changed")
		}
		if be.Uint32(childBox(b, "mvhd")[24:]) != 3300 {
			t.Fatal("movie duration")
		}
		media := childBox(childBox(b, "trak"), "mdia")
		if be.Uint32(childBox(media, "mdhd")[24:]) != 297000 {
			t.Fatal("track duration")
		}
		timing := childBox(childBox(childBox(media, "minf"), "stbl"), "stts")
		var n, total uint32
		for i := 16; i < len(timing); i += 8 {
			n += be.Uint32(timing[i:])
			total += be.Uint32(timing[i:]) * be.Uint32(timing[i+4:])
		}
		if n != count || total != 297000 {
			t.Fatalf("sample count=%d duration=%d", n, total)
		}
	}
}

func TestUnsupportedVideoIsPreserved(t *testing.T) {
	p := filepath.Join(t.TempDir(), "other.mp4")
	data := box("moov", box("mvhd", []byte{1, 2, 3}))
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := completeDuration(p, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	after, e := os.ReadFile(p)
	if e != nil || !bytes.Equal(after, data) {
		t.Fatal("unknown file was modified")
	}
}
