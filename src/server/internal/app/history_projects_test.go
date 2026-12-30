package app

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const historyFolderNoAnswer = "The machine did not answer the folder request."

type historyFolderOperation struct {
	id, command string
}

func historyFolderOpen(t *testing.T, f *projectApp, machineID, key string, delivered *linkv1.Command) historyFolderOperation {
	t.Helper()
	var operation historyFolderOperation
	storetest.Poll(t, "the keyed open folder operation and its queued command", func() bool {
		return f.obs.QueryRow(t.Context(), `SELECT o.id, c.id
			FROM folder_operations o JOIN link_commands c ON c.id=o.command_id AND c.machine_id=o.machine_id
			WHERE o.machine_id=$1 AND o.request_key=$2 AND o.state='open' AND c.outcome IS NULL
			AND (($3 AND c.dispatched) OR (NOT $3 AND c.sent_stream_id IS NULL AND NOT c.dispatched))`,
			machineID, key, delivered != nil).Scan(&operation.id, &operation.command) == nil
	})
	if delivered != nil && (operation.id != delivered.GetLookAtFolder().GetOperationId() || operation.command != delivered.GetId()) {
		t.Fatal("The delivered folder frame did not match its machine, operation and command records.")
	}
	return operation
}

func requireHistoryFolderFailure(t *testing.T, f *projectApp, machineID string, o historyFolderOperation, outcome string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
		SELECT FROM folder_operations o JOIN link_commands c ON c.id=o.command_id AND c.machine_id=o.machine_id
		WHERE o.id=$1 AND c.id=$2 AND o.machine_id=$3 AND o.state='failed' AND o.failure='no_answer'
		AND o.reply IS NULL AND c.outcome=$4 AND c.finished_at IS NOT NULL
		AND c.payload IS NULL AND c.staged_outcome IS NULL AND c.staged_event_number IS NULL
		AND o.xmin=c.xmin)`, o.id, o.command, machineID, outcome) {
		t.Error("The same committing write did not close the matched folder operation and settle its ledger outcome.")
	}
}

func TestProjectCallEndsAfterHistoryRestore(t *testing.T) {
	t.Parallel()
	t.Run("waiting calls and rollback", func(t *testing.T) {
		t.Parallel()
		f := startProjectApp(t)
		m := f.join(t)
		peer := f.online(t, m)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		const stagedKey, handedKey, queuedKey = "history-staged-inspect", "history-handed-add", "history-queued-inspect"
		inspect := func(path, key string) (*connect.Response[webv1.InspectFolderResponse], error) {
			return f.web.InspectFolder(ctx, projectRequest(&webv1.InspectFolderRequest{RunnerId: m.ID, Path: path}, key))
		}
		add := func() (*connect.Response[webv1.AddRepositoryResponse], error) {
			return f.web.AddRepository(ctx, projectRequest(&webv1.AddRepositoryRequest{RunnerId: m.ID, Path: "/handed"}, handedKey))
		}
		stagedCall := beginProjectRPC(t, func() (*connect.Response[webv1.InspectFolderResponse], error) {
			return inspect("/staged", stagedKey)
		})
		stagedCommand := peer.command(t, "/staged")
		staged := historyFolderOpen(t, f, m.ID, stagedKey, stagedCommand)
		peer.result(t, stagedCommand, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark+1)
		storetest.Poll(t, "the real result staging ahead of the mark", func() bool {
			return storetest.Scalar[bool](t, f.obs, "SELECT staged_outcome IS NOT DISTINCT FROM 'done' AND staged_event_number=$2 FROM link_commands WHERE id=$1",
				staged.command, int64(peer.mark+1))
		})
		handedCall := beginProjectRPC(t, add)
		handedCommand := peer.command(t, "/handed")
		handed := historyFolderOpen(t, f, m.ID, handedKey, handedCommand)
		queuedCall := beginProjectRPC(t, func() (*connect.Response[webv1.InspectFolderResponse], error) {
			return inspect("/queued", queuedKey)
		})
		queued := historyFolderOpen(t, f, m.ID, queuedKey, nil)

		reset := *m
		reset.RunID = projectTestID(t)
		storetest.Exec(t, f.obs, `CREATE TABLE fixture_project_reset (run_id text NOT NULL);
			CREATE SEQUENCE fixture_project_reset_attempt;
			CREATE FUNCTION fixture_reject_project_reset() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF EXISTS (SELECT FROM link_machines m, fixture_project_reset r
					WHERE m.machine_id=NEW.key AND m.admitted_run_id=r.run_id) THEN
					PERFORM nextval('fixture_project_reset_attempt');
					RAISE EXCEPTION 'The fixture aborted the admission feed write.';
				END IF;
				RETURN NEW;
			END $$;
			CREATE TRIGGER fixture_reject_project_reset BEFORE INSERT ON feed FOR EACH ROW
			WHEN (NEW.topic='machines') EXECUTE FUNCTION fixture_reject_project_reset()`)
		storetest.Exec(t, f.obs, "INSERT INTO fixture_project_reset (run_id) VALUES ($1)", reset.RunID)
		before := projectRemovalState(t, f)
		_, _, err := reset.Connect(ctx, f.link)
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("The signed reset did not reach its pre-commit fault. Received code %s.", connect.CodeOf(err))
		}
		if !storetest.Scalar[bool](t, f.obs, "SELECT is_called FROM fixture_project_reset_attempt") || projectRemovalState(t, f) != before {
			t.Fatal("The failed admission did not roll back the mark, folder calls, commands, incumbent and feed together.")
		}
		for _, done := range []<-chan struct{}{stagedCall.Done(), handedCall.Done(), queuedCall.Done()} {
			select {
			case <-done:
				t.Error("A waiting website call ended during the rolled-back admission.")
			default:
			}
		}
		storetest.Exec(t, f.obs, "DROP TRIGGER fixture_reject_project_reset ON feed")
		link, welcome, err := reset.Connect(ctx, f.link)
		if err != nil || welcome.GetLastEventNumber() != peer.mark {
			t.Fatal("The signed retry did not admit the reset at the original mark.")
		}
		defer link.CloseResponse()
		defer link.CloseRequest()
		requireProjectStatus(t, handedCall.Wait(t).err, connect.CodeDeadlineExceeded, historyFolderNoAnswer)
		requireProjectStatus(t, stagedCall.Wait(t).err, connect.CodeDeadlineExceeded, historyFolderNoAnswer)
		requireHistoryFolderFailure(t, f, m.ID, handed, "history_restored")
		requireHistoryFolderFailure(t, f, m.ID, staged, "done")
		if _, err := add(); err == nil {
			t.Error("A replayed Add Repository key did not return the stored failure.")
		} else {
			requireProjectStatus(t, err, connect.CodeDeadlineExceeded, historyFolderNoAnswer)
		}
		_, err = inspect("/staged", stagedKey)
		requireProjectStatus(t, err, connect.CodeDeadlineExceeded, historyFolderNoAnswer)
		if got := historyFolderOpen(t, f, m.ID, queuedKey, nil); got != queued {
			t.Fatal("Reset replaced the still-queued folder operation.")
		}

		current := &projectPeer{stream: keepAppStream(ctx, link), mark: welcome.GetLastEventNumber()}
		current.event(t, &linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Restored project peer", Cores: 2}}})
		command := current.command(t, "/queued")
		if command.GetId() != queued.command || command.GetLookAtFolder().GetOperationId() != queued.id {
			t.Fatal("The queued folder work did not keep its original command and operation identifiers.")
		}
		current.folder(t, command, projectFacts("/resolved/queued", "queued", "https://git.example.test/team/queued"), 0)
		first := queuedCall.Wait(t)
		replay, err := inspect("/queued", queuedKey)
		if first.err != nil || err != nil || first.reply == nil || replay == nil || !proto.Equal(first.reply.Msg, replay.Msg) {
			t.Error("The never-handed operation did not succeed and replay on its original keyed call.")
		}
	})

	t.Run("applied report", func(t *testing.T) {
		t.Parallel()
		testHistoryAppliedFolderReport(t, true)
	})
	t.Run("ordinary settlement control", func(t *testing.T) {
		t.Parallel()
		testHistoryAppliedFolderReport(t, false)
	})
}

func testHistoryAppliedFolderReport(t *testing.T, restore bool) {
	f := startProjectApp(t)
	m := f.join(t)
	peer := f.online(t, m)
	const path, key = "/complete", "history-finished-inspect"
	req := func() *connect.Request[webv1.InspectFolderRequest] {
		return projectRequest(&webv1.InspectFolderRequest{RunnerId: m.ID, Path: path}, key)
	}
	command, call := f.inspect(t, peer, m.ID, path, key)
	operation := historyFolderOpen(t, f, m.ID, key, command)
	// Apply the report without sending its command result. Reset must settle the
	// command and must leave the completed operation's reply as it was.
	report := &linkv1.FolderSeen{
		OperationId: operation.id, CommandId: operation.command,
		Result: &linkv1.FolderSeen_Facts{Facts: projectFacts("/resolved/complete", "complete", "https://git.example.test/team/complete")},
	}
	peer.event(t, &linkv1.Event{Report: &linkv1.Event_FolderSeen{FolderSeen: report}})
	original := call.Wait(t)
	if original.err != nil || original.reply == nil {
		t.Fatal("The original applied report did not answer its folder call.")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if !restore {
		peer.result(t, command, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, peer.mark)
		storetest.Poll(t, "the ordinary settlement following the applied report", func() bool {
			return storetest.Scalar[bool](t, f.obs, "SELECT COALESCE(outcome, '')='done' FROM link_commands WHERE id=$1", operation.command)
		})
		replayed, err := f.web.InspectFolder(ctx, req())
		if err != nil || replayed == nil || !proto.Equal(replayed.Msg, original.reply.Msg) {
			t.Error("Ordinary settlement overwrote the already applied folder response.")
		}
		return
	}

	reset := *m
	reset.RunID = projectTestID(t)
	link, welcome, err := reset.Connect(ctx, f.link)
	if err != nil || welcome.GetLastEventNumber() != peer.mark {
		t.Fatal("The signed reset did not admit the machine with its applied report.")
	}
	defer link.CloseResponse()
	defer link.CloseRequest()
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
			SELECT FROM folder_operations o JOIN link_commands c ON c.id=o.command_id
			WHERE o.id=$1 AND c.id=$2 AND o.machine_id=$3 AND c.machine_id=$3
			AND o.state='succeeded' AND o.failure IS NULL AND o.reply IS NOT NULL AND c.outcome='history_restored')`,
		operation.id, operation.command, m.ID) {
		t.Error("The history failure overwrote the already applied folder response or missed its matching command.")
	}
	replayed, err := f.web.InspectFolder(ctx, req())
	if err != nil || replayed == nil || !proto.Equal(replayed.Msg, original.reply.Msg) {
		t.Error("The original keyed reply did not survive the later command settlement.")
	}
}
