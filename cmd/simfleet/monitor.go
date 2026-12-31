package main

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

type observation struct {
	outcome
	State    string `json:"state"`
	Failures int    `json:"consecutiveFailures"`
	baseline [32]byte
	known    bool
}

// Only the read-only health payload can be repeated. Do not overlap rounds,
// replay writes or silently accept a replacement session on a reused port.
func monitor(ctx context.Context, ns fleet, interval time.Duration, count int, out io.Writer) int {
	b, _ := payload("health", "")
	enc := json.NewEncoder(out)
	rows := make([]observation, len(ns))
	status := 0
	for round := 1; round <= count; round++ {
		if round > 1 {
			select {
			case <-time.After(interval):
			case <-ctx.Done():
				return 1
			}
		}
		if ctx.Err() != nil {
			return 1
		}
		var active fleet
		for i, n := range ns {
			if rows[i].State != "blocked" {
				active = append(active, n)
			}
		}
		result := dispatch(ctx, active, "health", b)
		if ctx.Err() != nil {
			return 1
		}
		pending := false
		for i := range rows {
			r := &rows[i]
			if r.State == "blocked" {
				continue
			}
			r.outcome, result = result[0], result[1:]
			if r.OK && r.known && r.membership != r.baseline {
				r.OK, r.Data, r.Error = false, nil, "session or permission changed; verify node before restarting"
			}
			if r.OK {
				r.known, r.baseline = true, r.membership
				r.State = "ok"
				if r.Failures != 0 {
					r.State = "recovered"
				}
				r.Failures = 0
			} else {
				status = 1
				r.Failures++
				r.State = "blocked"
				if r.transient {
					r.State = "unavailable"
				}
			}
			pending = pending || r.State != "blocked"
		}
		if enc.Encode(map[string]any{"round": round, "time": time.Now().UTC(), "nodes": rows}) != nil {
			return 1
		}
		if !pending {
			break
		}
	}
	return status
}
