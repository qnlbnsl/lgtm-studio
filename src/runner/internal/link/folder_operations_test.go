package link

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// Tests of the folder operations of stage 1 in the link (s1-repo-C2): the clone, the merge and the
// log of a branch run as running work, report once through the required emitter, and answer the
// newest attempt.

type folderOperationFixture struct {
	*commandFixture
	events chan *linkv1.Event
	root   string
}

func newFolderOperationFixture(t *testing.T) *folderOperationFixture {
	t.Helper()
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	f := &folderOperationFixture{commandFixture: newCommandFixture(t, store, nil, nil, nil), events: make(chan *linkv1.Event, 4)}
	f.handler.filter = NewOutgoingFilter()
	f.root = t.TempDir()
	f.handler.runner.repositoryRoot = f.root
	f.handler.required = func(_ context.Context, event *linkv1.Event) (uint64, error) {
		f.events <- proto.CloneOf(event)
		return 1, nil
	}
	return f
}

// finish settles the next completion of running work, as the owner does.
func (f *folderOperationFixture) finish(t *testing.T) {
	t.Helper()
	select {
	case completion := <-f.handler.runnerCompletions():
		if err := f.handler.finishRunner(t.Context(), completion); err != nil {
			t.Fatalf("finish = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the folder operation did not complete")
	}
}

func (f *folderOperationFixture) event(t *testing.T) *linkv1.Event {
	t.Helper()
	select {
	case event := <-f.events:
		return event
	case <-time.After(10 * time.Second):
		t.Fatal("the folder operation sent no report")
		return nil
	}
}

func folderOperationCommand(n int, action any) *linkv1.Command {
	cmd := scanCommand(n, 1, tNow.Add(20*time.Second))
	switch action := action.(type) {
	case *linkv1.CloneRepository:
		cmd.Action = &linkv1.Command_CloneRepository{CloneRepository: action}
	case *linkv1.MergeBranch:
		cmd.Action = &linkv1.Command_MergeBranch{MergeBranch: action}
	case *linkv1.ReadBranchLog:
		cmd.Action = &linkv1.Command_ReadBranchLog{ReadBranchLog: action}
	}
	return cmd
}

func replaceFolderOperation[T any](t *testing.T, target *T, value T) {
	t.Helper()
	old := *target
	*target = value
	t.Cleanup(func() { *target = old })
}

func TestFolderOperationsReport(t *testing.T) {
	// Serial. The cases replace package-wide folder operations until cleanup.
	t.Run("clone", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		var stateDir string
		facts := &linkv1.FolderFacts{ResolvedPath: filepath.Join(f.root, "demo"), Name: "demo", MainBranch: "main", Clean: true}
		replaceFolderOperation(t, &cloneRepository, func(_ context.Context, root string, request *linkv1.CloneRepository, opts folders.CloneOptions) (*linkv1.FolderFacts, linkv1.CloneRefusal, error) {
			stateDir = opts.StateDir
			if root != f.root || request.GetName() != "demo" {
				return nil, linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE, nil
			}
			return facts, 0, nil
		})
		cmd := folderOperationCommand(1, &linkv1.CloneRepository{OperationId: sprint5ID(2), CloneLink: "https://git.example.invalid/demo.git", Name: "demo", ExpectedRoot: f.root})
		requireContinues(t, f.commandFixture, cmd)
		cloned := f.event(t).GetRepositoryCloned()
		if cloned.GetCommandId() != cmd.GetId() || cloned.GetOperationId() != sprint5ID(2) || !proto.Equal(cloned.GetFacts(), facts) {
			t.Fatalf("report = %v", cloned)
		}
		f.finish(t)
		f.reply(t, cmd, commandDone)
		if stateDir == "" || filepath.Join(stateDir, "client.db") != f.store.db.Path() {
			t.Fatalf("the clone's notes go to %q, not the state folder of client.db", stateDir)
		}
	})

	t.Run("clone with an unknown outcome sends no report", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		replaceFolderOperation(t, &cloneRepository, func(context.Context, string, *linkv1.CloneRepository, folders.CloneOptions) (*linkv1.FolderFacts, linkv1.CloneRefusal, error) {
			return nil, 0, folders.ErrCloneUnknown
		})
		cmd := folderOperationCommand(1, &linkv1.CloneRepository{OperationId: sprint5ID(2), CloneLink: "https://git.example.invalid/demo.git", Name: "demo", ExpectedRoot: f.root})
		requireContinues(t, f.commandFixture, cmd)
		f.finish(t)
		f.reply(t, cmd, commandFailed)
		if len(f.events) != 0 {
			t.Fatal("a clone with an unknown outcome sent a report")
		}
	})

	t.Run("merge with conflicted paths", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		long := strings.Repeat("x", conflictPathLimit+1)
		replaceFolderOperation(t, &mergeBranch, func(_ context.Context, request *linkv1.MergeBranch, opts folders.MergeOptions) (folders.MergeResult, error) {
			if opts.Workspace != f.root || request.GetTarget() != "main" {
				return folders.MergeResult{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_FAILED}, nil
			}
			return folders.MergeResult{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT, Conflicted: []string{"a.go", long, "b.go"}}, nil
		})
		cmd := folderOperationCommand(1, &linkv1.MergeBranch{OperationId: sprint5ID(2), ResolvedPath: f.root, Target: "main", Branch: "lgtm/work-abcdef"})
		requireContinues(t, f.commandFixture, cmd)
		merged := f.event(t).GetBranchMerged()
		if merged.GetCommandId() != cmd.GetId() || merged.GetRefusal() != linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT ||
			!slices.Equal(merged.GetConflictedPaths(), []string{"a.go", "b.go"}) || !merged.GetConflictedPathsCut() {
			t.Fatalf("report = %v", merged)
		}
		f.finish(t)
		f.reply(t, cmd, commandDone)
	})

	// A merge that its limit cut off and that could not be confirmed undone sends no report and
	// is answered as interrupted, so that the server refuses it as unknown (M3 of the conformance
	// review of repositories in full).
	t.Run("merge with an unknown outcome sends no report", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		replaceFolderOperation(t, &mergeBranch, func(context.Context, *linkv1.MergeBranch, folders.MergeOptions) (folders.MergeResult, error) {
			return folders.MergeResult{}, folders.ErrMergeUnknown
		})
		cmd := folderOperationCommand(1, &linkv1.MergeBranch{OperationId: sprint5ID(2), ResolvedPath: f.root, Target: "main", Branch: "lgtm/work-abcdef"})
		requireContinues(t, f.commandFixture, cmd)
		f.finish(t)
		f.reply(t, cmd, commandInterrupted)
		if len(f.events) != 0 {
			t.Fatal("a merge with an unknown outcome sent a report")
		}
	})

	t.Run("log", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		log := &linkv1.BranchLog{Commits: []*linkv1.BranchCommit{{Commit: strings.Repeat("a", 40), Subject: "First", Author: "Owner", CommittedUnix: 1}}}
		replaceFolderOperation(t, &readBranchLog, func(ctx context.Context, request *linkv1.ReadBranchLog, opts folders.BranchLogOptions) (*linkv1.BranchLog, linkv1.FolderRefusal) {
			if _, ok := ctx.Deadline(); !ok || opts.Display == nil || request.GetLimit() != 20 {
				return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE
			}
			return log, 0
		})
		cmd := folderOperationCommand(1, &linkv1.ReadBranchLog{OperationId: sprint5ID(2), ResolvedPath: f.root, Branch: "main", Limit: 20})
		requireContinues(t, f.commandFixture, cmd)
		seen := f.event(t).GetBranchLogSeen()
		if seen.GetCommandId() != cmd.GetId() || !proto.Equal(seen.GetLog(), log) {
			t.Fatalf("report = %v", seen)
		}
		f.finish(t)
		f.reply(t, cmd, commandDone)
	})
}

func TestFolderOperationsAdmission(t *testing.T) {
	// Serial. The cases replace package-wide folder operations until cleanup.
	t.Run("a second merge while one runs fails at once", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		release := make(chan struct{})
		replaceFolderOperation(t, &mergeBranch, func(context.Context, *linkv1.MergeBranch, folders.MergeOptions) (folders.MergeResult, error) {
			<-release
			return folders.MergeResult{Done: &linkv1.MergeDone{MergeCommit: strings.Repeat("b", 40), BranchHead: strings.Repeat("c", 40)}}, nil
		})
		first := folderOperationCommand(1, &linkv1.MergeBranch{OperationId: sprint5ID(2), ResolvedPath: f.root, Target: "dev", Branch: "work"})
		second := folderOperationCommand(3, &linkv1.MergeBranch{OperationId: sprint5ID(4), ResolvedPath: f.root, Target: "dev", Branch: "other"})
		requireContinues(t, f.commandFixture, first)
		requireContinues(t, f.commandFixture, second)
		f.reply(t, second, commandFailed)
		close(release)
		if f.event(t).GetBranchMerged().GetMerged().GetMergeCommit() == "" {
			t.Fatal("the first merge did not report its commit")
		}
		f.finish(t)
		f.reply(t, first, commandDone)
	})

	t.Run("without the required emitter the operations are unsupported", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		f.handler.required = nil
		cmd := folderOperationCommand(1, &linkv1.ReadBranchLog{OperationId: sprint5ID(2), ResolvedPath: f.root, Branch: "main", Limit: 1})
		requireContinues(t, f.commandFixture, cmd)
		f.reply(t, cmd, commandUnsupported)
	})

	t.Run("a wrong shape is an invalid command", func(t *testing.T) {
		f := newFolderOperationFixture(t)
		for name, action := range map[string]any{
			"log without a limit":    &linkv1.ReadBranchLog{OperationId: sprint5ID(2), ResolvedPath: f.root, Branch: "main"},
			"log over its limit":     &linkv1.ReadBranchLog{OperationId: sprint5ID(2), ResolvedPath: f.root, Branch: "main", Limit: 51},
			"merge without branch":   &linkv1.MergeBranch{OperationId: sprint5ID(2), ResolvedPath: f.root, Target: "main"},
			"long merge message":     &linkv1.MergeBranch{OperationId: sprint5ID(2), ResolvedPath: f.root, Target: "main", Branch: "w", Message: strings.Repeat("m", mergeMessageLimit+1)},
			"clone with a bad id":    &linkv1.CloneRepository{OperationId: "x", CloneLink: "https://a.invalid/b", Name: "b", ExpectedRoot: f.root},
			"clone with a long link": &linkv1.CloneRepository{OperationId: sprint5ID(2), CloneLink: strings.Repeat("l", cloneLinkLimit+1), Name: "b", ExpectedRoot: f.root},
		} {
			if _, err := f.handler.handle(t.Context(), folderOperationCommand(1, action)); !errors.Is(err, ErrInvalidCommand) {
				t.Errorf("%s: handle = %v, want an invalid command", name, err)
			}
		}
	})
}

func TestFolderOperationReportScreening(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("hidden-value-123456")
	screen := func(t *testing.T, event *linkv1.Event) (*linkv1.Event, error) {
		t.Helper()
		event = proto.CloneOf(event)
		unlock := filter.lockSecrets()
		defer unlock()
		handled, err := filter.screenFolderOperation(event)
		if !handled {
			t.Fatal("the report of a folder operation was not handled")
		}
		return event, err
	}
	at := timestamppb.New(tNow)

	merged := &linkv1.Event{HappenedAt: at, Report: &linkv1.Event_BranchMerged{BranchMerged: &linkv1.BranchMerged{
		OperationId: sprint5ID(1), CommandId: sprint5ID(2),
		Result:          &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT},
		ConflictedPaths: []string{"src/a.go", "keys/hidden-value-123456.txt"},
	}}}
	screened, err := screen(t, merged)
	if err != nil || !slices.Equal(screened.GetBranchMerged().GetConflictedPaths(), []string{"src/a.go"}) || !screened.GetBranchMerged().GetConflictedPathsCut() {
		t.Fatalf("screened merge = %v, %v; want the unsafe path left out and the list cut", screened, err)
	}

	seen := &linkv1.Event{HappenedAt: at, Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: &linkv1.BranchLogSeen{
		OperationId: sprint5ID(1), CommandId: sprint5ID(2),
		Result: &linkv1.BranchLogSeen_Log{Log: &linkv1.BranchLog{Commits: []*linkv1.BranchCommit{{
			Commit: strings.Repeat("a", 40), Subject: "Rotate hidden-value-123456", Author: "Owner",
		}}}},
	}}}
	screened, err = screen(t, seen)
	if err != nil || strings.Contains(screened.GetBranchLogSeen().GetLog().GetCommits()[0].GetSubject(), "hidden-value-123456") {
		t.Fatalf("screened log = %v, %v; want the subject masked", screened, err)
	}

	cloned := &linkv1.Event{HappenedAt: at, Report: &linkv1.Event_RepositoryCloned{RepositoryCloned: &linkv1.RepositoryCloned{
		OperationId: sprint5ID(1), CommandId: sprint5ID(2),
		Result: &linkv1.RepositoryCloned_Facts{Facts: &linkv1.FolderFacts{ResolvedPath: "/srv/hidden-value-123456", Name: "demo", MainBranch: "main"}},
	}}}
	screened, err = screen(t, cloned)
	if err != nil || screened.GetRepositoryCloned().GetRefusal() != linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE {
		t.Fatalf("screened clone = %v, %v; want PATH_NOT_USABLE", screened, err)
	}

	if handled, _ := filter.screenFolderOperation(&linkv1.Event{Report: &linkv1.Event_FolderSeen{FolderSeen: &linkv1.FolderSeen{}}}); handled {
		t.Fatal("another report was handled as a folder operation")
	}
}

func TestFolderOperationReportValidity(t *testing.T) {
	t.Parallel()
	merged := func(result *linkv1.BranchMerged) *linkv1.Event {
		result.OperationId, result.CommandId = sprint5ID(1), sprint5ID(2)
		return &linkv1.Event{Report: &linkv1.Event_BranchMerged{BranchMerged: result}}
	}
	commit := strings.Repeat("a", 40)
	for name, check := range map[string]struct {
		event *linkv1.Event
		want  bool
	}{
		"merge made":                 {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: commit, BranchHead: commit}}}), true},
		"already merged":             {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{BranchHead: commit, AlreadyMerged: true}}}), true},
		"merge without commit":       {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{BranchHead: commit}}}), false},
		"conflict with paths":        {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT}, ConflictedPaths: []string{"a"}}), true},
		"paths without conflict":     {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_FAILED}, ConflictedPaths: []string{"a"}}), false},
		"unknown refusal":            {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal(99)}}), false},
		"no result":                  {merged(&linkv1.BranchMerged{}), false},
		"another repository":         {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY}}), true},
		"not a repository":           {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY}}), true},
		"the refusal after the last": {merged(&linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY + 1}}), false},
		"a log of another repository": {&linkv1.Event{Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: &linkv1.BranchLogSeen{
			OperationId: sprint5ID(1), CommandId: sprint5ID(2),
			Result: &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY}}}}, true},
		"a log refused with a reserved value": {&linkv1.Event{Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: &linkv1.BranchLogSeen{
			OperationId: sprint5ID(1), CommandId: sprint5ID(2),
			Result: &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal(5)}}}}, false},
		"clone refusal": {&linkv1.Event{Report: &linkv1.Event_RepositoryCloned{RepositoryCloned: &linkv1.RepositoryCloned{
			OperationId: sprint5ID(1), CommandId: sprint5ID(2), Result: &linkv1.RepositoryCloned_Refusal{Refusal: linkv1.CloneRefusal_CLONE_REFUSAL_TIMED_OUT}}}}, true},
		"log over its limit": {&linkv1.Event{Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: &linkv1.BranchLogSeen{
			OperationId: sprint5ID(1), CommandId: sprint5ID(2),
			Result: &linkv1.BranchLogSeen_Log{Log: &linkv1.BranchLog{Commits: make([]*linkv1.BranchCommit, logLimitMax+1)}}}}}, false},
	} {
		handled, valid := validFolderOperationReport(check.event)
		if !handled || valid != check.want {
			t.Errorf("%s: handled %v, valid %v; want valid %v", name, handled, valid, check.want)
		}
	}
}
