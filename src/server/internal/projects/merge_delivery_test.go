package projects_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestMergeDeliveryRetainsRemoteMergeWhenLocalSyncFails(t *testing.T) {
	t.Parallel()
	testDelivery(t, false, false, false)
}

func TestDirectImportDeliveryWithoutRepositoryAgent(t *testing.T) {
	t.Parallel()
	testDelivery(t, true, false, false)
}

func TestDirectImportDeliveryAutomatic(t *testing.T) {
	t.Parallel()
	testDelivery(t, true, true, false)
}

func TestDirectImportReplacementDelivery(t *testing.T) {
	t.Parallel()
	testDelivery(t, true, true, true)
}

func testDelivery(t *testing.T, direct, auto, replacement bool) {
	f := newMergeFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), workflow.Migrations(), notify.Migrations(), settings.Migrations(), connections.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE repositories SET remote = 'https://github.com/Octo/shop.git' WHERE id = $1`, f.repository)
	f.exec(t, `INSERT INTO github_accounts (login_key, login, connected_at, via) VALUES ('octo', 'Octo', now(), 'token')`)
	project, _, branch := f.workProject(t, f.repository, f.main, "main")
	if direct {
		branch = "lgtm-studio-import"
		if replacement {
			branch += "-" + project
		}
		f.exec(t, `DELETE FROM projects WHERE repository_id=$1 AND kind='repository'`, f.repository)
		f.exec(t, `UPDATE repository_folders SET held_by_agent_id=NULL WHERE id=$1`, f.main)
		f.exec(t, `UPDATE projects SET branch=$2 WHERE id=$1`, project, branch)
		if _, err := f.request(t, project, ""); !errors.Is(err, projects.ErrMergeUnavailable) {
			t.Fatalf("An ordinary project without a repository agent got %v", err)
		}
		f.exec(t, `UPDATE projects SET import_request_id=$1, import_start_commit=$2 WHERE id=$1`, project, f.mainCommit)
	}
	head, remote, merged := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	if direct {
		f.exec(t, `INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest,verdict,review)
		VALUES($1,$2,'key','scope',$3,'reviewed',$4)`, project, head, strings.Repeat("d", 64), []byte("checked"))
	}
	if direct && !auto {
		f.exec(t, "CREATE TABLE project_outputs(project_id text,phase_id text,number int,text text)")
		f.exec(t, "INSERT INTO project_outputs VALUES($1,'import',1,$2)", project, "Verified setup commit "+head)
	}
	var blocked int
	source := branch
	mergedImport := make(chan string, 2)
	if direct {
		f.service.SetImportBlocked(func(_ context.Context, _ *store.Tx, id string) error {
			if id != project {
				t.Errorf("Blocked unrelated project %s", id)
			}
			blocked++
			return nil
		})
	}
	if auto {
		source = ""
		f.exec(t, `INSERT INTO import_github_delivery(project_id,repository,base_branch,base_commit,verified_commit) VALUES ($1,'octo/shop','main',$2,$3)`, project, strings.Repeat("d", 40), head)
		f.service.SetImportPublished(func(_ context.Context, _ *store.Tx, id, commit string) error {
			if id != project || commit != merged {
				t.Errorf("Premature import completion %s %s", id, commit)
			}
			mergedImport <- commit
			return nil
		})
		if _, err := f.request(t, project, ""); !errors.Is(err, projects.ErrMergeUnavailable) {
			t.Fatalf("Agent bypassed verification: %v", err)
		}
	}
	body := "Review text"
	if direct {
		body = ""
	}
	remoteBranch := branch
	if replacement {
		remoteBranch = "lgtm-studio-import"
	}
	github := reviewProvider{t: t, branch: remoteBranch, body: body, remoteHead: remote, mergeCommit: merged}
	f.service.SetMergeDelivery(github, func(context.Context, string) (string, error) { return head, nil }, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.service.RunMergeDelivery(ctx, func(err error) { t.Errorf("Merge delivery worker: %v", err) })
	}()
	t.Cleanup(func() { cancel(); <-done })

	if direct {
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.PublishImport(ctx, tx, f.repository, project)
		}); err != nil {
			t.Fatal(err)
		}
	} else if outcome, err := f.request(t, project, "Review text"); err != nil ||
		outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
		t.Fatalf("RequestMerge returned %s and %v.", outcome, err)
	}
	// The double records a command inside the worker's transaction, before it commits. A real
	// machine receives the command only from the committed outbox, so each wait below also
	// waits for the committed record of the command.
	storetest.Poll(t, "the queued push", func() bool {
		sent := f.link.sent()
		return len(sent) > 0 && sent[0].command.GetPushBranch().GetBranch() == source &&
			f.committedCommand(t, project, "delivery_command", "delivery_phase = 'pushing'") == sent[0].id
	})
	push := f.link.sent()[0]
	if direct {
		if auto {
			v := push.command.GetPushBranch().GetVerifiedImport()
			if replacement && (v.GetReplacementProjectId() != project || push.command.GetPushBranch().GetRemoteBranch() != remoteBranch) {
				t.Fatal("Replacement delivery lost its local or remote branch")
			}
			if v.GetVerifiedCommit() != head || v.GetBaseBranch() != "main" || v.GetRepository() != "octo/shop" {
				t.Fatalf("Missing delivery binding: %v", v)
			}
		}
		failed := link.Settlement{MachineID: f.machine, Command: &linkv1.Command{Id: push.id}, Outcome: link.OutcomeFailed,
			PushBranch: &linkv1.PushBranchResult{Failure: "Remote branch in use."}}
		problem := failed.PushBranch.Failure
		if !auto {
			// A successful manual push can still report a different local revision.
			failed.Outcome = link.OutcomeDone
			failed.PushBranch = &linkv1.PushBranchResult{LocalCommit: strings.Repeat("e", 40), RemoteCommit: remote}
			problem = "Studio could not confirm publication of the verified import. Check the remote branch before retrying."
		}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.SettleMergePush(ctx, tx, failed)
		}); err != nil {
			t.Fatal(err)
		}
		if blocked != 1 || f.merge(t, project).GetDeliveryError() != problem || f.committedCommand(t, project, "delivery_command", "delivery_phase='blocked'") != push.id {
			t.Fatal("A refused import must wait for a retry without losing the verified commit.")
		}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.PublishImport(ctx, tx, f.repository, project)
		}); err != nil {
			t.Fatal(err)
		}
		storetest.Poll(t, "the retry of the same commit", func() bool {
			sent := f.link.sent()
			return len(sent) > 1 && (!auto || sent[1].command.GetPushBranch().GetVerifiedImport().GetVerifiedCommit() == head) &&
				f.committedCommand(t, project, "delivery_command", "delivery_phase='pushing'") == sent[1].id
		})
		push = f.link.sent()[1]
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleMergePush(ctx, tx, link.Settlement{MachineID: f.machine,
			Command: &linkv1.Command{Id: push.id}, Outcome: link.OutcomeDone,
			PushBranch: &linkv1.PushBranchResult{LocalCommit: head, RemoteCommit: remote}})
	}); err != nil {
		t.Fatal(err)
	}
	if auto {
		storetest.Poll(t, "the automatic remote merge", func() bool { return f.merge(t, project).GetMergeCommit() == merged })
		if got := f.notices.kinds(); len(got) != 0 {
			t.Fatalf("direct import sent repository chat notices: %v", got)
		}
		if len(mergedImport) != 1 || len(f.link.sent()) != 2 {
			t.Fatal("Expected one handover and no local sync")
		}
		return
	}
	storetest.Poll(t, "the open pull request", func() bool {
		merge := f.merge(t, project)
		return merge.GetDelivery().GetGithub().GetNumber() == 19 && merge.GetPublishedHead() == head && !merge.GetDeliveryPending()
	})
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project, ReviewedHead: head}, "approve-delivery")); err != nil {
		t.Fatal(err)
	}
	storetest.Poll(t, "the sync of the remote merge", func() bool {
		sent := f.link.sent()
		return len(sent) > 1 && sent[len(sent)-1].command.GetMergeBranch().GetGithubSync().GetCommit() == merged &&
			f.committedCommand(t, project, "command_id", "state = 'merging'") == sent[len(sent)-1].id
	})
	sync := f.link.sent()[len(f.link.sent())-1]
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyBranchMerged(ctx, tx, f.machine, &linkv1.BranchMerged{
			CommandId: sync.id, OperationId: sync.command.GetMergeBranch().GetOperationId(),
			Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_NOT_CLEAN},
		})
	}); err != nil {
		t.Fatal(err)
	}
	merge := f.merge(t, project)
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED || merge.GetMergeCommit() != merged ||
		merge.GetDelivery().GetGithub().GetState() != "MERGED" || !strings.Contains(merge.GetLocalSync(), "left alone") {
		t.Fatalf("The dirty checkout changed the GitHub result: %v.", merge)
	}
}

// committedCommand reads the command that the committed merge record of the project names in
// column, when the record matches condition, and the empty string otherwise.
func (f *mergeFixture) committedCommand(t *testing.T, project, column, condition string) string {
	t.Helper()
	var id string
	err := f.observer.QueryRow(t.Context(), "SELECT coalesce("+column+", '') FROM project_merges WHERE project_id = $1 AND "+condition, project).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatalf("The merge record of the project could not be read: %v", err)
	}
	return id
}

type reviewProvider struct {
	t                                     *testing.T
	branch, remoteHead, mergeCommit, body string
}

func (g reviewProvider) PrepareMergePull(_ context.Context, _, _ string, pull connections.PullRequest, _ string) (connections.PreparedMergePull, error) {
	if pull.Head != g.branch || pull.Title != "Work" || pull.Body != g.body || pull.Base != "main" {
		g.t.Errorf("The review would open a pull request with %+v.", pull)
	}
	return connections.PreparedMergePull{
		Delivery: &webv1.ProjectMerge_GitHub{Number: 19, State: "OPEN", Title: pull.Title, Body: pull.Body},
	}, nil
}

func (g reviewProvider) MergeReviewPull(_ context.Context, _, _ string, number uint64, pull connections.PullRequest, head string) (connections.PullMerge, error) {
	if number != 19 || pull.Head != g.branch || pull.Base != "main" || head != g.remoteHead {
		g.t.Errorf("The review would merge pull %d at %s with %+v.", number, head, pull)
	}
	return connections.PullMerge{Commit: g.mergeCommit}, nil
}
