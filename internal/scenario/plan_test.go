package scenario

import (
	"strings"
	"testing"
)

func TestPlanLimits(t *testing.T) {
	valid := `[{"op":"wait","ms":50},{"op":"tap","point":[0,9999]},{"op":"expect","text":"确定"},{"op":"frame"}]`
	if steps, w, e := Plan([]byte(valid)); e != nil || len(steps) != 4 || !w {
		t.Fatal(steps, w, e)
	}
	for _, raw := range []string{
		"null", "[]", "[null]", valid + "[]",
		`[{"op":"wait","ms":49}]`, `[{"op":"wait","ms":10001}]`,
		`[{"op":"frame","text":""}]`, `[{"op":"tap","point":[null,1]}]`,
		`[{"op":"tap","point":[0,10000]}]`, `[{"op":"tap","point":[-1,1]}]`, `[{"op":"tap","point":[1]}]`,
		`[{"op":"tap","point":[1,2.4]}]`, `[{"op":"shell"}]`,
		`[{"op":"expect","text":" "}]`, `[{"op":"expect","TEXT":"abc"}]`, `[{"op":"frame","op":"frame"}]`,
		"[" + strings.Repeat(`{"op":"wait","ms":10000},`, 3) + `{"op":"wait","ms":50}]`,
		"[" + strings.Repeat(`{"op":"frame"},`, 40) + `{"op":"frame"}]`,
		strings.Repeat(" ", 12288) + valid,
	} {
		if _, _, e := Plan([]byte(raw)); e == nil {
			t.Errorf("accepted %.80s", raw)
		}
	}
}
