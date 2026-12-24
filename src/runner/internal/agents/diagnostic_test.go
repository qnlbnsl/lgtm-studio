package agents

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func fixtureDiagnosticDisplay(text string, limit int) string {
	return outputDisplay(strings.ReplaceAll(text, acpFixturePrivate, "[redacted]"), limit)
}

func TestVendorDiagnosticOnStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a := newBudgetAgent(t)
		defer a.close()
		done := a.startCall(t.Context(), &struct{}{})
		a.write(fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"error\":{\"code\":-32603,\"message\":%q}}\n",
			a.request(), "Usage limit reached. "+acpFixturePrivate))
		err := <-done
		var diagnostic acpDiagnostic
		if !errors.As(err, &diagnostic) || startupReason(err) != reasonOther {
			t.Fatal("the start call did not retain the adapter diagnostic")
		}
		filter := OutputFilter{Display: fixtureDiagnosticDisplay}
		if filter.diagnostic(diagnostic.message) != "Usage limit reached. [redacted]" || strings.Contains(err.Error(), acpFixturePrivate) {
			t.Fatal("the start diagnostic did not stay separate from the ordinary error string")
		}
	})
}

func TestVendorDiagnosticOnFailedTurn(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, reply string
		proved      bool
	}{
		{"error before proof", fmt.Sprintf(`"error":{"code":-32603,"message":%q}`, "Usage limit reached. "+acpFixturePrivate), false},
		{"session failure", fmt.Sprintf(`"result":{"stopReason":"end_turn","_meta":{"jetbrains":{"air":{"version":1,"sessionFailure":{"severity":"error","title":%q}}}}}`,
			"Usage limit reached. "+acpFixturePrivate), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			proof := make(chan error, 1)
			pending := &acpPending{id: 2, turn: make(chan linkv1.TurnOutcome, 1), proved: test.proved, onProof: func(err error) { proof <- err }}
			session := &acpSession{pending: pending, filter: OutputFilter{Display: fixtureDiagnosticDisplay}}
			frame := fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":2,%s}\n", test.reply)
			control, err := readACPControl(t.Context(), bufio.NewReader(strings.NewReader(frame)), "", pending)
			if err != nil {
				t.Fatal(err)
			}
			if err := session.handleReply(t.Context(), pending, &control); err != nil {
				t.Fatal(err)
			}
			outcome, reported := <-pending.turn
			if !reported || outcome != linkv1.TurnOutcome_TURN_OUTCOME_FAILED ||
				session.turnDiagnostics[pending.turn] != "Usage limit reached. [redacted]" {
				t.Fatal("the failed turn did not retain its screened adapter diagnostic")
			}
		})
	}
}

func TestRefusedStartReportHasItsOwnReason(t *testing.T) {
	t.Parallel()
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	proof := make(chan error, 1)
	pending := &acpPending{turn: make(chan linkv1.TurnOutcome, 1), onProof: func(err error) { proof <- err }}
	session := &acpSession{dir: dir, pending: pending}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	session.handleStartReport(ctx, pending, acpStartReportProof{
		messageType: "system", subtype: "init", session: "fixture", cwd: dir.Name(),
		serversClean: false, pluginsClean: true, skillsClean: true,
	}, "fixture")
	want := linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED
	if startupReason(<-proof) != want || turnEndReason(session.turnFailure()) != want {
		t.Fatal("the start report did not name the unexpected entry as its reason")
	}
}

func TestKeeperReportsTheScreenedStartDiagnostic(t *testing.T) {
	t.Parallel()
	const message = "Usage limit reached. [redacted]"
	k := &keeper{changed: make(chan struct{}, 1)}
	k.ended(reasonOther, true, message)
	if !k.gone.GetBeforeStarted() || k.gone.GetReason() != reasonOther || k.gone.GetErrorMessage() != message {
		t.Fatal("the keeper omitted the screened diagnostic from the failed start")
	}
}

type diagnosticDiscard struct{ io.Writer }

func (diagnosticDiscard) Close() error { return nil }

func TestCodexFailedSignInReportsTheScreenedDiagnostic(t *testing.T) {
	t.Parallel()
	output := strings.Join([]string{
		`{"id":1,"result":{}}`,
		`{"method":"account/login/completed","params":{"loginId":"another","success":false,"error":"Wrong attempt."}}`,
		fmt.Sprintf(`{"method":"account/login/completed","params":{"loginId":"login-1","success":false,"error":%q}}`,
			"Device approval was refused for "+acpFixturePrivate+"."),
		`{"id":2,"result":{"type":"chatgptDeviceCode","loginId":"login-1","verificationUrl":"https://auth.openai.com/codex/device","userCode":"ABCD-1234"}}`,
		"",
	}, "\n")
	result := codexDeviceLogin(t.Context(), &guardProcess{
		Input: diagnosticDiscard{io.Discard}, Output: io.NopCloser(strings.NewReader(output)),
	}, func(string, string) error { return nil })
	filter := OutputFilter{Display: fixtureDiagnosticDisplay}
	if result.success || filter.diagnostic(result.message) != "Device approval was refused for [redacted]." {
		t.Fatal("the failed sign-in did not retain its own screened diagnostic")
	}
}
