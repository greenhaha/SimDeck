package scenario

import "testing"

func TestAutomaticWaitBudget(t *testing.T) {
	for _, s := range []string{`[{"op":"wait_for","text":"go"}]`, `[{"op":"wait_for","ms":60,"text":""}]`, `[{"op":"wait_for","ms":60,"text":"X","extra":5}]`, `[{"op":"wait","ms":10000},{"op":"wait_for","ms":10000,"text":"X"},{"op":"wait","ms":10000},{"op":"wait","ms":50}]`} {
		if _, _, err := Plan([]byte(s)); err == nil {
			t.Error("accepted", s)
		}
	}
	steps, w, err := Plan([]byte(`[{"op":"wait_for","text":"go","ms":2000}]`))
	if err != nil || w || steps[0].MS != 2000 {
		t.Fatal(err)
	}
}
