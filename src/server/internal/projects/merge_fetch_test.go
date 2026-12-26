package projects_test

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestMergedImportIsFetchedForItsNextDelivery(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(), notify.Migrations(), settings.Migrations(), connections.Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		testMergeFetch(t, migrated.NewStore(t, "merge_fetch", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "fetch.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), parts...); err != nil {
			t.Fatal(err)
		}
		testMergeFetch(t, db)
	})
}

func testMergeFetch(t *testing.T, db *store.Store) {
	repository, folder, project, first, merged := mergeID(t), mergeID(t), mergeID(t), strings.Repeat("a", 40), strings.Repeat("c", 40)
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	registry := machines.NewRegistry()
	var machine machines.Machine
	write := func(apply func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), apply); err != nil {
			t.Fatalf("%#v", err)
		}
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		if machine, err = registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: public, HostName: "Fixture", TokenID: mergeID(t)}); err != nil {
			return err
		}
		if err := registry.SetApproved(ctx, tx, machine.ID, "Fixture"); err != nil {
			return err
		}
		for _, row := range []struct {
			sql  string
			args []any
		}{
			{"INSERT INTO repositories(id,name,main_branch,remote,remote_omitted) VALUES ($1,'shop','main','https://github.com/octo/shop.git',false)", []any{repository}},
			{"INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path,first_commit,root_commits) VALUES ($1,$2,$3,'/work/shop',$4,$5)", []any{folder, repository, machine.ID, first, []string{first}}},
			{`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
 VALUES ($1,$2,$3,$4,$5,'Import','Goal','import','lgtm-studio-import','main','request',$6)`, []any{project, repository, folder, machine.ID, mergeID(t), first}},
			{"INSERT INTO import_github_delivery(project_id,repository,base_branch,base_commit,previous_basic) VALUES ($1,'octo/shop','main',$2,$3)", []any{project, merged, first}},
			{`INSERT INTO project_merges(project_id,state,target,requested_at,merge_commit,merged_at,github_merge_commit,published_head,delivery_remote,delivery_phase)
 VALUES ($1,'merged','main',clock_timestamp(),$2,clock_timestamp(),$2,$3,'https://github.com/octo/shop.git','fetch')`, []any{project, merged, first}},
		} {
			if _, err := tx.Exec(ctx, row.sql, row.args...); err != nil {
				return err
			}
		}
		return nil
	})
	sent := &mergeLinkDouble{}
	service := projects.NewService(db, auth.NewSessions(db, auth.Password{}), registry, sent, nil, t.Context(), projects.Limits{})
	ready := make(chan string, 4)
	service.SetImportMergeFetched(func(_ context.Context, _ *store.Tx, id string) error {
		ready <- id
		return nil
	})
	service.SetMergeDelivery(nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.RunMergeDelivery(ctx, func(err error) { t.Errorf("The delivery worker: %v", err) })
	}()
	t.Cleanup(func() { cancel(); <-done })

	record := func() (state, phase, problem, command string) {
		t.Helper()
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, "SELECT state,delivery_phase,delivery_error,coalesce(command_id,'') FROM project_merges WHERE project_id=$1", project).Scan(&state, &phase, &problem, &command)
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	next := func(n int) mergeSentCommand {
		t.Helper()
		storetest.Poll(t, "the fetch of the merge commit", func() bool {
			commands := sent.sent()
			_, phase, _, command := record()
			return len(commands) == n && phase == "fetching" && command == commands[n-1].id
		})
		command := sent.sent()[n-1]
		merge := command.command.GetMergeBranch()
		if sync := merge.GetGithubSync(); command.machine != machine.ID || !sync.GetFetchOnly() || sync.GetCommit() != merged || sync.GetRepository() != "octo/shop" || sync.GetFolderId() != folder || merge.GetFolderTarget() == nil {
			t.Fatal("the fetch does not name the confirmed merge", command)
		}
		return command
	}
	report := func(command mergeSentCommand, result *linkv1.BranchMerged) {
		t.Helper()
		result.CommandId, result.OperationId = command.id, command.command.GetMergeBranch().GetOperationId()
		write(func(ctx context.Context, tx *store.Tx) error {
			return service.ApplyBranchMerged(ctx, tx, machine.ID, result)
		})
	}
	again := func(want string) {
		t.Helper()
		state, phase, problem, _ := record()
		if state != "merged" || phase != "fetch" || !strings.Contains(problem, want) || len(ready) != 0 {
			t.Fatal("a failed fetch must stay open and keep the merge", state, phase, problem, len(ready))
		}
		write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE project_merges SET delivery_next=clock_timestamp() WHERE project_id=$1", project)
			return err
		})
	}
	report(next(1), &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_FAILED}})
	again("could not fetch the merge commit")
	command := next(2)
	write(func(ctx context.Context, tx *store.Tx) error {
		return service.SettleRepositoryCommand(ctx, tx, link.Settlement{MachineID: machine.ID, Command: &linkv1.Command{Id: command.id, Action: command.command.Action}, Outcome: link.OutcomeExpired})
	})
	again("could not fetch the merge commit")
	command = next(3)
	write(func(ctx context.Context, tx *store.Tx) error {
		return service.SettleRepositoryCommand(ctx, tx, link.Settlement{MachineID: machine.ID, Command: &linkv1.Command{Id: command.id, Action: command.command.Action}, Outcome: link.OutcomeFailed, RunnerTooOld: true})
	})
	again("Update the runner on this machine")
	command = next(4)
	report(command, &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: merged, BranchHead: merged}}})
	if state, phase, problem, _ := record(); state != "merged" || phase != "" || problem != "" || len(ready) != 1 || <-ready != project {
		t.Fatal("the fetched merge is not ready", state, phase, problem)
	}
	report(command, &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: merged, BranchHead: merged}}})
	if len(ready) != 0 {
		t.Fatal("a repeated report was announced twice")
	}
}
