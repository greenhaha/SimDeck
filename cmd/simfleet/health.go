package main

import (
	"crypto/sha256"
	"encoding/json"
	"simdeck/internal/scenario"
	"strings"
)

// Report grants, not physical device readiness. Only aggregates may escape
// this path, even when an older or untrusted endpoint adds extra fields.
type health struct {
	Devices         int   `json:"devices"`
	Screen          int   `json:"screen"`
	InspectAllowed  int   `json:"inspectAllowed"`
	InspectVerified int   `json:"inspectVerified"`
	Tap             int   `json:"tap"`
	LatencyMS       int64 `json:"latencyMs"`
}

func capabilities(raw []byte) (health, bool) {
	h, _, ok := readCapabilities(raw)
	return h, ok
}

// Session generation and grants must stay fixed. A transient "inspect"
// verification or a different ordering does not change the assignment.
func readCapabilities(raw []byte) (health, [32]byte, bool) {
	var rows []struct {
		ID, Session          string
		Screen, Inspect, Tap *bool
		Allowed              *bool `json:"inspect_allowed"`
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) < 1 || len(rows) > 32 {
		return health{}, [32]byte{}, false
	}
	h := health{Devices: len(rows)}
	type grant struct {
		Session              string
		Screen, Allowed, Tap bool
	}
	seen := map[string]grant{}
	for _, r := range rows {
		if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.Session) == "" || seen[r.ID].Session != "" || r.Screen == nil || r.Allowed == nil || r.Inspect == nil || r.Tap == nil || *r.Tap && !*r.Screen || *r.Inspect && !*r.Allowed || !*r.Screen && !*r.Allowed {
			return health{}, [32]byte{}, false
		}
		seen[r.ID] = grant{r.Session, *r.Screen, *r.Allowed, *r.Tap}
		if *r.Screen {
			h.Screen++
		}
		if *r.Allowed {
			h.InspectAllowed++
		}
		if *r.Inspect {
			h.InspectVerified++
		}
		if *r.Tap {
			h.Tap++
		}
	}
	stable, _ := json.Marshal(seen)
	return h, sha256.Sum256(stable), true
}

func preflight(raw, plan []byte) string {
	h, ok := capabilities(raw)
	if !ok {
		return "missing or invalid node capabilities"
	}
	steps, writes, err := scenario.Plan(plan)
	if err != nil || writes {
		return "invalid read-only plan"
	}
	for _, s := range steps {
		switch s.Op {
		case "frame":
			if h.Screen != h.Devices {
				return "screen permission required on every target"
			}
		case "expect", "wait_for":
			if h.InspectAllowed != h.Devices {
				return "inspect permission required on every target"
			}
		}
	}
	return ""
}
