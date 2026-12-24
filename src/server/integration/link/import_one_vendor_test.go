package linktest

import (
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The review of an import deliverable has no board task. With one vendor signed in, the Import lead
// asks the owner with the team as the reviewed subject. The permission holds the submission that
// the lead asked about: a new version of the deliverable needs a new question.
func TestImportReviewWithOneVendor(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newScriptedImport(t)
	lead := f.startImport()
	lead.chooseExtras()
	// The sample's screens and suites need a browser and a design editor. This deliverable is a file.
	f.sql("UPDATE sprints SET goal='Describe how the order service starts.' WHERE id=$1", f.sprint)
	worker := lead.call("start_worker", uiArgs{
		"role": "team_lead", "sprint_id": f.sprint, "work_area": "backend", "task": "Describe the start command.",
	}).GetStartWorker()
	team := f.actor(worker.WorkerId)
	for _, step := range [][2]string{{"decompose", "Solo: one file."}, {"execute", "Solo: One file needs one author."}, {"collect", "Described the command."}, {"verify", "The description is in the branch."}} {
		team.call("move_sprint", uiArgs{"sprint_id": f.sprint, "to_phase_id": step[0], "output": step[1]})
	}
	review := uiArgs{"role": "reviewer", "reviewed_subject_id": worker.WorkerId, "work_area": "backend", "complexity": "medium",
		"complexity_reason": "One described command.", "task": "Review the deliverable."}
	start := func(grant string) uiArgs {
		args := uiArgs{"user_model_grant_id": grant}
		for name, value := range review {
			args[name] = value
		}
		return args
	}
	lead.refused("start_worker", review, "same_vendor_review")

	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	ask := func() string {
		t.Helper()
		return lead.call("ask_owner", uiArgs{"question": "May the author's vendor review the description?", "same_vendor_review": true,
			"reviewed_subject_id": worker.WorkerId, "work_area": "backend", "complexity": "medium"}).GetAskOwner().GetRequestId()
	}
	accept := func(id string) {
		t.Helper()
		answered, err := stageOneAnswer(t, requests, &web.AnswerRequestRequest{RequestId: id, Answer: &web.AnswerRequestRequest_Accept{Accept: true}})
		if err != nil || answered.GetSameVendorReviewer().GetHarness() != "claude" {
			t.Fatalf("The owner's acceptance returned %v (%v).", answered, err)
		}
	}
	grants := func(before string) string {
		return scalar[string](t, f.db, "SELECT coalesce((SELECT id FROM model_policy_grants WHERE id<>$1),'')", before)
	}
	change := func(goal string) { f.sql("UPDATE sprints SET goal=$2 WHERE id=$1", f.sprint, goal) }

	// A change while the question is open leaves the acceptance without a permission.
	asked := ask()
	change("Describe how the order service starts and stops.")
	accept(asked)
	if id := grants(""); id != "" {
		t.Fatal("The acceptance of a changed deliverable gave a permission.")
	}
	// A change after the answer ends the permission.
	accept(ask())
	stale := grants("")
	change("Describe how the order service starts, stops and reports its state.")
	lead.refused("start_worker", start(stale), "Ask the owner again")
	accept(ask())
	grant := grants(stale)
	if grant == "" {
		t.Fatal("The second acceptance gave no new permission.")
	}
	reviewer := lead.call("start_worker", start(grant)).GetStartWorker()
	if reviewer.GetHarness() != "claude" {
		t.Fatalf("The reviewer started on %q, want Claude Code.", reviewer.GetHarness())
	}
	command := f.scripts.command(f.scripts.nextStart(t, reviewer.WorkerId, 0))
	if !strings.Contains(command.GetGoal(), "reports its state") {
		t.Fatal("The reviewer did not receive the allowed version of the requirement.")
	}
	if second := lead.invoke("start_worker", start(grant), ""); second.GetRefusal() == nil {
		t.Fatal("One permission started a second reviewer.")
	}
}
