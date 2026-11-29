package runner

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// ScriptedLaunch returns the launch of the scripted agent for Options.Launch in tests. A start
// runs adapter with the scenario scripts/<start-id>.json, and the guard checks the adapter
// against digest before it executes.
//
// It is a stub of the test writer for item 9: every start fails as if the adapter were missing.
func ScriptedLaunch(adapter string, digest [32]byte, scripts string) func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
	_, _, _ = adapter, digest, scripts
	return func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
		return adapterLaunch{}, errGuardAdapter
	}
}
