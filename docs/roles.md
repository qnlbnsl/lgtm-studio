# How an agent receives its instructions

The Go server ships [one instruction file per role](../src/server/internal/teams/roles/shipped/).
The [role editor](../src/client/ui/src/agent-files.tsx) lets the owner save a replacement or restore the shipped text.
The [agent files contract](../src/contracts/proto/lgtm/v1/agent_files.proto) defines `WatchRoleTexts` and `SaveRoleText`.

## What happens when an agent starts

The [server](../src/server/internal/teams/roles/roles.go) composes the instructions and stores them with the start.
The start command identifies the expected content by its digest.
The runner fetches the text through `GetStartInstructions` and checks the digest before using it.

The [runner link](../src/contracts/proto/lgtm/link/v1/link.proto) carries the same instructions in local and remote installations.
A change to a role applies when the server composes a new start.
