package linktest

import "github.com/qnlbnsl/lgtm-studio/src/client/clienttest"

// attachSprintFiveRunner gives the client of a Stack item 7 scenario the scripted runner
// fixture of Runner item 9, copying every field of runner into clienttest.Options.Runner.
func attachSprintFiveRunner(opts *clienttest.Options, runner itemSevenRunner) {
	opts.Runner = &clienttest.RunnerFixture{
		HelperExecutable: runner.HelperExecutable, AdapterPath: runner.AdapterPath,
		AdapterSHA256: runner.AdapterSHA256, ScriptDirectory: runner.ScriptDirectory,
		SignInPath: runner.SignInPath, BufferBytes: runner.BufferBytes, Checkpoint: runner.Checkpoint,
	}
}
