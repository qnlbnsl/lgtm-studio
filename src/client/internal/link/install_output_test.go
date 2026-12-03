package link

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestInstallOutputPassesTheFilter: a piece of an installation's output leaves the machine and
// survives a replay; a piece without output, over 64 KiB, of an unknown harness, or holding a
// secret does not (stage 2, part 10, rule 52).
func TestInstallOutputPassesTheFilter(t *testing.T) {
	piece := func(harness string, output []byte) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessInstallOutput{
			HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: harness, Output: output},
		}}
	}
	const secret = "fixture-install-secret-0123456789"
	filter := NewOutgoingFilter()
	filter.AddSecrets(secret)
	for _, valid := range []*linkv1.Event{
		piece("codex", []byte("Codex\nVersion: 0.172.0\nInstalling the pinned parts.\n")),
		piece("claude", bytes.Repeat([]byte("x"), installOutputLimit)),
	} {
		if _, err := filter.filterReport(proto.CloneOf(valid)); err != nil {
			t.Fatalf("the filter refused a piece of %d bytes: %v", len(valid.GetHarnessInstallOutput().GetOutput()), err)
		}
		if !validAgentReport(valid) {
			t.Fatalf("the replay refused a piece of %d bytes", len(valid.GetHarnessInstallOutput().GetOutput()))
		}
	}
	for name, invalid := range map[string]*linkv1.Event{
		"empty":   piece("codex", nil),
		"large":   piece("codex", bytes.Repeat([]byte("x"), installOutputLimit+1)),
		"unknown": piece("opencode", []byte("Installed.\n")),
	} {
		if _, err := filter.filterReport(proto.CloneOf(invalid)); err == nil {
			t.Fatalf("the filter took the %s piece", name)
		}
		if validAgentReport(invalid) {
			t.Fatalf("the replay took the %s piece", name)
		}
	}
	if _, err := filter.filterReport(piece("codex", []byte("token "+secret+"\n"))); err == nil {
		t.Fatal("the filter took a piece that holds a secret")
	}
}
