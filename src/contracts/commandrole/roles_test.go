package commandrole

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestMachineRoleCommands(t *testing.T) {
	t.Parallel()
	// Exercise every wire arm, including credential, checkout and Actions
	// commands. A dedicated runner only accepts the explicit exceptions.
	actions := (&linkv1.Command{}).ProtoReflect().Descriptor().Oneofs().ByName("action").Fields()
	for i := range actions.Len() {
		action := actions.Get(i)
		cmd := new(linkv1.Command)
		cmd.ProtoReflect().Mutable(action)
		agentHost, testHost, previewHost := true, false, false
		switch action.Name() {
		case "restart", "scan_harnesses", "set_state", "delete_sign_in_credentials", "stop_test_job", "stop_preview":
			previewHost = true
			testHost = true
		case "run_preview":
			agentHost = false
		case "list_tests", "run_test_part":
			agentHost, testHost = false, true
		}
		if Allowed(cmd, true, false, false) != agentHost || Allowed(cmd, false, true, false) != testHost || Allowed(cmd, false, false, true) != previewHost || !Allowed(cmd, true, true, true) {
			t.Errorf("incorrect role for %s", action.Name())
		}
	}
}

func TestPreviewOnlyAuthority(t *testing.T) {
	t.Parallel()
	run := &linkv1.RunPreview{UseRunningSite: true, PreviewId: "site", Port: 4000}
	cmd := &linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: run}}
	if !Allowed(cmd, false, false, true) || Allowed(cmd, true, true, false) {
		t.Fatal("incorrect registered preview authority")
	}
	run.Command = "start"
	if Allowed(cmd, false, false, true) {
		t.Fatal("Preview can launch a command")
	}
	kinds := (&linkv1.MachineCall{}).ProtoReflect().Descriptor().Oneofs().ByName("kind").Fields()
	for i := range kinds.Len() {
		arm := kinds.Get(i)
		call := new(linkv1.MachineCall)
		call.ProtoReflect().Mutable(arm)
		if CallAllowed(call, false, true) {
			t.Errorf("Preview accepts unscoped %s", arm.Name())
		}
	}
	ex := &linkv1.HttpExchange{PreviewId: "site", Websocket: true}
	call := &linkv1.MachineCall{Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: ex}}
	if !CallAllowed(call, false, true) || CallAllowed(call, true, false) {
		t.Fatal("incorrect preview socket authority")
	}
	ex.Websocket = false
	ex.Capture = &linkv1.UiPageScript{}
	if CallAllowed(call, false, true) {
		t.Fatal("Preview accepts browser automation")
	}
}
