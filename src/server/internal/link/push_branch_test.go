package link

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestPushBranchRetainsTheDispatchedResult(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	machine := f.machine(t, bytes.Repeat([]byte{1}, 32), "push station")
	f.approve(t, machine.ID)
	stream := f.admit(t, machine.ID, 1)
	folder := fixtureStreamID(t)
	outboxFixtureExec(t, f.obs, `
CREATE TABLE repository_folders (id text PRIMARY KEY, machine_id text, resolved_path text, first_commit text, root_commits text[])`)
	const first, second = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	outboxFixtureExec(t, f.obs, `
INSERT INTO repository_folders VALUES ($1, $2, '/work/checked-out', $3, ARRAY[$3, $4])`, folder, machine.ID, first, second)
	source, destination := "feature/local", "feature/remote"
	var binding *linkv1.VerifiedImportPush
	var single *linkv1.ImportCommit
	dispatch := func() string {
		t.Helper()
		var id string
		err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := f.r.Lock(ctx, tx, machine.ID)
			if err != nil {
				return err
			}
			id, err = f.state.EnqueueCommand(ctx, tx, machine.ID, &linkv1.Command{
				Action: &linkv1.Command_PushBranch{PushBranch: &linkv1.PushBranch{
					FolderId: folder, ResolvedPath: "/work/another-folder", Branch: source, RemoteBranch: destination, VerifiedImport: binding, ImportCommit: single,
				}},
			}, time.Minute)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		outboxFixtureExec(t, f.obs, `
UPDATE link_commands SET sent_stream_id = $2, attempt = 1, dispatched = true WHERE id = $1`, id, stream.ID)
		return id
	}
	id := dispatch()
	payload := storetest.Scalar[[]byte](t, f.obs, "SELECT payload FROM link_commands WHERE id = $1", id)
	var queued linkv1.Command
	if err := proto.Unmarshal(payload, &queued); err != nil || queued.GetPushBranch().GetResolvedPath() != "/work/checked-out" {
		t.Fatal("The push did not bind the saved checkout.")
	}
	// The push names the saved checkout by its stored root commits (issues 1718 and 2033).
	if target := queued.GetPushBranch().GetFolderTarget(); target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED ||
		target.GetFolderId() != folder || !slices.Equal(target.GetRootCommits(), []string{first, second}) ||
		queued.GetPushBranch().GetFirstCommit() != first {
		t.Fatalf("The push named the folder %v, want the saved checkout's root commits.", target)
	}
	result := &linkv1.CommandResult{
		CommandId: id, Attempt: 1, Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE,
	}
	requireResultError(t, f, machine.ID, stream.ID, result, ErrInvalidMessage)
	result.PushBranch = &linkv1.PushBranchResult{RemoteCommit: strings.Repeat("1", 40), Published: 3}
	requireResultError(t, f, machine.ID, stream.ID, result, nil)
	outcome := storetest.Scalar[string](t, f.obs, "SELECT outcome FROM link_commands WHERE id = $1", id)
	raw := storetest.Scalar[[]byte](t, f.obs, "SELECT push_result FROM link_commands WHERE id = $1", id)
	var published linkv1.PushBranchResult
	if err := proto.Unmarshal(raw, &published); err != nil || outcome != "done" || !proto.Equal(result.PushBranch, &published) {
		t.Fatal("The successful push did not retain its result.")
	}

	source, destination = "", "lgtm-studio-import"
	const replacement = "0190a000-0000-7000-8000-000000000001"
	binding = &linkv1.VerifiedImportPush{ReplacementProjectId: replacement, Repository: "owner/project", BaseBranch: "main", BaseCommit: first, VerifiedCommit: second}
	single = &linkv1.ImportCommit{Title: "Import", Author: &linkv1.GitIdentity{Name: "octo", Email: "42+octo@users.noreply.github.com", Sign: true}, BaseCommit: first, VerifiedCommit: second, PublishedCommit: first, BaseBranch: "main"}
	verifiedID := dispatch()
	data := storetest.Scalar[[]byte](t, f.obs, "SELECT payload FROM link_commands WHERE id = $1", verifiedID)
	var verified linkv1.Command
	if err := proto.Unmarshal(data, &verified); err != nil || !proto.Equal(binding, verified.GetPushBranch().GetVerifiedImport()) || verified.GetPushBranch().GetBranch() != "" {
		t.Fatal("The outbox dropped the verified import binding.")
	}
	if !proto.Equal(single, verified.GetPushBranch().GetImportCommit()) {
		t.Fatal("The outbox dropped the commit of the import.")
	}
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		command, branch, err := PendingPushBranch(ctx, tx, machine.ID, folder)
		if command != verifiedID || branch != destination+"-"+replacement {
			t.Fatalf("Unbound import credentials: %q %q %v", command, branch, err)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result.CommandId = verifiedID
	requireResultError(t, f, machine.ID, stream.ID, result, nil)
	source, destination, binding = "feature/local", "feature/remote", nil
	single = nil
	var settled []Settlement
	if err := f.state.RegisterPart(PartHooks{CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
		CommandPushBranch: func(_ context.Context, _ *store.Tx, result Settlement) error {
			settled = append(settled, result)
			return nil
		},
	}}); err != nil {
		t.Fatal(err)
	}
	for i, reason := range []linkv1.PushFailureReason{
		linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED,
		linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK,
	} {
		id := dispatch()
		const installationID = 9
		isApp := reason == linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED
		if isApp {
			outboxFixtureExec(t, f.obs, `UPDATE link_commands SET push_installation_id = $2 WHERE id = $1`, id, installationID)
		}
		push := &linkv1.PushBranchResult{RemoteCommit: strings.Repeat("1", 40), FailureReason: reason}
		result := &linkv1.CommandResult{CommandId: id, Attempt: 1,
			Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, PushBranch: push}
		requireResultError(t, f, machine.ID, stream.ID, result, ErrInvalidMessage)

		result.Outcome = linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		push.RemoteCommit, push.Failure = "", strings.Repeat("x", 512)
		push.FailureReason = 999
		requireResultError(t, f, machine.ID, stream.ID, result, ErrInvalidMessage)
		push.FailureReason = reason
		if isApp {
			result.LastEventNumber = 1
		}
		requireResultError(t, f, machine.ID, stream.ID, result, nil)
		if isApp {
			if len(settled) != 0 {
				t.Fatal("The push settled before its event watermark was covered.")
			}
			if _, err := f.state.ApplyEvent(t.Context(), machine.ID, stream.ID, &linkv1.Event{Number: 1}); err != nil {
				t.Fatal(err)
			}
		}
		requireResultError(t, f, machine.ID, stream.ID, result, nil)

		if len(settled) != i+1 || !proto.Equal(settled[i].PushBranch, push) {
			t.Fatalf("Settlement of %s did not deliver the typed result once.", reason)
		}
		bound := settled[i].PushInstallationID
		if isApp && (bound == nil || *bound != installationID) || !isApp && bound != nil {
			t.Fatalf("Settlement of %s lost its issued installation binding.", reason)
		}
		raw := storetest.Scalar[[]byte](t, f.obs, "SELECT push_result FROM link_commands WHERE id = $1", id)
		var retained linkv1.PushBranchResult
		if err := proto.Unmarshal(raw, &retained); err != nil || !proto.Equal(&retained, push) {
			t.Fatalf("Settlement of %s did not retain the typed failure.", reason)
		}
	}
}
