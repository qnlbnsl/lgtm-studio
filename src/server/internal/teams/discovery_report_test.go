package teams_test

import (
	"context"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestDiscoveryReport(t *testing.T) {
	t.Parallel()
	parts := []store.Migrations{projects.Migrations(), agents.Migrations(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), previews.Migrations(), requests.Migrations()}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkDiscoveryReport(t, migrated.NewStore(t, "teams_discovery_report", parts...))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db := migrated.OpenSQLite(t, parts...)
		checkDiscoveryReport(t, db)
	})
}

// reportWorkers reads the stored last answer, and stands in for the rest of the Agents part.
type reportWorkers struct{ fakeWorkers }

func (*reportWorkers) LastAnswer(ctx context.Context, tx *store.Tx, worker string, limit int) (string, bool, error) {
	return agents.LastAnswer(ctx, tx, worker, limit)
}

func (*reportWorkers) ReadWorker(_ context.Context, _ *store.Tx, _, worker string) (agents.Worker, error) {
	return agents.Worker{ID: worker, Role: web.AgentRole_AGENT_ROLE_EXPLORER, State: web.AgentState_AGENT_STATE_IDLE}, nil
}

func checkDiscoveryReport(t *testing.T, db *store.Store) {
	seedImportLead(t, db)
	f := toolsFixture{db: db, part: teams.NewWithWorkers(&reportWorkers{})}
	work := board.New(db, nil, workflow.NewService(db))
	f.part.SetBoard(work)
	notices := teams.NewNotices(nil)
	notices.SetImportBoard(work)
	write := func(run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatalf("%#v", err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, query, args...); return err })
	}
	read := func(query string, args ...any) (value string) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error { return tx.QueryRow(ctx, query, args...).Scan(&value) })
		return value
	}
	explorer := func(id, part string) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
VALUES ($1,'project','machine-1',$1,'claude',1,'working',true,$1,'run',1,1,40,1,1,'explorer','lead','Explore.')`, id); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES ($1,1,1,transaction_timestamp(),1,'user','Explore.')`, id)
			return err
		})
		exec(`INSERT INTO import_discovery(project_id,part,state,worker_id) VALUES ('project',$2,'working',$1)
ON CONFLICT (project_id,part) DO UPDATE SET state='working',worker_id=excluded.worker_id`, id, part)
	}
	made := uint64(0) // The turn that the runner names. Zero names none.
	submit := func(id, call, report string) *link.CallToolResponse {
		t.Helper()
		reply, err := f.call(t, &link.CallToolRequest{AgentId: id, StartId: id, RunId: "run", CallId: call, Turn: made,
			Tool: &link.CallToolRequest_SubmitDiscoveryReport{SubmitDiscoveryReport: &link.SubmitDiscoveryReportRequest{Report: report}}})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	saved := func(id, call, report string) {
		t.Helper()
		if reply := submit(id, call, report); reply.GetSubmitDiscoveryReport() == nil {
			t.Fatalf("The report %s of %s was not saved: %v", call, id, reply)
		}
	}
	refused := func(id, call, report, want string) {
		t.Helper()
		if sentence := submit(id, call, report).GetRefusal().GetSentence(); !strings.Contains(sentence, want) {
			t.Fatalf("The report %s of %s got the refusal %q, want %q.", call, id, sentence, want)
		}
	}
	state := func(part, want string) {
		t.Helper()
		if got := read("SELECT state FROM import_discovery WHERE project_id='project' AND part=$1", part); got != want {
			t.Fatalf("The part %s is %s, want %s.", part, got, want)
		}
	}
	answer := func(id, want string) {
		t.Helper()
		reply, err := f.call(t, &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "read-" + id,
			Tool: &link.CallToolRequest_ReadWorker{ReadWorker: &link.ReadWorkerRequest{WorkerId: id}}})
		if got := reply.GetReadWorker(); err != nil || got.GetLastAnswer() != want || got.GetLastAnswerCut() {
			t.Fatalf("The lead read %v of %s (%v), want %q.", reply, id, err, want)
		}
	}
	both := func(id, wantAnswer, wantReport string) {
		t.Helper()
		reply, err := f.call(t, &link.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "both-" + id,
			Tool: &link.CallToolRequest_ReadWorker{ReadWorker: &link.ReadWorkerRequest{WorkerId: id}}})
		if got := reply.GetReadWorker(); err != nil || got.GetLastAnswer() != wantAnswer || got.GetLastAnswerCut() || got.GetDiscoveryReport() != wantReport {
			t.Fatalf("The lead read %.300q beside the report %.300q of %s (%v).", got.GetLastAnswer(), got.GetDiscoveryReport(), id, err)
		}
	}
	posts := func(id, want string) {
		t.Helper()
		if got := read("SELECT CAST(count(*) AS text) FROM posts WHERE author_agent_id=$1", id); got != want {
			t.Fatalf("The lead got %s messages about %s, want %s.", got, id, want)
		}
	}
	// open opens a turn, in the order of the calls and not of the numbers, as Send now does.
	opened := 0
	open := func(id string, turn int) {
		t.Helper()
		opened++
		exec(`INSERT INTO thread_items(agent_id,number,turn,began_at,turn_opened_at,revision,kind,text) VALUES ($1,$2,$2,transaction_timestamp(),$3,1,'user','Go on.')`,
			id, turn, time.Now().Add(time.Duration(opened)*time.Minute))
	}
	say := func(id string, turn int, text string) {
		t.Helper()
		exec(`INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES ($1,$2,$3,transaction_timestamp(),1,'agent',$4)`, id, turn+20, turn, text)
	}
	end := func(id string, change agents.WorkerChange) {
		t.Helper()
		change.MachineID, change.WorkerID, change.LeadID, change.Turn = "machine-1", id, "lead", max(change.Turn, 1)
		next := "idle"
		if change.Kind == agents.WorkerEnded {
			next = change.State
		} else if change.Outcome == link.TurnOutcome_TURN_OUTCOME_FINISHED {
			exec("UPDATE agents SET last_turn=$2,last_answer_turn=$2 WHERE id=$1", id, change.Turn)
		}
		exec("UPDATE agents SET state=$2,active_turn=NULL,failure_reason=nullif($3,'') WHERE id=$1", id, next, change.FailureReason)
		write(func(ctx context.Context, tx *store.Tx) error { return notices.WorkerChanged(ctx, tx, change) })
	}
	turn := func(outcome link.TurnOutcome) agents.WorkerChange {
		return agents.WorkerChange{Kind: agents.WorkerTurnEnded, Outcome: outcome}
	}

	explorer("paused", "dependencies")
	exec("INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256) VALUES ('project','repo','define',$1)", make([]byte, 32))
	exec("INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES ('project','',transaction_timestamp())")
	exec("UPDATE agents SET state='failed',active_turn=NULL,holds_folder=false,resume_mark='with_turn',failure_reason='paused' WHERE id='paused'")
	for range 2 {
		if err := teams.SettleDiscovery(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		if state := read("SELECT state FROM import_discovery WHERE worker_id='paused'"); state != "working" {
			t.Fatalf("Discovery during pause or offline resume: %s", state)
		}
		exec("DELETE FROM project_pauses")
	}
	exec("DELETE FROM project_stages")
	explorer("unreadable", "unreadable")
	end("unreadable", agents.WorkerChange{Kind: agents.WorkerEnded, State: "failed", FailureReason: "account_unreadable"})
	posts("unreadable", "1")

	// The report outlives every other end of the turn and of the explorer, and the lead hears of it once.
	for name, change := range map[string]agents.WorkerChange{
		"cancelled": turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED),
		"errored":   turn(link.TurnOutcome_TURN_OUTCOME_FAILED),
		"stalled":   {Kind: agents.WorkerStalled},
		"stopped":   {Kind: agents.WorkerEnded, State: "stopped"},
		"died":      {Kind: agents.WorkerEnded, State: "failed", FailureReason: "process_ended"},
	} {
		explorer(name, name)
		saved(name, "1", "Report of "+name)
		state(name, "reported")
		end(name, change)
		state(name, "reported")
		answer(name, "Report of "+name)
		posts(name, "1")
	}

	// The last message repeats the report, and the lead reads it once. A later turn adds its answer.
	explorer("repeats", "products")
	refused("repeats", "empty", " \n", "empty")
	refused("repeats", "long", strings.Repeat("a", 16385), "16384")
	state("products", "working")
	saved("repeats", "1", strings.Repeat("a", 16384))
	saved("repeats", "1", strings.Repeat("a", 16384))
	saved("repeats", "2", strings.Repeat("a", 16384))
	posts("repeats", "1")
	saved("repeats", "3", "Corrected report")
	posts("repeats", "2")
	say("repeats", 1, "Here is the report again: Corrected report")
	end("repeats", turn(link.TurnOutcome_TURN_OUTCOME_FINISHED))
	posts("repeats", "2")
	answer("repeats", "Corrected report")
	open("repeats", 2)
	say("repeats", 2, "The second product is retired.")
	later := turn(link.TurnOutcome_TURN_OUTCOME_FINISHED)
	later.Turn = 2
	end("repeats", later)
	both("repeats", "The second product is retired.", "Corrected report")

	// A text answer alone still reports.
	explorer("speaks", "tests")
	say("speaks", 1, "The report as a last message")
	end("speaks", turn(link.TurnOutcome_TURN_OUTCOME_FINISHED))
	state("tests", "reported")
	answer("speaks", "The report as a last message")
	posts("speaks", "1")

	// The call can reach the server after the end of its turn.
	explorer("late", "interface")
	end("late", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	state("interface", "interrupted")
	saved("late", "1", "The late report")
	state("interface", "reported")
	if detail := read("SELECT detail FROM import_discovery WHERE part='interface'"); detail != "" {
		t.Fatalf("The reported part still shows %q.", detail)
	}

	// A call of the first turn arrives after the report of the second one, and does not replace it. Within
	// one turn the later call wins.
	explorer("stale", "order")
	end("stale", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	open("stale", 2)
	made = 2
	saved("stale", "2", "The corrected report")
	made = 1
	refused("stale", "1", "The first report", "a newer report")
	saved("stale", "1a", "The corrected report")
	made = 2
	refused("stale", "19", "An older call of the turn", "a newer report")
	answer("stale", "The corrected report")
	posts("stale", "1")

	// A late call counts for its own turn, so the answer of the turn in which it arrives stays readable.
	explorer("delayed", "delay")
	end("delayed", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	open("delayed", 2)
	say("delayed", 2, "The answer of the second turn")
	second := turn(link.TurnOutcome_TURN_OUTCOME_FINISHED)
	second.Turn = 2
	end("delayed", second)
	made = 1
	saved("delayed", "1", "The report of the first turn")
	both("delayed", "The answer of the second turn", "The report of the first turn")

	// The last message brought the same report before the call arrived. The lead hears of it once.
	explorer("twice", "twice")
	say("twice", 1, "I read the files.\n\nThe same report")
	end("twice", turn(link.TurnOutcome_TURN_OUTCOME_FINISHED))
	saved("twice", "1", "The same report")
	posts("twice", "1")
	answer("twice", "The same report")

	// A report of the full size leaves the whole answer to a later question readable.
	explorer("full", "full")
	saved("full", "1", strings.Repeat("r", 16384))
	end("full", turn(link.TurnOutcome_TURN_OUTCOME_FINISHED))
	open("full", 2)
	say("full", 2, strings.Repeat("a", 16384))
	end("full", second)
	both("full", strings.Repeat("a", 16384), strings.Repeat("r", 16384))

	// Send now runs turn 4 before the waiting turn 3. A delayed report of turn 4 does not replace the
	// correction of turn 3.
	explorer("sent", "sent")
	end("sent", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	open("sent", 4)
	open("sent", 3)
	made = 3
	saved("sent", "2", "The correction of turn 3")
	made = 4
	refused("sent", "1", "The report of turn 4", "a newer report")
	answer("sent", "The correction of turn 3")
	posts("sent", "1")

	// The answer of the waiting turn 3 is newer than the report of turn 4, and stays readable.
	explorer("waited", "waited")
	end("waited", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	open("waited", 4)
	saved("waited", "1", "The report of turn 4")
	open("waited", 3)
	say("waited", 3, "The answer of turn 3")
	third := turn(link.TurnOutcome_TURN_OUTCOME_FINISHED)
	third.Turn = 3
	end("waited", third)
	both("waited", "The answer of turn 3", "The report of turn 4")

	// Turn 2 gave the lead the text that the cancelled turn 1 had submitted. The lead hears of it once.
	explorer("again", "again")
	end("again", turn(link.TurnOutcome_TURN_OUTCOME_CANCELLED))
	open("again", 2)
	say("again", 2, "The submitted report")
	end("again", second)
	posts("again", "1")
	made = 1
	saved("again", "1", "The submitted report")
	posts("again", "1")
	both("again", "The submitted report", "")
	made = 0

	// Only the explorer that holds the part reports it. The lead still reads the earlier report.
	explorer("new", "interface")
	refused("late", "2", "A report of the former explorer", "A new explorer takes over")
	refused("lead", "report", "A report of the lead", "does not have the tool submit_discovery_report")
	state("interface", "working")
	answer("late", "The late report")
	saved("new", "1", "The new report")

	// The owner's choices follow the reports. A repeated report still succeeds.
	exec("UPDATE import_discovery SET single_product=true WHERE part='products'")
	refused("new", "2", "A changed report", "choices have begun")
	saved("new", "3", "The new report")
	answer("new", "The new report")
}
