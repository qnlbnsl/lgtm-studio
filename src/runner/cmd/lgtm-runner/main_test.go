package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestVersionPrintsVersion(t *testing.T) {
	// Serial. This case changes the shared version setting.
	old := version
	t.Cleanup(func() { version = old })
	for _, v := range []string{old, "9.8.7-test"} {
		version = v
		var out, errOut bytes.Buffer
		code := run([]string{"version"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("version %q: return code %d, want 0", v, code)
		}
		if out.String() != v+"\n" {
			t.Fatalf("version %q: stdout %q, want %q", v, out.String(), v+"\n")
		}
	}
}

// deploy/stack-service.sh reads both numbers.
func TestLinkRevisionPrintsTheRevisionOfTheSource(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("../../../contracts/linkrevision/revision.go")
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"link-revision"}, &out, &errOut); code != 0 {
		t.Fatalf("return code %d, want 0", code)
	}
	if line := "\nconst Current = " + out.String(); !strings.Contains(string(source), line) {
		t.Errorf("the source of the revision has no line %q", line)
	}
}

func TestJoinAndRunRequireInputAndEnrollment(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Setenv("LGTM_RUNNER_STATE_DIR", commandStateDir(t))
	for _, tc := range []struct {
		cmd        string
		wantStatus int
		wantText   string
	}{
		{"join", 2, "Usage:"},
		{"run", 1, "join"},
	} {
		var out, errOut bytes.Buffer
		code := run([]string{tc.cmd}, &out, &errOut)
		if code != tc.wantStatus {
			t.Errorf("%s: return code %d, want %d", tc.cmd, code, tc.wantStatus)
		}
		if out.Len() != 0 {
			t.Errorf("%s: stdout must be empty", tc.cmd)
		}
		if !strings.Contains(strings.ToLower(errOut.String()), strings.ToLower(tc.wantText)) {
			t.Errorf("%s: stderr did not include the required instruction", tc.cmd)
		}
	}
}

func TestUnknownCommandPrintsUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"serve"}} {
		var out, errOut bytes.Buffer
		code := run(args, &out, &errOut)
		if code != 2 {
			t.Errorf("args %v: return code %d, want 2", args, code)
		}
		for _, want := range []string{"join", "run", "share-preview", "unshare-preview", "version"} {
			if !strings.Contains(errOut.String(), want) {
				t.Errorf("args %v: usage %q does not name %q", args, errOut.String(), want)
			}
		}
	}
}
