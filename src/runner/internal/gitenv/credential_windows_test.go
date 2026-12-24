package gitenv

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Real Git invokes this test binary in its helper role for the local
// challenge server in credential_test.go, as it invokes the installed runner.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == CredentialRole {
		os.Exit(CredentialMain(os.Args[2:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

func TestUnusedPipeRelease(t *testing.T) {
	t.Parallel()
	cmd := &exec.Cmd{Path: `C:\fixture\git.exe`, Env: []string{}}
	release, err := LendToken(cmd, "https://example.invalid/repo", "synthetic-fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	if len(cmd.ExtraFiles) != 0 || strings.Contains(strings.Join(cmd.Env, "\n"), "synthetic-fixture-token") {
		t.Fatal("secret or inherited descriptor added to the command")
	}
	done := make(chan struct{})
	go func() { release(); release(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("release left an unused pipe waiting for a runner")
	}
}

func TestWrongPipePeerGetsNoCredential(t *testing.T) {
	t.Parallel()
	cmd := &exec.Cmd{Path: `C:\fixture\git.exe`, Env: []string{}}
	release, err := LendToken(cmd, "https://example.invalid/repo", "synthetic-fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	helper := Settings(cmd.Env)[1].Value
	_, id, ok := strings.Cut(helper, " "+CredentialRole+" ")
	if !ok {
		t.Fatal("helper missing")
	}
	var reply bytes.Buffer
	if CredentialMain([]string{id, "get"}, strings.NewReader("protocol=https\nhost=example.invalid\n"), &reply) == 0 || reply.Len() != 0 {
		t.Fatal("a process outside the Git command obtained the credential")
	}
}
