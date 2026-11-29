package linktest

import "github.com/qnlbnsl/lgtm-studio/src/client/clienttest"

// attachSprintFiveRunner is a stub of the test writer for Stack item 7.
//
// Runner item 9 adds clienttest.Options.Runner of type *clienttest.RunnerFixture. The builder
// replaces this body with the one assignment below, copying every field of runner:
//
//	opts.Runner = &clienttest.RunnerFixture{
//		HelperExecutable: runner.HelperExecutable, AdapterPath: runner.AdapterPath,
//		AdapterSHA256: runner.AdapterSHA256, ScriptDirectory: runner.ScriptDirectory,
//		SignInPath: runner.SignInPath, BufferBytes: runner.BufferBytes, Checkpoint: runner.Checkpoint,
//	}
//
// Until then the client runs without the scripted agent, and each paired scenario of item 7
// fails on its first description, creation or start assertion.
func attachSprintFiveRunner(opts *clienttest.Options, runner itemSevenRunner) {
	_, _ = opts, runner
}
