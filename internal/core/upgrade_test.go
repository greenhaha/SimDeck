package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The rollback contract is the original JSON, not a dump of today's struct.
func TestUpgradeFrom25AndRollback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "locations.json")
	type legacy struct {
		Photo string `json:"shot"`
		Movie string `json:"video"`
		Group string `json:"group"`
	}
	v := legacy{filepath.Join(dir, "截图 folder"), filepath.Join(dir, "video"), "date"}
	old, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	var s storage
	j := journal{file: filepath.Join(dir, "recovery-v1.sqlite")}
	defer j.close()
	if err = s.load(path); err != nil || s.get() != (locations{v.Photo, v.Movie, v.Group}) {
		t.Fatalf("load 2.5: %+v %v", s.get(), err)
	}
	if err = j.open(false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(j.file); !os.IsNotExist(err) {
		t.Fatal("upgrade unexpectedly enabled recovery")
	}
	if err = j.open(true); err != nil {
		t.Fatal(err)
	}
	j.close()
	if data, e := os.ReadFile(path); e != nil || string(data) != string(old) {
		t.Fatal("opt-in changed legacy file")
	}
	now := s.get()
	now.Group = "device"
	if err = s.save(now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	var rollback legacy
	v.Group = "device"
	if err != nil || json.Unmarshal(data, &rollback) != nil || rollback != v {
		t.Fatalf("2.5 cannot read new settings: %s, %v", data, err)
	}
	if err = j.open(false); err != nil {
		t.Fatal(err)
	}
	if err = j.erase(); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != string(data) {
		t.Fatal("erasing recovery changed legacy file")
	}
}
func TestUpgradeKeepsDamagedLocations(t *testing.T) {
	f := filepath.Join(t.TempDir(), "locations.json")
	const truncated = `{"shot":`
	if e := os.WriteFile(f, []byte(truncated), 0600); e != nil {
		t.Fatal(e)
	}
	var s storage
	if s.load(f) == nil || s.get() != (locations{}) {
		t.Fatal("invalid settings not rejected")
	}
	if b, e := os.ReadFile(f); e != nil || string(b) != truncated {
		t.Fatal("overwrote damaged settings")
	}
}
