package signins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestServerLogsOneSafeSignInOutcome(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_attempt_outcome_log")
	var output bytes.Buffer
	f.service = NewService(Options{
		Store: f.store, Secrets: f.secrets, Registry: machines.NewRegistry(), Commands: f.link,
		Logger: slog.New(slog.NewJSONHandler(&output, nil)),
	})
	machineID := f.addMachine(t, "studio", HarnessClaude)
	f.link.online[machineID] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")
	attempt, err := f.start(t, signIn.GetId(), machineID, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.report(t, machineID, &linkv1.Event{Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
		AttemptId: attempt.GetId(), Outcome: linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER, RefusalRule: "unknown-escape",
	}}})

	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"msg": "sign_in_attempt_ended", "attempt_id": attempt.GetId(), "sign_in_id": signIn.GetId(),
		"harness": "claude", "method": "terminal", "outcome": "refused", "refusal_rule": "unknown-escape",
	} {
		if got := record[key]; got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if _, ok := record["duration_ms"].(float64); !ok {
		t.Errorf("duration_ms = %v, want a number", record["duration_ms"])
	}
}

func TestExpiredAttemptWritesItsOutcomeWithoutRunnerFinish(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_expired_attempt_outcome")
	var output bytes.Buffer
	f.service = NewService(Options{
		Store: f.store, Secrets: f.secrets, Registry: machines.NewRegistry(), Commands: f.link,
		Logger: slog.New(slog.NewJSONHandler(&output, nil)),
	})
	machineID := f.addMachine(t, "studio", HarnessClaude)
	f.link.online[machineID] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")
	attempt, err := f.start(t, signIn.GetId(), machineID, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_in_attempts SET expires_at = clock_timestamp() - interval '1 second' WHERE id = $1`, attempt.GetId())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if ended, err := f.service.SweepExpiredAttempts(t.Context()); err != nil || ended != 1 {
		t.Fatalf("expiry sweep ended %d attempts: %v", ended, err)
	}
	f.requireState(t, signIn.GetId(), lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_EXPIRED)

	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["attempt_id"] != attempt.GetId() || record["outcome"] != "timed_out" {
		t.Fatalf("expiry outcome record = %v", record)
	}
}

func TestExpirySweepEndsMoreAttemptsThanOneWriteCanChange(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_expired_attempt_batches")
	const count = store.MaxWriteChanges + 1
	if err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO sign_ins (id, harness, name, position, added_at, secret_changed_at)
SELECT '10000000-0000-4000-8000-' || lpad(n::text, 12, '0'), 'claude', 'Expired ' || n, n - 1,
       clock_timestamp(), clock_timestamp()
FROM generate_series(1, $1) AS n`, count)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO sign_in_attempts (id, sign_in_id, machine_id, method, state, started_at, expires_at)
SELECT '20000000-0000-4000-8000-' || lpad(n::text, 12, '0'),
       '10000000-0000-4000-8000-' || lpad(n::text, 12, '0'),
       'fixture-machine', 'terminal', 'starting',
       clock_timestamp() - interval '20 minutes', clock_timestamp() - interval '5 minutes'
FROM generate_series(1, $1) AS n`, count)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	ended, err := f.service.SweepExpiredAttempts(t.Context())
	if err != nil || ended != count {
		t.Fatalf("The expiry sweep ended %d of %d attempts: %v", ended, count, err)
	}
	var open, expired int
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE ended_at IS NULL),
count(*) FILTER (WHERE state = 'expired' AND ended_at IS NOT NULL) FROM sign_in_attempts`).Scan(&open, &expired)
	}); err != nil {
		t.Fatal(err)
	}
	if open != 0 || expired != count {
		t.Fatalf("After the expiry sweep, %d attempts are open and %d are expired; want 0 and %d.", open, expired, count)
	}
}

func TestRolledBackAttemptEndDoesNotLogOrDeduplicateOutcome(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "signins_rolled_back_attempt_outcome")
	var output bytes.Buffer
	f.service = NewService(Options{
		Store: f.store, Secrets: f.secrets, Registry: machines.NewRegistry(), Commands: f.link,
		Logger: slog.New(slog.NewJSONHandler(&output, nil)),
	})
	machineID := f.addMachine(t, "studio", HarnessClaude)
	f.link.online[machineID] = true
	signIn := f.add(t, HarnessClaude, "Personal", "")
	attempt, err := f.start(t, signIn.GetId(), machineID, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatal(err)
	}
	event := &linkv1.Event{Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
		AttemptId: attempt.GetId(), Outcome: linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER, RefusalRule: "unknown-escape",
	}}}
	rollback := store.NewDomainError("The fixture rolls back after ending the attempt.")
	err = f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.ApplySignInFinished(ctx, tx, machineID, event); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("rolled-back end returned %v", err)
	}
	if output.Len() != 0 {
		t.Fatalf("rolled-back end wrote an outcome: %q", output.String())
	}

	f.report(t, machineID, event)
	lines := bytes.Split(bytes.TrimSpace(output.Bytes()), []byte{'\n'})
	if len(lines) != 1 {
		t.Fatalf("committed retry wrote %d outcomes: %q", len(lines), output.String())
	}
	var record map[string]any
	if err := json.Unmarshal(lines[0], &record); err != nil {
		t.Fatal(err)
	}
	if record["attempt_id"] != attempt.GetId() || record["outcome"] != "refused" || record["refusal_rule"] != "unknown-escape" {
		t.Fatalf("committed outcome record = %v", record)
	}
}
