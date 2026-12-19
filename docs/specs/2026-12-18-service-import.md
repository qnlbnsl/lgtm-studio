# Importing a headless service

Case 02 of the [import questionnaire](2026-12-18-import-questionnaire.md), 2026-12-18.

Decision on 2026-12-18. Put an application programming interface (API) playground and a database explorer under Design.
Show relationships between tables with a crow’s foot entity–relationship diagram.
These tools also apply to the backend of an application that has screens.
The following layout, defaults and verification steps are proposals.

## Which plugins appear after import

Decision on 2026-12-18. Deliver the optional tools as plugins so each repository shows only relevant controls.
Studio owns discovery, saved import status, permissions and the existing places where plugins can appear.
Use the results of the import scan to match enabled plugins without starting an agent or a service.

| Plugin | When it applies | Where it appears |
| --- | --- | --- |
| API Playground | The project exposes a supported service interface. | A Design tab with request and response tools. |
| Database Explorer | The project has a supported database schema. | One Design tab containing Diagram, Structure, Rows and Query. |
| Sample datasets | A mockup, service or test uses sample data. | A shared selector and import actions inside those tools. |
| Documentation viewer | A service has a supported description and needs a local viewer. | A **View docs** action that opens Browser. Existing documentation pages open directly. |
| Preview provider | The repository contains a supported interface and the owner selected previews. | Target controls within Previews. |

Keep bundled plugins enabled by default and hide unmatched controls.
A command-line project without a service or database gains no new tabs.
Let the owner disable an individual plugin without losing its saved configuration.
Re-enabling it restores its controls and rechecks the relevant inputs.
Disabling one plugin leaves the other tools usable.
For example, a sample request can run without Database Explorer.
The same visibility rules apply in Personal and Connect.

## Follow one request from its documentation to a database row

1. Open **Design → API Playground** and select **Create task**.
2. Choose **View docs** to open that operation in **Design → Browser**.
3. Return to the prepared request, select a sample project and send it.
4. Inspect the response and copy the new task identifier.
5. Open **Design → Database Explorer** and find that task in the same sample environment.
6. Follow its project reference and inspect the other tasks in that project.

Keep the request draft, response and database selection when changing views.
Show the sample environment and machine in both tools.
Keep the surrounding Design navigation intact for now.

## One dataset selector across the project

Decision on 2026-12-18. Share the environment selector across interactive mockups, the API Playground, Database Explorer and automated test setup.
During import, reuse suitable fixtures and generate missing sample datasets for the selected tools.
Let the owner create, name and save custom datasets.

| Dataset | Example for a task service |
| --- | --- |
| **Empty** | Show a new workspace with no projects or tasks. |
| **Typical** | Show two projects with open and completed tasks. |
| **Heavy** | Create enough tasks to exercise paging, search and long lists. |
| **Edge cases** | Include unassigned tasks, missing optional dates and unusually long titles. |

### What travels with the repository

Decision on 2026-12-18. Store reusable dataset definitions and generators in `.lgtm/fixtures/`.
Support importing comma-separated values (CSV), JavaScript Object Notation (JSON) and database dumps.
Generate large datasets on demand on the selected client.

For example, a Heavy definition can request 1,000 users, 10,000 projects and 100,000 tasks.
Save the relationships, generator version and seed so a fresh checkout can reproduce the same records.
Keep the generated database outside the worktree.

### Proposed flow for importing sample data

Choose **Import dataset** from the shared selector.
Show the destination machine and project before transferring a file.
Map fields to the sample schema and flag ambiguous or missing columns.
For a supported database dump, use an isolated disposable database and import only the selected data.
Keep the active dataset intact if the import fails.
Validate the row counts and relationships before making the new dataset available.

Keep uploaded files and their contents local to the selected client by default.
Offer **Save to repository** separately for a reusable definition or a reviewed sample.
Show exactly which files and values would be committed.
Never include the original dump in an automatic import commit.
Identify a dataset that needs a local source on another machine and offer to supply it there.

### Proposed switching behavior

Start with **Typical** and remember the selection for this project.
Prepare **Heavy** on demand so an import can finish on a small machine.
Switch the linked interactive tools together once the new environment is ready.
If preparation fails, keep the previous environment selected and explain why.
Keep unsent edits and requests with their original environment.
Never replay them on a different dataset.

Edits affect the working copy of the sample data.
**Save as dataset** creates a reusable named version.
**Reset sample data** restores the selected version in the active environment.
Changing datasets never overwrites a saved version.

Use the selector to choose the starting data for a test run.
Give each run its own clean copy and record the dataset name and revision with its results.
Switching or resetting interactive data leaves running tests untouched.
Let a saved test specify a dataset so it runs reproducibly without an open Studio window.

## Use the Browser for reference documentation

Prefer the project's existing documentation page when available.
When only an OpenAPI description exists, offer to render it locally with a viewer such as RapiDoc.
Open the result in the existing Browser and preserve the selected operation where the viewer supports it.
Keep private descriptions on the selected client and avoid uploading them to a public viewer.
Use the Playground for sending requests against the sample service.
If a description is missing, show discovered operations with their sources and identify uncertain inputs.
Keep those observations separate from the published contract.

## What the API Playground shows

Group operations by service and resource in a searchable list.
Show the request method, path, parameters, headers and editable body together.
Populate examples from the contract or sample fixtures.
Show the response status, elapsed time, headers and formatted body after each request.
Compare the response with the declared schema when available.
Keep unsuccessful responses visible for inspection.
Save reusable examples without credentials.
Use a stable operation identifier to reopen an example after a restart.

## What the Database Explorer shows

Offer **Diagram**, **Structure**, **Rows** and **Query** inside Database Explorer.
Let the owner search for a table, pan and zoom, or focus on one table and its neighbors.
Select a connection to highlight the columns on both sides and explain the relationship in words.

```mermaid
erDiagram
    PROJECTS ||..o{ TASKS : contains
    TASKS ||..o{ COMMENTS : receives
```

Each task belongs to exactly one project.
A project can have zero or many tasks.
Each comment belongs to exactly one task.
A task can have zero or many comments.

Show primary keys, foreign keys, column types, optional values, unique constraints and indexes.
Derive the relationship ends from the actual constraints.
For example, a required foreign key makes the parent mandatory for each child.
A unique constraint on that foreign key limits the parent to at most one child.
Label relationships inferred from application code and let the owner hide them.
Never present a naming convention as a database constraint.

Open a table to browse, sort and filter pages of synthetic rows.
Follow a foreign key directly to the referenced row.

### Editing disposable sample data

Decision on 2026-12-18. Allow direct row edits and custom Structured Query Language (SQL) queries only in disposable development databases.
In **Rows**, let the owner add, edit and delete sample records.
In **Query**, let the owner run a statement and inspect the result, affected row count or database error.
Show the active project, machine and sample database beside the editor.
Changes appear in the Playground on the next request.
**Reset sample data** restores the original fixtures.

The executing client must verify the selected disposable environment before every operation.
Use a database account confined to that environment.
Never take a connection destination from the editor or a repository setting.
If the machine disconnects or the database is replaced, keep the draft and stop execution.
Require the owner to select the new environment before running the draft.

## What import prepares and what starts on demand

Discover service definitions, documentation, schema files, migrations, fixtures and startup commands alongside the architecture scan.
Record each source revision and which parts Studio could verify.
Build the initial diagram from readable schema definitions where possible.
Keep the saved diagram and request examples available while the service is stopped.
Skip visual design questions for a service without screens.

On the first live request or row inspection, reuse an authorized sample environment for the same project and revision.
Otherwise prepare a disposable database, apply the project's migrations and load deterministic sample records.
Start the service only when required.
Use the [shared installation rules](2026-12-18-web-import.md) for missing prerequisites.
Never fall back to a production connection or use Studio's own server database.
Wait for readiness and compare the running schema against the saved diagram.
Surface differences with their source and keep unverified claims visible.
Offer **Reset sample data** for just this environment.
Stop idle services and preserve the recipe for recreating them.

After a project changes a contract or migration, refresh the affected examples and relationships.
Verify them in a clean sample environment before marking those changes complete.
Reopening an unchanged repository uses the saved inventory without launching an agent.

## How the execution machine affects both tools

Follow the [four deployment modes](../modes.md).
In single node local mode, run the sample service and its database on the local client.
In multi node local mode, keep both on the selected client and share their status through the server.
In single node remote mode, closing the viewing window leaves execution on the connected client.
In multi node remote mode, keep both views attached to the same environment when another client becomes available.
If the selected client disconnects, keep the saved reference material readable.
Never replay an interrupted write automatically.

## What proves that the import works

Use the [service example](2026-12-18-import-examples.md) with two sample projects.
Create a task in the second project and verify the returned identifier against the stored row.
Verify that navigating from the row selects the second project.
Confirm that the first project's tasks remain unchanged.
Break database startup and check that the saved diagram and request definitions remain usable.
Repair the prerequisite and retry only the affected setup.
Reset the sample data and confirm the newly created task is gone.
