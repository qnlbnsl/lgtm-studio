package testtime

import (
	"testing"
	"time"
)

func TestObservationAllowance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ left, want time.Duration }{
		{time.Hour, time.Minute},
		{10 * time.Minute, 20 * time.Second},
		{time.Minute, 5 * time.Second},
		{time.Second, 500 * time.Millisecond},
		{-time.Second, 0},
	} {
		if got := allowance(tc.left, 5*time.Second); got != tc.want {
			t.Errorf("with %v left, got %v, want %v", tc.left, got, tc.want)
		}
	}
}
