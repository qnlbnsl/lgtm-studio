package b

import "testing"

func TestValue(t *testing.T) {
	if got := Value(); got < 2 {
		t.Fatalf("The value is %d. Want at least two.", got)
	}
}
