// Package config shares the preference schema and atomic file writes between clients.
package config

import (
	"os"
	"path/filepath"
)

type Preferences struct {
	Background  string `json:"background"`
	Wall        string `json:"wall"`
	Tablets     bool   `json:"tablets"`
	Equal       bool   `json:"equal"`
	Meter       bool   `json:"meter"`
	Burst       bool   `json:"burst"`
	Quality     string `json:"quality"`
	Sensitivity int    `json:"sensitivity"`
	Layout      string `json:"layout"`
	FPS         int    `json:"fps"`
	Headless    bool   `json:"headless"`
	HostGPU     bool   `json:"hostGPU"`
	Locked      bool   `json:"locked"`
	HoverScroll bool   `json:"hoverScroll"`
}

func Save(file string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(file), ".settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), file)
}
