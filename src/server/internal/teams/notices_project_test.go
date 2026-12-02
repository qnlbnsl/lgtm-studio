package teams

import (
	"context"
	"strings"
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// sentNotice is one notice that the fake sender stored.
type sentNotice struct{ machineID, leadID, workerID, text string }

// fakeSender stands in for the Agents part's waiting notices, and for its stall time.
type fakeSender struct{ sent []sentNotice }

func (f *fakeSender) SendNotice(_ context.Context, _ *store.Tx, machineID, leadID, workerID, text string) error {
	f.sent = append(f.sent, sentNotice{machineID, leadID, workerID, text})
	return nil
}

func (f *fakeSender) WorkerStall() time.Duration { return 10 * time.Minute }

// Stage 1, part 5: the repository agent hears of the leads of the projects that it started by the
// project's name, and of every merge of its repository's projects, on its own machine.
func TestRepositoryAgentNotices(t *testing.T) {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_repository_notices"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	write := func(what string, run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	write("The stand-in tables could not be made", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, name text NOT NULL, kind text,
    archived boolean NOT NULL, lead_agent_id text NOT NULL);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text NOT NULL);
INSERT INTO projects VALUES
    ('repo-project', 'r1', 'sample', 'repository', false, 'repo-agent'),
    ('old-repo-project', 'r1', 'sample', 'repository', true, 'old-agent'),
    ('work-1', 'r1', 'Import the data', 'work', false, 'lead-1'),
    ('work-2', 'r2', 'Other', 'work', false, 'lead-2');
INSERT INTO agents VALUES ('repo-agent', 'm-main'), ('old-agent', 'm-old'), ('lead-1', 'm-main'), ('lead-2', 'm-main')`)
		return err
	})
	sender := &fakeSender{}
	notices := &Notices{sender: sender, stall: sender}

	write("The lead's notice could not be stored", func(ctx context.Context, tx *store.Tx) error {
		for _, change := range []agents.WorkerChange{
			{Kind: agents.WorkerEnded, MachineID: "m-main", WorkerID: "lead-1", LeadID: "repo-agent", State: "failed",
				FailureReason: "machine_restarted", ProjectLead: true},
			{Kind: agents.WorkerStalled, MachineID: "m-main", WorkerID: "lead-1", LeadID: "repo-agent", ProjectLead: true},
		} {
			if err := notices.WorkerChanged(ctx, tx, change); err != nil {
				return err
			}
		}
		return nil
	})
	want := []sentNotice{
		{"m-main", "repo-agent", "lead-1", `The lead of project "Import the data" (work-1) errored. ` + FailureSentence("machine_restarted")},
		{"m-main", "repo-agent", "lead-1", `The lead of project "Import the data" (work-1) has written nothing for 10 minutes.`},
	}
	if len(sender.sent) != len(want) || sender.sent[0] != want[0] || sender.sent[1] != want[1] {
		t.Fatalf("The repository agent received %q, want %q.", sender.sent, want)
	}
	if FailureSentence("machine_restarted") == FailureSentence("") || FailureSentence("client_updated") == FailureSentence("") {
		t.Error("The reasons machine_restarted and client_updated must have sentences of their own.")
	}

	sender.sent = nil
	conflict := &webv1.ProjectMerge{Target: "main", Refusal: webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT,
		ConflictedPaths: []string{"a.go", "b.go"}, ConflictedPathsCut: true}
	write("The merge notices could not be stored", func(ctx context.Context, tx *store.Tx) error {
		for _, notice := range []projects.MergeNotice{
			{Kind: projects.MergeDeclined, RepositoryID: "r1", ProjectID: "work-1", ProjectName: "Import the data", LeadAgentID: "lead-1",
				Merge: &webv1.ProjectMerge{Target: "main", DeclineNote: new("Wait for the release.")}},
			{Kind: projects.MergeRefused, RepositoryID: "r1", ProjectID: "work-1", ProjectName: "Import the data", LeadAgentID: "lead-1",
				Merge: conflict},
			{Kind: projects.MergeMerged, RepositoryID: "r1", ProjectID: "work-1", ProjectName: "Import the data", LeadAgentID: "lead-1",
				Merge: &webv1.ProjectMerge{Target: "main", MergeCommit: new("abc123")}},
			// A repository without an agent hears nothing.
			{Kind: projects.MergeMerged, RepositoryID: "r2", ProjectID: "work-2", ProjectName: "Other", LeadAgentID: "lead-2",
				Merge: &webv1.ProjectMerge{Target: "main"}},
		} {
			if err := notices.MergeChanged(ctx, tx, notice); err != nil {
				return err
			}
		}
		return nil
	})
	if len(sender.sent) != 3 {
		t.Fatalf("The repository agent received %d merge notices, want 3: %q.", len(sender.sent), sender.sent)
	}
	for _, sent := range sender.sent {
		if sent.machineID != "m-main" || sent.leadID != "repo-agent" || sent.workerID != "lead-1" {
			t.Errorf("A merge notice went to %+v, want the current repository agent on its machine, about the project's lead.", sent)
		}
	}
	for i, wantText := range []string{
		"The owner declined the merge of project \"Import the data\" (work-1) into \"main\".\nThe owner's note:\n\nWait for the release.",
		"The merge of project \"Import the data\" (work-1) into \"main\" was refused: the merge conflicted and was undone.\n" +
			"The conflicted files are:\n- a.go\n- b.go\nMore files conflicted than are listed.",
		"The project \"Import the data\" (work-1) was merged into \"main\" with the merge commit abc123.",
	} {
		if sender.sent[i].text != wantText {
			t.Errorf("Merge notice %d is %q, want %q.", i+1, sender.sent[i].text, wantText)
		}
	}
	if long := cutNotice(strings.Repeat("é", 20_000)); len(long) > noticeBytes || !strings.HasSuffix(long, "[The notice is cut here.]") {
		t.Errorf("A long notice was cut to %d bytes, want at most %d with the cut line.", len(long), noticeBytes)
	}
}
