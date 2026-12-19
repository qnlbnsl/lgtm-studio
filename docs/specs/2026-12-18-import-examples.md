# Sample repositories for testing imports

Proposed examples, 2026-12-18. These are designs for future repositories.
Start each case with the [import questionnaire](2026-12-18-import-questionnaire.md).

**Use one small, working Git repository per case.**
Each example is a product Studio can actually import.
The example's own Design mockups are a separate, optional deliverable.
Prefer an open-source project forked to the owner's GitHub account for each case.
Pin the upstream revision and record the source, license, target platform and repeatable setup steps.
Use a disposable base branch of the fork for deliberate failures.
Exercise automatic pushes to `lgtm-studio-import` against a disposable remote or an isolated test fork.
Run one import at a time per fork. Keep all pull requests within that fork.
Use synthetic sample data and a disposable database.
Avoid projects that require real customer accounts to demonstrate the first useful action.
Use a small purpose-built example only where a fork cannot reproduce a specific condition.
The task list in the table illustrates the behavior to exercise.
Adapt the scenario to the selected project's own domain.
Only the combined repository intentionally mixes products.

## Which example comes next?

The order is a suggestion for discussion.
Each row names a separate repository and a proposed check.
The automatic setup column describes what to attempt on a suitable machine.
Where a platform requires a host tool, run a separate case without it.

| Case | Sample project | Automatic setup to exercise | First visible proof | Deliberate failure |
| --- | --- | --- | --- | --- |
| 01 | Web application | Restore a pinned Node.js workspace and start its sample service. | Open a task and change its status. | The dependency lockfile is inconsistent. |
| 02 | Headless service | Restore Go modules and create a temporary database. | Read a seeded task through the service. | The database cannot start. |
| 03 | Command-line tool | Create an isolated Python environment and install the locked packages. | Use the guide in the existing Terminal to list two tasks from a sample file. | A package download is interrupted. |
| 04 | Library or software development kit | Follow the ordinary setup choices for the checkout. | The guide identifies the existing example and test suite without running them. | An application also exports a reusable package. |
| 05 | Static website | Detect a plain website that needs no package installation. | Open the task guide and follow its second page link. | A referenced asset is missing. |
| 06 | Native macOS application | Resolve Swift packages on a Mac with compatible developer tools. | Open the task window and a detail sheet. | The selected client cannot build the target. |
| 07 | Native Windows application | Restore .NET packages on a suitable Windows client. | Open a task window and apply a filter. | The required desktop development tools are absent. |
| 08 | Native Linux application | Restore Rust dependencies and check for native graphics libraries. | Open the task list on a graphical test session. | A required native library is missing. |
| 09 | Android application | Resolve Gradle dependencies and check the selected emulator. | Open a seeded task on the emulator. | There is no compatible virtual device. |
| 10 | iPhone and iPad application | Resolve Swift packages and select available simulators. | Verify a task detail on the phone and a split view on the tablet. | Only the phone simulator is available. |
| 11 | Cross-platform application | Reuse shared Flutter dependencies within each checkout. | Open the same sample task on each requested target. | Only one target has a capable client. |
| 12 | Desktop shell with a web interface | Restore Electron and renderer dependencies in a workspace. | A desktop command opens the correct task in the renderer. | The website runs but the desktop bridge fails. |
| 13 | Browser extension | Discover the manifest and restore authorized build packages. | On request, load the extension in a disposable profile and open the popup with sample tasks. | A required extension asset is missing. |
| 14 | Host application plugin | Discover the host and entry points without launching it. | Start a project from the guide without a host-specific Studio plugin. | The host version is unsupported. |
| 15 | Infrastructure project | Read local declarations without connecting to a provider. | Follow a service to its mounted storage and open the declaration. | A provider plugin is unavailable. |
| 16 | Data pipeline | Trace a sample input through a transformation to its destination. | Follow the path in Architecture with the same tabs as before. | A requested sample run encounters a missing input column. |
| 17 | Machine learning project | Discover model and dataset references on a client without model weights or specialized hardware. | Open the pipeline map and guide without a model download, hardware reservation or training run. | A separately requested inference check encounters a damaged local model fixture. |
| 18 | Embedded firmware | Discover the board and toolchain with no hardware attached. | Open the guide and hardware interface map without starting a simulator or flashing a device. | A missing board definition leaves the target unresolved while other discovery finishes. |
| 19 | Game | Discover the engine version, scenes and assets without an installed engine. | Inspect the gameplay map and confirm that only interface elements are selected for OpenPencil. | Report a missing scene asset without downloading or launching the engine. |
| 20 | Combined repository | Prepare the shared library and sample service once. Start independent product work in parallel. | The website and desktop application show the same sample task in separate previews. | The desktop preview fails while the website remains usable. |

## Check the shared workflow before starting an agent

Exercise the [entry decision](2026-12-18-import-workflow.md) on one disposable repository before varying the product type.
Count model calls, branch writes, open decisions and import projects from Studio's records.
Before the first choice, expect zero model calls, branch writes and new projects in every case.

| Variation | Expected result |
| --- | --- |
| No settings or only `.lgtm/tests.json` | Show exactly one invitation from Studio in repository chat. Preserve existing settings. Repeat without an eligible harness. |
| Valid saved setup with a partial source inventory | Restore the guide. Report incomplete source coverage separately. |
| Missing asset in a valid setup | Restore the other assets. Offer repair only for the affected results. |
| Setup exists but its Git object cannot be read | Show the interrupted check. Restore the saved setup when the read succeeds. Never show a fresh invitation. |
| Invalid or unsupported committed setup | Identify the file and preserve it. Do not replace it automatically. |
| Uncommitted replacement for a valid setup | Restore from the selected commit. Preserve the local file and show the notice about excluded changes. |
| A full setup arrives after a remembered skip | Restore the full setup without asking again. |
| The owner switches bases while the scan is running | Return the earlier scan last. Only the newly selected base can affect the decision. |
| Two windows answer the same invitation differently | Accept only the first recorded choice. Verify one branch and exactly one project for Start or zero for Skip. |
| The server stops after saving Start but before launching the lead | Recover the same assignment once. Verify that the owner sees neither a second invitation nor a duplicate project. |
| Another client adds the repository during an import | Open the active import with its real client and outstanding decision. Start no duplicate work. |
| A previously merged setup disappears from the same base | Show the earlier revision for review. Do not recreate deleted files. |

## Verify which agent starts

Use separate model choices for repository chat and high-complexity planning so a wrong selection is visible.
Check the actual session launches and model calls alongside the visible messages.

| Action | Expected result |
| --- | --- |
| Clone 20 repositories and open their chats twice | Each chat shows one setup result. Studio starts zero agents and makes zero model calls. |
| Skip setup work and choose who merges | Studio writes the basic setup and handles the merge choice without a model call. |
| Start an import from the invitation | The first session belongs to the import project's lead and runs in its worktree. The repository chat retains the original message and a link to the project. |
| The first high-complexity choice lacks coordination capability | The next eligible choice runs with project lead permissions and its configured effort. |
| No eligible high-complexity choice exists | Keep one project and show the reason. Restore access and resume once without launching the repository agent. |
| Send the first repository message while the import runs | One repository agent responds using the saved progress. The import continues in its own chat. |
| Finish an import without talking to the repository agent | Delivery and the saved guide require no repository agent session. The first later conversation receives the verified results. |

## Verify parallel discovery

1. Start a full import with enough capacity for all five assignments. Hold each assignment open until the others have started. Verify that they share one source revision and that only one Architecture analysis exists.
2. Release the product findings and architecture overview first. Verify that the lead can publish the checked guide and enable **New project** while other assignments are running.
3. Report the same missing package from two assignments. Expect one saved requirement. Verify that discovery neither prompted for installation nor ran an application or test.
4. Interrupt the design search before it reaches a known screen. Confirm that the lead reports incomplete coverage. Resume the search and verify that completed assignments do not restart.
5. Repeat with limited capacity. Check that independent assignments fill available slots and queued work starts when a slot opens.
6. Request only test integration on a later import. Confirm that Studio reuses valid findings and starts no unrelated design or architecture work.

## Verify the discovery model choices

1. Give Medium and High distinct eligible models. Check that the import project lead and Architecture agent use High while all four discovery workers start at Medium.
2. Introduce conflicting workspace instructions that the dependency worker cannot resolve. Check that only its assignment moves to High and retains its findings, revision and read-only permissions.
3. Disconnect the client during discovery. Verify that recovery preserves the assigned complexity and starts no duplicate worker.

## Verify environment preparation on first use

| Situation | Expected result |
| --- | --- |
| Clone 20 configured repositories | Open their guides and connect another client. Verify zero package downloads, installation prompts, container starts and agent surveys. |
| Request a preview and tests together under Ask first | For the same workspace and inputs, show one installation decision with the machine and storage estimate. Prepare once and resume both authorized actions. |
| Move a trusted project to an Automatic client | Start a preview. Reuse available tools and restore only the missing dependencies. Verify that an untrusted clone cannot grant itself the same permission. |
| Move that project to a Manual client | Report the missing dependencies without installing them. Check the owner's setup when requested and resume the preview. |
| Use a project with a Docker Compose definition | Start only the required disposable services and their dependencies. Preserve existing volumes and unrelated services. |
| Reclaim disk space | Remove an unused, reproducible environment while another remains active. Verify that the next request recreates the missing environment and leaves persistent data intact. |

## Verify automatic installation trust

1. Trust one repository and request setup for another repository under the same owner. Expect a prompt for the second repository.
2. Trust the verified owner. Prepare a third repository on another Automatic client of the same server. Expect no prompt. Repeat on a fresh Studio installation and expect a prompt.
3. Choose **Ask every time** for one repository under that owner. Start two concurrent requests for the same setup and expect one decision. Reuse the environment without a prompt, then request a fresh installation and expect a new decision.
4. Try an untrusted fork, a transfer to an untrusted owner and an unverifiable source. Confirm that each requires approval before installation.
5. Revoke trust and retry preparation. Verify that neither a saved configuration nor an earlier clone can restore the revoked grant.

## Verify isolation through the merge

Exercise basic setup, full import and a later targeted import on both a fresh clone and an existing checkout.
Record the original branch, commit, index and local file contents before starting.

| Variation | Expected result |
| --- | --- |
| Clean checkout | Studio creates a separate worktree at the selected commit before any import work. A restart reuses it. |
| Staged, unstaged and untracked changes | Put distinct markers in each, including an untracked setup file. Verify that none enters the guide, map, imported files or published history. The owner receives one notice and no extra question. |
| Worktree creation fails | Resume the same assignment after recovery. No import command ran in the original folder. |
| Local edits during remote delivery | Verify that the remote base includes the import. Compare the original branch, index and files with the owner's last edits. No automatic pull occurred. |
| Unpushed local commit | Confirm that the import never publishes that commit or its content. Recheck the candidate against the destination base. |
| Local-only base in use | Keep the verified branch while the base has local changes. After the owner clears them, merge once and verify that the base contains the import. |

## Select the first web fork after discussing it

Look for a first web example with two views, a shared task row, a service and two sample tasks with distinct titles.
Prefer a workspace manifest, a pinned package manager, a lockfile and a real dependency that the app imports.
The base version has no Studio metadata, credentials or previously installed packages.
The local service starts with disposable data.
Neither external accounts nor a production connection are necessary.

Maintain small, reproducible variations as commits on the same example repository.
Keep the expected outcomes in the external test harness so the importing agent cannot replace the answers.

| Variation | What the test must establish |
| --- | --- |
| Skip the wizard | Verify that only the basic configuration was committed and pushed to the import branch. Preserve existing settings. Check that no import project or install started. Confirm Studio asks who should merge in repository chat. |
| Restore or upgrade basic setup | Reconnect on the same server and restore a merged basic setup on another installation. Start a full import through the repository agent. Exercise both merged and unmerged basic configurations. Check for exactly one project. |
| Manual merge after skipping | Choose **I’ll merge it**. Ensure that Studio leaves the base unchanged, shows the comparison and recognizes a later manual merge. |
| Local repository | Create the same branch and basic commit without a remote. Show local merge choices without contacting GitHub. |
| Automatic delivery | Verify the remote import commit. Confirm that Studio merges once the selected work passes and branch rules allow it. Require no second merge prompt. |
| Early project start | Hold the mock data and design teams open. Start a new project with the saved guide. Check that its branch excludes unfinished assets and the import keeps running. |
| Concurrent product change | Merge a project that changes one imported screen. Recheck the affected screen before delivering the import. Preserve unrelated results and the product change. |
| First change after import | Add Reopen to the shared task row in OpenPencil. Preview the component with sample data before wiring it. Verify the selected task, retry and persistence in the integrated app. Reopen the same sample states after delivery. |
| Stale shared component | Change the shared row after preview. Check that both affected screens need fresh evidence. Keep unrelated checks valid and reject an older import result. |
| Mockup approval | Try an existing menu action and a new side panel. The default asks only about the panel. **Always** asks about both changes. **Automatic** proceeds after independent verification. A broken action goes back for repair in every mode. |
| Failed verification | Break an available preview. Confirm that it cannot be deferred as a missing machine or silently merged. |
| Interrupted push | Lose the acknowledgement after the remote accepts the commit. Resume without duplicate pushes, projects or merge questions. |
| Existing import branch | Seed unrelated changes on the remote branch. Confirm that Studio preserves them and reports the conflict. |
| Stale approval | Change the remote tip before accepting the merge. Confirm that the old decision cannot authorize the new commit. |
| Declined installation | Confirm that no tools, packages or services start automatically. Select live interface work and verify that Studio explains the new prerequisite once. |
| Shared tools | Open two projects pinned to different Node.js versions. Check both versions in terminals, agents and previews. Verify the owner's shell default stays unchanged. |
| Mixed repository | Restore a web workspace and a Python service with only a requirements file. Prove that two working copies can load conflicting package versions without changing the host. |
| Missing native client | Start on Linux. Deliver the verified work and save the native prerequisite. Connect a capable machine and request only the missing check. |
| Concurrent teams | Start two workers at once. Verify that downloads are reused and that changing one working copy's packages leaves the other intact. |
| Interface checklist | Verify that applicable options start checked and visible. Select only previews and confirm that no design question or mockup team appears. Select interactive mockups in another run and check that Studio explains the sample data dependency. |
| Complete coverage | Confirm the default and inspect the workload estimate. Reveal a previously missed dialog during review. Verify that the total grows and delivery waits for the dialog and its interactions. |
| Essential coverage | Select the main task journey. Verify that the required sign-in screen is included and unrelated account administration is listed outside coverage. |
| Custom coverage | Select a single screen with a shared component. Verify the component on that screen without importing every screen that uses it. Resume and expand coverage without repeating unchanged checks. |
| Responsive layouts | Use a site with a navigation layout between two nonstandard breakpoints. Verify that Studio captures it. Resize across both boundaries and preserve the current task. Repeat without detectable widths and check the three fallback sizes. |
| Light and dark themes | Exercise three layouts in both supported themes. Expect six visual checks for one screen state. Break only the dark phone preview and verify that a passing light capture cannot replace it. |
| Single theme | Import a light-only application while Studio uses dark mode. Verify that the preview stays light and no dark variant is generated. |
| Existing layout defect | Reproduce the same clipped menu on twelve screens in the source and preview. Verify one recommendation with all twelve links, no production edits and no blocked delivery. |
| Mixed defects | Clip the menu at an additional width in the preview alone. Confirm that the team must repair that difference while the original defect remains a recommendation. |
| Unavailable comparison | Prevent the source from loading. Verify that Studio preserves the missing evidence and cannot dismiss the preview failure as an existing defect. |
| Recommendation summary | Finish with findings of different severities. Verify one summary in repository chat, ordered by impact. Confirm that no agent wakes and no improvement project starts automatically. |
| Supplied design | Upload a Figma file before continuing. Verify that the upload leaves the checklist open. Continue with editable designs selected. Preserve the original and report drift against the application. |
| Design only in Figma | Start without the plugin or a local file. Supply an export when asked. Verify that Studio uses the selected design and never starts reconstruction. |
| Future Figma plugin | Link a file and check for a newer revision. Revoke access and restart Studio. Preserve the imported copy and offer an export or reconnection. |
| Design deferred | Choose to supply a design later. Verify that independent work continues and no drawing is generated. Skip interface import in a separate run and verify that no source question appears. |
| Owner requests reconstruction | Reconstruct an editable drawing from the running website. Reopen it and compare the same sample states. |
| Many similar differences | Show one decision for a shared design difference and route a separate broken interaction to the team. |
| Discover only | Document the suite commands. Verify unchanged runner settings and zero test runs. |
| Configure testing | Accept the default. Verify that Studio reads back every suite and its environment without installing dependencies or running tests. |
| Stale runner settings | Start with a missing suite and an outdated browser command. Confirm that one decision updates the effective definition and that no stale run starts. |
| Configure and run | Run a suite with a known failing test. Verify the baseline counts, run link and recommendation. Confirm that import continues without editing tests or product files. |
| Runner preparation failure | Stop setup before the first test. Confirm that Studio reports the diagnostic, records no product failure and retries only the affected suite after recovery. |
| No tests | Verify that Studio skips the testing question and offers a follow-up project after import. Repeat with an interrupted scan and verify that Studio reports uncertainty instead. |
| Clean machine | Start without the required runtime or package cache. Studio obtains supported tools, restores the declared packages and launches the app without manual shell commands. |
| Real interaction | Select the second task, change its state and reload. The first task remains unchanged. A page title alone cannot pass this check. |
| Live updates | Point the existing frontend at a sample WebSocket service. Confirm that a second task updates and reconnects without contacting production. Recommend reuse only after the trial succeeds. |
| Coupled component | Use a component whose endpoint cannot be switched. Block external connections. Verify that Studio explains the constraint and leaves product code unchanged. |
| Follow-up project | Repeat a recommendation after a lost response. Resume on another client and verify one finding. Start the project twice and verify that both attempts open the same project with its evidence. |
| Repository memory | Start a fresh chat from a clean clone on another installation. Verify that the guide identifies the active frontend and its limitations without replaying the survey. Change an entry point and verify that only affected facts need refreshing. |
| Independent screens | Choose separate screens despite a successful reuse trial. Test both shared and rebuilt components. Change one original component and verify that only the shared version follows it. |
| Existing checkout | Preserve an unrelated uncommitted change. Restore packages in an isolated working directory. |
| Repeat import | Reuse compatible tools and verified packages. Avoid duplicate projects, records, prompts and setup commits. |
| Changed dependency | Change one pinned dependency with its lockfile. Refresh the affected installation and prove the new version loads. |
| Broken lockfile | Detect the inconsistent inputs. Preserve the original files and identify the affected workspace. Resume after the corrected revision is supplied. |
| Offline or low space | Stop the affected operation with a specific reason. Restore capacity or connectivity and continue without repeating completed steps. |
| Private dependency | Use a disposable test registry. Request missing access once. Verify that no credential survives in logs, Git or exports. |
| Installation script | Use a harmless script that writes a marker inside the isolated setup. Verify that the marker appears only in the intended workspace. |
| Missing tool permission | Disable tool downloads. Explain the missing runtime and respect the setting. |
| Saved setup | Restore portable settings on a clean machine. Request the same action and verify that preparation follows the destination machine's preference. |

## Follow a sample request through a headless service

Use the [service walkthrough](2026-12-18-service-import.md) with a pinned fork and synthetic data.

| Variation | What the test must establish |
| --- | --- |
| Reference documentation | Open the selected operation in Browser. Return to the Playground with the draft intact. Repeat with only a local OpenAPI description. |
| Plugin visibility | Import a command-line tool without a service or schema. Confirm that it gains no Design tabs. Import a service with a database. Disable Database Explorer and verify that the Playground still works. Restore the plugin and confirm its saved settings survive. |
| Shared environment | Create a task through the Playground. Locate its row in Database Explorer and follow its foreign key to the correct project. Reset the fixture and verify the task disappears. |
| Dataset switching | Select Empty, Typical, Heavy and Edge cases in turn. Verify that the Playground and Explorer agree. Repeat with interactive mockups in the combined example. Keep the previous selection if preparation fails. |
| Saved dataset | Save an edited sample as a named dataset. Start a test with it, then switch and reset the interactive environment. Confirm the test retains its original data and the saved version can be reopened. |
| Portable fixtures | Generate Heavy from the same committed definition and seed on two clean clients. Compare record identifiers, counts and relationships. Check that neither checkout contains the generated database. |
| Imported sample data | Load equivalent synthetic records from comma-separated values, JavaScript Object Notation and a supported database dump. Compare rows and relationships. Confirm that the import branch contains no uploaded data by default. |
| Invalid sample data | Introduce a missing parent record. Report the affected relationship and keep the previously selected dataset usable. |
| Direct editing | Edit a sample task in Rows. Read it in Query, update it there and verify the new value through the Playground. Reset and verify the original fixtures. |
| Database isolation | Try a non-disposable test destination and a different project's database. Confirm both row edits and queries are refused before execution. Switch machines with a query pending and verify that it stays unsent. |
| Diagram accuracy | Compare required, nullable and unique foreign keys with the diagram. Include a similarly named column without a constraint. Verify that it never appears as a confirmed relationship. |
| Database unavailable | Fail startup deliberately. Keep the saved schema and request examples available. Recover without repeating discovery or sending a write twice. |

## Check the shared desktop import on macOS, Windows and Linux

Use the same workflow with the three native examples.
First verify that discovery completes without a build or launch.
Then request the native preview on a compatible client and repeat under memory pressure.

| Variation | What the test must establish |
| --- | --- |
| Desktop app | Import without opening a simulator. Reuse a matching build and display the selected window. Check that unrelated windows stay private. |
| Unity game | Share the running game. Close its window and verify the stream ends without switching to the editor or desktop. |
| Take control | Verify that viewing sends no input. Take control, hold a movement key, turn with the mouse and jump. Confirm the game responds to all three actions together. Release control and verify the stream continues. |
| Focus and connection loss | Hold a movement key and a mouse button, then switch to chat or interrupt the connection. Verify both inputs release on the client. Confirm that the next window receives no game input and that reconnecting restores viewing only. |
| Scaled preview | Resize the preview and click a known game menu item. Verify the correct item activates and clicks in the margins do nothing. |
| Memory pressure | Request previews from two projects on one constrained client. Confirm that no competing heavy job starts and that unrelated discovery continues. |
| No compatible client | Verify that a saved design or browser reconstruction leaves native launch unverified. Do not install developer tools or simulator runtimes automatically. |
| Disconnected viewer | Stop capture and free the stream resources. Leave an independently started application running. |

## Check mobile import without physical devices

Run discovery for Android and iOS with no virtual device installed.
Verify that import finishes without downloading a runtime or asking for a phone.
Request a native preview with a compatible emulator or simulator already running and verify that Studio reuses it.
Repeat with a physical phone connected and no virtual device available.
Confirm that Studio leaves the phone untouched and allows deferral.

## Add a second target after a cross-platform import

Import a Flutter project on Linux and request an Android preview.
Verify the shared code appears once in the architecture map.
Later request an iOS preview on a compatible Mac.
Confirm that the Mac prepares its local dependencies and reuses the saved design and sample data.
Check that the Android result remains intact and that the iOS launch has its own evidence.
Repeat after an iOS-only change and verify that Studio leaves the shared import untouched.

## Import Studio as a desktop shell with a web interface

Use a disposable checkout and profile for LGTM Studio.
Choose an existing desktop action and trace it from the web interface to the host on the architecture map.
Show the sample response in a browser preview and verify that the simulated action is labeled.
Request the native preview and check the same action against the desktop host.
Interrupt the host connection while the web interface still works.
Verify that the browser result stays available and the native check reports the broken connection.
Restore the connection and retry only the affected check.

## Import a browser extension with and without a live preview

First finish discovery with preview skipped and confirm that Studio never loads the extension.
Then request a preview and confirm that the popup reads the expected sample tasks.
Remove a required asset and check that Studio reports the failed preview without losing the manifest inventory.
Verify that the owner's normal browser profile is unchanged in all three runs.

## Import a plugin without its host

Import the repository without the host application or a matching Studio plugin.
Check that the guide identifies the host and entry point and that a new project can start.
Enable the matching Studio plugin and request a preview with an unsupported host version.
Verify that only the preview is deferred.
Supply a compatible isolated host and run the sample command without repeating discovery.

## Show infrastructure only where it exists

Import an application whose guide mentions Terraform but contains no infrastructure definitions.
Confirm the Infrastructure tab is absent.
Add a Compose file with a service, a database, a startup dependency and a named volume.
Verify the generic icons, labeled connections and source links with provider plugins disabled.
Check that the startup dependency creates no invented traffic flow.
Run without cloud access and confirm that no service starts or deployment command runs.
Remove the file and confirm that the tab disappears after a successful refresh.

## Continue the iPhone example from Linux on a Mac

Run the [iPhone scenario](2026-12-18-existing-project-imports.md) with a supplied design and a requested build and simulator launch.
Check the summary against the actual saved results.
Require one explanation of the missing Mac and no repeated agent retries.

| Variation | What the test must establish |
| --- | --- |
| Connect a Mac | Follow the link to Machines during the import. Select the Mac and verify its tools and revision. Run only the selected checks. |
| Finish on Linux | Verify that the guide allows project work. Confirm that the import merges with native checks still identified as unverified. |
| Years later on a Mac | Advance the base revision and clone it on a fresh Mac. Show one optional setup action. Request tests alone. Use current sources and leave previews deferred. |
| Repeated events | Repeat clone, startup, client registration and reconnect events. Count zero model calls, agent launches and unsolicited chat questions during discovery. Do not repeat a dismissed offer. |
| Missing tools | Match the operating system on a Mac without Xcode. Show the prerequisite and never claim the simulator can run. |
| Continue on another installation | Start from a clean clone of the pushed import branch. Recover the verified portable results and remaining targets. Verify that local permissions did not travel. |
| Mac lacks the simulator | Finish the build if possible. Keep the launch check open and identify the missing runtime. Do not request another Mac when this one can be prepared. |
| Mac disconnects | Stop only the affected checks. Reconnect twice and verify there is one resumed assignment. |
| Source changes during transfer | Recheck changed inputs before accepting earlier evidence. Preserve independent results. |
| Owner skips interface and native work | Finish the remaining selected parts without asking for a Mac. Enable interface import later without repeating architecture work. |

## Check the two static website paths

Open a plain site in the existing web preview and follow a link to its second page.
Expect no installation prompt or unrelated service tools.
Remove one image and verify the preview identifies the broken reference without starting a backend.
Repeat with a generated site and verify that the preview serves the declared output after the authorized build.

## Check that library detection leaves the scope alone

Import a library and an application with similar package metadata.
Confirm that the guide preserves the application's entry point and the library's documented example.
With no verification requested, both imports must finish without a consumer project, test run or extra approval.
Request one existing suite separately and verify that Studio runs only the selected suite.

## Check the product selection

1. Import one application with a shared library, an example and two build targets. Expect no product question.
2. Add a second active application and a retired dashboard. Confirm that one checklist selects the two active products and explains why the dashboard is unchecked.
3. Remove the retirement notice and supply conflicting deployment evidence. Verify that the dashboard is marked uncertain and that its folder name alone cannot exclude it as retired.
4. Select the dashboard and deselect the second application. Reconnect and verify that the choice persists. Prepare the shared library once and start no team for the excluded application.

## Import several products in parallel

1. Select the website and desktop application. Leave the mobile application out of this run.
2. On a machine with enough resources, verify that the two product teams overlap in time under one import lead. Check that only one team edits the shared design file.
3. Block the desktop preview. Confirm that the web team can finish and that the import still shows the desktop failure.
4. Repair the desktop preview. Verify that the web team does not repeat its work. Open both previews from the integrated branch and compare the sample task against the shared data.
5. Import the mobile application later without a compatible simulator. Verify that its own design and mockups can reuse the sample service. Defer only the requested simulator check.
6. Connect a compatible client and request that check. Confirm that Studio restores the correct product and leaves the other previews intact.

## Verify the completion report

1. Close repository chat before delivery. Replay the delivery event and reconnect from a second client on the same server. Expect one message for the run and no repository agent launch.
2. Compare the counts with the saved evidence. Check that multiple themes share one screen count and configured suites have no implied test results.
3. Hold a push open and verify that Studio shows pending delivery. Complete the merge with two deferred checks. Open the report and verify the reasons and next actions.
4. Finish the two checks through a targeted import. Verify that the new message describes only that work and the earlier report retains its original scope.
5. Overlap two teams and omit usage measurements from one client. Verify elapsed time against the run timestamps and check that the usage total is marked partial.
6. Open **View report** and verify that no new project starts. Choose **Start project** and confirm that Studio opens the normal project creation flow.

## Run every example through the same checks

These checks exercise Studio in a disposable test installation.
They never add tasks to the owner's import project.

1. Create a disposable Studio profile, a fresh Git checkout and an empty installation cache.
2. Record the expected tools, versions, package inputs, working directories, allowed file changes and owner questions outside the checkout.
3. Import through Studio's normal entry point. Request the example's first useful action. Allow installation when needed under the selected machine's preference. Do not prepare dependencies manually for automatic setup cases.
4. Compare the detected product, requested permissions and actual installations with the expected inputs. Check dependency loading only when the example includes execution.
5. Perform the case's first useful action. Verify the observed state independently of the import agent's report.
6. Introduce the deliberate failure. Check that Studio identifies the affected step and leaves independent work available. Restore the missing prerequisite and verify resumption.
7. Import again from the same revision, then from a fresh clone with the saved settings. Compare file changes, repeated downloads, owner prompts, elapsed time and disk use.
8. Remove only the example's temporary processes, services, browser profiles, checkouts and caches. Preserve a small report of the checks and outcomes.

Measure the number of owner interruptions separately from the number of agent turns.
After the wizard choices, the target is zero routine interruptions.
A target that cannot run on the available machine is unverified.
An expected failure passes the recovery test only when the cause and next action are correct.

## Which machines to use

Use an isolated test installation for each run.
Never reset the active Studio workspace to test an example.
Leave at least one processor core available and enforce a temporary storage budget.

- **Single node local.** Start with a fresh Personal installation. Verify restart on the same machine.
- **Multi node local.** Put a platform-specific example on the appropriate client. Disconnect it and verify that Studio identifies the affected work.
- **Single node remote.** Close the viewing window while the remote server and execution client stay available. Check that the work continues.
- **Multi node remote.** Assign different targets to compatible clients. Verify that one unavailable target cannot block the others.

Start with one compatible machine per example.
Repeat the shared recovery cases across [deployment modes](../modes.md) before expanding the test matrix.

## Regression cases from the 2026-12-18 design review

Run these cases in Personal and Connect.

| Case | Expected result |
| --- | --- |
| Switch the remote after accepting the invitation. | Keep the work local until the owner confirms the new destination. |
| Advance the base between review and merge. | Reject the stale merge and recheck affected inputs. |
| Lose the reply after a squash merge and delete the branch. | Confirm the recorded merge once. Preserve a new branch with the same name. |
| Open two phone products on Linux and decline one preview. | Offer only the deferred preview when cloning on a compatible Mac. |
| Restore an intact bundle on another server and then change its bytes without renaming it. | Distinguish restored assets from verified behavior. Flag the changed bundle without using a model. |
| A test service tries to flash a device while a unit suite runs. | Defer the restricted service. Finish the ordinary suite. Cancel the import and confirm that the base settings never changed. |
| Discover no cases, skip all cases or time out after one of 30. | Show two unexecuted suites and one partial result. Preserve the diagnostic and stop repeated retries. |
| A menu is clipped in both the original and the saved preview. | A reviewer reproduces the defect in isolated fixtures. Record the product defect without spending a repair round. |
| Restart between a verdict and its notification. | The responsible lead resumes exactly once with the recorded owner decision. |
| Replace a lead while a browser repeats the same failure. | Preserve the original deadline and stop the loop even if the browser remains busy. |
