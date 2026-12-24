package linktest

import (
	"fmt"
	"strings"
	"testing"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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

// A team of an import has one vendor, and its builder finishes without naming a commit. The team lead,
// which alone can start the task's reviewer, asks the owner for it and for nothing else. The permission
// and the reviewer hold the commit that the runner read at the finish, and not the builder's branch,
// which moves on afterwards.
func TestImportTeamReviewsWithOneVendor(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newScriptedImport(t)
	f.scripts.plan9 = func(id string, start *pb.StartAgent, _ bool) sprintNineConfig {
		config := f.scripts.base(id, start)
		steps := []sprintNineAction{nineWhere("place")}
		for i := range 64 {
			steps = append(steps, nineCall(sprintSevenCall{ArgumentsFile: fmt.Sprintf("args%d", i), Result: fmt.Sprintf("result%d", i)}))
		}
		config.Turns = [][]sprintNineAction{steps}
		return config
	}
	lead := f.startImport()
	lead.chooseExtras()
	f.sql("UPDATE sprints SET goal='Describe how the order service starts.' WHERE id=$1", f.sprint)
	teamID := lead.call("start_worker", uiArgs{
		"role": "team_lead", "sprint_id": f.sprint, "work_area": "backend", "task": "Describe the start command.",
	}).GetStartWorker().GetWorkerId()
	team := f.actor(teamID)
	team.call("move_sprint", uiArgs{"sprint_id": f.sprint, "to_phase_id": "decompose", "output": "One described command."})
	team.call("add_tasks", uiArgs{"sprint_id": f.sprint, "tasks": []any{
		partThreeATask("Start guide", "build", []string{"START.md"}), partThreeATask("Stop guide", "build", []string{"STOP.md"})}})
	task := scalar[string](t, f.db, "SELECT id FROM tasks WHERE sprint_id=$1 ORDER BY number LIMIT 1", f.sprint)
	team.call("move_sprint", uiArgs{"sprint_id": f.sprint, "to_phase_id": "execute", "output": "Two files, two builders."})
	builder := f.actor(team.call("start_worker", uiArgs{"role": "builder", "task_id": task}).GetStartWorker().GetWorkerId())
	restAWrite(t, builder.dir, "START.md", []byte("Run python3 product.py.\n"))
	finished := strings.TrimSpace(sprintNineCommit(t, builder.dir, "Describe the start"))
	builder.call("finish_task", uiArgs{"task_id": task, "outcome": "complete", "summary": "START.md describes the start.", "files_changed": []string{"START.md"}})
	review := scalar[string](t, f.db, "SELECT id FROM tasks WHERE subject_task_id=$1", task)
	if head := scalar[string](t, f.db, "SELECT coalesce(commit, 'none') || ' ' || coalesce(head_commit, 'none') FROM tasks WHERE id=$1", task); head != "none "+finished {
		t.Fatalf("The task holds the commit and the head %q, want none and %s.", head, finished)
	}

	start := uiArgs{"role": "reviewer", "task_id": review}
	question := uiArgs{"question": "May the author's vendor review it?", "task_id": review, "same_vendor_review": true}
	team.refused("start_worker", start, "same_vendor_review")
	team.refused("ask_owner", uiArgs{"question": "Which port should the service use?"}, "Only the import lead asks the owner")
	lead.refused("ask_owner", question, "belongs to the sprint of a team lead")
	// Without a known commit there is nothing that the owner can allow, and nothing to review.
	f.sql("UPDATE tasks SET head_commit=NULL WHERE id=$1", task)
	team.refused("ask_owner", question, "does not know the commit")
	team.refused("start_worker", start, "does not know the commit")
	f.sql("UPDATE tasks SET head_commit=$2 WHERE id=$1", task, finished)

	asked := team.call("ask_owner", question).GetAskOwner().GetRequestId()
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := stageOneAnswer(t, requests, &web.AnswerRequestRequest{RequestId: asked, Answer: &web.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
		t.Fatal(err)
	}
	start["user_model_grant_id"] = scalar[string](t, f.db, "SELECT id FROM model_policy_grants")
	waitFor(t, 30*time.Second, "the team lead to hear the owner's answer", func() bool {
		return scalar[bool](t, f.db, "SELECT EXISTS(SELECT FROM thread_items WHERE agent_id=$1 AND text LIKE '%' || $2 || '%')", teamID, start["user_model_grant_id"])
	})
	restAWrite(t, builder.dir, "START.md", []byte("Something else entirely.\n"))
	sprintNineCommit(t, builder.dir, "Replace the description")
	start["in_lead_checkout"] = true
	team.refused("start_worker", start, "Omit in_lead_checkout")
	delete(start, "in_lead_checkout")
	reviewer := f.actor(team.call("start_worker", start).GetStartWorker().GetWorkerId())
	if point := f.scripts.command(reviewer.start).GetWorktreeStartPoint(); point != finished {
		t.Fatalf("The reviewer started at %q, want the finished commit %s.", point, finished)
	}
	if head := sprintSevenGit(t, reviewer.dir, "rev-parse", "HEAD"); head != finished {
		t.Fatalf("The reviewer reads the commit %s, want %s.", head, finished)
	}
}
