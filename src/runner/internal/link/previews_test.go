package link

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
)

const testPreviewID = "0190a1b2-c3d4-7e5f-8a9b-000000000001"

// fakePreviewRunner keeps the preview commands that reach it.
type fakePreviewRunner struct {
	runs  []*linkv1.RunPreview
	stops []*linkv1.StopPreviewCommand
}

func (f *fakePreviewRunner) Withdraw(bool, bool) {}
func (f *fakePreviewRunner) Admit(run *linkv1.RunPreview, emit previews.Emit, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), linkv1.CommandOutcome) {
	f.runs = append(f.runs, run)
	return nil, outcomeDone
}

func (f *fakePreviewRunner) Stop(stop *linkv1.StopPreviewCommand, emit previews.Emit) linkv1.CommandOutcome {
	f.stops = append(f.stops, stop)
	return outcomeDone
}

// The shape of RunPreview and StopPreviewCommand is checked, and each reaches the agent supervisor of
// previews; a runner without one answers them unsupported.
func TestPreviewCommandsReachTheRunner(t *testing.T) {
	t.Parallel()
	valid := &linkv1.RunPreview{PreviewId: testPreviewID, CheckoutPath: "/work/repo", Command: "pnpm dev", Port: 5173}
	run := func(change func(*linkv1.RunPreview)) *linkv1.Command {
		request := &linkv1.RunPreview{PreviewId: valid.PreviewId, CheckoutPath: valid.CheckoutPath, Command: valid.Command, Port: valid.Port}
		if change != nil {
			change(request)
		}
		return &linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: request}}
	}
	if kind, err := runnerCommandKind(run(nil)); err != nil || kind != runnerPreviewRun {
		t.Fatalf("a valid start: %v, %v", kind, err)
	}
	scoped := func(r *linkv1.RunPreview) {
		r.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
		r.ComponentPath, r.PreparePackages = "src/client", true
		r.PackageManifests = []string{"src/client/ui/package.json"}
		r.WorkspaceLockfiles = []string{"pnpm-lock.yaml"}
	}
	if kind, err := runnerCommandKind(run(scoped)); err != nil || kind != runnerPreviewRun {
		t.Fatalf("nested application: %v, %v", kind, err)
	}
	for name, change := range map[string]func(*linkv1.RunPreview){
		"sibling": func(r *linkv1.RunPreview) {
			scoped(r)
			r.PackageManifests = append(r.PackageManifests, "src/other/package.json")
		},
		"sibling lockfile": func(r *linkv1.RunPreview) { scoped(r); r.WorkspaceLockfiles = []string{"src/other/pnpm-lock.yaml"} },
		"no manifests":     func(r *linkv1.RunPreview) { scoped(r); r.PackageManifests = nil },
		"manifest traversal": func(r *linkv1.RunPreview) {
			scoped(r)
			r.PackageManifests = []string{"src/client/../other/package.json"}
		},
		"unscoped preparation": func(r *linkv1.RunPreview) { r.PreparePackages = true },
		"unapproved workspace": func(r *linkv1.RunPreview) { r.WorkspaceLockfiles = []string{"pnpm-lock.yaml"} },
		"traversal": func(r *linkv1.RunPreview) {
			r.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
			r.ComponentPath = "../web"
			r.PreparePackages = true
		},
		"no identifier":    func(r *linkv1.RunPreview) { r.PreviewId = "preview" },
		"relative folder":  func(r *linkv1.RunPreview) { r.CheckoutPath = "work/repo" },
		"unclean folder":   func(r *linkv1.RunPreview) { r.CheckoutPath = "/work/../repo" },
		"empty command":    func(r *linkv1.RunPreview) { r.Command = "" },
		"long command":     func(r *linkv1.RunPreview) { r.Command = strings.Repeat("a", 1025) },
		"port zero":        func(r *linkv1.RunPreview) { r.Port = 0 },
		"port above range": func(r *linkv1.RunPreview) { r.Port = 65536 },
	} {
		if _, err := runnerCommandKind(run(change)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	stop := &linkv1.Command{Action: &linkv1.Command_StopPreview{StopPreview: &linkv1.StopPreviewCommand{PreviewId: testPreviewID}}}
	if kind, err := runnerCommandKind(stop); err != nil || kind != runnerPreviewStop {
		t.Fatalf("a valid stop: %v, %v", kind, err)
	}

	held := &fakePreviewRunner{}
	h := &commandHandler{runner: runnerCommandOptions{previews: held}}
	previewOutcome := func(msg *linkv1.Command, kind runnerKind) linkv1.CommandOutcome {
		_, outcome := h.previewCommand(msg, kind, func() bool { return true })
		return outcome
	}
	if outcome := previewOutcome(run(nil), runnerPreviewRun); outcome != outcomeUnsupported {
		t.Fatalf("a handler without required reports answered %v", outcome)
	}
	h.required = func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil }
	if previewOutcome(run(nil), runnerPreviewRun) != outcomeDone || previewOutcome(stop, runnerPreviewStop) != outcomeDone ||
		len(held.runs) != 1 || len(held.stops) != 1 || held.runs[0].GetPort() != 5173 {
		t.Fatalf("runs %v, stops %v", held.runs, held.stops)
	}
	var none *previews.Runner
	h.runner.previews = none
	if outcome := previewOutcome(run(nil), runnerPreviewRun); outcome != outcomeUnsupported {
		t.Fatalf("a runner without previews answered %v", outcome)
	}
}

// The error of a failed preview leaves the machine masked, a report that breaks its rules is
// refused, and a numbered report is valid on replay.
func TestPreviewReportsAreScreened(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("sk-preview-secret-value")
	report := func(state linkv1.PreviewRunState, detail string) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{
			PreviewId: testPreviewID, State: state, Error: detail}}}
	}
	failed := report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "token sk-preview-secret-value refused")
	failed.GetPreviewObserved().FailureReason = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED
	screened, err := filter.screenRunnerReport(failed)
	if err != nil {
		t.Fatal(err)
	}
	if text := screened.GetPreviewObserved().GetError(); screened.GetPreviewObserved().FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || strings.Contains(text, "sk-preview-secret-value") || !strings.Contains(text, "refused") {
		t.Fatalf("error %q", text)
	}
	for name, event := range map[string]*linkv1.Event{
		"missing reason":        report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "boom"),
		"running with an error": report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "boom"),
		"no state":              report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_UNSPECIFIED, ""),
		"long error":            report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, strings.Repeat("e", 2049)),
	} {
		if _, err := filter.screenRunnerReport(event); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	data, err := encodeReport(report(linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, ""))
	if err != nil {
		t.Fatalf("a stopped preview's report is not stored: %v", err)
	}
	if _, err := decodeNumberedReport(7, data); err != nil {
		t.Fatalf("a stored report of a preview is refused on replay: %v", err)
	}
}
