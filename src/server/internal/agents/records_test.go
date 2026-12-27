package agents

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

var _ projects.AgentLifecycle = (*Service)(nil)

const initialRecordsGoal = "  Keep the goal exactly.\n\tContinue with café and 🌱.  "

func TestAgentsMigration(t *testing.T) {
	t.Parallel()
	t.Run("Manifest", func(t *testing.T) {
		t.Parallel()
		manifest := Migrations()
		if manifest.Part != "agents" || manifest.Files == nil {
			t.Fatal("The migration manifest does not supply the Agents schema.")
		}
		sql, err := fs.ReadFile(manifest.Files, "0001_agents.sql")
		if err != nil || strings.TrimSpace(string(sql)) == "" {
			t.Fatal("The first Agents migration is missing or empty.")
		}
	})

	t.Run("BlankDatabase", func(t *testing.T) {
		t.Parallel()
		config := storetest.NewDatabase(t, "agents_records")
		db := openRecordsStore(t, config)
		requireRecordsWrite(t, db.Migrate(t.Context(), Migrations()), "Agents could not migrate its own schema in a blank database.")
		observer := openRecordsObserver(t, config)
		for _, table := range []string{"agents", "thread_items", "thread_output_items", "harness_choices", "agent_stop_intents", "agent_deferred_settlements"} {
			if !storetest.Scalar[bool](t, observer, "SELECT to_regclass($1) IS NOT NULL", table) {
				t.Errorf("The Agents migration did not create %s.", table)
			}
		}
		files, err := fs.ReadDir(Migrations().Files, ".")
		if err != nil {
			t.Fatal("The Agents migrations could not be listed.")
		}
		if got := storetest.Scalar[int](t, observer, "SELECT version FROM schema_migrations WHERE part = 'agents'"); got != len(files) {
			t.Errorf("The Agents ledger records version %d, want the newest migration %d.", got, len(files))
		}
	})

	// Nothing tells whether the owner picked the account of a lead from before the column, so the lead keeps it.
	t.Run("EarlierAccountStaysPicked", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		machineID := f.machine(t)
		f.saveChoice(t, machineID)
		chosen, governed := recordsLead(t, machineID), recordsLead(t, machineID)
		requireRecordsWrite(t, f.create(t, chosen, initialRecordsGoal, recordsID(t)), "The first fixture lead could not be saved.")
		requireRecordsWrite(t, f.create(t, governed, initialRecordsGoal, recordsID(t)), "The second fixture lead could not be saved.")
		work := recordsID(t)
		script, err := fs.ReadFile(Migrations().Files, "0056_owner_sign_in.sql")
		if err != nil {
			t.Fatal(err)
		}
		requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			for _, sql := range []string{
				"ALTER TABLE agents DROP COLUMN owner_sign_in_id",
				"UPDATE agents SET sign_in_id = '" + work + "', owner_harness_default = id = '" + chosen.Id + "'",
				string(script),
			} {
				if _, err := tx.Exec(ctx, sql); err != nil {
					return err
				}
			}
			return nil
		}), "The migration did not run on a table with leads.")
		observer := f.observer
		if got := storetest.Scalar[string](t, observer, "SELECT coalesce(owner_sign_in_id, '') FROM agents WHERE id = $1", chosen.Id); got != work {
			t.Errorf("The earlier lead has the picked account %q, want %q.", got, work)
		}
		if got := storetest.Scalar[string](t, observer, "SELECT coalesce(owner_sign_in_id, '') FROM agents WHERE id = $1", governed.Id); got != "" {
			t.Errorf("The lead with a governed model has the picked account %q, want none.", got)
		}
	})

	t.Run("CountersAndStart", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		machineID := f.machine(t)
		first, second := recordsLead(t, machineID), recordsLead(t, machineID)
		firstStart, secondStart := recordsID(t), recordsID(t)
		f.saveChoice(t, machineID)
		requireRecordsWrite(t, f.create(t, first, initialRecordsGoal, firstStart), "The first fixture lead could not be saved and bound.")
		requireRecordsWrite(t, f.create(t, second, initialRecordsGoal, secondStart), "The second fixture lead could not be saved and bound.")

		t.Run("BindOnce", func(t *testing.T) {
			// Serial. The cases share the same agent records.
			err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
				return service.BindLeadStart(ctx, tx, first.GetId(), firstStart)
			})
			requireRecordsWrite(t, err, "Rebinding the same start failed.")
			err = f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
				return service.BindLeadStart(ctx, tx, first.GetId(), recordsID(t))
			})
			if err == nil {
				t.Error("Binding a second start to the lead succeeded.")
			}
			if !storetest.Scalar[bool](t, f.observer, "SELECT start_id = $2 FROM agents WHERE id = $1", first.GetId(), firstStart) {
				t.Error("The first lead lost its original start binding.")
			}
		})

		for _, tc := range []struct {
			name, statement, code string
			args                  []any
		}{
			{"UniqueBoundStart", "UPDATE agents SET start_id = $2 WHERE id = $1", "23505", []any{second.GetId(), firstStart}},
			{"UniqueProject", "UPDATE agents SET project_id = $2 WHERE id = $1", "23505", []any{second.GetId(), first.GetProjectId()}},
			{"NonPositiveLastTurn", "UPDATE agents SET last_turn = 0 WHERE id = $1", "23514", []any{first.GetId()}},
			{"NegativeItemCounter", "UPDATE agents SET last_item_number = -1 WHERE id = $1", "23514", []any{first.GetId()}},
			{"NegativeThreadHead", "UPDATE agents SET thread_revision = -1 WHERE id = $1", "23514", []any{first.GetId()}},
			{"NegativeStateBarrier", "UPDATE agents SET state_thread_revision = -1 WHERE id = $1", "23514", []any{first.GetId()}},
			{"StartingWithActiveTurn", "UPDATE agents SET active_turn = 1 WHERE id = $1", "23514", []any{first.GetId()}},
			{"ZeroItemNumber", "UPDATE thread_items SET number = 0 WHERE agent_id = $1", "23514", []any{first.GetId()}},
			{"ZeroItemRevision", "UPDATE thread_items SET revision = 0 WHERE agent_id = $1", "23514", []any{first.GetId()}},
			{"UserItemAtWrongTurn", "UPDATE thread_items SET turn = 2 WHERE agent_id = $1", "23514", []any{first.GetId()}},
			{"StateBarrierAboveHead", "UPDATE agents SET state_thread_revision = 2 WHERE id = $1", "23514", []any{first.GetId()}},
			{"ZeroStateBarrier", "UPDATE agents SET state_thread_revision = 0 WHERE id = $1", "23514", []any{first.GetId()}},
			// Set both revisions to zero so the barrier's upper bound cannot reject the zero head on its own.
			{"ZeroThreadHead", "UPDATE agents SET thread_revision = 0, state_thread_revision = 0 WHERE id = $1", "23514", []any{first.GetId()}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the same agent records.
				rejectRecordsSQL(t, f.observer, tc.code, tc.statement, tc.args...)
			})
		}
		t.Run("WorkingTurnNeedsUserItem", func(t *testing.T) {
			// Serial. The cases share the same agent records.
			working := f.seedCountLead(t, machineID, "working", true)
			_, err := f.observer.Exec(t.Context(), `
UPDATE agents SET active_turn = 2, last_turn = 2, last_item_number = 2,
    thread_revision = 2, state_thread_revision = 2 WHERE id = $1`, working)
			var rejected *pgconn.PgError
			if !errors.As(err, &rejected) || (rejected.Code != "23514" && rejected.Code != "23503") {
				t.Fatal("The schema did not reject a working turn without its user item.")
			}
		})
		t.Run("NonUserItemCannotOpenWorkingTurn", func(t *testing.T) {
			// Serial. The cases share the same agent records.
			working := f.seedCountLead(t, machineID, "working", true)
			_, err := f.observer.Exec(t.Context(), `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 2, 2, transaction_timestamp(), 2, 'agent', 'Scripted answer')`, working)
			requireRecordsWrite(t, err, "The fixture could not seed a non-user item at the candidate turn.")

			const openCandidateTurn = `
UPDATE agents SET active_turn = 2, last_turn = 2, last_item_number = 2,
    thread_revision = 2, state_thread_revision = 2 WHERE id = $1`
			rejectRecordsSQL(t, f.observer, "23503", openCandidateTurn, working)

			_, err = f.observer.Exec(t.Context(), "UPDATE thread_items SET kind = 'user' WHERE agent_id = $1 AND number = 2", working)
			requireRecordsWrite(t, err, "The fixture could not make the candidate item a user item.")
			_, err = f.observer.Exec(t.Context(), openCandidateTurn, working)
			requireRecordsWrite(t, err, "The user item could not open the candidate turn.")
			if !storetest.Scalar[bool](t, f.observer, "SELECT active_turn = 2 FROM agents WHERE id = $1", working) {
				t.Error("The lead did not save the user item's turn as active.")
			}
		})
	})

	t.Run("RestartPreservesFirstTurn", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		machineID := f.machine(t)
		lead, start := recordsLead(t, machineID), recordsID(t)
		f.saveChoice(t, machineID)
		requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, start), "The fixture lead could not be saved before restart.")
		f.db.Close()
		reopened := openRecordsStore(t, f.config)
		requireRecordsWrite(t, reopened.Migrate(t.Context(), Migrations(), workflow.Migrations(), machines.Migrations(), projects.Migrations()), "The Agents migration could not be reapplied after restart.")
		var preserved bool
		err := reopened.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT text = $2 FROM thread_items WHERE agent_id = $1 AND number = 1 AND turn = 1 AND revision = 1`,
				lead.GetId(), initialRecordsGoal).Scan(&preserved)
		})
		if err != nil || !preserved {
			t.Fatal("The first thread item did not survive the reopened store.")
		}
		requireRecordsLead(t, openRecordsObserver(t, f.config), lead, initialRecordsGoal, start)
	})
}

func TestLeadCreationAtomic(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machineID := f.machine(t)
	f.saveChoice(t, machineID)
	before := recordsFeedHead(t, f.observer)
	lead, start := recordsLead(t, machineID), recordsID(t)
	// The ASCII prefix makes this the exact decoded limit. Its suffix checks verbatim UTF-8 and whitespace.
	goal := strings.Repeat("x", 32768-len(initialRecordsGoal)) + initialRecordsGoal
	var transactionTime time.Time
	err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&transactionTime); err != nil {
			return err
		}
		if err := service.CreateLead(ctx, tx, lead, goal, nil); err != nil {
			return err
		}
		var unbound bool
		err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agents WHERE id = $1 AND coalesce(start_id::text, '') = '')`, lead.GetId()).Scan(&unbound)
		if err != nil || !unbound {
			t.Error("CreateLead did not save a starting lead awaiting its start binding.")
		}
		if err := service.BindLeadStart(ctx, tx, lead.GetId(), start); err != nil {
			return err
		}
		count, err := service.CountHeldLeads(ctx, tx, machineID)
		if err == nil && count != 1 {
			t.Errorf("The create transaction sees %d held leads, want 1.", count)
		}
		return err
	})
	requireRecordsWrite(t, err, "The starting lead and its first item could not commit.")
	requireRecordsLead(t, f.observer, lead, goal, start)
	if saved := storetest.Scalar[time.Time](t, f.observer, "SELECT created_at FROM agents WHERE id = $1", lead.GetId()); !saved.Equal(transactionTime) {
		t.Error("The lead does not use the same transaction timestamp as its caller.")
	}
	got := storetest.Rows[[]string](t, f.observer, "SELECT ARRAY[topic, scope, key, change] FROM feed WHERE position > $1 ORDER BY position", before)
	want := [][]string{{"agents", "", lead.GetId(), "saved"}, {"agent_thread", lead.GetId(), "1/1", "saved"}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string, string]) &&
		!slices.EqualFunc(got, [][]string{want[1], want[0]}, slices.Equal[[]string, string]) {
		t.Error("The create write did not publish exactly one lead save and one scoped 1/1 item save.")
	}

	t.Run("RollbackAfterBind", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		before := recordsFeedHead(t, f.observer)
		aborted, abortedStart := recordsLead(t, machineID), recordsID(t)
		abort := store.NewDomainError("The fixture interrupted the write after binding the start.")
		err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
			if err := service.CreateLead(ctx, tx, aborted, initialRecordsGoal, nil); err != nil {
				return err
			}
			if err := service.BindLeadStart(ctx, tx, aborted.GetId(), abortedStart); err != nil {
				return err
			}
			var saved bool
			err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM agents a JOIN thread_items i ON i.agent_id = a.id
    WHERE a.id = $1 AND a.start_id = $2 AND a.holds_folder AND i.number = 1 AND i.turn = 1
)`, aborted.GetId(), abortedStart).Scan(&saved)
			if err != nil || !saved {
				t.Error("The interrupted transaction did not reach a saved lead, bound start and stored goal.")
			}
			return abort
		})
		if !errors.Is(err, abort) {
			t.Fatal("The fixture did not reach the fault after binding the start.")
		}
		requireNoRecordsWrite(t, f, aborted, before)
		if got := f.count(t, machineID); got != 1 {
			t.Errorf("The interrupted write changed the occupied count to %d, want 1.", got)
		}
		requireRecordsLead(t, f.observer, lead, goal, start)
	})
}

func TestAgentHarnessChoiceSelection(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machineID := f.machine(t)
	choice := f.saveChoice(t, machineID)
	description := choice.GetDescription()

	for _, tc := range []struct {
		name, model, effort string
		permission          webv1.PermissionLevel
	}{
		{"OmittedUsesDefaults", "", "", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW},
		{"DefaultModelEffort", "", "default-effort", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW},
		{"ExplicitModel", "first", "", webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY},
		{"ExplicitModelAndEffort", "first", "first-effort", webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the same agent records.
			lead, start := recordsLead(t, machineID), recordsID(t)
			lead.PermissionLevel = tc.permission
			if tc.model != "" {
				lead.ModelId = proto.String(tc.model)
			}
			if tc.effort != "" {
				lead.EffortId = proto.String(tc.effort)
			}
			requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, start), "A selectable lead was refused.")
			requireRecordsLead(t, f.observer, lead, initialRecordsGoal, start)
		})
	}

	for _, tc := range []struct{ name, model, effort string }{
		{"WrongModelEffort", "first", "second-effort"},
		{"DefaultEffortOnExplicitModel", "first", "default-effort"},
		{"ExplicitEffortWithoutModel", "", "first-effort"},
		{"UnknownModel", "missing", ""},
		{"UnknownEffort", "", "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the same agent records.
			lead := recordsLead(t, machineID)
			if tc.model != "" {
				lead.ModelId = proto.String(tc.model)
			}
			if tc.effort != "" {
				lead.EffortId = proto.String(tc.effort)
			}
			requireRecordsChoiceRefusal(t, f, lead)
		})
	}

	t.Run("AnotherMachinesDescription", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		requireRecordsChoiceRefusal(t, f, recordsLead(t, f.machine(t)))
	})

	t.Run("PendingAndRemoved", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		savedChoiceDouble(t, f, choice, true, nil)
		requireRecordsChoiceRefusal(t, f, recordsLead(t, machineID))
		savedChoiceDouble(t, f, choice, false, nil)
		requireRecordsChoiceRefusal(t, f, recordsLead(t, machineID))
	})

	t.Run("MissingAuto", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		missingAuto := proto.CloneOf(description)
		missingAuto.Modes = []*webv1.HarnessOption{{Id: "plan", Label: "Plan"}}
		invalid := proto.CloneOf(choice)
		invalid.Result = &webv1.HarnessChoice_Description{Description: missingAuto}
		savedChoiceDouble(t, f, choice, true, invalid)
		requireRecordsChoiceRefusal(t, f, recordsLead(t, machineID))
	})

	t.Run("CutDescriptionRemainsUsable", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		cut := proto.CloneOf(choice)
		cut.GetDescription().Cut = true
		savedChoiceDouble(t, f, choice, true, cut)
		lead, start := recordsLead(t, machineID), recordsID(t)
		requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, start), "A usable cut description was refused.")
		requireRecordsLead(t, f.observer, lead, initialRecordsGoal, start)
	})

	t.Run("SupersededBeforeWrite", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		savedChoiceDouble(t, f, choice, true, choice)
		lead := recordsLead(t, machineID)
		lead.ModelId = proto.String("first")
		lead.EffortId = proto.String("first-effort")
		previous := storetest.Scalar[[]byte](t, f.observer, "SELECT result FROM harness_choices WHERE id = $1", choice.GetId())
		seen := &webv1.HarnessChoice{}
		if err := proto.Unmarshal(previous, seen); err != nil || !proto.Equal(seen, choice) {
			t.Fatal("The preflight fixture did not observe the original usable choices.")
		}

		newest := proto.CloneOf(choice)
		newest.GetDescription().SignedIn = false
		savedChoiceDouble(t, f, choice, true, newest)
		requireRecordsChoiceRefusal(t, f, lead)

		refusal := proto.CloneOf(choice)
		refusal.Result = &webv1.HarnessChoice_Failure{Failure: webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT}
		savedChoiceDouble(t, f, choice, true, refusal)
		requireRecordsChoiceRefusal(t, f, lead)

		replacement := proto.CloneOf(choice)
		replacement.GetDescription().Models = replacement.GetDescription().Models[1:]
		savedChoiceDouble(t, f, choice, true, replacement)
		requireRecordsChoiceRefusal(t, f, lead)
	})
}

func TestCountHeldLeads(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	first, second := f.machine(t), f.machine(t)
	if got := f.count(t, first); got != 0 {
		t.Fatalf("An empty machine has %d held leads, want 0.", got)
	}
	// The fixtures establish the rows independently of CreateLead so the count has its own red.
	var newlyFailed string
	for _, tc := range []struct {
		state string
		held  bool
		want  uint32
	}{
		{"starting", true, 1},
		{"working", true, 2},
		{"idle", true, 3},
		{"failed", true, 4},
		{"stopped", true, 5},
		{"failed", false, 5},
		{"stopped", false, 5},
	} {
		id := f.seedCountLead(t, first, tc.state, tc.held)
		if tc.state == "failed" && tc.held {
			newlyFailed = id
		}
		if got := f.count(t, first); got != tc.want {
			t.Errorf("After adding a %s lead with hold %t, the first machine has %d held leads, want %d.", tc.state, tc.held, got, tc.want)
		}
	}
	f.seedCountLead(t, second, "working", true)
	f.seedCountLead(t, second, "failed", false)
	if got := f.count(t, first); got != 5 {
		t.Errorf("Rows on the second machine changed the first machine count to %d, want 5.", got)
	}
	if got := f.count(t, second); got != 1 {
		t.Errorf("The second machine has %d held leads, want 1.", got)
	}

	deferredRelease := func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return releaseRecordsProjectionDouble(ctx, tx, newlyFailed)
	}
	abort := store.NewDomainError("The fixture interrupted the release write.")
	err := f.write(t, first, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := deferredRelease(ctx, tx, service); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal("The fixture did not reach the interrupted release.")
	}
	if got := f.count(t, first); got != 5 {
		t.Errorf("The rolled-back release changed the held count to %d, want 5.", got)
	}
	requireRecordsWrite(t, f.write(t, first, deferredRelease), "The release projection fixture could not clear the hold.")
	if got := f.count(t, first); got != 4 {
		t.Errorf("The committed release left %d held leads, want 4.", got)
	}
	if got := f.count(t, second); got != 1 {
		t.Errorf("The first machine release changed the second machine count to %d, want 1.", got)
	}

	t.Run("ClearedHoldCountsUntilFinal", func(t *testing.T) {
		// Serial. The cases share the same agent records.
		before := f.count(t, first)
		working := f.seedCountLead(t, first, "working", false)
		if got := f.count(t, first); got != before+1 {
			t.Errorf("The working lead with a cleared hold left %d occupied slots, want %d.", got, before+1)
		}
		err := f.write(t, first, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET state = 'stopped', active_turn = NULL WHERE id = $1", working)
			return err
		})
		requireRecordsWrite(t, err, "The fixture could not stop the lead with a cleared hold.")
		if got := f.count(t, first); got != before {
			t.Errorf("The stopped lead with a cleared hold left %d occupied slots, want %d.", got, before)
		}
	})
}

// TestLeadStopIntentStorage exercises the exact-tuple writers owned by item 1.
func TestLeadStopIntentStorage(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	first, second := f.machine(t), f.machine(t)
	lead := f.seedCountLead(t, first, "starting", true)
	start := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead)
	otherStart, otherAgent := recordsID(t), recordsID(t)
	command, nextCommand := recordsID(t), recordsID(t)
	otherCommand, otherAgentCommand, otherMachineCommand := recordsID(t), recordsID(t), recordsID(t)
	at := time.Date(2026, time.November, 28, 10, 0, 0, 0, time.UTC)
	ownerAt, retryAt := at.Add(time.Second), at.Add(2*time.Second)

	write := func(machineID string, use func(context.Context, *store.Tx) error) error {
		return f.write(t, machineID, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return use(ctx, tx)
		})
	}
	put := func(machineID, agentID, startID string, unknown bool, owner *string, when time.Time) {
		t.Helper()
		err := write(machineID, func(ctx context.Context, tx *store.Tx) error {
			return f.service.putStopIntent(ctx, tx, machineID, agentID, startID, unknown, owner, when)
		})
		requireRecordsWrite(t, err, "Saving a stop intent failed.")
	}
	install := func(machineID, agentID, startID, commandID string) error {
		return write(machineID, func(ctx context.Context, tx *store.Tx) error {
			return f.service.installStopCommand(ctx, tx, machineID, agentID, startID, commandID)
		})
	}
	check := func(machineID, agentID, startID string, unknown bool, owner, commandID *string, when time.Time) {
		t.Helper()
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
    AND unknown_start = $4 AND owner_requested_by IS NOT DISTINCT FROM $5
    AND command_id IS NOT DISTINCT FROM $6 AND requested_at = $7
)`, machineID, agentID, startID, unknown, owner, commandID, when) {
			t.Error("The exact stop intent lost its first attribution, time, kind or command.")
		}
	}

	put(first, lead, start, false, nil, at)
	check(first, lead, start, false, nil, nil, at)
	requireRecordsWrite(t, install(first, lead, start, command), "The known stop intent could not install a command.")
	put(first, lead, start, false, proto.String("owner"), ownerAt)
	put(first, lead, start, false, proto.String("owner"), retryAt)
	put(first, lead, start, false, nil, retryAt)
	_ = install(first, lead, start, nextCommand)
	check(first, lead, start, false, proto.String("owner"), &command, ownerAt)

	put(first, lead, otherStart, true, nil, retryAt)
	requireRecordsWrite(t, install(first, lead, otherStart, otherCommand), "An overlapping unknown start could not install its own command.")
	put(first, otherAgent, start, true, nil, retryAt)
	requireRecordsWrite(t, install(first, otherAgent, start, otherAgentCommand), "An overlapping unknown agent could not install its own command.")
	put(second, lead, start, true, nil, retryAt)
	requireRecordsWrite(t, install(second, lead, start, otherMachineCommand), "Another machine could not install its own command.")
	check(first, lead, start, false, proto.String("owner"), &command, ownerAt)

	// A settlement for another attempt cannot retire the known command.
	_ = write(first, func(ctx context.Context, tx *store.Tx) error {
		return f.service.retireStopCommand(ctx, tx, first, lead, start, otherCommand)
	})
	check(first, lead, start, false, proto.String("owner"), &command, ownerAt)
	check(first, lead, otherStart, true, nil, &otherCommand, retryAt)
	check(first, otherAgent, start, true, nil, &otherAgentCommand, retryAt)
	check(second, lead, start, true, nil, &otherMachineCommand, retryAt)

	err := write(first, func(ctx context.Context, tx *store.Tx) error {
		return f.service.retireStopCommand(ctx, tx, first, lead, start, command)
	})
	requireRecordsWrite(t, err, "The matching settled attempt could not retire.")
	check(first, lead, start, false, proto.String("owner"), nil, ownerAt)
	requireRecordsWrite(t, install(first, lead, start, nextCommand), "The retired attempt did not leave room for a replacement.")
	check(first, lead, start, false, proto.String("owner"), &nextCommand, ownerAt)

	// This directly exercises the writer that item 2 calls after confirmed cleanup.
	err = write(first, func(ctx context.Context, tx *store.Tx) error {
		return f.service.deleteStopIntent(ctx, tx, first, lead, otherStart)
	})
	requireRecordsWrite(t, err, "The matching unknown stop intent could not be deleted.")
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3)`,
		first, lead, otherStart) {
		t.Error("Exact cleanup left the matching unknown stop intent.")
	}
	check(first, lead, start, false, proto.String("owner"), &nextCommand, ownerAt)
	check(first, otherAgent, start, true, nil, &otherAgentCommand, retryAt)
	check(second, lead, start, true, nil, &otherMachineCommand, retryAt)
	if !storetest.Scalar[bool](t, f.observer, "SELECT holds_folder FROM agents WHERE id = $1", lead) {
		t.Error("Deleting a different start's intent cleared the known lead's hold.")
	}
}

type leadRecordsFixture struct {
	config   *pgxpool.Config
	db       *store.Store
	observer *pgx.Conn
	registry *machines.Registry
	service  *Service
}

func newLeadRecordsFixture(t *testing.T) *leadRecordsFixture {
	t.Helper()
	parts := []store.Migrations{machines.Migrations(), projects.Migrations(), workflow.Migrations()}
	// A zero manifest leaves the schema absent, which the table assertion detects.
	if manifest := Migrations(); manifest.Part != "" && manifest.Files != nil {
		parts = append(parts, manifest)
	}
	config := migrated.NewDatabase(t, "agents_records", parts...)
	db := openRecordsStore(t, config)
	observer := openRecordsObserver(t, config)
	if !storetest.Scalar[bool](t, observer, "SELECT to_regclass('agents') IS NOT NULL") {
		t.Fatal("The Agents migration did not create the lead table.")
	}
	registry := machines.NewRegistry()
	service := NewService(db, nil, registry, nil, nil, nil, t.Context())
	if service == nil {
		t.Fatal("The Agents constructor returned no service.")
	}
	return &leadRecordsFixture{config: config, db: db, observer: observer, registry: registry, service: service}
}

func openRecordsStore(t *testing.T, config *pgxpool.Config) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The Agents fixture store could not open.")
	}
	t.Cleanup(db.Close)
	return db
}

func openRecordsObserver(t *testing.T, config *pgxpool.Config) *pgx.Conn {
	t.Helper()
	observer, err := pgx.ConnectConfig(t.Context(), config.ConnConfig.Copy())
	if err != nil {
		t.Fatal("The independent Agents fixture observer could not connect.")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = observer.Close(ctx)
	})
	return observer
}

func (f *leadRecordsFixture) machine(t *testing.T) string {
	t.Helper()
	tokenID := recordsID(t)
	var machine machines.Machine
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		machine, err = f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
			PublicKey: make([]byte, 32), HostName: "Scripted machine", TokenID: tokenID,
		})
		if err != nil {
			return err
		}
		if err := f.registry.SetApproved(ctx, tx, machine.ID, machine.ID); err != nil {
			return err
		}
		if err := f.registry.NoteReady(ctx, tx, machine.ID); err != nil {
			return err
		}
		// Every machine reports its limit before it runs an agent.
		return f.registry.ApplyFacts(ctx, tx, machine.ID, &linkv1.Facts{Os: "Linux", AgentLimit: 64})
	})
	requireRecordsWrite(t, err, "The fixture could not save an approved machine.")
	return machine.ID
}

func (f *leadRecordsFixture) write(t *testing.T, machineID string, op func(context.Context, *store.Tx, projects.AgentLifecycle) error) error {
	t.Helper()
	return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, machineID); err != nil {
			return err
		}
		return op(ctx, tx, f.service)
	})
}

func (f *leadRecordsFixture) create(t *testing.T, lead *webv1.Agent, goal, start string) error {
	t.Helper()
	return f.write(t, lead.GetRunnerId(), func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := service.CreateLead(ctx, tx, lead, goal, nil); err != nil {
			return err
		}
		return service.BindLeadStart(ctx, tx, lead.GetId(), start)
	})
}

func (f *leadRecordsFixture) count(t *testing.T, machineID string) uint32 {
	t.Helper()
	var count uint32
	err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		var err error
		count, err = service.CountHeldLeads(ctx, tx, machineID)
		return err
	})
	requireRecordsWrite(t, err, "The Agents service could not count the occupied slots.")
	return count
}

func recordsID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal("The fixture could not allocate an identifier.")
	}
	return id
}

func recordsLead(t *testing.T, machineID string) *webv1.Agent {
	t.Helper()
	return &webv1.Agent{
		Id: recordsID(t), ProjectId: recordsID(t), RunnerId: machineID,
		Role: webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, Name: "Scripted project lead", Harness: "claude",
		PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
	}
}

// saveChoice supplies the usable result that item 7 will persist from a report.
func (f *leadRecordsFixture) saveChoice(t *testing.T, machineID string) *webv1.HarnessChoice {
	t.Helper()
	choice := &webv1.HarnessChoice{
		Id: recordsID(t), RunnerId: machineID, Harness: "claude", SignInId: proto.String(recordsID(t)),
		Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{
			AdapterVersion: "1.0.0", SignedIn: true,
			Modes:               []*webv1.HarnessOption{{Id: "auto", Label: "Automatic"}, {Id: "plan", Label: "Plan"}},
			DefaultModelEfforts: []*webv1.HarnessOption{{Id: "default-effort", Label: "Default effort"}},
			Models: []*webv1.HarnessModel{
				{Id: "first", Label: "First model", Efforts: []*webv1.HarnessOption{{Id: "first-effort", Label: "First effort"}}},
				{Id: "second", Label: "Second model", Efforts: []*webv1.HarnessOption{{Id: "second-effort", Label: "Second effort"}}},
			},
		}},
	}
	f.fixtureStudioSignIn(choice.GetSignInId())
	savedChoiceDouble(t, f, choice, true, choice)
	return choice
}

func savedChoiceDouble(t *testing.T, f *leadRecordsFixture, choice *webv1.HarnessChoice, present bool, result *webv1.HarnessChoice) {
	t.Helper()
	var data []byte
	if result != nil {
		var err error
		data, err = proto.Marshal(result)
		if err != nil {
			t.Fatal("The fixture could not encode the harness choice.")
		}
	}
	commandID := recordsID(t)
	err := f.write(t, choice.GetRunnerId(), func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := tx.Exec(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id, result)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (machine_id, harness) DO UPDATE
SET present = EXCLUDED.present, describe_command_id = EXCLUDED.describe_command_id, result = EXCLUDED.result`,
			choice.GetId(), choice.GetRunnerId(), choice.GetHarness(), present, commandID, data)
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not store the current harness choice.")
}

func (f *leadRecordsFixture) seedCountLead(t *testing.T, machineID, state string, held bool) string {
	t.Helper()
	return f.seedCountLeads(t, machineID, state, held, 1)[0]
}

func (f *leadRecordsFixture) seedCountLeads(t *testing.T, machineID, state string, held bool, count int) []string {
	t.Helper()
	ids := make([]string, 0, count)
	err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		for range count {
			lead := recordsLead(t, machineID)
			ids = append(ids, lead.GetId())
			start, run := recordsID(t), recordsID(t)
			if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, created_at,
    last_turn, holds_folder, start_id, last_item_number, thread_revision, state_thread_revision)
VALUES ($1, $2, $3, $4, 'claude', $5, 'starting', transaction_timestamp(), 1, true, $6, 1, 1, 1)`,
				lead.GetId(), lead.GetProjectId(), machineID, lead.GetName(), int32(lead.GetPermissionLevel()), start); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', $2)`, lead.GetId(), initialRecordsGoal); err != nil {
				return err
			}
			if state == "starting" {
				continue
			}
			_, err := tx.Exec(ctx, `
UPDATE agents SET state = $2, holds_folder = $3, run_id = $4, session_id = 'scripted-session',
    started_at = transaction_timestamp(), active_turn = CASE WHEN $2 = 'working' THEN 1 END,
    failure_reason = CASE WHEN $2 = 'failed' THEN 'other' END, failure_before_start = false
WHERE id = $1`, lead.GetId(), state, held, run)
			if err != nil {
				return err
			}
		}
		return nil
	})
	requireRecordsWrite(t, err, "The direct database fixture could not seed the leads and holds.")
	return ids
}

// releaseRecordsProjectionDouble supplies the hold change that item 2 will apply after exact cleanup.
func releaseRecordsProjectionDouble(ctx context.Context, tx *store.Tx, agentID string) error {
	_, err := tx.Exec(ctx, "UPDATE agents SET holds_folder = false WHERE id = $1", agentID)
	return err
}

func requireRecordsChoiceRefusal(t *testing.T, f *leadRecordsFixture, lead *webv1.Agent) {
	t.Helper()
	before := recordsFeedHead(t, f.observer)
	err := f.create(t, lead, initialRecordsGoal, recordsID(t))
	if !errors.Is(err, projects.ErrLeadChoiceUnavailable) {
		t.Error("The unavailable choice did not return the Projects refusal sentinel.")
	}
	requireNoRecordsWrite(t, f, lead, before)
}

func requireRecordsLead(t *testing.T, observer *pgx.Conn, lead *webv1.Agent, goal, startID string) {
	t.Helper()
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (
    SELECT FROM agents WHERE id = $1 AND project_id = $2 AND machine_id = $3 AND name = $4
    AND harness = 'claude' AND permission_level = $5 AND start_id = $6
    AND model_id IS NOT DISTINCT FROM $7 AND effort_id IS NOT DISTINCT FROM $8
    AND state = 'starting' AND holds_folder AND active_turn IS NULL AND last_turn = 1
    AND last_item_number = 1 AND thread_revision = 1 AND state_thread_revision = 1
    AND started_at IS NULL AND last_output_at IS NULL
    AND coalesce(run_id::text, '') = '' AND coalesce(session_id, '') = '' AND coalesce(mode_id, '') = ''
)`, lead.GetId(), lead.GetProjectId(), lead.GetRunnerId(), lead.GetName(), int32(lead.GetPermissionLevel()),
		startID, lead.ModelId, lead.EffortId) {
		t.Error("The saved lead does not match its selection, starting state, hold, start or first-turn barrier.")
	}
	if !storetest.Scalar[bool](t, observer, `
SELECT EXISTS (
    SELECT FROM thread_items WHERE agent_id = $1 AND number = 1 AND turn = 1
    AND revision = 1 AND kind = 'user' AND text = $2
) AND (SELECT count(*) FROM thread_items WHERE agent_id = $1) = 1`, lead.GetId(), goal) {
		t.Error("The thread did not preserve exactly one verbatim goal as user item 1 on turn 1 at revision 1.")
	}
}

func requireNoRecordsWrite(t *testing.T, f *leadRecordsFixture, lead *webv1.Agent, after int64) {
	t.Helper()
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agents WHERE id = $1 OR project_id = $2)
    OR EXISTS (SELECT FROM thread_items WHERE agent_id = $1)
    OR EXISTS (SELECT FROM feed WHERE position > $3)`, lead.GetId(), lead.GetProjectId(), after) {
		t.Error("The refused transaction left a lead, a goal or a published reference.")
	}
}

func recordsFeedHead(t *testing.T, observer *pgx.Conn) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, observer, "SELECT coalesce(max(position), 0) FROM feed")
}

func requireRecordsWrite(t *testing.T, err error, failure string) {
	t.Helper()
	if err != nil {
		var dbErr *store.Error
		if errors.As(err, &dbErr) {
			t.Fatalf("%s PostgreSQL returned SQLSTATE %s.", failure, dbErr.SQLState)
		}
		t.Fatal(failure)
	}
}

func rejectRecordsSQL(t *testing.T, observer *pgx.Conn, code, statement string, args ...any) {
	t.Helper()
	_, err := observer.Exec(t.Context(), statement, args...)
	var rejected *pgconn.PgError
	if !errors.As(err, &rejected) {
		t.Fatalf("The invalid fixture write was not rejected with SQLSTATE %s.", code)
	}
	if rejected.Code != code {
		t.Fatalf("The invalid fixture write got SQLSTATE %s, want %s.", rejected.Code, code)
	}
}

// fixtureStudioSignIn supplies explicit Studio credentials for tests about other launch rules.
func (f *leadRecordsFixture) fixtureStudioSignIn(id string) {
	if f.service.signInsHeld() {
		return
	}
	choice := SignInChoice{ID: id, Revision: 1}
	f.service.SetSignIns(SignInHooks{
		Held: func(_ context.Context, _ machines.Querier, harness string) (bool, error) {
			return harness == "claude", nil
		},
		Preferred: func(context.Context, machines.Querier, string, string) (SignInChoice, bool, error) {
			return choice, true, nil
		},
		Usable: func(_ context.Context, _ machines.Querier, _, _, wanted string) (SignInChoice, bool, error) {
			return choice, wanted == id, nil
		},
		Usage: func(ctx context.Context, tx *store.Tx, machine, harness, _ string) (string, selection.Usage, bool, error) {
			id, limits, err := f.service.workerAccount(ctx, tx, machine, harness)
			return id, limits, id != "", err
		},
		Candidates: func(context.Context, machines.Querier, string, string) ([]SignInChoice, error) {
			return []SignInChoice{choice}, nil
		},
	})
}
