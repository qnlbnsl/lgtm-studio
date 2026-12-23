package a

import "testing"

func TestValue(t *testing.T) {
	if got := Value(); got < 1 {
		t.Fatalf("The value is %d. Want a positive value.", got)
	}
}
