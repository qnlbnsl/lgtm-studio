# Which Codex sign-in a runner uses

The [runner](../src/client/internal/runner/harness_home.go) prepares a separate harness folder for each agent.
It supplies that folder to Codex as `CODEX_HOME`.
The authentication files link to the session for the selected sign-in on that runner.
A renewal updates that shared session.

For sign-in problems, check the selected machine and sign-in.
See [how the runner handles Codex sign-ins](../src/client/internal/runner/signin_codex.go).
For conversation recovery, see [how to choose a checkpoint](session-recovery.md).
