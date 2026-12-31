package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPoolFlags(t *testing.T) {
	if supportsPool("-read-only\n-no-snapshot-load\n-no-window") || supportsPool("Try -read-only\n-no-window\n-no-snapshot") || !supportsPool("  -read-only enable\r\n-no-snapshot disables\r\n-no-window") {
		t.Fatal("incorrect capability detection")
	}
	var kit tools
	d := device{AVD: "Pixel_9"}
	for _, tc := range []struct {
		headless, gpu bool
		want          []string
	}{{false, false, []string{"-avd", d.AVD}}, {true, true, []string{"-avd", d.AVD, "-no-window", "-gpu", "host"}}} {
		args, e := kit.launchArgs(d, tc.headless, tc.gpu)
		if e != nil || !slices.Equal(args, tc.want) {
			t.Fatal("unexpected personal AVD flags", args, e)
		}
	}
	d.Pool = true
	if _, e := kit.launchArgs(d, false, false); e == nil {
		t.Fatal("pool fallback")
	}
}
func TestPoolSlotOwnership(t *testing.T) {
	kit := tools{poolRoot: t.TempDir()}
	id := "SimDeckLab_0123456789abcdef0123"
	home := filepath.Join(kit.poolRoot, id)
	dir := filepath.Join(home, id+".avd")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	save := func(path, s string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	meta, _ := json.Marshal(poolSlot{"SimDeckQA", id, "system-images;android-36;google_apis;arm64-v8a"})
	save(filepath.Join(home, "slot.json"), string(meta))
	ini := filepath.Join(home, id+".ini")
	cfg := filepath.Join(dir, "config.ini")
	save(ini, "path="+dir+"\n")
	save(cfg, "hw.ramSize = 3G\r\n")
	d, ok := kit.slot(id)
	if !ok || !d.Pool || d.poolHome != home || d.ID != "android:"+id || bootMiB(d) != 3072 {
		t.Fatal(d)
	}
	known := map[string]device{id: {Name: "external"}}
	if kit.addSlots(known) == nil || len(known) != 0 {
		t.Fatal("collision ignored")
	}
	for _, raw := range []string{"path=" + kit.poolRoot, "path=" + dir + "\npath=" + dir, "path.rel=" + dir} {
		save(ini, raw)
		if _, ok := kit.slot(id); ok {
			t.Fatal("invalid path accepted", raw)
		}
	}
	save(ini, "path="+dir+"\n")
	if _, ok := kit.slot("../" + id); ok {
		t.Fatal("invalid ID")
	}
	if e := os.Rename(cfg, cfg+".bak"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(cfg+".bak", cfg); e != nil {
		t.Skip(e)
	}
	if _, ok := kit.slot(id); ok {
		t.Fatal("symbolic config accepted")
	}
}
