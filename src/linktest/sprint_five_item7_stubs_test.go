package linktest

import "github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"

// attachSprintFiveRunner gives the runner of a Stack item 7 scenario the scripted agent supervisor
// fixture of Runner item 9, copying every field of agent supervisor into runnertest.Options.Runner.
func attachSprintFiveRunner(opts *runnertest.Options, runner itemSevenRunner) {
	opts.Runner = &runnertest.RunnerFixture{
		HelperExecutable: runner.HelperExecutable, AdapterPath: runner.AdapterPath,
		AdapterSHA256: runner.AdapterSHA256, ScriptDirectory: runner.ScriptDirectory,
		SignInPath: runner.SignInPath, BufferBytes: runner.BufferBytes, Checkpoint: runner.Checkpoint,
	}
}
