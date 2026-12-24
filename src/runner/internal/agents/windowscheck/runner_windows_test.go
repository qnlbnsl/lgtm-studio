// These public API tests run separately from the Unix process fixtures in runner.
package windowscheck

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

type noSignIns struct{ t *testing.T }

func (s noSignIns) MaskSignIn(...string) { s.t.Error("native runner read credentials") }
func (s noSignIns) PutSignIn(context.Context, *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	s.t.Error("native runner tried to upload credentials")
	return nil, nil
}

func TestWindowsRunnerRefusesUnisolatedWork(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	iso := agents.NewIsolation(ctx, agents.IsolationOptions{Home: home, StandIn: true})
	result := iso.Probe(ctx)
	if result.Kind != sandbox.KindNone || result.State != sandbox.StateMissing || result.Program != "" {
		t.Fatal("native runner reported a working sandbox", result)
	}
	if path, err := iso.JobSandboxProgram(ctx); err == nil || path != "" {
		t.Fatal("native runner allowed a test job without isolation")
	}
	var event *linkv1.Event
	opts := agents.Options{
		StateDir: t.TempDir(), RunID: "fixture-run", Limit: 1, Keepers: true,
		Env:         []string{"HOME=" + home, "USERPROFILE=" + home},
		SignInStore: noSignIns{t},
		Emit:        func(_ context.Context, e *linkv1.Event) (uint64, error) { event = e; return 1, nil },
		Refresh:     func() error { t.Error("native runner reached the checkout"); return nil },
	}
	// A missing isolation object is never permission to run on the host.
	r, err := agents.New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown(ctx)
	if err := r.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	outcome, err := r.Start(ctx, "fixture-start", &linkv1.StartAgent{
		AgentId: "fixture-agent", Harness: "claude", Goal: "Check the fixture.",
		ResolvedPath:    filepath.Join(home, "checkout"),
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS,
	}, nil)
	if err != nil || outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED ||
		event.GetAgentStartFailed().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE {
		t.Fatalf("native start returned %v, %v, %v", outcome, err, event)
	}
	if _, err := r.CommitRelease(event, func() (uint64, error) { return 1, nil }); err != nil {
		t.Fatal(err)
	}
	event = nil
	signInID := "0190a0b0-0000-7000-8000-0000000000aa"
	chat := &linkv1.StartAgent{
		AgentId: "fixture-chat", Harness: "claude", Goal: "Check the fixture.",
		GlobalChat: true, ChatId: "0190a0b0-0000-7000-8000-0000000000cc", SignInId: &signInID,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
	}
	if !agents.ValidGlobalChatStart(chat) {
		t.Fatal("invalid global chat fixture")
	}
	outcome, err = r.Start(ctx, "fixture-global", chat, nil)
	if err != nil || outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED ||
		event.GetAgentStartFailed().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE {
		t.Fatalf("native global chat returned %v, %v, %v", outcome, err, event)
	}
	if _, err := r.CommitRelease(event, func() (uint64, error) { return 2, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(opts.StateDir, "chat-scratch")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("native global chat created scratch state", err)
	}
	signIn := &linkv1.BeginSignIn{SignInId: "fixture-account", AttemptId: "fixture-attempt", Harness: "claude", Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER}
	if r.BeginSignIn(signIn, opts.Emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatal("native sign-in attempted a home import")
	}
	if agents.GuardMain() == 0 || agents.KeeperMain() == 0 || agents.UsageRelayMain(home, nil) == 0 {
		t.Fatal("unsupported process role succeeded")
	}
	if agents.EndAgentsMain(opts.StateDir) != 0 {
		t.Fatal("quit failed after a refused start")
	}
}

func TestWindowsRefusesChatToolsAndPromotion(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if code := agents.ToolsMain(t.Context(), filepath.Join(dir, "tools.sock"), nil, nil, func(string) string {
		t.Fatal("native tools server read a credential")
		return ""
	}); code == 0 {
		t.Fatal("native tools server started")
	}
	reply, refusal := agents.StageChatPromotion(t.Context(), dir, dir, dir, &linkv1.StageChatPromotion{})
	if reply != nil || refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatal("native promotion was not refused", reply, refusal)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("native tools or promotion changed the fixture", err)
	}
}
