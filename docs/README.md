# Documentation index

[The deployment modes](modes.md) define where the server and clients run.
Every design says how it behaves in each mode where it differs.

Start with the [self-hosted deliverables and handoffs](specs/2026-12-12-self-hosted-deliverables.md).
The current designs cover [chat scopes](specs/2026-12-06-chats-and-projects-design.md), [desktop and server installations](specs/2026-12-12-desktop-and-server.md), [test selection](specs/2026-12-11-scoped-tests-and-held-gates-design.md) and [planning and review](specs/2026-12-12-planning-and-review.md).

- [Role instructions](roles.md) explain what agents receive at startup.
- [Workflow definitions](workflows.md) explain which build loop a project uses.
- [The demonstration](demonstration.md) describes a change to Studio that goes through Studio.
- [Notification settings](notifications.md) cover delivery and retries.
- [Codex sign-ins](codex-accounts.md) explain how a runner uses the selected account.
- [Model settings](../src/server/internal/modelpolicy/README.md) describe how Studio chooses a model.
- [The feature list](features.md) records features and their decisions.
- [The open issues](issues.md) record problems and their required fixes.
- [The designs](specs/) describe individual changes.

## Earlier guides

On 2026-12-21, Studio retired the guides for the TypeScript engine, its terminal commands and its prototype website.
The previous guides remain in Git history at `05f8f4f57`.
Use the [deployment guide](../deploy/README.md) for current setup instructions.
