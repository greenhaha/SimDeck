//go:build darwin && simdeck_e2e

package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyntheticServer(t *testing.T) {
	dir, slot := os.Getenv("SIMDECK_QA_DIR"), os.Getenv("SIMDECK_QA_SLOT")
	if !filepath.IsAbs(dir) || !(slot == "A" || slot == "B" || slot == "C" || slot == "D" || slot == "E") {
		t.Skip("run through tests/e2e/run.sh")
	}
	base := filepath.Join(dir, slot)
	if len(os.Args) == 3 && strings.HasPrefix(os.Args[2], "synthetic-qa") {
		frames := [][]byte{}
		for j := 0; j < 12; j++ {
			img := image.NewGray(image.Rect(0, 0, 480, 960))
			for k := range img.Pix {
				x, y := k%480, k/480
				img.Pix[k] = byte(((x/12+(y+j*4)/48)%2)*126 + 100)
			}
			var b bytes.Buffer
			jpeg.Encode(&b, img, nil)
			frames = append(frames, b.Bytes())
		}
		var req [1]byte
		for j := 0; ; j = (j + 1) % len(frames) {
			if _, e := io.ReadFull(os.Stdin, req[:]); e != nil {
				return
			}
			b := frames[j]
			if _, err := os.Stat(base + "still"); err == nil {
				b = frames[0]
			}
			if e := binary.Write(os.Stdout, binary.LittleEndian, uint32(len(b))); e != nil {
				return
			}
			if _, e := os.Stdout.Write(b); e != nil {
				return
			}
		}
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	a := newDeck(tools{helper: exe, developer: "-test.run=^TestSyntheticServer$"}, t.TempDir())
	t.Cleanup(a.shutdown)
	a.journal.file = filepath.Join(t.TempDir(), "recovery-v1.sqlite")
	count := 1
	if slot == "C" {
		count = 4
	}
	// D exercises the browser, authorization and real HTTP frame cache at the
	// grant limit. Never start 32 helper processes or launch real guests.
	var cached bytes.Buffer
	if slot == "D" || slot == "E" {
		count = 32
		if slot == "E" {
			count = 2
		}
		a.tools = tools{}
		if err := jpeg.Encode(&cached, image.NewGray(image.Rect(0, 0, 192, 384)), nil); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < count; i++ {
		serial := fmt.Sprintf("synthetic-qa-%d", i)
		d := device{ID: "ios:" + serial, OS: "iOS", State: "on", Name: fmt.Sprintf("Synthetic test %d", i), Session: nonce(12), Serial: serial}
		a.devices[d.ID] = d
		if slot == "D" || slot == "E" {
			a.sourceLocked(d).latest = sample{data: cached.Bytes(), tag: nonce(12), mode: "surface", edge: 640, checked: time.Now().Add(15 * time.Minute)}
		}
	}
	a.loaded = true
	free, warn := memoryBudget()
	a.updateBudgetLocked(free, warn)
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	host, token := ln.Addr().String(), nonce(24)
	route := a.handler(host, token)
	link := "http://" + host + "/#" + token
	if os.Getenv("STUDIO_UI") == "1" {
		s := &studioSession{file: filepath.Join(t.TempDir(), "preferences.json")}
		route = a.routes(host, "", s)
		link = "http://" + host + "/studio/#" + s.issue()
	}
	if slot == "E" {
		readers, err := a.nodeReaders(NodeOptions{Minutes: 15, Devices: []string{"ios:synthetic-qa-0", "ios:synthetic-qa-1"}})
		if err != nil {
			t.Fatal(err)
		}
		route = a.nodeHandler(host)
		link = "http://" + host + "/watch.html\n" + readers[0].token + "\n" + readers[1].token
	}
	server := &http.Server{Handler: route}
	defer server.Close()
	go server.Serve(ln)
	path := base + "url"
	if e = os.WriteFile(path+".tmp", []byte(link), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path+".tmp", path); e != nil {
		t.Fatal(e)
	}
	defer os.Remove(path)
	for i := 0; i < 680; i++ {
		if _, e := os.Stat(base + "done"); e == nil {
			return
		}
		time.Sleep(time.Second)
		free, warn := memoryBudget()
		a.mu.Lock()
		a.updateBudgetLocked(free, warn)
		a.mu.Unlock()
		if warn && i%5 == 0 {
			value, err := exec.Command("sysctl", "-n", "kern.memorystatus_vm_pressure_level").Output()
			if err != nil || strings.TrimSpace(string(value)) != "2" {
				t.Fatal("critical pressure, stop")
			}
		}
		if free < 3500 {
			t.Fatal("resource gate")
		}
	}
	t.Fatal("timeout waiting for test cleanup")
}
