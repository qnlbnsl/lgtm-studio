package link

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

const (
	signInAttempt = "0190a000-0000-7000-8000-0000000000a1"
	signInRecord  = "0190a000-0000-7000-8000-0000000000b2"
)

// The three commands of an attempt keep their declared fields, and a command outside the bounds of
// the contract is refused before it is stored. Stage 2, part 6.
func TestSignInCommandsKeepTheirFields(t *testing.T) {
	t.Parallel()
	folder := "/home/owner/.claude"
	for _, accepted := range []struct {
		kind    CommandKind
		command *linkv1.Command
	}{
		{CommandBeginSignIn, &linkv1.Command{Action: &linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: signInAttempt, SignInId: signInRecord, Harness: "claude", Method: linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL,
		}}}},
		{CommandBeginSignIn, &linkv1.Command{Action: &linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: signInAttempt, SignInId: signInRecord, Harness: "claude",
			Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER, LoginFolder: &folder,
		}}}},
		{CommandSignInInput, &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 3, Data: bytes.Repeat([]byte("k"), SignInInputLimit),
		}}}},
		{CommandSignInInput, &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 1, Cols: 43, Rows: 19,
		}}}},
		{CommandSignInInput, &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 2, Data: []byte("code\r"), AuthorizationCode: true,
		}}}},
		{CommandSignInInput, &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 3, RegistryChoice: 1, Data: []byte("1\r"),
		}}}},
		{CommandCancelSignIn, &linkv1.Command{Action: &linkv1.Command_CancelSignIn{CancelSignIn: &linkv1.CancelSignIn{AttemptId: signInAttempt}}}},
	} {
		kind, clean, err := commandAction(accepted.command)
		if err != nil || kind != string(accepted.kind) || !proto.Equal(clean, accepted.command) {
			t.Fatalf("commandAction(%v) returned %q, %v, %v; want %q with the same fields.", accepted.command, kind, clean, err, accepted.kind)
		}
	}

	relative, long := "owner/.claude", "/"+strings.Repeat("a", signInFolderLimit)
	begin := func(edit func(*linkv1.BeginSignIn)) *linkv1.Command {
		b := &linkv1.BeginSignIn{AttemptId: signInAttempt, SignInId: signInRecord, Harness: "claude",
			Method: linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER}
		edit(b)
		return &linkv1.Command{Action: &linkv1.Command_BeginSignIn{BeginSignIn: b}}
	}
	for name, refused := range map[string]*linkv1.Command{
		"an attempt that is not a lowercase UUID": begin(func(b *linkv1.BeginSignIn) { b.AttemptId = strings.ToUpper(signInAttempt) }),
		"no sign-in":         begin(func(b *linkv1.BeginSignIn) { b.SignInId = "" }),
		"an unknown harness": begin(func(b *linkv1.BeginSignIn) { b.Harness = "other" }),
		"no method":          begin(func(b *linkv1.BeginSignIn) { b.Method = linkv1.SignInMethod_SIGN_IN_METHOD_UNSPECIFIED }),
		"a relative folder":  begin(func(b *linkv1.BeginSignIn) { b.LoginFolder = &relative }),
		"a folder too long":  begin(func(b *linkv1.BeginSignIn) { b.LoginFolder = &long }),
		"a terminal and a folder": begin(func(b *linkv1.BeginSignIn) {
			b.Method, b.LoginFolder = linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, &folder
		}),
		"an input without a sequence":                 {Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{AttemptId: signInAttempt, Data: []byte("k")}}},
		"an empty input":                              {Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{AttemptId: signInAttempt, Sequence: 1}}},
		"a menu choice with different terminal input": {Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{AttemptId: signInAttempt, Sequence: 1, RegistryChoice: 1, Data: []byte("2\r")}}},
		"an input too long": {Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: signInAttempt, Sequence: 1, Data: bytes.Repeat([]byte("k"), SignInInputLimit+1),
		}}},
		"a cancellation without an attempt": {Action: &linkv1.Command_CancelSignIn{CancelSignIn: &linkv1.CancelSignIn{}}},
	} {
		if _, _, err := commandAction(refused); !errors.Is(err, ErrInvalidMessage) {
			t.Fatalf("commandAction accepted %s: %v.", name, err)
		}
	}
}

// The two reports of an attempt reach their routes only with a valid shape: a piece of output of
// 1 to 16,384 bytes within the first 64 KiB, and an end from the fixed list.
func TestSignInReportsHaveTheirShape(t *testing.T) {
	t.Parallel()
	output := func(offset uint64, size int) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_SignInOutput{SignInOutput: &linkv1.SignInOutput{
			AttemptId: signInAttempt, Offset: offset, Data: bytes.Repeat([]byte("o"), size),
		}}}
	}
	finished := func(outcome linkv1.SignInOutcome) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_SignInFinished{SignInFinished: &linkv1.SignInFinished{
			AttemptId: signInAttempt, Outcome: outcome,
		}}}
	}
	for _, accepted := range []struct {
		event *linkv1.Event
		kind  ReportKind
	}{
		{output(0, 1), ReportSignInOutput},
		{output(SignInOutputLimit-SignInOutputPieceLimit, SignInOutputPieceLimit), ReportSignInOutput},
		{finished(linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN), ReportSignInFinished},
		{finished(linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER), ReportSignInFinished},
	} {
		if got := permittedReportKind(machines.ApprovalApproved, accepted.event); got != accepted.kind {
			t.Fatalf("The report %v got the route %q, want %q.", accepted.event.GetReport(), got, accepted.kind)
		}
	}
	for name, refused := range map[string]*linkv1.Event{
		"an empty piece":                 output(0, 0),
		"a piece too long":               output(0, SignInOutputPieceLimit+1),
		"a piece past 64 KiB":            output(SignInOutputLimit-1, 2),
		"an end without an outcome":      finished(linkv1.SignInOutcome_SIGN_IN_OUTCOME_UNSPECIFIED),
		"an end with an unknown outcome": finished(linkv1.SignInOutcome(99)),
	} {
		if got := permittedReportKind(machines.ApprovalApproved, refused); got != "" {
			t.Fatalf("%s got the route %q, want none.", name, got)
		}
	}
	if got := permittedReportKind(machines.ApprovalWaiting, output(0, 1)); got != "" {
		t.Fatalf("A machine that waits for approval got the route %q for its output, want none.", got)
	}
}
