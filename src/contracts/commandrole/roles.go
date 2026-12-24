// Package commandrole defines which machine roles can receive a link command.
package commandrole

import linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

// MaxPreviewSockets leaves most of the 64 service calls available to other work.
const MaxPreviewSockets = 16

// Allowed checks a validated command. All roles need standing updates, restarts
// and scans. Cleanup remains available after the relevant role is removed.
// Only test jobs may run on a dedicated test machine. Packing their
// source and running a checkout's Actions workflow both require an agent host.
func Allowed(command *linkv1.Command, agents, tests, previews bool) bool {
	switch command.GetAction().(type) {
	case *linkv1.Command_SetState, *linkv1.Command_Restart, *linkv1.Command_ScanHarnesses,
		*linkv1.Command_DeleteSignInCredentials, *linkv1.Command_StopTestJob:
		return true
	case *linkv1.Command_StopPreview:
		return true
	case *linkv1.Command_RunPreview:
		return previews && (agents || RegisteredSite(command.GetRunPreview()))
	case *linkv1.Command_ListTests, *linkv1.Command_RunTestPart:
		return tests
	default:
		return agents
	}
}

// RegisteredSite excludes every launch option from a viewing request.
func RegisteredSite(run *linkv1.RunPreview) bool {
	return run.GetUseRunningSite() && run.Command == "" && run.CheckoutPath == "" && run.FolderTarget == nil && !run.PreparePackages
}

// CallAllowed confines preview hosts to the registered site's HTTP traffic.
// A live agent's browser, managed capture and comparison use agent authority.
func CallAllowed(call *linkv1.MachineCall, agents, previews bool) bool {
	ex := call.GetHttpExchange()
	if ex == nil {
		return agents
	}
	if ex.GetDevelopmentSite() != nil || ex.GetCompareUi() {
		return agents && ex.PreviewId == "" && !ex.Websocket
	}
	return previews && ex.PreviewId != "" && (ex.Capture == nil || agents && !ex.Websocket)
}
