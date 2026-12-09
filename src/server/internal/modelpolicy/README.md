# The server model policy service

This package stores service, project, and repository model preferences.
It calls the pure resolver in `src/server/modeldefaults`.
It prepares governed agent starts and Git-message calls for the server parts that own their transport.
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
The application supplies transaction-consistent account and model quota readings from the usage service.
The production policy refuses a database inventory without that quota reader.
Runtime reports establish availability.
They never grant capability tags or change the approved vendor.
An injected approved list can include profiles validated by `modeldefaults.WithProfile`.
Its profile revisions participate in preview checks.

Settings fills use each placement's configured run mode.
A durable worker resolution requires an explicit run mode.
A new lead can use the trusted configured mode on its selected machine.
The inventory keeps separate placements for the available native and Agent Client Protocol modes.
Neither operation changes a harness's saved run mode.
The database inventory tables remain locked during a durable operation.
The service settings row serializes model edits, resolution, recovery, and reopening.

## The launch and assignment boundary

A trusted server caller supplies an assignment classification to `ResolveInTx`.
The service reloads the task's project and the project's repository.
`TaskRequest` derives the classification, boundaries, author providers, and pair relationships from saved board data.
Ad hoc starts validate and persist the same classification before creating their process.
`ResolveGranted` validates structured user authority before supplying a grant to the resolver.
`ResolveProjectGranted` binds a project grant to a saved creation intent, including its repository, goal digest, and work area.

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

## The runtime authority records

A governed assignment retains its immutable resolution and its original launch binding.
`Assign` resolves another task against current preferences and the running process's actual placement.
A process that used a task grant cannot be reused for another assignment.
`ValidateContinuation` preserves an active assignment's original authority while rechecking hard eligibility.
A preference edit alone does not replace an active exact-choice grant.
A changed classification, account revision, run mode, observed identity, or assignment binding refuses delivery.
An unused task grant is also bound to the classification revision captured at issuance.
The server saves continuation evidence with each executable message.
The outbox repeats validation immediately before transport.

Builder and test tasks reserve both identities through the pure pair resolver before either start.
Observed identities take precedence over reservations.
Review requests derive provider identities from verified author observations.
Independent reviewer evidence comes from separately verified saved reviewer assignments.
The continuation and dispatch boundaries refresh that evidence.

A discrepancy remains blocked after later matching reports.
Its transaction blocks affected assignments and pairs and withdraws task and dependent completion credit.
A fresh resolution, matching new launch, and rerun are required for recovery.
The agent service requests a process stop through its existing controls.
The board feed publishes assignment and blocking changes in the same transaction.
The website task projection preserves the requested resolution when an assignment is blocked.

Each board wake retains its own recipient binding and validation or refusal.
A reply uses the original post author's saved binding.
It cannot acquire the author's newer assignment.
A stale queued wake is retired with a durable per-recipient refusal.

## The client enforcement boundary

The command link saves independent client policy versions for agent starts and text generation.
A client that lacks the relevant version cannot receive governed work.
The runner validates bounded approved metadata and the fetched credential revision before the first prompt.
It retains observed choices separately from requested choices.
A later adapter configuration discrepancy blocks further prompts and steering.
Git-message generation carries the same launch policy and requires a matching observed reply before returning text.

## The remaining acceptance work

Governed Claude Code native sessions wait for authenticated model and effort observations before sending their goal.
They pin effort and disable fast mode through the program controls.
Unknown or changed observations block prompts and completion.
The existing native capability check still applies to the selected machine and harness.
Unpaired ad hoc test writers are refused because they cannot prove a distinct builder reservation.
Board-backed test writers use the durable pair reservation path.
Automatic new attempts after a definitive post-command quota or account refusal remain unimplemented.
Transport failures also need explicit durable uncertain-outcome reconciliation before automatic retry can be added.
The immutable command is never changed to another model during transport replay.
A refused public start can still roll back its resolution and fallback attention with the enclosing project or tool write.
That failure history needs a durable boundary that preserves the refusal without committing partial launch work.
The remaining acceptance races also need integration coverage through the actual queues.
These limitations keep issue 2122 open.
