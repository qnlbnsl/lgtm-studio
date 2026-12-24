package testrun

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCIIsolationLoopback(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	folders, err := newPartFolders(filepath.Join(state, "tests", "parts", newID()))
	if err != nil {
		t.Fatal(err)
	}
	program := testSandboxProgram(t)
	opts := Options{
		SandboxProgram: func(context.Context) (string, error) { return program, nil },
		StateDir:       state, Env: testEnv(t), SystemEnv: append(testEnv(t), "HOME="+os.Getenv("HOME")),
	}
	wrap, err := jobSandbox(t.Context(), opts, folders, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer server.Close()
	launch := launcher{wrap: wrap}
	for _, loopback := range []bool{false, true} {
		p := process{argv: []string{"/usr/bin/curl", "--fail", "--silent", "--show-error", server.URL}, dir: folders.source, env: opts.Env, loopback: loopback, limit: 10 * time.Second}
		wrapped, err := wrap(p)
		if err != nil {
			t.Fatal(err)
		}
		profile := wrapped.argv[2]
		for _, rule := range []string{`(deny network-outbound (remote ip "*:*"))`, `(allow network-outbound (remote ip "localhost:*"))`} {
			if strings.Contains(profile, rule) != loopback {
				t.Errorf("Unexpected network policy for loopback=%v: %s", loopback, rule)
			}
		}
		if result := launch.run(t.Context(), p); result.failed() {
			t.Errorf("Local connection failed for loopback=%v: %s %v", loopback, result.output, result.err)
		}
	}
}
