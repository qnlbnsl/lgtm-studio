package projects_test

import (
	"context"
	"path"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const madeRoot = "/workspace/original"

type repositoryMadeFixture struct {
	*reportFixture
	creationService *projects.Service
	root            *repositoryRootDouble
	streamID        string
	mark            uint64
}

type madeOperation struct {
	call createRepositoryCall
	row  reportOperation
}

func newRepositoryMadeFixture(t *testing.T) *repositoryMadeFixture {
	t.Helper()
	report := newReportFixture(t, reportControls{})
	root := &repositoryRootDouble{State: report.state, machine: report.machine, root: madeRoot, fresh: true}
	return &repositoryMadeFixture{
		reportFixture: report, creationService: report.operationFixture.service(t, report.db, root),
		root: root, streamID: repositoryStreamID(t, report, report.machine),
	}
}

func (f *repositoryMadeFixture) admitCreation(t *testing.T) madeOperation {
	t.Helper()
	return f.admitCreationNamed(t, "new-repository")
}

// admitCreationNamed admits a creation of the repository name under the fixture's root.
func (f *repositoryMadeFixture) admitCreationNamed(t *testing.T, name string) madeOperation {
	t.Helper()
	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: name}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	caller := call.start(t, ctx, f.creationService)
	admission := awaitCreateRepository(t, f.operationFixture, call, madeRoot, caller)
	cancel()
	caller.Wait(t)
	return madeOperation{
		call: call, row: reportOperation{
			call: operationCall{machine: call.machine}, id: admission.operationID, command: admission.commandID,
		},
	}
}

func (op madeOperation) resolved() string { return path.Join(madeRoot, op.call.name) }

func (op madeOperation) evidence() *linkv1.RepositoryMade {
	return &linkv1.RepositoryMade{
		OperationId: op.row.id, CommandId: op.row.command,
		Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: op.resolved(), Name: op.call.name, MainBranch: "main",
			CheckedOutBranch: new("main"), Clean: true,
		}},
	}
}

func madeRefusal(op madeOperation, reason linkv1.RepositoryRefusal) *linkv1.RepositoryMade {
	return &linkv1.RepositoryMade{OperationId: op.row.id, CommandId: op.row.command,
		Result: &linkv1.RepositoryMade_Refusal{Refusal: reason}}
}

// repositoryMadeLinkDouble uses the existing numbered route to deliver a typed creation
// callback. Link item 3 provides the real RepositoryMade route for the composition test.
func (f *repositoryMadeFixture) repositoryMadeLinkDouble(t *testing.T,
	apply func(context.Context, *store.Tx, string) error) *link.State {
	t.Helper()
	state := link.NewState(f.db, f.registry, f.hub)
	if err := state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportFolderSeen: func(ctx context.Context, tx *store.Tx, machine string, _ *linkv1.Event) error {
				if apply == nil {
					return nil
				}
				return apply(ctx, tx, machine)
			},
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandLookAtFolder:   f.creationService.SettleRepositoryCommand,
			link.CommandMakeRepository: f.creationService.SettleRepositoryCommand,
		},
	}); err != nil {
		t.Fatal("The fixture could not register the repository callbacks.")
	}
	return state
}

func (f *repositoryMadeFixture) madeEvent(t *testing.T, machine, stream string, number uint64,
	made *linkv1.RepositoryMade) (link.EventResult, error) {
	t.Helper()
	state := f.repositoryMadeLinkDouble(t, func(ctx context.Context, tx *store.Tx, authenticatedMachine string) error {
		return f.creationService.ApplyRepositoryMade(ctx, tx, authenticatedMachine, made)
	})
	return state.ApplyEvent(t.Context(), machine, stream, repositoryEvent(number, madeCarrierEvent(made)))
}

func madeCarrierEvent(made *linkv1.RepositoryMade) *linkv1.FolderSeen {
	return &linkv1.FolderSeen{OperationId: made.GetOperationId(), CommandId: made.GetCommandId(),
		Result: &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE}}
}

func (f *repositoryMadeFixture) applyMade(t *testing.T, made *linkv1.RepositoryMade) {
	t.Helper()
	f.mark++
	result, err := f.madeEvent(t, f.machine, f.streamID, f.mark, made)
	f.requireCreationMark(t, f.machine, f.mark, result, err)
}

func (f *repositoryMadeFixture) requireCreationMark(t *testing.T, machine string, mark uint64, result link.EventResult, err error) {
	t.Helper()
	if err != nil || !result.Applied || result.Mark != mark {
		t.Fatal("The numbered report did not commit and advance the Link mark.")
	}
	f.requireMark(t, machine, mark)
}

func (f *repositoryMadeFixture) settle(t *testing.T, machine string, cmd *linkv1.Command, outcome link.SettlementOutcome) {
	t.Helper()
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, machine); err != nil {
			return err
		}
		return f.creationService.SettleRepositoryCommand(ctx, tx, link.Settlement{
			MachineID: machine, Command: cmd, Outcome: outcome,
		})
	})
	if err != nil {
		t.Fatal("The repository settlement callback did not commit.")
	}
}

func madeCommand(row reportOperation, name string) *linkv1.Command {
	return &linkv1.Command{Id: row.command, Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
		OperationId: row.id, Name: name, ExpectedRoot: madeRoot,
	}}}
}

func lookCommand(row reportOperation) *linkv1.Command {
	return &linkv1.Command{Id: row.command, Action: &linkv1.Command_LookAtFolder{LookAtFolder: &linkv1.LookAtFolder{
		OperationId: row.id, Path: "/workspace/checkout",
	}}}
}

func (f *repositoryMadeFixture) requireCreationReply(t *testing.T, op madeOperation) *webv1.CreateRepositoryResponse {
	t.Helper()
	row := f.row(t, op.row)
	var reply webv1.CreateRepositoryResponse
	if row.state != "succeeded" || row.failure != "" || proto.Unmarshal(row.reply, &reply) != nil ||
		reply.GetRepository() == nil || reply.GetFolder() == nil {
		t.Fatal("The creation did not store a complete successful repository reply.")
	}
	f.requireCreationReceipt(t, op)
	requireOperationReply(t, op.call.run(t.Context(), f.creationService, op.call.key), row.reply)
	requireRepositoryFolder(t, reply.GetFolder(), op.call.machine, op.resolved())
	requireRepositoryProjection(t, f.reportFixture, reply.GetRepository(), reply.GetFolder())
	return &reply
}

func (f *repositoryMadeFixture) requireCreationReceipt(t *testing.T, op madeOperation) {
	t.Helper()
	if !repositoryObserve[bool](t, f.reportFixture, `
SELECT EXISTS (SELECT FROM receipts r JOIN folder_operations o USING (request_key)
               WHERE o.id = $1 AND r.request_key = $2 AND r.held AND r.reply = convert_to(o.id, 'UTF8'))`, op.row.id, op.call.key) {
		t.Fatal("The original held receipt no longer identifies the creation operation.")
	}
}

func (f *repositoryMadeFixture) requireCreationFailure(t *testing.T, op madeOperation, state string, code connect.Code, sentence string) {
	t.Helper()
	if row := f.row(t, op.row); row.state != state || row.failure == "" || row.reply != nil {
		t.Fatalf("The creation did not store the expected %s state and refusal.", state)
	}
	f.requireCreationReceipt(t, op)
	requireOperationRefusal(t, op.call.run(t.Context(), f.creationService, op.call.key), code, sentence)
}

func (f *repositoryMadeFixture) requireNewRetentionStamp(t *testing.T, op madeOperation, before time.Time) {
	t.Helper()
	if !repositoryObserve[bool](t, f.reportFixture, `
SELECT COALESCE(retention_started_at BETWEEN $2 AND clock_timestamp(), false)
FROM folder_operations WHERE id = $1`, op.row.id, before) {
		t.Error("The first terminal creation write did not stamp retention with the database clock.")
	}
}

func (f *repositoryMadeFixture) replaceCurrentRoot(t *testing.T) {
	t.Helper()
	f.root.root = "/workspace/replacement"
	f.mark++
	result, err := f.state.ApplyEvent(t.Context(), f.machine, f.streamID, &linkv1.Event{
		Number: f.mark, Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{
			Os: "Linux", Cores: 2, Workspace: "/workspace", RepositoryRoot: new(f.root.root),
		}},
	})
	f.requireCreationMark(t, f.machine, f.mark, result, err)
}

func (f *repositoryMadeFixture) databaseTime(t *testing.T) time.Time {
	t.Helper()
	return repositoryObserve[time.Time](t, f.reportFixture, "SELECT clock_timestamp()")
}

func (f *repositoryMadeFixture) acceptCreationResult(t *testing.T, state *link.State, op madeOperation, outcome linkv1.CommandOutcome) {
	t.Helper()
	f.exec(t, "UPDATE link_commands SET dispatched = true, sent_stream_id = $2 WHERE id = $1", op.row.command, f.streamID)
	if err := state.AcceptResult(t.Context(), f.machine, f.streamID, &linkv1.CommandResult{
		CommandId: op.row.command, Attempt: 1, LastEventNumber: f.mark, Outcome: outcome,
	}); err != nil {
		t.Fatal("Link did not settle the dispatched creation result.")
	}
}

func TestRepositoryMadeEvidence(t *testing.T) {
	t.Parallel()
	t.Run("CapturedRootAndReplay", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op := f.admitCreation(t)
		f.replaceCurrentRoot(t)
		before := f.databaseTime(t)
		f.applyMade(t, op.evidence())
		reply := f.requireCreationReply(t, op)
		requireRepositoryMetadata(t, reply.GetRepository(), &webv1.Repository{
			Id: reply.GetRepository().GetId(), Name: op.call.name, MainBranch: "main", Letters: "NR",
		})
		if !repositoryObserve[bool](t, f.reportFixture,
			"SELECT first_commit IS NULL FROM repository_folders WHERE id = $1", reply.GetFolder().GetId()) {
			t.Error("The unborn checkout has a stored first commit.")
		}
		f.requireNewRetentionStamp(t, op, before)
		saved := f.row(t, op.row)
		stamp := repositoryObserve[time.Time](t, f.reportFixture, "SELECT retention_started_at FROM folder_operations WHERE id = $1", op.row.id)
		state := f.repositoryMadeLinkDouble(t, nil)
		f.acceptCreationResult(t, state, op, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE)
		f.requireCommand(t, op.row, 1, "done", "", nil)
		f.applyMade(t, madeRefusal(op, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS))
		f.requireUnchanged(t, op.row, saved)
		if got := repositoryObserve[time.Time](t, f.reportFixture, "SELECT retention_started_at FROM folder_operations WHERE id = $1", op.row.id); !got.Equal(stamp) {
			t.Error("A later result or report changed the first terminal timestamp.")
		}
		f.requireCommand(t, op.row, 1, "done", "", nil)

		f.root.fresh = false
		counts := f.counts(t)
		f.requireCreationReply(t, op)
		if f.counts(t) != counts {
			t.Error("Replaying the completed creation queued a command or rewrote its receipt.")
		}
		requireRepositoryCounts(t, f.reportFixture, 1, 1)
		requireRepositorySaves(t, f.reportFixture, reply.GetRepository().GetId())
	})

	t.Run("ContradictoryFacts", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		saved, folder := seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{first: new("existing-commit")})
		for _, tc := range []struct {
			name string
			edit func(*linkv1.FolderFacts)
		}{
			{"CurrentRoot", func(facts *linkv1.FolderFacts) { facts.ResolvedPath = path.Join(f.root.root, facts.Name) }},
			{"NestedChild", func(facts *linkv1.FolderFacts) { facts.ResolvedPath = path.Join(madeRoot, "nested", facts.Name) }},
			{"WrongName", func(facts *linkv1.FolderFacts) { facts.Name = "different-name" }},
			{"WrongMain", func(facts *linkv1.FolderFacts) { facts.MainBranch = "trunk" }},
			{"WrongCheckoutBranch", func(facts *linkv1.FolderFacts) { facts.CheckedOutBranch = new("topic") }},
			{"Detached", func(facts *linkv1.FolderFacts) { facts.CheckedOutBranch = nil }},
			{"Dirty", func(facts *linkv1.FolderFacts) { facts.Clean = false }},
			{"Remote", func(facts *linkv1.FolderFacts) { facts.Remote = new("https://example.test/new-repository.git") }},
			{"FirstCommit", func(facts *linkv1.FolderFacts) { facts.FirstCommit = new("unexpected-commit") }},
			{"CurrentCommit", func(facts *linkv1.FolderFacts) { facts.CurrentCommit = new("unexpected-commit") }},
			{"OmittedRemote", func(facts *linkv1.FolderFacts) { facts.RemoteOmitted = true }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				f.root.root = madeRoot
				op := f.admitCreation(t)
				f.replaceCurrentRoot(t)
				made := op.evidence()
				tc.edit(made.GetFacts())
				before := f.databaseTime(t)
				f.applyMade(t, made)
				f.requireCreationFailure(t, op, "failed", connect.CodeFailedPrecondition, repositoryCreationInvalidPath)
				f.requireNewRetentionStamp(t, op, before)
			})
		}
		saved.Folders = []*webv1.RepositoryFolder{folder}
		requireRepositoryProjection(t, f.reportFixture, saved, folder)
		requireRepositoryCounts(t, f.reportFixture, 1, 1)
		requireRepositorySaves(t, f.reportFixture)
	})

	t.Run("FixedRefusals", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		for _, tc := range []struct {
			name     string
			refusal  linkv1.RepositoryRefusal
			code     connect.Code
			sentence string
		}{
			{"NameExists", linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS, connect.CodeAlreadyExists, "That repository name already exists on the machine."},
			{"PathNotUsable", linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE, connect.CodeFailedPrecondition, repositoryCreationInvalidPath},
			{"NotReadable", linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NOT_READABLE, connect.CodeFailedPrecondition, "The folder cannot be read."},
			{"InitializationFailed", linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED, connect.CodeFailedPrecondition, "The machine could not initialize the repository."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				op := f.admitCreation(t)
				before := f.databaseTime(t)
				f.applyMade(t, madeRefusal(op, tc.refusal))
				f.requireCreationFailure(t, op, "failed", tc.code, tc.sentence)
				f.requireNewRetentionStamp(t, op, before)
				failed := f.row(t, op.row)
				f.applyMade(t, op.evidence())
				f.requireUnchanged(t, op.row, failed)
			})
		}
		f.requireNoMembership(t)
	})

	t.Run("OrdinaryOutcomes", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		for _, tc := range []struct {
			outcome         link.SettlementOutcome
			state, sentence string
		}{
			{link.OutcomeExpired, "failed", "The machine did not take the folder command."},
			{link.OutcomeUnsupported, "failed", "The machine did not take the folder command."},
			{link.OutcomeDone, "unknown", repositoryCreationUnknown},
			{link.OutcomeFailed, "unknown", repositoryCreationUnknown},
			{link.OutcomeInterrupted, "unknown", repositoryCreationUnknown},
			{link.OutcomeTimedOut, "unknown", repositoryCreationUnknown},
			{link.OutcomeHistoryRestored, "unknown", repositoryCreationUnknown},
		} {
			t.Run(string(tc.outcome), func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				op := f.admitCreation(t)
				before := f.databaseTime(t)
				cmd := madeCommand(op.row, op.call.name)
				f.settle(t, f.machine, cmd, tc.outcome)
				f.requireCreationFailure(t, op, tc.state, connect.CodeDeadlineExceeded, tc.sentence)
				f.requireNewRetentionStamp(t, op, before)
				settled := f.row(t, op.row)
				f.settle(t, f.machine, cmd, link.OutcomeDone)
				f.requireUnchanged(t, op.row, settled)
			})
		}
		f.requireNoMembership(t)
	})

	t.Run("Correlation", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op, other := f.admitCreation(t), f.admitCreation(t)
		before, otherBefore := f.row(t, op.row), f.row(t, other.row)
		for _, tc := range []struct {
			name string
			edit func(*linkv1.RepositoryMade)
		}{
			{"Operation", func(made *linkv1.RepositoryMade) { made.OperationId = other.row.id }},
			{"Command", func(made *linkv1.RepositoryMade) { made.CommandId = other.row.command }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				made := op.evidence()
				tc.edit(made)
				f.applyMade(t, made)
				f.requireUnchanged(t, op.row, before)
				f.requireUnchanged(t, other.row, otherBefore)
				f.requireNoMembership(t)
			})
		}
		t.Run("Machine", func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			peer := f.registerPeer(t, "Other creation fixture")
			f.open(t, peer, 0)
			result, err := f.madeEvent(t, peer.ID, repositoryStreamID(t, f.reportFixture, peer.ID), 1, op.evidence())
			f.requireCreationMark(t, peer.ID, 1, result, err)
			f.requireUnchanged(t, op.row, before)
			f.requireNoMembership(t)
		})
		for _, add := range []bool{false, true} {
			name := "Inspect"
			if add {
				name = "Add"
			}
			t.Run(name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				look := f.admit(t, projectMigrationID(t), add)
				lookBefore := f.row(t, look)
				made := op.evidence()
				made.OperationId, made.CommandId = look.id, look.command
				f.applyMade(t, made)
				f.applyMade(t, &linkv1.RepositoryMade{OperationId: look.id, CommandId: look.command,
					Result: &linkv1.RepositoryMade_Refusal{Refusal: linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS}})
				f.requireUnchanged(t, look, lookBefore)
				f.requireNoMembership(t)
			})
		}
		t.Run("ValidAfterMismatches", func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			f.applyMade(t, op.evidence())
			f.requireCreationReply(t, op)
		})
	})

	// A settlement closes a creation only when its machine, operation and command all match (issue 1756).
	t.Run("SettlementCorrelation", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		peer := f.registerPeer(t, "Other settlement fixture")
		op, other := f.admitCreation(t), f.admitCreation(t)
		before, otherBefore := f.row(t, op.row), f.row(t, other.row)
		for _, tc := range []struct {
			name    string
			machine string
			edit    func(*linkv1.Command)
		}{
			{"Machine", peer.ID, func(*linkv1.Command) {}},
			{"Operation", f.machine, func(cmd *linkv1.Command) { cmd.GetMakeRepository().OperationId = other.row.id }},
			{"Command", f.machine, func(cmd *linkv1.Command) { cmd.Id = other.row.command }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				cmd := madeCommand(op.row, op.call.name)
				tc.edit(cmd)
				f.settle(t, tc.machine, cmd, link.OutcomeExpired)
				f.requireUnchanged(t, op.row, before)
				f.requireUnchanged(t, other.row, otherBefore)
			})
		}
		t.Run("ValidAfterMismatches", func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			f.settle(t, f.machine, madeCommand(op.row, op.call.name), link.OutcomeExpired)
			f.requireCreationFailure(t, op, "failed", connect.CodeDeadlineExceeded, "The machine did not take the folder command.")
			f.requireUnchanged(t, other.row, otherBefore)
		})
	})

	t.Run("NoEvidence", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op := f.admitCreation(t)
		before := f.row(t, op.row)
		for _, reason := range []linkv1.RepositoryRefusal{linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_UNSPECIFIED, 99} {
			f.applyMade(t, madeRefusal(op, reason))
			f.requireUnchanged(t, op.row, before)
		}
		made := op.evidence()
		made.Result = nil
		f.applyMade(t, made)
		f.requireUnchanged(t, op.row, before)
		f.requireNoMembership(t)
		f.applyMade(t, op.evidence())
		f.requireCreationReply(t, op)
	})

	t.Run("FolderSeenCannotSettleCreation", func(t *testing.T) {
		t.Parallel()
		for _, arm := range []string{"Facts", "Refusal"} {
			t.Run(arm, func(t *testing.T) {
				t.Parallel()
				f := newRepositoryMadeFixture(t)
				op := f.admitCreation(t)
				before := f.row(t, op.row)
				seen := op.row.facts()
				if arm == "Refusal" {
					seen.Result = &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE}
				}
				f.mark++
				result, err := f.state.ApplyEvent(t.Context(), f.machine, f.streamID, repositoryEvent(f.mark, seen))
				f.requireCreationMark(t, f.machine, f.mark, result, err)
				f.requireUnchanged(t, op.row, before)
				f.requireNoMembership(t)
				f.applyMade(t, op.evidence())
				f.requireCreationReply(t, op)
			})
		}
	})

	t.Run("SettlementKinds", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		for _, add := range []bool{false, true} {
			name := "Inspect"
			if add {
				name = "Add"
			}
			t.Run("MakeCannotSettle"+name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				look := f.admit(t, projectMigrationID(t), add)
				before := f.row(t, look)
				f.settle(t, f.machine, madeCommand(look, "new-repository"), link.OutcomeExpired)
				f.requireUnchanged(t, look, before)
				if add {
					f.settle(t, f.machine, lookCommand(look), link.OutcomeExpired)
					f.requireFailure(t, look, "not_taken", connect.CodeDeadlineExceeded, "The machine did not take the folder command.")
				} else {
					f.settle(t, f.machine, lookCommand(look), link.OutcomeHistoryRestored)
					f.requireFailure(t, look, "no_answer", connect.CodeDeadlineExceeded, operationDeadline)
				}
			})
		}
		t.Run("LookCannotSettleCreation", func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			op := f.admitCreation(t)
			before := f.row(t, op.row)
			f.settle(t, f.machine, lookCommand(op.row), link.OutcomeDone)
			f.requireUnchanged(t, op.row, before)
			err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
					return err
				}
				return f.creationService.SettleCommand(ctx, tx, f.machine, op.row.command, string(link.OutcomeDone))
			})
			if err != nil {
				t.Error("The original Look settlement did not ignore the creation row.")
			}
			f.requireUnchanged(t, op.row, before)
			f.applyMade(t, op.evidence())
			f.requireCreationReply(t, op)
		})
	})

	t.Run("Removed", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op := f.admitCreation(t)
		f.exec(t, `UPDATE folder_operations SET state = 'failed', failure = 'machine_removed',
retention_started_at = clock_timestamp() WHERE id = $1`, op.row.id)
		before := f.row(t, op.row)
		f.applyMade(t, op.evidence())
		f.applyMade(t, madeRefusal(op, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS))
		f.requireUnchanged(t, op.row, before)
		f.requireCreationFailure(t, op, "failed", connect.CodeNotFound, "The machine was removed.")
		f.requireNoMembership(t)
	})

	t.Run("RowLockBeforeAttachment", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op := f.admitCreation(t)
		f.exec(t, `
CREATE SEQUENCE fixture_creation_reached_attachment;
CREATE FUNCTION fixture_observe_creation_attachment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM nextval('fixture_creation_reached_attachment');
    RETURN NEW;
END;
$$;
CREATE TRIGGER fixture_observe_creation_attachment BEFORE INSERT ON repositories
FOR EACH ROW EXECUTE FUNCTION fixture_observe_creation_attachment();`)
		gate, err := f.observer.Begin(t.Context())
		if err != nil {
			t.Fatal("The fixture could not open the operation lock transaction.")
		}
		defer func() { _ = gate.Rollback(context.Background()) }()
		if _, err := gate.Exec(t.Context(), "SELECT id FROM folder_operations WHERE id = $1 FOR UPDATE", op.row.id); err != nil {
			t.Fatal("The fixture could not lock the creation operation.")
		}
		made := op.evidence()
		state := f.repositoryMadeLinkDouble(t, func(ctx context.Context, tx *store.Tx, machine string) error {
			return f.creationService.ApplyRepositoryMade(ctx, tx, machine, made)
		})
		applying := storetest.Start(t, func() repositoryEventResult {
			result, err := state.ApplyEvent(t.Context(), f.machine, f.streamID, repositoryEvent(1, madeCarrierEvent(made)))
			return repositoryEventResult{result: result, err: err}
		})
		awaitRepositoryBlock(t, f.reportFixture, applying, int32(f.observer.PgConn().PID()))
		if repositoryObserve[bool](t, f.reportFixture, "SELECT is_called FROM fixture_creation_reached_attachment") {
			t.Error("The report attempted to attach a repository before locking the matching operation.")
		}
		f.requireMark(t, f.machine, 0)
		whileBlocked := f.databaseTime(t)
		if err := gate.Commit(t.Context()); err != nil {
			t.Fatal("The fixture could not release the creation operation lock.")
		}
		applied := applying.Wait(t)
		f.requireCreationMark(t, f.machine, 1, applied.result, applied.err)
		f.requireCreationReply(t, op)
		f.requireNewRetentionStamp(t, op, whileBlocked)
	})

	t.Run("AtomicRollback", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		op := f.admitCreation(t)
		before := f.row(t, op.row)
		f.exec(t, `
CREATE SEQUENCE fixture_creation_reached_feed;
CREATE FUNCTION fixture_refuse_creation_feed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.topic = 'repositories' AND EXISTS (
        SELECT FROM folder_operations o JOIN link_machines m USING (machine_id)
        JOIN repository_folders f USING (machine_id)
        WHERE o.kind = 'create' AND o.state = 'succeeded' AND o.reply IS NOT NULL
          AND m.event_mark = 1 AND f.resolved_path = o.expected_root || '/' || o.requested_name
    ) THEN
        PERFORM nextval('fixture_creation_reached_feed');
        RAISE EXCEPTION 'The creation fixture refused the feed write.';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER fixture_refuse_creation_feed BEFORE INSERT ON feed
FOR EACH ROW EXECUTE FUNCTION fixture_refuse_creation_feed();`)
		result, err := f.madeEvent(t, f.machine, f.streamID, 1, op.evidence())
		if err == nil || result.Applied || result.Mark != 0 {
			t.Error("The injected feed failure did not abort the complete Link write.")
		}
		if !repositoryObserve[bool](t, f.reportFixture, "SELECT is_called FROM fixture_creation_reached_feed") {
			t.Error("The write did not reach the fault with the new membership, reply and mark visible inside it.")
		}
		f.requireMark(t, f.machine, 0)
		f.requireUnchanged(t, op.row, before)
		f.requireCreationReceipt(t, op)
		f.requireNoMembership(t)

		f.exec(t, "DROP TRIGGER fixture_refuse_creation_feed ON feed")
		f.applyMade(t, op.evidence())
		reply := f.requireCreationReply(t, op)
		requireRepositorySaves(t, f.reportFixture, reply.GetRepository().GetId())
	})

	t.Run("FeedRefresh", testRepositoryMadeFeedRefresh)
}

func testRepositoryMadeFeedRefresh(t *testing.T) {
	t.Parallel()
	f := newRepositoryMadeFixture(t)
	add, caller := startRepositoryAdd(t, f.reportFixture, f.machine, nil, "~/manual")
	op := f.admitCreation(t)
	made := op.evidence()
	seen := (repositoryOrigin{first: new("manual-first-commit")}).report(add, "/workspace/manual")
	var observedRefresh bool
	state := f.repositoryMadeLinkDouble(t, func(ctx context.Context, tx *store.Tx, machine string) error {
		observedRefresh = link.UseFeedRefresh(ctx)
		if err := f.creationService.ApplyFolderSeen(ctx, tx, machine, seen); err != nil {
			return err
		}
		return f.creationService.ApplyRepositoryMade(ctx, tx, machine, made)
	})
	// Link item 4 selects refresh when an event covers at least two staged outcomes.
	// The staged declaration yields ordinary publication until that selector lands.
	for range 2 {
		look := f.admit(t, projectMigrationID(t), false)
		f.exec(t, "UPDATE link_commands SET dispatched = true, sent_stream_id = $2 WHERE id = $1", look.command, f.streamID)
		if err := state.AcceptResult(t.Context(), f.machine, f.streamID, &linkv1.CommandResult{
			CommandId: look.command, Attempt: 1, LastEventNumber: 1, Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE,
		}); err != nil {
			t.Fatal("Link did not stage the fixture result.")
		}
		f.requireCommand(t, look, 1, "", "done", new(uint64(1)))
	}
	head := repositoryFeedHead(t, f.reportFixture)
	result, err := state.ApplyEvent(t.Context(), f.machine, f.streamID, repositoryEvent(1, madeCarrierEvent(made)))
	f.requireCreationMark(t, f.machine, 1, result, err)
	addedRow, added := requireRepositoryAdd(t, f.reportFixture, add, caller.Wait(t))
	requireOperationReply(t, add.call.run(t.Context(), f.service, add.call.key), addedRow.reply)
	created := f.requireCreationReply(t, op)
	requireRepositoryCounts(t, f.reportFixture, 2, 2)
	if observedRefresh {
		requireRepositorySavesAfter(t, f.reportFixture, head, "refresh")
	} else {
		requireRepositorySavesAfter(t, f.reportFixture, head, added.GetRepository().GetId(), created.GetRepository().GetId())
		t.Log("The staged Link fixture supplied ordinary publication. Link item 7 verifies selection of refresh mode.")
	}
}

func TestRepositoryMadeSharesAttachment(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"ManualThenCreation", "CreationThenManual"} {
		t.Run(order, func(t *testing.T) {
			t.Parallel()
			f := newRepositoryMadeFixture(t)
			op := f.admitCreation(t)
			manualFacts := repositoryOrigin{
				remote: new("https://example.test/new-repository.git"), first: new("saved-first-commit"),
			}.report
			var firstRepository *webv1.Repository
			var firstFolder *webv1.RepositoryFolder
			var firstTerminal time.Time
			if order == "ManualThenCreation" {
				// Seed the retained unknown state. Ordinary outcome mapping is observed separately.
				f.exec(t, `UPDATE folder_operations SET state = 'unknown', failure = 'unknown',
retention_started_at = clock_timestamp() - interval '1 hour' WHERE id = $1`, op.row.id)
				firstTerminal = repositoryObserve[time.Time](t, f.reportFixture,
					"SELECT retention_started_at FROM folder_operations WHERE id = $1", op.row.id)
				f.acceptCreationResult(t, f.state, op, linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED)
				f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
				add, caller := startRepositoryAdd(t, f.reportFixture, f.machine, nil, "~/manual")
				applyRepositoryEvent(t, f.reportFixture, f.streamID, add, &f.mark, manualFacts(add, op.resolved()))
				_, reply := requireRepositoryAdd(t, f.reportFixture, add, caller.Wait(t))
				firstRepository, firstFolder = reply.GetRepository(), reply.GetFolder()
			} else {
				f.applyMade(t, op.evidence())
				reply := f.requireCreationReply(t, op)
				firstRepository, firstFolder = reply.GetRepository(), reply.GetFolder()
			}

			// Give the saved checkout a later hold and different per-checkout evidence.
			holder := projectMigrationID(t)
			// The repository's set is its one folder's set, from which it is derived, so a report of
			// the same roots changes neither (review 2 of issue 2033).
			checkoutRoot := rootOf("checkout-first-commit")
			savedRoot := checkoutRoot
			f.exec(t, `UPDATE repository_folders SET held_by_agent_id = $2, first_commit = $3, root_commits = ARRAY[$3] WHERE id = $1`,
				firstFolder.GetId(), holder, checkoutRoot)
			f.exec(t, `UPDATE repositories SET main_branch = 'saved-main', first_commit = $2, root_commits = ARRAY[$2],
remote = 'https://example.test/new-repository.git' WHERE id = $1`, firstRepository.GetId(), savedRoot)
			want := &webv1.Repository{Id: firstRepository.GetId(), Name: op.call.name, MainBranch: "saved-main", Letters: "NR",
				FirstCommit: &savedRoot, Remote: new("https://example.test/new-repository.git")}
			requireHold := func(t *testing.T) {
				t.Helper()
				if !repositoryObserve[bool](t, f.reportFixture, `
SELECT COALESCE(held_by_agent_id = $2 AND first_commit = $3 AND root_commits = ARRAY[$3], false)
FROM repository_folders WHERE id = $1`, firstFolder.GetId(), holder, checkoutRoot) {
					t.Error("Reusing the checkout replaced its saved first commit or its later hold.")
				}
			}

			var secondRepository *webv1.Repository
			var secondFolder *webv1.RepositoryFolder
			if order == "ManualThenCreation" {
				f.applyMade(t, op.evidence())
				reply := f.requireCreationReply(t, op)
				secondRepository, secondFolder = reply.GetRepository(), reply.GetFolder()
				got := repositoryObserve[time.Time](t, f.reportFixture,
					"SELECT retention_started_at FROM folder_operations WHERE id = $1", op.row.id)
				if !got.Equal(firstTerminal) {
					t.Error("Late evidence changed the first terminal timestamp.")
				}
				f.requireCommand(t, op.row, 1, "interrupted", "", nil)
			} else {
				// The same folder is added again with the first commit that the server holds for it;
				// another first commit is another repository (issue 2033).
				_, reply := applyRepositoryAdd(t, f.reportFixture, f.machine, f.streamID, &f.mark, nil,
					op.resolved(), repositoryOrigin{first: new("checkout-first-commit")})
				secondRepository, secondFolder = reply.GetRepository(), reply.GetFolder()
			}
			if !proto.Equal(firstFolder, secondFolder) {
				t.Fatal("The two attachment paths returned different saved folder identities.")
			}
			requireRepositoryMetadata(t, secondRepository, want)
			requireHold(t)
			requireRepositoryCounts(t, f.reportFixture, 1, 1)
			requireRepositorySaves(t, f.reportFixture, firstRepository.GetId())

			if order == "CreationThenManual" {
				other, otherFolder := seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{})
				add, caller := startRepositoryAdd(t, f.reportFixture, f.machine, &other.Id, "~/explicit")
				applyRepositoryEvent(t, f.reportFixture, f.streamID, add, &f.mark, manualFacts(add, op.resolved()))
				requireOperationRefusal(t, caller.Wait(t), connect.CodeAlreadyExists, "The folder is already saved for another repository.")
				f.requireFailure(t, add, "folder_owned_elsewhere", connect.CodeAlreadyExists, "The folder is already saved for another repository.")
				requireRepositoryProjection(t, f.reportFixture, secondRepository, firstFolder)
				other.Folders = []*webv1.RepositoryFolder{otherFolder}
				requireRepositoryProjection(t, f.reportFixture, other, otherFolder)
				requireHold(t)
				requireRepositoryCounts(t, f.reportFixture, 2, 2)
				requireRepositorySaves(t, f.reportFixture, firstRepository.GetId())
			}
		})
	}
}
