package linuxworker

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestCommandIsFixedAndTokensStayOutOfArguments(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"join", "https://server.invalid", "secret"}, {"join", "https://user:password@server.invalid", "-"}, {"run", "--shell"}, {"setup", "/tmp/archive", "/tmp/location"}, {"--exec", "sh"}} {
		if _, err := command("1.2.3", args, true); err == nil {
			t.Fatalf("allowed unexpected arguments %q", args)
		}
	}
	for _, args := range [][]string{{"status"}, {"check"}, {"run"}, {"join", "https://server.invalid", "-"}, {"end-agents"}} {
		got, err := command("1.2.3", args, true)
		if err != nil {
			t.Fatal(err)
		}
		head := []string{"--distribution", "LGTM-Studio", "--user", "lgtm", "--cd", "/", "--exec", "/usr/bin/env", "-i"}
		if !slices.Equal(got[:len(head)], head) || !slices.Equal(got[len(got)-len(args):], args) || !slices.Contains(got, "HOME="+home) || !slices.Contains(got, client) || slices.Contains(got, "LGTM_STOP_ON_STDIN_EOF=true") != (args[0] == "run") {
			t.Fatalf("unsafe worker command: %q", got)
		}
	}
}

func TestImageIntegrity(t *testing.T) {
	t.Parallel()
	const fixture = "worker root filesystem"
	digest := fmt.Sprintf("%x  rootfs.tar\n", sha256.Sum256([]byte(fixture)))
	if err := verifyBundle(strings.NewReader(fixture), strings.NewReader(digest)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", digest + "extra", strings.Repeat("a", 64), strings.Repeat("a", 513)} {
		if err := verifyBundle(strings.NewReader(fixture), strings.NewReader(bad)); err == nil {
			t.Fatal("accepted invalid digest")
		}
	}
	if err := verifyBundle(strings.NewReader(fixture+"changed"), strings.NewReader(digest)); err == nil {
		t.Fatal("accepted changed worker")
	}
}
