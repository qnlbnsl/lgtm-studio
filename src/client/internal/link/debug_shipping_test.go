package link

import (
	"testing"
	"time"
)

func TestDebugSecretsNeverRefreshOrWait(t *testing.T) {
	t.Parallel()
	f := NewCheckedOutgoingFilter(func() ([]string, error) { t.Error("debug observation refreshed credentials"); return nil, nil })
	f.AddSecrets("synthetic-secret")
	values, ok := f.DebugSecrets()
	if !ok || len(values) != 1 || values[0] != "synthetic-secret" {
		t.Fatalf("wrong debug snapshot: %v %v", values, ok)
	}
	f.mu.Lock()
	done := make(chan bool, 1)
	go func() { _, ok := f.DebugSecrets(); done <- ok }()
	select {
	case ok := <-done:
		if ok {
			t.Error("contended snapshot admitted")
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("debug snapshot blocked")
	}
	f.mu.Unlock()
}
