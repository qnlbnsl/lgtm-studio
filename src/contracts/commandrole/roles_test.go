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
		agentHost, testHost := true, false
		switch action.Name() {
		case "restart", "scan_harnesses", "set_state", "delete_sign_in_credentials", "stop_test_job":
			testHost = true
		case "list_tests", "run_test_part":
			agentHost, testHost = false, true
		}
		if Allowed(cmd, true, false) != agentHost || Allowed(cmd, false, true) != testHost || !Allowed(cmd, true, true) {
			t.Errorf("incorrect role for %s", action.Name())
		}
	}
}
