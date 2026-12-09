package signins

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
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
