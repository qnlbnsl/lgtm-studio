package api

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestSharedStreamCarriesTheFollows: the website sends every server stream through the shared
// stream, so the sign-in terminal, a harness install and an owner's terminal show their output
// only when it carries these three procedures as well as the watches.
func TestSharedStreamCarriesTheFollows(t *testing.T) {
	t.Parallel()
	for _, procedure := range []string{
		lgtmv1connect.SignInServiceFollowSignInOutputProcedure,
		lgtmv1connect.HarnessSettingsServiceFollowHarnessInstallProcedure,
		lgtmv1connect.TerminalServiceAttachTerminalProcedure,
		lgtmv1connect.RunnerServiceWatchRunnersProcedure,
	} {
		if !streamableProcedure(procedure) {
			t.Errorf("The shared stream does not carry %s.", procedure)
		}
	}
	for _, procedure := range []string{
		lgtmv1connect.RunnerServiceCreateRunnerTokenProcedure,
		lgtmv1connect.StreamServiceOpenStreamsProcedure,
	} {
		if streamableProcedure(procedure) {
			t.Errorf("The shared stream carries %s, which is not a server stream of the website.", procedure)
		}
	}
}
