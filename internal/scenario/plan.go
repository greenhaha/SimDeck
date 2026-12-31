// Package scenario defines the step format used by both SimDeck and simfleet.
package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Deliberately not a scripting language: no loops, file access or shell.
// Tap coordinates are basis points of the current frame, not host pixels.
type Step struct {
	Page  string `json:"page,omitempty"`
	Op    string `json:"op"`
	Text  string `json:"text,omitempty"`
	MS    int    `json:"ms,omitempty"`
	Point []int  `json:"point,omitempty"`
}

// Plan validates the complete script before any actions run.
// The second result signals that desktop consent is required.
func Plan(raw []byte) ([]Step, bool, error) {
	var steps []Step
	e := errors.New("请提供 1–40 步 JSON 数组，仅支持 frame、expect、wait_for、wait 、tap、tap_element 和 swipe")
	if len(raw) > 12288 || json.Unmarshal(raw, &steps) != nil || len(steps) < 1 || len(steps) > 40 {
		return nil, false, e
	}
	// Unmarshal alone silently accepts duplicate object keys. Reject
	// ambiguous instructions even when a later value would be valid.
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, false, e
	}
	writes := false
	total := 0
	for i, s := range steps {
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			return nil, false, e
		}
		fields := map[string]json.RawMessage{}
		for dec.More() {
			k, err := dec.Token()
			key, isString := k.(string)
			if err != nil || !isString || fields[key] != nil {
				return nil, false, e
			}
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return nil, false, e
			}
			fields[key] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, false, e
		}
		valid := len(fields) == 1 && fields["op"] != nil
		switch s.Op {
		case "frame":
		case "expect":
			valid = len(fields) == 2 && fields["op"] != nil && fields["text"] != nil && strings.TrimSpace(s.Text) != "" && len(s.Text) <= 512
		case "wait_for":
			valid = len(fields) == 3 && fields["op"] != nil && fields["text"] != nil && fields["ms"] != nil && strings.TrimSpace(s.Text) != "" && len(s.Text) <= 512 && s.MS >= 50 && s.MS <= 10000
			total += s.MS
		case "wait":
			valid = len(fields) == 2 && fields["op"] != nil && fields["ms"] != nil && s.MS >= 50 && s.MS <= 10000
			total += s.MS
		case "tap_element":
			writes = true
			valid = len(fields) == 3 && fields["op"] != nil && fields["text"] != nil && fields["page"] != nil && strings.TrimSpace(s.Page) != "" && len(s.Page) <= 512 && strings.TrimSpace(s.Text) != "" && len(s.Text) <= 512
		case "tap", "swipe":
			writes = true
			keys, points := 2, 2
			if fields["page"] != nil {
				keys++
			}
			valid = fields["op"] != nil && fields["point"] != nil && !bytes.Contains(fields["point"], []byte("null")) && (fields["page"] == nil || strings.TrimSpace(s.Page) != "" && len(s.Page) <= 512)
			if s.Op == "swipe" {
				points = 4
				keys++
				valid = valid && fields["ms"] != nil && s.MS >= 75 && s.MS <= 3000
				if len(s.Point) == 4 && s.Point[0] == s.Point[2] && s.Point[1] == s.Point[3] {
					valid = false
				}
				total += s.MS
			}
			valid = valid && len(fields) == keys && len(s.Point) == points
			for _, v := range s.Point {
				if v < 0 || v > 9999 {
					valid = false
				}
			}
		default:
			valid = false
		}
		if !valid {
			return nil, false, fmt.Errorf("第 %d 步格式错误：%w", i+1, e)
		}
	}
	if total > 30000 {
		return nil, false, errors.New("累计等待不能超过 30 秒")
	}
	return steps, writes, nil
}
