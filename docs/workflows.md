# Which build loop a project uses

The [workflow library](../src/server/internal/workflow/library.go) selects the first valid definition in this order.

1. The repository override applies to projects in that repository.
2. The server override applies across the installation.
3. The [shipped build loop](../src/server/internal/workflow/build-loop.json) supplies the default.

The library skips a missing file and reports an invalid one.
The [deployment guide](../deploy/README.md#replace-the-build-loop-with-workflow-files) describes the override folder and saved versions.

## Edit and check a workflow

The [Workflows editor](../src/client/ui/src/screens/workflows/) uses the [workflow service](../src/contracts/proto/lgtm/v1/workflows.proto).
The service can validate a definition without saving it.
A save creates the next version for the chosen scope.
If the base version is stale, reload the definition and review the intervening edits before saving again.
Deleting an override lets the next applicable definition take effect.
