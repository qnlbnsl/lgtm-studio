# How an agent receives its instructions

The Go server ships [one instruction file for each role](../src/server/internal/teams/roles/shipped/), and several shipped profiles can share one file.
A profile that the owner or a repository adds has its own prompt, as [Agent profiles and workflows](workflows.md) describes.
The [role editor](../src/client/ui/src/agent-files.tsx) lets the owner save a replacement for a shipped profile's text or restore it.
The [agent files contract](../src/contracts/proto/lgtm/v1/agent_files.proto) defines `WatchRoleTexts` and `SaveRoleText`.

## What happens when an agent starts

The [server](../src/server/internal/teams/roles/roles.go) composes the instructions and stores them with the start.
The start command identifies the expected content by its digest.
The runner fetches the text through `GetStartInstructions` and checks the digest before using it.

The [runner link](../src/contracts/proto/lgtm/link/v1/link.proto) carries the same instructions in local and remote installations.
A project's run keeps the text with which it began, so a changed text reaches the projects that start later.
