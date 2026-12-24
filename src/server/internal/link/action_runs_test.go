package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const actionRun = "0190a000-0000-7000-8000-0000000000c3"

// The two commands of action runs keep their declared fields, and a command outside their bounds
// is refused. Stage 2, part 9, sprint F.
func TestActionCommandsKeepTheirFields(t *testing.T) {
	t.Parallel()
	run := &linkv1.RunAction{RunId: actionRun, CheckoutPath: "/work/trees/lead", Commit: strings.Repeat("a", 40),
		File: ".github/workflows/ci.yml", WorkflowSha256: strings.Repeat("b", 64), Branch: "lgtm/shop",
		EventName: "repository_dispatch", StudioSetupObject: strings.Repeat("c", 40), StudioSetupElsewhere: true}
	kind, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: run}})
	if err != nil || kind != string(CommandRunAction) || !proto.Equal(clean.GetRunAction(), run) {
		t.Fatalf("RunAction gave %q, %v, %v.", kind, clean, err)
	}
	kind, _, err = commandAction(&linkv1.Command{Action: &linkv1.Command_CancelActionRun{CancelActionRun: &linkv1.CancelActionRun{RunId: actionRun}}})
	if err != nil || kind != string(CommandCancelActionRun) {
		t.Fatalf("CancelActionRun gave %q, %v.", kind, err)
	}
	for name, bad := range map[string]func(*linkv1.RunAction){
		"missing approval": func(r *linkv1.RunAction) { r.WorkflowSha256 = "" },
		"missing setup":    func(r *linkv1.RunAction) { r.StudioSetupObject = "" },
		"invalid setup":    func(r *linkv1.RunAction) { r.StudioSetupObject = "abc" },
		"setup on push":    func(r *linkv1.RunAction) { r.EventName = "push" },
		"short commit":     func(r *linkv1.RunAction) { r.Commit = "abc" },
		"relative path":    func(r *linkv1.RunAction) { r.CheckoutPath = "trees/lead" },
		"absolute file":    func(r *linkv1.RunAction) { r.File = "/etc/ci.yml" },
		"no run":           func(r *linkv1.RunAction) { r.RunId = "" },
	} {
		copied := proto.Clone(run).(*linkv1.RunAction)
		bad(copied)
		if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: copied}}); err == nil {
			t.Errorf("%s: RunAction was accepted.", name)
		}
	}
}

// The three reports of a run are routed when their shape is valid, and dropped otherwise.
func TestActionReportsAreBounded(t *testing.T) {
	t.Parallel()
	exit := int32(1)
	cases := []struct {
		name  string
		event *linkv1.Event
		want  ReportKind
	}{
		{"plan", &linkv1.Event{Report: &linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{
			RunId: actionRun, Jobs: []*linkv1.ActionJobPlan{{Id: "test", Name: "Test", Steps: []string{"Run"}}}}}}, ReportActionRunStarted},
		{"too many jobs", &linkv1.Event{Report: &linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{
			RunId: actionRun, Jobs: make([]*linkv1.ActionJobPlan, ActionPlanLimit+1)}}}, ""},
		{"ended step", &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
			RunId: actionRun, Job: 0, Step: 1, State: linkv1.RunState_RUN_STATE_FAILED, ExitCode: &exit}}}, ReportActionStepChanged},
		{"exit of a running step", &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
			RunId: actionRun, State: linkv1.RunState_RUN_STATE_RUNNING, ExitCode: &exit}}}, ""},
		{"step outside the plan", &linkv1.Event{Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
			RunId: actionRun, Step: ActionPlanLimit, State: linkv1.RunState_RUN_STATE_RUNNING}}}, ""},
		{"end", &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
			RunId: actionRun, Outcome: linkv1.RunState_RUN_STATE_PASSED, Tests: &linkv1.TestCounts{Passed: 3}}}}, ReportActionRunEnded},
		{"end that runs", &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
			RunId: actionRun, Outcome: linkv1.RunState_RUN_STATE_RUNNING}}}, ""},
		{"long reason", &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
			RunId: actionRun, Outcome: linkv1.RunState_RUN_STATE_FAILED, Reason: strings.Repeat("x", ActionReasonLimit+1)}}}, ""},
	}
	for _, c := range cases {
		if got := actionReportKind(c.event); got != c.want {
			t.Errorf("%s: the kind is %q, want %q.", c.name, got, c.want)
		}
	}
}

// RunAction keeps the repository's owner/name that the run names as GITHUB_REPOSITORY, and refuses
// a name that GitHub would not allow. The second rehearsal of the move found every run named
// local/<folder>, because the rebuilt command dropped the field.
func TestRunActionKeepsTheRepositoryName(t *testing.T) {
	t.Parallel()
	run := &linkv1.RunAction{RunId: actionRun, CheckoutPath: "/work/trees/lead", Commit: strings.Repeat("a", 40),
		File: ".github/workflows/ci.yml", WorkflowSha256: strings.Repeat("b", 64), Branch: "main", Repository: "example-owner/storefront"}
	_, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: run}})
	if err != nil || clean.GetRunAction().GetRepository() != "example-owner/storefront" {
		t.Fatalf("RunAction gave %v, %v, want the repository example-owner/storefront.", clean, err)
	}
	for _, bad := range []string{"storefront", "a/b/c", "/storefront", "owner/", "owner/..", "own er/shop",
		"owner/shop\n", "owner/" + strings.Repeat("x", 101)} {
		copied := proto.Clone(run).(*linkv1.RunAction)
		copied.Repository = bad
		if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: copied}}); err == nil {
			t.Errorf("RunAction with the repository %q was accepted.", bad)
		}
	}
}
