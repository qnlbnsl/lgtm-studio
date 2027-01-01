# Documentation index

[The deployment modes](modes.md) define where the server and the runners run.
Every design says how it behaves in each mode where it differs.

## Start with the present state

- [The project README](../README.md) names the parts of Studio and the commands to build and check them.
- [The website checklist](website-checklist.md) lists what each screen does and whether it works.
- [The feature list](features.md) records features, their states and their decisions.
- [The open issues](issues.md) record problems and their required fixes.
- [The contract](../src/contracts/README.md) defines what the parts exchange.
- [The deployment guide](../deploy/README.md) explains how to run the server and the runners.
- [The interface guide](../src/client/ui/README.md) and [the desktop guide](../src/client/electron/README.md) cover the client.

## Read a guide for one part

- [Role instructions](roles.md) explain what agents receive at startup.
- [Workflow definitions](workflows.md) explain which build loop a project uses.
- [The demonstration](demonstration.md) describes a change to Studio that goes through Studio.
- [Notification settings](notifications.md) cover delivery and retries.
- [Codex sign-ins](codex-accounts.md) explain how a runner uses the selected account.
- [Model settings](../src/server/internal/modelpolicy/README.md) describe how Studio chooses a model.
- [OpenCode](opencode.md) explains how a runner uses a local model.
- [A Studio candidate](candidate.md) explains how to run one disposable Studio from a checkout.
- [Portable setup](portable-setup.md) covers moving a setup to another server.
- [Session recovery](session-recovery.md) covers continuing a conversation in a new project.
- [Runner imports](runner-imports.md) explains how a fresh import places components and reviews the saved files.
- [Import diagnostics](import-tool-diagnostics.md) explain how Studio reports a blocked import.
- [Remote checks](remote-checks.md) explain how to run the tests on another computer.
- [Architecture parity](architecture-floorplan-parity.md) records an audit of the Architecture page.

## Read a design as a record

[The designs](specs/) describe individual changes.
A dated design records what was decided on its date, and later work can differ from it.
The designs for the import of a repository include the [import workflow](specs/2026-12-18-import-workflow.md) and the [import handoff](specs/2026-12-15-import-handoff.md).
That import is in use for the first time and is not finished.
Other designs cover [self-hosted deliverables](specs/2026-12-12-self-hosted-deliverables.md), [chat scopes](specs/2026-12-06-chats-and-projects-design.md), [desktop and server installations](specs/2026-12-12-desktop-and-server.md), [test selection](specs/2026-12-11-scoped-tests-and-held-gates-design.md) and [planning and review](specs/2026-12-12-planning-and-review.md).

## Earlier guides

On 2026-12-21, Studio retired the guides for the TypeScript engine, its terminal commands and its prototype website.
The previous guides remain in Git history at `05f8f4f57`.
Use the [deployment guide](../deploy/README.md) for current setup instructions.
