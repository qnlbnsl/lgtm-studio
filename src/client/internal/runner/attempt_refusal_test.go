package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestStructuredStartRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status int
		want   error
	}{{429, acpQuotaExhausted}, {403, acpAccountBlocked}, {500, nil}, {0, nil}} {
		reply := acpReply{code: -32603, providerStatus: tc.status, message: "rate limit exceeded"}
		got := reply.eligibilityRefusal()
		if tc.want == nil && got != nil || tc.want != nil && !errors.Is(got, tc.want) {
			t.Fatalf("status %d: %v", tc.status, got)
		}
	}
	if startupReason(acpQuotaExhausted) != linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED {
		t.Fatal("lost quota classification")
	}
}

func TestGenerationReconciliationRequiresExactMachineAndReadableGuard(t *testing.T) {
	t.Parallel()
	g := &Generator{}
	r := &Runner{opts: Options{MachineID: "machine", StateDir: t.TempDir()}}
	g.Keep(r)
	request := &linkv1.GenerateText{LaunchPolicy: &v1.ModelLaunchPolicy{ResolutionId: "resolution", Placement: &v1.ModelPlacement{MachineId: "other"}}}
	if g.ReconcileGeneration(t.Context(), request) != nil {
		t.Fatal("another machine's guard absence became cleanup proof")
	}
	request.LaunchPolicy.Placement.MachineId = "machine"
	path := generationGuardJournal(r.opts.StateDir, request)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if g.ReconcileGeneration(t.Context(), request) != nil {
		t.Fatal("an unreadable guard became cleanup proof")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if g.ReconcileGeneration(t.Context(), request).GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER {
		t.Fatal("proved cleanup was not definitive")
	}
}
