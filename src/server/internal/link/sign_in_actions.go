package link

import (
	"bytes"
	"path"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The commands and reports of a sign-in attempt. Stage 2, part 6, rules 50 to 58, 63 to 68 and 74.
const (
	// CommandBeginSignIn starts an attempt on the machine.
	CommandBeginSignIn CommandKind = "begin_sign_in"
	// CommandSignInInput sends the owner's keys to an attempt's sign-in program.
	CommandSignInInput CommandKind = "sign_in_input"
	// CommandCancelSignIn ends a waiting attempt.
	CommandCancelSignIn CommandKind = "cancel_sign_in"
	// CommandDeleteSignInCredentials removes revoked credentials from a machine.
	CommandDeleteSignInCredentials CommandKind = "delete_sign_in_credentials"

	// ReportSignInOutput is a masked piece of the output of an attempt's program.
	ReportSignInOutput ReportKind = "sign_in_output"
	// ReportSignInFinished is the end of an attempt.
	ReportSignInFinished ReportKind = "sign_in_finished"
)

// The bounds of the contract for an attempt.
const (
	// SignInOutputPieceLimit is the largest piece of output in one report.
	SignInOutputPieceLimit = 16_384
	// SignInOutputLimit is the most output of one attempt that is relayed and kept.
	SignInOutputLimit = 64 * 1024
	// SignInInputLimit is the largest input in one command.
	SignInInputLimit = 4096
	// signInFolderLimit is the longest login folder.
	signInFolderLimit = 8192
)

// signInCommandAction rebuilds a command of a sign-in attempt from its declared fields. It reports
// false for every other command and for an attempt's command outside the bounds of the contract.
func signInCommandAction(command *linkv1.Command) (string, *linkv1.Command, bool) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_BeginSignIn:
		begin := action.BeginSignIn
		if begin == nil || !ValidBeginSignIn(begin) {
			return "", nil, false
		}
		return string(CommandBeginSignIn), &linkv1.Command{Action: &linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: begin.AttemptId, SignInId: begin.SignInId, Harness: begin.Harness, Method: begin.Method,
			LoginFolder: copyOptionalString(begin.LoginFolder), RestoreExisting: begin.RestoreExisting,
		}}}, true
	case *linkv1.Command_SignInInput:
		input := action.SignInInput
		if input == nil || !runUUID.MatchString(input.GetAttemptId()) || input.GetSequence() == 0 ||
			!ValidSignInInput(input.GetData(), input.GetCols(), input.GetRows(), input.GetAuthorizationCode(), input.GetRegistryChoice()) {
			return "", nil, false
		}
		return string(CommandSignInInput), &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: input.AttemptId, Sequence: input.Sequence, Data: bytes.Clone(input.Data),
			Cols: input.Cols, Rows: input.Rows, AuthorizationCode: input.AuthorizationCode, RegistryChoice: input.RegistryChoice,
		}}}, true
	case *linkv1.Command_CancelSignIn:
		cancel := action.CancelSignIn
		if cancel == nil || !runUUID.MatchString(cancel.GetAttemptId()) {
			return "", nil, false
		}
		return string(CommandCancelSignIn), &linkv1.Command{Action: &linkv1.Command_CancelSignIn{CancelSignIn: &linkv1.CancelSignIn{
			AttemptId: cancel.AttemptId,
		}}}, true
	case *linkv1.Command_DeleteSignInCredentials:
		if action == nil {
			return "", nil, false
		}
		cleanup := action.DeleteSignInCredentials
		if (cleanup.GetHarness() != "claude" && cleanup.GetHarness() != "antigravity") ||
			!runUUID.MatchString(cleanup.GetSignInId()) || cleanup.GetThroughRevision() == 0 {
			return "", nil, false
		}
		return string(CommandDeleteSignInCredentials), &linkv1.Command{Action: &linkv1.Command_DeleteSignInCredentials{
			DeleteSignInCredentials: &linkv1.DeleteSignInCredentials{
				Harness: cleanup.Harness, SignInId: cleanup.SignInId, ThroughRevision: cleanup.ThroughRevision,
			},
		}}, true
	}
	return "", nil, false
}

// ValidBeginSignIn checks the bounds of the contract: identifiers, a harness, a method, and a login
// folder only with the method of an existing folder, absolute, clean and at most 8,192 bytes.
func ValidBeginSignIn(begin *linkv1.BeginSignIn) bool {
	if !runUUID.MatchString(begin.GetAttemptId()) || !runUUID.MatchString(begin.GetSignInId()) ||
		!(agentHarness(begin.GetHarness()) || begin.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_REGISTRY && registryhome.ValidID(begin.GetHarness())) {
		return false
	}
	switch begin.GetMethod() {
	case linkv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE:
		return begin.LoginFolder == nil
	case linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		return begin.LoginFolder == nil || ValidLoginFolder(begin.GetLoginFolder())
	}
	return false
}

// ValidLoginFolder accepts an absolute clean path of valid text within 8,192 bytes.
func ValidLoginFolder(folder string) bool {
	return folder != "" && path.IsAbs(folder) && path.Clean(folder) == folder && validReportText(folder, signInFolderLimit)
}

// signInReportKind selects the route of a report of an attempt with a valid shape, or "".
func signInReportKind(event *linkv1.Event) ReportKind {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_SignInOutput:
		if report != nil && validSignInOutput(report.SignInOutput) {
			return ReportSignInOutput
		}
	case *linkv1.Event_SignInFinished:
		if report != nil && validSignInFinished(report.SignInFinished) {
			return ReportSignInFinished
		}
	}
	return ""
}

// ValidSignInInput checks keys or a viewport change on an attempt's ordered input stream.
func ValidSignInInput(data []byte, cols, rows uint32, code bool, choice uint32) bool {
	if !registryhome.ValidChoice(choice, data, code) {
		return false
	}
	if len(data) == 0 {
		return !code && cols >= 10 && cols <= 500 && rows >= 5 && rows <= 300
	}
	if len(data) > SignInInputLimit || cols != 0 || rows != 0 {
		return false
	}
	return !code || len(data) > 1 && data[len(data)-1] == '\r' && !bytes.ContainsAny(data[:len(data)-1], "\r\n")
}

// validSignInOutput accepts a piece of 1 to 16,384 bytes that ends within the first 64 KiB.
func validSignInOutput(report *linkv1.SignInOutput) bool {
	size := uint64(len(report.GetData()))
	return report != nil && runUUID.MatchString(report.GetAttemptId()) && size >= 1 && size <= SignInOutputPieceLimit &&
		report.GetOffset() <= SignInOutputLimit-size && registryhome.ValidMethodLabels(report.GetAuthMethods()) && validReportText(report.GetAuthorizationUrl(), 8192)
}

// validSignInFinished accepts an outcome from the fixed list.
func validSignInFinished(report *linkv1.SignInFinished) bool {
	if report == nil || !runUUID.MatchString(report.GetAttemptId()) || !validReportText(report.GetErrorMessage(), diagnosticMessageLimit) ||
		!validSignInRefusalRule(report.GetRefusalRule()) {
		return false
	}
	switch report.GetOutcome() {
	case linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN, linkv1.SignInOutcome_SIGN_IN_OUTCOME_EXPIRED,
		linkv1.SignInOutcome_SIGN_IN_OUTCOME_CANCELLED, linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING,
		linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER:
		return true
	}
	return false
}

func validSignInRefusalRule(rule string) bool {
	if len(rule) > 32 {
		return false
	}
	for _, char := range rule {
		if char != '-' && (char < 'a' || char > 'z') {
			return false
		}
	}
	return true
}
