package scenario

import (
	"strings"
	"testing"
)

func TestGestureBoundaries(t *testing.T) {
	for _, s := range []string{`{"op":"tap_element","page":"Settings","text":"Wi-Fi"}`, `{"op":"tap","point":[0,9999],"page":"Home"}`, `{"op":"swipe","point":[0,0,9999,9999],"ms":75}`} {
		if a, w, e := Plan([]byte("[" + s + "]")); e != nil || !w || len(a) != 1 {
			t.Fatal(a, w, e)
		}
	}
	for _, s := range []string{`{"op":"tap_element","text":"x"}`, `{"op":"tap_element","text":"x","page":" "}`, `{"op":"tap","point":[0,0],"page":null}`, `{"op":"swipe","point":[1,0,1,0],"ms":300}`, `{"op":"swipe","point":[0,0,1,1],"ms":74}`, `{"op":"swipe","point":[1,null,2,2],"ms":75}`, `{"op":"swipe","point":[0,0,1,1],"ms":3001}`, `{"op":"swipe","point":[0,0,10000,1],"ms":3000}`, strings.Repeat(`{"op":"wait","ms":10000},`, 3) + `{"op":"swipe","point":[0,0,1,1],"ms":75}`} {
		if _, _, e := Plan([]byte("[" + s + "]")); e == nil {
			t.Fatal(s)
		}
	}
}
