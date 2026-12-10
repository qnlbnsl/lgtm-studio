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

func TestExpiredAttemptWritesItsOutcomeWithoutClientFinish(t *testing.T) {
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

func TestRolledBackAttemptEndDoesNotLogOrDeduplicateOutcome(t *testing.T) {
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
	rollback := errors.New("roll back after ending the attempt")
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
