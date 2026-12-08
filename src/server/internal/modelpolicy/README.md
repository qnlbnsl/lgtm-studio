# The server model policy service

This package stores service, project, and repository model preferences.
It calls the pure resolver in `src/server/modeldefaults`.
It does not start agents or generate Git messages.
The server installs the schema and imports legacy preferences before serving Settings.

## The Settings calls

`WatchModelDefaults` returns the local record, inherited records, Guide cells, suggestions, and selection previews.
The scope identifies one service, project, or repository.
A project supplies its repository through its saved relationship.
A repository can preview a project only when that project belongs to it.
A preview does not create a resolution or an attention item.
Test-writer and reviewer previews retain their identity constraints when no paired subject is available.

`SetModelDefaults` checks the user's current authority before disclosing a replay.
It checks authority again inside the write transaction.
The existing authentication system has one owner identity.
`Options.Authorize` is the boundary for a future scoped permission system.
It must evaluate permissions inside the supplied transaction.
Agent and machine credentials supply no user authority.

The target revision must match.
The inherited revisions, list version, inventory revision, and approved profile revisions must also match.
A changed preview returns a failed-precondition response with the fresh projection as a Protocol Buffers error detail.
An initial fill preserves existing explicit edits.
Every saved edit retains an audit record, including resets and list acknowledgements.
The deprecated model-row call translates authenticated edits into this same store.
Agent proposals cannot become persistent defaults through that compatibility call.
Older service and harness settings calls preserve omitted migrated model fields.
Those calls reject conflicting model preferences after migration.
The unchanged first-run completion call can configure a Git-message writer when none exists.
That call saves its choice into Small jobs with the completion flag and policy edit history.
It preserves an omitted effort for the existing generator.
Later competing settings writes remain refused.

## Invalid imported ladders remain editable

An imported ladder can exceed the new shape limit when several legacy harness rows combine.
The local projection retains all its choices.
Resolution rejects the entire invalid ladder as an unapproved policy and permits fallback.
The projection therefore remains readable even when an import needs a valid choice.
An edit can repair one ladder while retaining other unchanged invalid imports.
New or changed ladders still require a valid shape.
Reset can remove the imported choices.

## The inventory and approved metadata

The loader binds a model report to its machine and sign-in.
A missing account report cannot borrow another account's models.
A disabled server credential cannot become a local sign-in.
A local sign-in has an explicit machine-scoped identity and description revision.
Runtime reports establish availability.
They never grant capability tags or change the approved vendor.
An injected approved list can include profiles validated by `modeldefaults.WithProfile`.
Its profile revisions participate in preview checks.

Settings fills use each placement's configured run mode.
A durable resolution requires an explicit run mode.
Neither operation changes a harness's saved run mode.
The database inventory tables remain locked during a durable operation.
The service settings row serializes model edits, resolution, recovery, and reopening.

## The integration boundary for the next stage

A trusted server caller supplies an assignment classification to `ResolveInTx`.
The service reloads the task's project and the project's repository.
The caller remains responsible for deriving the classification and pair constraints from its saved assignment.
The next stage must integrate that derivation with pair reservations and launch enforcement.
It must also validate any conversation grant before supplying grant authority.

The caller must keep the resolution and its command in the same store transaction.
The launch identifier stays stable across definitive-refusal retries.
Each attempt has a distinct attempt identifier.
An identical launch-and-attempt replay returns its original resolution.
A changed request for that identity is refused.
The caller must reconcile an uncertain outcome before requesting another attempt.

`ConfirmAttempt` updates only the history for the verified resolution and attempt.
A selected replacement is never labelled as a verified launch before this call.
`Attention` returns the latest affected launch and the distinct launch count.
`History` pages through all attempts without overwriting earlier replacements.
These methods are internal server boundaries.
The existing contract carries their item, occurrence, and history references in each fallback.

`Recover` checks every context in the open occurrence against fresh eligibility.
A successful fallback does not recover its skipped override.
The same override revision reopens the same item with a new occurrence after recovery.
Editing or removing a ladder closes its previous item as superseded or removed.
Scope and ladder revisions remain separate so an unrelated edit does not split an existing condition.
