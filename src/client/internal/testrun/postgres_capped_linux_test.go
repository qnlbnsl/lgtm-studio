//go:build linux

package testrun

import (
	"testing"
	"time"
)

func TestCappedPostgresList(t *testing.T) {
	t.Parallel()
	if _, ok := postgresTools(t)["docker"]; !ok {
		t.Skip("Docker with the PostgreSQL image is required")
	}
	source := packSource(t, map[string]string{"example.txt": "ok"})
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), source, rec, func(o *Options) {
		o.NoMemoryCap = false
		o.StopMinimum = time.Minute
	})
	if !memoryCapSupported(t.Context(), r.opts.SystemEnv) {
		t.Skip("User scopes cannot enforce a memory cap")
	}
	definition := definitionText(t, map[string]any{
		"key": "db", "kind": "command", "services": map[string]any{"postgres": map[string]string{"variable": "LGTM_TEST_POSTGRES"}},
		"command": map[string]string{"whole": "test -n \"$LGTM_TEST_POSTGRES\""},
	})
	cmd, job := listCommand(source, definition, "db")
	if r.Begin(cmd, 1) != outcomeDone {
		t.Fatal("test was not accepted")
	}
	e := rec.ended(t, job, 2*time.Minute)
	if e.GetFault() != faultNone {
		t.Fatalf("capped PostgreSQL list: %v", e.GetFault())
	}
}
