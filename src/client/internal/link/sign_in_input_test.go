package link

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestSignInResizeReachesTheRunnerBeforeInput(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "cursor"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			double := &signInRunnerDouble{}
			handler := &commandHandler{
				runner:   runnerCommandOptions{signIns: double},
				required: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
			}
			dispatch := func(command *linkv1.Command) linkv1.CommandOutcome {
				t.Helper()
				kind, err := runnerCommandKind(command)
				if err != nil {
					t.Fatalf("The link refused %T at sequence %d: %v.", command.GetAction(), command.GetSignInInput().GetSequence(), err)
				}
				return handler.signInOutcome(command, kind)
			}
			begin := beginSignIn(linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
			begin.GetBeginSignIn().Harness = harness
			if dispatch(begin) != outcomeDone || len(double.begun) != 1 || double.begun[0].GetHarness() != harness {
				t.Fatal("The terminal attempt did not reach the runner.")
			}
			resize := &linkv1.SignInInput{AttemptId: signInLinkAttempt, Sequence: 1, Cols: 43, Rows: 19}
			keys := &linkv1.SignInInput{AttemptId: signInLinkAttempt, Sequence: 2, Data: []byte("\r")}
			if harness == "claude" {
				keys.Data, keys.AuthorizationCode = []byte("fixture-code\r"), true
			}
			for _, input := range []*linkv1.SignInInput{resize, keys} {
				dispatch(signInCommand(&linkv1.Command_SignInInput{SignInInput: input}))
			}
			if len(double.inputs) != 2 || !proto.Equal(double.inputs[0], resize) || !proto.Equal(double.inputs[1], keys) {
				t.Fatal("The runner did not receive the resize followed by the terminal input.")
			}
		})
	}
}

func TestSignInLinkRefusesMalformedTerminalInput(t *testing.T) {
	t.Parallel()
	for _, input := range []*linkv1.SignInInput{
		{Cols: 43},
		{Cols: 501, Rows: 19},
		{Cols: 43, Rows: 19, AuthorizationCode: true},
		{Cols: 43, Rows: 19, Data: []byte("key")},
		{Data: []byte("code\n"), AuthorizationCode: true},
	} {
		input.AttemptId, input.Sequence = signInLinkAttempt, 1
		if _, err := runnerCommandKind(signInCommand(&linkv1.Command_SignInInput{SignInInput: input})); err != ErrInvalidCommand {
			t.Errorf("The link admitted malformed terminal input: %v.", input)
		}
	}
}
