package runner

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestClientLogsOneSafeSignInOutcome(t *testing.T) {
	var output bytes.Buffer
	r := &Runner{opts: Options{Logger: slog.New(slog.NewJSONHandler(&output, nil))}}
	request := &linkv1.BeginSignIn{
		AttemptId: "attempt-2151", SignInId: "sign-in-2151", Harness: claudeHarness,
		Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
	}
	r.logSignInOutcome(request, linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER, "glyph", 27*time.Second)

	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"msg": "sign_in_attempt_ended", "attempt_id": "attempt-2151", "sign_in_id": "sign-in-2151",
		"harness": "claude", "method": "terminal", "outcome": "refused", "refusal_rule": "glyph",
	} {
		if got := record[key]; got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if record["duration_ms"] != float64(27000) {
		t.Errorf("duration_ms = %v, want 27000", record["duration_ms"])
	}
	if strings.Contains(output.String(), "token") || strings.Contains(output.String(), "terminal bytes") {
		t.Fatal("the outcome log contains private sign-in content")
	}
}

func TestClaudeScreenNamesItsRefusalRule(t *testing.T) {
	scanner := new(claudeTokenScanner)
	defer scanner.close()
	scanner.push([]byte("wide glyph: 界"), false)
	if got := scanner.refusalRule(); got != "glyph" {
		t.Fatalf("refusal rule = %q, want glyph", got)
	}
}
