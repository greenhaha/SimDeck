package core

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

func uniqueNode(nodes []node, text string) (node, error) {
	var match node
	count := 0
	for _, n := range nodes {
		if text != "" && (text == n.Label || text == n.Text || text == n.Resource) {
			count++
			match = n
		}
	}
	if count != 1 || match.blocked {
		return node{}, errors.New("无法唯一定位可用控件，已停止操作")
	}
	return match, nil
}

var boundsRE = regexp.MustCompile(`^\[([0-9.]+),([0-9.]+)\]\[([0-9.]+),([0-9.]+)\]$`)

func rectangle(bounds string) ([4]float64, bool) {
	var p [4]float64
	m := boundsRE.FindStringSubmatch(bounds)
	if len(m) != 5 {
		return p, false
	}
	for i, s := range m[1:] {
		v, e := strconv.ParseFloat(s, 64)
		if e != nil || v > 32768 {
			return p, false
		}
		p[i] = v
	}
	return p, p[2] > p[0] && p[3] > p[1]
}

// idb bounds are in points, not pixels. A cropped or unknown viewport
// cannot establish scale. Never infer it from the largest button.
func elementCenter(nodes []node, text, osName, panel string, w, h int) (int, int, error) {
	n, e := uniqueNode(nodes, text)
	if e != nil {
		return 0, 0, e
	}
	invalid := errors.New("控件范围、方向或屏幕比例无法确认，未点击")
	rect, ok := rectangle(n.Bounds)
	if !ok || w <= 0 || h <= 0 {
		return 0, 0, invalid
	}
	pw, ph := float64(w), float64(h)
	switch osName {
	case "Android":
		if !n.Clickable {
			return 0, 0, errors.New("目标未标记为可点击，请改用可点击元素的资源 ID")
		}
		if panel != "" {
			x, y, _ := strings.Cut(panel, "x")
			a, ea := strconv.Atoi(x)
			b, eb := strconv.Atoi(y)
			if ea != nil || eb != nil || a <= 0 || b <= 0 || a > 32768 || b > 32768 {
				return 0, 0, invalid
			}
			pw, ph = float64(a), float64(b)
		}
	case "iOS":
		pw, ph = 0, 0
		for _, v := range nodes {
			if !v.viewport || v.blocked {
				continue
			}
			r, valid := rectangle(v.Bounds)
			if !valid || r[0] != 0 || r[1] != 0 || pw != 0 && (r[2] != pw || r[3] != ph) {
				return 0, 0, invalid
			}
			pw, ph = r[2], r[3]
		}
	default:
		return 0, 0, invalid
	}
	if rect[2] > pw || rect[3] > ph || math.Abs(pw*float64(h)/(ph*float64(w))-1) > 0.01 {
		return 0, 0, invalid
	}
	x := int((rect[0] + rect[2]) * 0.5 * float64(w) / pw)
	y := int((rect[1] + rect[3]) * 0.5 * float64(h) / ph)
	if float64(x)*pw/float64(w) < rect[0] || float64(y)*ph/float64(h) < rect[1] {
		return 0, 0, invalid
	}
	return x, y, nil
}
