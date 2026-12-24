package agents

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestExternalCodexPolicy(t *testing.T) {
	t.Parallel()
	const other = `{"id":2,"method":"thread/resume","params":{"threadId":"a"}}`
	for _, mode := range []string{"readOnly", "workspaceWrite"} {
		input := `{"id":9007199254740993,"method":"turn/start","params":{"sandboxPolicy":{"type":"` + mode + `","networkAccess":false},"approvalPolicy":"on-request","input":[{"text":"hi"}]}}`
		var out bytes.Buffer
		if err := forwardExternalCodex(strings.NewReader(other+"\n"+input+"\n"), &out, mode); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), other+"\n") {
			t.Fatal("changed non-turn request")
		}
		var turn struct {
			ID     int64
			Params struct {
				SandboxPolicy  struct{ Type, NetworkAccess string }
				ApprovalPolicy string
				Input          []struct{ Text string }
			}
		}
		if err := json.Unmarshal(out.Bytes()[len(other)+1:], &turn); err != nil {
			t.Fatal(err)
		}
		if turn.ID != 9007199254740993 || turn.Params.SandboxPolicy.Type != "externalSandbox" || turn.Params.SandboxPolicy.NetworkAccess != "restricted" || turn.Params.ApprovalPolicy != "on-request" || len(turn.Params.Input) != 1 || turn.Params.Input[0].Text != "hi" {
			t.Fatalf("unexpected turn: %s", out.String())
		}
		otherPolicy := "readOnly"
		if mode == otherPolicy {
			otherPolicy = "workspaceWrite"
		}
		for _, invalid := range []string{`{"sandboxPolicy":{"type":"` + otherPolicy + `","networkAccess":false}}`, "{}", `{"permissions":"other"}`, `{"sandboxPolicy":{"type":"dangerFullAccess"}}`, `{"sandboxPolicy":{"type":"readOnly","networkAccess":true}}`, `{"sandboxPolicy":{"type":"workspaceWrite","networkAccess":true}}`} {
			out.Reset()
			if forwardExternalCodex(strings.NewReader(`{"method":"turn/start","params":`+invalid+"}\n"), &out, mode) == nil || out.Len() > 0 {
				t.Errorf("unexpected policy accepted: %s", invalid)
			}
		}
	}
}

func TestExternalCodexLevelBoundaries(t *testing.T) {
	t.Parallel()
	for _, level := range []linkv1.PermissionLevel{1, 3, 4, 5} {
		for _, next := range []linkv1.PermissionLevel{1, 3, 4, 5} {
			want := level == next || level == 3 && next == 4 || level == 4 && next == 3
			session := acpSession{setup: acpSessionSetup{fixedCodexLevel: level}, harness: codexHarness}
			if !want && session.setLevel(t.Context(), next) {
				t.Fatal("changed a running sandbox boundary")
			}
			if got := codexSeatbeltPolicy(level) == codexSeatbeltPolicy(next); got != want {
				t.Fatalf("transition %v to %v compatible: %v", level, next, got)
			}
		}
	}
}
