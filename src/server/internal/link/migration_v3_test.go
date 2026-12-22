package link

import (
	"bytes"
	"io/fs"
	"math"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestSprintFiveLinkSchema(t *testing.T) {
	t.Parallel()
	t.Run("EmbeddedManifest", func(t *testing.T) {
		t.Parallel()
		if _, err := fs.Stat(Migrations().Files, "0004_link_revision_three.sql"); err != nil {
			t.Fatal("The Link manifest does not include migration 0004_link_revision_three.sql.")
		}
	})

	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		f := newPresenceFixture(t, nil)
		if got := storetest.Scalar[int](t, f.obs, "SELECT version FROM schema_migrations WHERE part = 'link'"); got < 6 {
			t.Errorf("The fresh Link schema recorded migration %d, want 6 or later.", got)
		}

		machine := f.machine(t, bytes.Repeat([]byte{1}, 32), "sprint five schema")
		f.approve(t, machine.ID)
		streamID := seedLinkMigrationConnection(t, f, machine.ID)

		t.Run("RevisionTwoDefaults", func(t *testing.T) {
			// Serial. The cases share the migration database and its observer.
			if got := storetest.Scalar[int](t, f.obs, `SELECT count(*) FROM information_schema.columns
				WHERE table_schema = current_schema() AND is_nullable = 'NO'
				AND (table_name, column_name, data_type) IN (
					('link_connections', 'fresh_report_after', 'bigint'),
					('link_connections', 'agent_starts_received', 'boolean'),
					('link_connections', 'repository_root_received', 'boolean'),
					('link_machines', 'history_first_frame_pending', 'boolean')
				)`); got != 4 {
				t.Fatal("The fresh schema is missing a required Sprint 5 column or has the wrong column type.")
			}
			if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
					SELECT FROM link_connections
					WHERE machine_id = $1 AND fresh_report_after = 0
						AND NOT agent_starts_received AND NOT repository_root_received
				) AND EXISTS (
					SELECT FROM link_machines
					WHERE machine_id = $1 AND NOT history_first_frame_pending
				)`, machine.ID) {
				t.Error("Writes that omit the Sprint 5 columns did not receive the zero and false defaults.")
			}
			requireLinkMigrationConstraint(t, f.obs, "23514",
				"UPDATE link_connections SET fresh_report_after = -1 WHERE machine_id = $1", machine.ID)
			outboxFixtureExec(t, f.obs, "UPDATE link_connections SET fresh_report_after = $2 WHERE machine_id = $1",
				machine.ID, int64(math.MaxInt64))
			if got := storetest.Scalar[int64](t, f.obs,
				"SELECT fresh_report_after FROM link_connections WHERE machine_id = $1", machine.ID); got != math.MaxInt64 {
				t.Error("The freshness cutoff did not retain the largest signed 64-bit event number.")
			}
		})

		now := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
		const insertCommand = `INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
			VALUES ($1, $2, $3, ''::bytea, $4, $5)`
		t.Run("ActionLabels", func(t *testing.T) {
			// Serial. The cases share the migration database and its observer.
			for _, action := range []string{
				"scan_harnesses", "set_state", "restart", "look_at_folder",
				"start_agent", "prompt", "cancel_turn", "stop_agent", "describe_harness", "make_repository",
			} {
				t.Run(action, func(t *testing.T) {
					// Serial. The cases share the migration database and its observer.
					var stored string
					err := f.obs.QueryRow(t.Context(), insertCommand+" RETURNING action",
						fixtureStreamID(t), machine.ID, action, now, now.Add(time.Minute)).Scan(&stored)
					if err != nil || stored != action {
						t.Fatalf("The fresh schema did not store the allowed action %q.", action)
					}
				})
			}
			t.Run("UnknownLabel", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				requireLinkMigrationConstraint(t, f.obs, "23514", insertCommand,
					fixtureStreamID(t), machine.ID, "unknown_action", now, now.Add(time.Minute))
			})
		})

		// Issue 1726. A dispatched command of each action newer than revision 2 durably stages a
		// result whose last event number is ahead of the server's mark, and the stage reads back.
		// A staging rule that admits only the four older actions fails here.
		t.Run("StageNewActionResults", func(t *testing.T) {
			// Serial. The cases share the migration database and its observer.
			mark := storetest.Scalar[int64](t, f.obs, "SELECT event_mark FROM link_machines WHERE machine_id = $1", machine.ID)
			outcomes := []string{"done", "failed", "expired", "unsupported", "interrupted"}
			for i, action := range []string{
				"start_agent", "prompt", "cancel_turn", "stop_agent", "describe_harness", "make_repository",
				"steer", "answer_request", "set_level", "clone_repository", "merge_branch", "read_branch_log",
			} {
				t.Run(action, func(t *testing.T) {
					// Serial. The cases share the migration database and its observer.
					id, outcome, number := fixtureStreamID(t), outcomes[i%len(outcomes)], mark+1+int64(i)
					outboxFixtureExec(t, f.obs, insertCommand, id, machine.ID, action, now, now.Add(time.Minute))
					outboxFixtureExec(t, f.obs, `UPDATE link_commands
						SET dispatched = true, sent_stream_id = $2, staged_outcome = $3, staged_event_number = $4
						WHERE id = $1`, id, streamID, outcome, number)
					var stagedOutcome string
					var stagedNumber int64
					err := f.obs.QueryRow(t.Context(), `SELECT staged_outcome, staged_event_number FROM link_commands
						WHERE id = $1 AND outcome IS NULL AND finished_at IS NULL AND payload IS NOT NULL`, id).
						Scan(&stagedOutcome, &stagedNumber)
					if err != nil || stagedOutcome != outcome || stagedNumber != number {
						t.Errorf("The stage of a %s result did not read back with its outcome and event number.", action)
					}
				})
			}
		})

		t.Run("ExistingCommandConstraints", func(t *testing.T) {
			// Serial. The cases share the migration database and its observer.
			scanID, standingID := fixtureStreamID(t), fixtureStreamID(t)
			outboxFixtureExec(t, f.obs, insertCommand, scanID, machine.ID, "scan_harnesses", now, now.Add(time.Minute))
			outboxFixtureExec(t, f.obs, insertCommand, standingID, machine.ID, "set_state", now, now.Add(time.Minute))

			t.Run("StageWithoutWatermark", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
					SET dispatched = true, sent_stream_id = $2, staged_outcome = 'done'
					WHERE id = $1`, scanID, streamID)
			})
			t.Run("HistoryRestoredWithoutHandoff", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
					SET dispatched = true, sent_stream_id = $2, outcome = 'history_restored', finished_at = $3, payload = NULL
					WHERE id = $1`, scanID, streamID, now)
			})
			t.Run("AttemptOutsideRange", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				for _, attempt := range []int64{0, math.MaxUint32 + 1} {
					requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
						SET sent_stream_id = $2, attempt = $3 WHERE id = $1`, scanID, streamID, attempt)
				}
			})
			t.Run("ExpiredStandingNotice", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
					SET dispatched = true, sent_stream_id = $2, outcome = 'expired', finished_at = $3, payload = NULL
					WHERE id = $1`, standingID, streamID, now)
			})
			t.Run("TerminalWithoutFinishTime", func(t *testing.T) {
				// Serial. The cases share the migration database and its observer.
				requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
					SET dispatched = true, sent_stream_id = $2, outcome = 'done', payload = NULL
					WHERE id = $1`, scanID, streamID)
			})
		})
	})
}
