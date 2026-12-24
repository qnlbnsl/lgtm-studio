package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCursorTerminalLoginStoresTheMachineSession(t *testing.T) {
	t.Parallel()
	const access = "fixture-login-access"
	const document = `{"accessToken":"` + access + `","refreshToken":"fixture-login-refresh"}`
	const prompt = "Complete sign-in in the browser."
	state, home := t.TempDir(), t.TempDir()
	if err := prepareCursorHome(home, ""); err != nil {
		t.Fatal(err)
	}
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	store := &signInStoreDouble{stored: true}
	r := &Runner{opts: Options{StateDir: state, SignInStore: store,
		Filter: OutputFilter{NewText: func() TextStream { return &signInMaskStream{store: store} }}}}
	reports := &signInReports{}
	output := make(chan struct{}, 1)
	request := terminalBegin()
	request.Harness = cursorHarness
	conversation := &signInConversation{runner: r, request: request, master: master,
		attempt: &signInAttempt{input: make(chan *linkv1.SignInInput)}, readDone: make(chan struct{}),
		relay: signInRelay{attempt: signInAttemptID, emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			number, err := reports.emit(ctx, event)
			select {
			case output <- struct{}{}:
			default:
			}
			return number, err
		}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	outcomes := make(chan linkv1.SignInOutcome, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		outcomes <- conversation.runCursor(ctx, home)
	}()
	defer func() {
		cancel()
		_ = terminal.Close()
		<-done
		conversation.close()
	}()
	if _, err := terminal.WriteString(prompt + "\n"); err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(reports.text(t), prompt) {
		select {
		case <-output:
		case <-ctx.Done():
			t.Fatal("The browser prompt was not relayed.")
		}
	}
	if err := writePrivateFile(cursorCredentials(home), codexAuthName, []byte(document)); err != nil {
		t.Fatal(err)
	}
	select {
	case outcome := <-outcomes:
		if outcome != linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN {
			t.Fatalf("Cursor terminal sign-in ended with %v.", outcome)
		}
	case <-ctx.Done():
		t.Fatal("The new sign-in document was not read.")
	}
	_, puts, masked := store.state()
	if len(puts) != 1 || puts[0].GetAttemptId() != signInAttemptID || puts[0].GetSignInId() != signInTestID ||
		string(puts[0].GetSessionDocument()) != document || !masked[0] {
		t.Fatal("The machine did not send the masked sign-in document for its attempt.")
	}
	local, err := os.ReadFile(cursorSessionPath(filepath.Join(cursorSessionRoot(state), signInTestID)))
	if err != nil || string(local) != document {
		t.Fatalf("The machine cache did not receive the sign-in (%v).", err)
	}
	if strings.Contains(reports.text(t), access) {
		t.Fatal("The terminal relayed a sign-in secret.")
	}
}

func TestCursorQuestionAndPlanAnswers(t *testing.T) {
	t.Parallel()
	session, _ := requestTestSession(t, "cursor")
	for _, tc := range []struct {
		method, params, question, reply, dismissal string
		multiple                                   bool
		picks                                      []uint32
	}{
		{"cursor/ask_question",
			`{"toolCallId":"question","questions":[{"id":"checks","prompt":"Which checks?","allowMultiple":true,"options":[{"id":"vet","label":"Vet"},{"id":"unit","label":"Unit"}]}]}`,
			"Which checks?", `{"outcome":{"answers":[{"questionId":"checks","selectedOptionIds":["unit","vet"]}],"outcome":"answered"}}`,
			"skipped", true, []uint32{1, 0}},
		{"cursor/create_plan", `{"toolCallId":"plan","name":"Checks","plan":"Run the unit tests."}`,
			"Run the unit tests.", `{"outcome":{"outcome":"accepted"}}`, "rejected", false, []uint32{0}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			// Serial. The cases use the same session.
			var params cursorQuestionParams
			if err := json.Unmarshal([]byte(tc.params), &params); err != nil {
				t.Fatal(err)
			}
			request := params.elicitation(tc.method, acpFixtureSession)
			asked, held := session.describeQuestion(&request)
			if len(asked.GetQuestions()) != 1 || asked.GetQuestions()[0].GetText() != tc.question ||
				asked.GetQuestions()[0].GetMultiple() != tc.multiple {
				t.Fatalf("Question = %v.", asked)
			}
			question := asked.GetQuestions()[0]
			if tc.method == "cursor/create_plan" && (question.GetOptions()[0].GetLabel() != "Accept plan" ||
				question.GetOptions()[1].GetLabel() != "Reject plan") {
				t.Fatalf("Plan options = %v.", question.GetOptions())
			}
			answer := &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{
				Answers: []*linkv1.QuestionAnswer{{Options: tc.picks}},
			}}}
			result, ok := held.cursorAnswer(answer)
			body, err := json.Marshal(result)
			if !ok || err != nil || string(body) != tc.reply {
				t.Fatalf("Reply = %s, %v.", body, err)
			}
			deny := &linkv1.AnswerRequest{Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY}}
			result, ok = held.cursorAnswer(deny)
			if !ok || result["outcome"].(map[string]any)["outcome"] != tc.dismissal {
				t.Fatalf("Dismissal = %v.", result)
			}
			result = heldCancelFrame(&heldRequest{id: json.RawMessage("1"), question: held})
			if result["result"].(map[string]any)["outcome"].(map[string]any)["outcome"] != "cancelled" {
				t.Fatalf("Cancellation = %v.", result)
			}
		})
	}
}

func TestCursorSessionRenewalUsesTheMachineCopy(t *testing.T) {
	t.Parallel()
	const id = "55555555-5555-4555-8555-555555555555"
	const first = `{"accessToken":"fixture-access","refreshToken":"fixture-refresh"}`
	const renewed = `{"accessToken":"fixture-new-access"}`
	state := t.TempDir()
	session, err := cacheCursorSession(state, id, &linkv1.GetSignInResponse{
		Revision: 1,
		Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: []byte(first)},
	})
	if err != nil {
		t.Fatal(err)
	}
	homeA, homeB := t.TempDir(), t.TempDir()
	for _, home := range []string{homeA, homeB} {
		if err := prepareCursorHome(home, session); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePrivateFile(cursorCredentials(homeA), "auth.json", []byte(renewed)); err != nil {
		t.Fatal(err)
	}
	shared, err := os.ReadFile(filepath.Join(cursorCredentials(homeB), "auth.json"))
	if err != nil || string(shared) != renewed {
		t.Fatalf("The second agent did not see the renewal (%v).", err)
	}
	if err := prepareCursorHome(homeA, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cursorCredentials(homeA), "auth.json")); !os.IsNotExist(err) {
		t.Fatalf("The old credential reached a key launch (%v).", err)
	}
	values, valid := CursorSessionSecrets(shared)
	if !valid || !slices.Contains(values, "fixture-new-access") {
		t.Fatal("The renewed credential could not be screened.")
	}
}
