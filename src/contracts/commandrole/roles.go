// Package commandrole defines which machine roles can receive a link command.
package commandrole

import linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

// Allowed checks a validated command. Both roles need standing updates, restarts
// and scans. Credential deletion remains available after the Agents role is
// removed. Only test jobs may run on a dedicated test machine. Packing their
// source and running a checkout's Actions workflow both require an agent host.
func Allowed(command *linkv1.Command, agents, tests bool) bool {
	switch command.GetAction().(type) {
	case *linkv1.Command_SetState, *linkv1.Command_Restart, *linkv1.Command_ScanHarnesses,
		*linkv1.Command_DeleteSignInCredentials:
		return true
	case *linkv1.Command_ListTests, *linkv1.Command_RunTestPart, *linkv1.Command_StopTestJob:
		return tests
	default:
		return agents
	}
}
