# The guided first run: welcome, agents and repositories

This design replaces the website's first run with the "Guided" version of the onboarding mock.
The owner chose the Guided layout on 2026-12-07.
The mock lives in the LGTM Studio Premium repository under `design/builds/onboarding-variants.src.html`.
The owner approved its welcome, its agent step and its repository step over several rounds on 2026-12-07.

## What the owner decided on 2026-12-07

- **The layout is Guided.** One step fills the window, with a step list beside it on a wide screen.
- **The welcome shows three cards.** They are Personal, "Pro, Team or Enterprise", and Studio server.
- **Pro, Team and Enterprise are not built yet.** Their card stays on the welcome, but its button is disabled and marked "Coming soon".
- **Personal has no separate link to a server.** The Studio server card is that path.
- **The login stays on the website for now.** One computer needs no password, but the website cannot read the local secret by itself. The password goes away when the Electron desktop app exists and can hand the secret to the page.
- **The default folder for repositories is `~/projects`.** The owner calls this name a placeholder.
- **GitHub sign-in uses GitHub's device flow with one shared LGTM Studio GitHub App.** The owner registered the App on 2026-12-07. Its client identifier is `Iv23lifTdzOZ7AC781Q5`. A client identifier is public, and the device flow needs no client secret and no private key.

## The screens

### Welcome

The welcome asks one question: where does Studio run?

| Card | Button | What happens |
|---|---|---|
| Personal, free | Start (primary) | The website connects to the server that served it, signs in, and opens the agent step. |
| Pro, Team or Enterprise | Coming soon (disabled) | Nothing yet. The card names the plans so people know they exist. |
| Studio server | Connect | The existing connection screen asks for the server address, then the login. The agent step follows. |

The welcome shows only while setup is not done, as the current first run does.
`ServiceSettings.first_run_done` stays the flag.

### Agents

This step reuses the current harness step.
It lists every agent of the Agent Client Protocol (ACP) registry and a custom command, not a fixed short list.
Sign-in for each agent follows the agent's own sign-in methods.
"Skip for now" stays.
The agents found on the machine come first, then the rest of the registry, then a custom ACP agent.
The registry list is the one that "Add harness" offers, in `src/frontend/src/screens/harness-catalog.tsx`.

The step is drawn the same way on the sample and on a server, in `src/frontend/src/screens/agents-step.tsx`.
On a server, each harness found on a machine shows its version from the machine's scan, its adapter from the harness description, and "Ready" or "Needs sign-in".
A harness is ready when a sign-in of the server works on a machine, or when a machine described it as signed in.
The server runs only Claude Code, Codex, Antigravity CLI and Cursor today.
Its other registry agents and the custom ACP agent show "Coming soon" with a disabled "Add", and a lead harness that no machine has opens the server's installation.

The server marks the computer that hosts it, from the token of the server's own command `lgtm-server join-token --hosts-server`.
That computer still waits for approval, like every machine that joins.
On the Personal path, the step approves it through the owner's session, with the name and roles that the approval card offers, so the card does not replace the agents.
The step does so only when exactly one waiting machine is marked and no approved machine hosts the server.
Any other machine that waits keeps its approval card, above the agents.

A clone does not need a signed-in agent, as the owner decided on 2026-12-07.
Without one, the clone goes ahead, and the repository's agent starts when the person chooses one on the repository page.

### Repositories

The step has three tabs.
Every tab adds to one list, and "Add repositories" adds them all at once.

**Folders.**
Studio scans only folders the person names.
It scans its own folder (`~/projects`) automatically.
"Add folder", with a folder-plus icon, scans another folder the person picks.
The tab shows a checklist of the Git repositories found, with each one's path, branch and state, and "Select all" or "Select none" for each folder.
A scanned folder selects nothing, so the person chooses each repository. The owner decided this on 2026-12-07, after a folder of 149 repositories selected all of them.
Each folder counts its picks, as "2 of 12 selected".
A folder of more than 8 repositories shows a filter by name or path, and "Select all" takes only the repositories that the filter shows.
The primary action names how many repositories it adds, as "Add 3 repositories", and is disabled while no tab has a pick.
A picked folder with no repositories shows a short error, not an empty list.

**GitHub.**
1. "Sign in to GitHub" starts the device flow. The screen shows the code and a button that copies it and opens GitHub's device page.
2. The screen waits while the person approves on GitHub.
3. "Install on GitHub" opens the App's installation page, where the person picks repositories.
4. The tab lists the repositories the App can reach, with account switching and search.
5. Repositories already on this machine are disabled with an "In ~/projects" tag.
6. Ticked repositories are cloned into the Studio folder.

"Use the GitHub CLI's sign-in" stays as a second choice for people who already use `gh`.

**Git link.**
The person pastes an HTTPS or SSH link.
A folder tree shows where the clone goes, in the way GitHub Desktop and GitKraken show a local path.
The Studio folder is selected by default.
The new folder's name follows the link and can be edited, like `git clone <link> ./other-name`.
An empty name, a name with a slash, or a folder that already exists shows a red line and disables Clone.
A destination outside the Studio folder shows a hint.

### Done

The last screen lists every repository that was added or cloned.
Its primary button starts the first project, which is the current "First project" step.
Its secondary button opens Home.

## Repository instructions after import, decided on 2026-12-08

On the first run after a repository is imported, its repository agent walks the owner through its instructions file in the conversation.
The agent says that the file exists and summarises what it says.
It asks the owner to let agents use it, with the choices "Approve", "Refuse" and "Open file".
The conversation presents permission to use the repository's instructions, rather than an edit waiting for review.
If no agent is signed in yet, this conversation starts when the owner chooses a harness and the repository agent starts.
A repository without an instructions file has no file approval request.

Studio selects `AGENTS.md` first, then `CLAUDE.md` if `AGENTS.md` is absent.
Every harness receives the same approved text.
The one-level `@` import rule and exact-text approval remain as defined in [rules 30 to 34e of the guardrail design](2026-12-02-guardrail-files-design.md#the-repository-file).
The repository agent starts without the unapproved instructions.
The summary explains the file as material awaiting approval.
It does not grant the file authority over the agent.
Opening the file grants no approval either.
"Approve" records approval of the exact expanded text for that repository.
"Refuse" keeps that text out of agent instructions and records the refusal.
A changed text needs its own approval.
A running agent receives newly approved instructions only at its next start or resume.

The bell and Needs attention retain the same request as a fallback.
Its label is "Let agents use this repository's instructions file?".
The conversation and the fallback resolve the same decision.
They do not create separate approvals.
The fallback retains the file's text and the difference from the last approved text.
Issue 2124 records the conversation and wording changes.
Issue 2125 records the shared file selection.

This behavior is the same in all four [deployment modes](../modes.md).
The file comes from the working folder on the client that runs the repository agent.

The implementation checks must cover the conversation after import, opening without approval, refusal, and approval through either surface.
They must also cover an import without a signed-in harness and a changed file requiring a new approval.

## What changes in each part

### Contracts

- **ConnectionService gains a device sign-in.**
  `StartGitHubSignIn` returns a sign-in identifier, the user code, GitHub's verification address, the expiry, the polling interval and the App's installation address.
  `GetGitHubSignIn` returns its state: waiting, signed in (with the GitHub login), expired, denied or failed. The website asks again after each interval.
  `GithubMode` gains a value for this sign-in.
- **ProjectService gains folder scanning and browsing.**
  `ScanFolders` takes a machine and folders and returns the Git repositories found, with path, name, branch, whether the work tree is clean, and whether Studio already has it.
  `ListFolders` takes a machine and a folder and returns its child folders, marking which are repositories. The Git link tree uses it.
- **`SetUpRepositoryRequest` gains a folder name and a parent folder.** Both are optional. Without them the clone keeps today's behaviour.
- **The link to the client gains `ScanFolder` and `ListChildren`.** `CloneRepository` gains the parent folder.
- **Git operations that reach GitHub use a short-lived token** when the person's GitHub sign-in covers the repository. No command carries the token. The client asks the existing call `GetPushToken` for each operation, and a clone asks it too.
- **The link gains `MakeSigningKey`.** The client answers with the public key, and the server registers it on GitHub.

### Server

- A device-flow client asks GitHub for a code, then polls GitHub at the given interval and slows down when GitHub says so.
- The GitHub address is configurable, so tests use a fake GitHub.
- The client identifier is built in. A server setting can replace it for a self-hosted install that wants its own App.
- The user's access token and refresh token go into OpenBao, like every other GitHub secret today.
- No token reaches a log or a reply.
- Tokens renew before they expire. A device-flow token renews without a client secret.
- Repository listing uses the user's token: `/user/installations`, then each installation's repositories. This code exists for the per-install App and is reused.
- The per-install App, made from a manifest, stays in Settings for anyone who wants a bot identity.

### Client

- `ScanFolder` walks a named folder to a depth of three.
  It stops at each `.git` and skips hidden folders and dependency folders such as `node_modules`.
  It leaves out a linked Git worktree, whose `.git` file names a folder in the `worktrees` folder of another repository's Git folder, and it counts the worktrees that it left out.
  A separated Git folder and a submodule also have a `.git` file, and they stay repositories.
  It returns at most 500 repositories and stops after a time limit.
- `ListChildren` lists one folder's child folders.
- A clone may go into a parent folder other than the Studio folder.
  The parent must exist, be a folder the client user can write to, and not already hold the name.
- The default for `repositories_folder` becomes `~/projects` for new installs. An existing setting is kept.
- A Git command with a token runs with a one-command credential helper that reads the token from standard input.
- The client makes and keeps the machine's SSH signing key, and sets signing and the author in each Studio repository.

### Website

- New hash routes cover the welcome and the three setup steps. They replace the steps "Harnesses", "Repository" and "First project" in `screens/auth.tsx`.
- Texts go into `texts/en.json`, styles into `css/auth.css` and tokens from `css/tokens.css`.
- New Lucide icons are folder-plus, folder-open, folder-git-2 and pencil.
- The sample server (`src/mock-server`) answers the new calls, so "Use sample data" walks the whole flow.

### Design contract

- "The first run" in `design/DESIGN.md` is rewritten for these screens.
- "Layout and density" gains a `Platforms:` line. It names the desktop website at a desk, the Electron desktop app later, and the phone website for review.

## Contract details

These names are the proposal that the contract change starts from.
The implementer may adjust them to the contract's conventions and records each change here.

The contract change landed on 2026-12-07.
The names below are the ones in the contract, and the list "Changes from the proposal" records what differs from the first proposal.

### The website contract, `lgtm.v1`

- `ConnectionService.StartGitHubSignIn` takes no fields.
  It answers `sign_in_id`, `user_code`, `verification_uri`, `expires_at`, `interval_seconds` and `install_link`.
- `ConnectionService.GetGitHubSignIn` takes `sign_in_id`.
  It answers `state` (waiting, signed in, expired, denied or failed) and, once signed in, `login`.
  The website asks again after each interval. The server polls GitHub; the website never talks to GitHub.
- `ConnectionService.CancelGitHubSignIn` takes `sign_in_id`.
- `GithubMode` gains `GITHUB_MODE_SIGN_IN`.
  `ListGitHubAccounts` and `SearchGitHubRepositories` answer for this mode with the person's installations.
- `ProjectService.ScanFolders` takes `client_id` and `folders`.
  It answers one result per folder: the folder as the machine resolved it, a fixed refusal or the repositories found, and `cut` when the cap stopped the scan.
  Each repository has `path`, `name`, `branch`, `clean` and, when Studio already has it, `repository_id`.
- `ProjectService.ListFolders` takes `client_id` and `path`.
  It answers the resolved path, a fixed refusal or the child folders, each with `name` and `is_repository`.
- `SetUpRepositoryRequest` gains `optional string name` and `optional string parent_folder`.
- `SetUpRepositoryRequest.harness` became `optional string harness`, as the owner decided on 2026-12-07. A request without a harness clones the repository and starts no agent, and it carries no model, effort or permission level either. The repository's agent starts later with `CreateProject` of the kind repository, when the person chooses an agent.

### The link, `lgtm.link.v1`

The link stays at revision 4 and is amended in place with the same base, as the contract's README describes for earlier amendments.

- `ScanFolder` and `ListChildren` follow the pattern of `LookAtFolder`.
- `CloneRepository` gains `parent_folder`.
- `GetPushTokenRequest` gains `clone_operation_id`, so that a clone asks `GetPushToken` for its token as fetches and pushes already do. No command carries a token.
- `MakeSigningKey` asks the client for the machine's SSH signing key. The client makes the key once and answers with its public half.
- `GitIdentity` holds the author's name, email and whether to sign. The commands that start an agent carry it.

### Changes from the proposal

- **The state of a sign-in is the enum `GithubSignInState`.** Its values are waiting, signed in, expired, denied and failed. The enum is spelled `Github`, like `GithubMode`, because the lint rule derives the prefix `GITHUB_` from the name.
- **A folder refusal on the website is the enum `FolderScanRefusal`.** Its values are not a folder, not readable and path not usable. `ScannedFolder.refusal` and `ListFoldersResponse.refusal` use it, and the website chooses the sentence.
- **`ScanFolders` takes from 1 through 16 folders.** Its result per folder is `ScannedFolder`, with `path`, `resolved_path`, `refusal`, `repositories` and `cut`.
- **`ScannedFolder` and `FolderScanned` also carry `worktrees_left_out`.** The owner found on 2026-12-07 that a scan of a folder of projects reported each linked worktree as a repository. The scan leaves worktrees out, and the Folders tab says how many it left out.
- **Each `ScannedRepository` also carries `remote`,** the credential-free origin, so that the GitHub tab can mark a repository that is already on the machine.
- **`ListFoldersResponse` also carries `cut`.** The list holds at most 1,000 child folders, sorted by name, and includes hidden folders so that a taken name is visible.
- **`ScanFolders` and `ListFolders` need no request key,** because they are read-only. The server waits for the machine under the clocks of `InspectFolder`.
- **A clone into a chosen parent can fail in two new ways.** `CloneRefusal` in the link gained `CLONE_REFUSAL_PARENT_MISSING` and `CLONE_REFUSAL_PARENT_NOT_WRITABLE`, and `CloneFailureReason` on the website gained `CLONE_FAILURE_REASON_PARENT_MISSING` and `CLONE_FAILURE_REASON_PARENT_NOT_WRITABLE`.
- **`ScanFolder` and `ListChildren` are commands, like `LookAtFolder`.** Their reports are `FolderScanned` and `ChildrenListed`, which come in pages so that each event fits the link's budget of 49,152 bytes. `Command` carries the commands as fields 63 and 64, and `Event` carries the reports as fields 62 and 63. A scan reaches a depth of three, reports at most 500 repositories and stops after 10 seconds.
- **`MakeSigningKey` is a command with no fields.** Its report is `SigningKeyMade`, which holds the public key in the OpenSSH form or a `SigningKeyRefusal`. `Command` carries it as field 65, and `Event` carries the report as field 64. The key is an Ed25519 key.
- **There is no `GitCredential` message.** The coordinator decided on 2026-12-07 that tokens never travel in commands, because the server stores commands and sends them again for up to 23 hours. The client asks `GetPushToken` for each Git operation that reaches GitHub instead: `MergeBranch`, `PushBranch`, `PushCheckout`, `GitRemote` and `RunAction` already do, and `CloneRepository` now does through the new field `GetPushTokenRequest.clone_operation_id`. The server answers with a fresh token from the person's GitHub sign-in when it covers the repository, or with `machine_credentials` set otherwise. `LookAtFolder` keeps its short lookup of the default branch with the machine's own keys.
- **`GitIdentity` already existed,** with `name` and `email`, and `StartAgent` already carried it as `git_identity`. It gained `sign`.

## Tests

- **Go, server:** the device flow against a fake GitHub covers approval, waiting, slowing down, expiry, denial and renewal, and checks that no token appears in logs.
- **Go, client:** scanning temporary folders covers nesting, the depth limit, skipped folders and the result cap. Cloning covers a chosen parent and a name that already exists.
- **Browser, sample server, desktop and phone sizes:**
  - Walk the welcome to the done screen.
  - Check that the "Coming soon" button is disabled.
  - Run the folder scan and its selection.
  - Run the GitHub sign-in and install with a fake GitHub.
  - In the Git link tab, rename the folder, try a name that clashes, and choose a destination outside the Studio folder.
- **The real server:** one run of the browser walk against the Go server, with a fake GitHub.

## Order of work

1. Contracts.
2. Server and client, in parallel.
3. The sample server.
4. The website.
5. Browser tests and the design contract.

Each part reaches `dev` through a pull request from the `onboarding-guided` branch.

## Git credentials and signing, decided on 2026-12-07

The owner decided that when the person's GitHub sign-in reaches a repository, Studio uses it for that repository's Git work.
The owner also decided that Studio's commits are signed.

- **Git credentials.** For a GitHub repository, the client asks the server for a short-lived token with the call `GetPushToken` before each Git operation that needs GitHub: clone, fetch and push. Tokens never travel in commands.
  The client gives the token to Git through a credential helper that reads standard input, for that one command only.
  The token is never written to disk, to the repository's settings, to the remote's address or to a log.
  `GetPushToken` already hands a client a token for a connected App or a personal access token, and a GitHub sign-in uses the same call.
  A repository with no GitHub sign-in keeps using the machine's own Git keys.
- **Signing.** Each machine gets its own SSH signing key, made by the client and kept in the client's state folder.
  The server registers the public key on the person's GitHub account with `POST /user/ssh_signing_keys`.
  The client signs through the environment of the agent's processes, not through the repository's own settings, so a folder the person added keeps its configuration.
  The environment sets `gpg.format ssh`, `user.signingkey` and `commit.gpgsign true` with `GIT_CONFIG_COUNT`, and the author with `GIT_AUTHOR_NAME`, `GIT_AUTHOR_EMAIL`, `GIT_COMMITTER_NAME` and `GIT_COMMITTER_EMAIL`.
  The commit author is the person's GitHub name and GitHub's no-reply address, by a decision of 2026-12-29.
  GitHub then shows Studio's commits as verified.
- **App permissions this needs.** Besides contents, pull requests, workflows and metadata, the App needs two account permissions: "SSH signing keys" (read and write) and "Email addresses" (read).
- **App permissions for checks and issues.** The owner decided on 2026-12-08 that the App also asks for "Checks" (read), "Commit statuses" (read), "Actions" (read and write) and "Issues" (read and write). Agents watch a pull request's checks, read the logs of its workflows, re-run its jobs, and work from issues. An App made before this change keeps its old permissions until its owner adds these in the App's settings on GitHub, and each installation then accepts them once.
- **App permissions for repository settings.** The owner decided on 2026-12-08 that the App also asks for "Secrets", "Variables" and "Environments" (read and write), "Repository creation" (write), and "Administration", "Deployments", "Dependabot alerts", "Code scanning alerts" and "Secret scanning alerts" (read). GitHub never returns a secret's value, so an agent sees only the names of secrets. A secret's value comes from the owner or from the server's vault, and never passes through an agent. Overwriting or deleting a secret that exists waits for the owner. The general chat confirms a new repository's name and visibility before it creates it. Administration stays read-only, because its write level deletes repositories and changes branch protection.

## The App on GitHub

The App's slug is `lgtm-studio`, so its installation address is `https://github.com/apps/lgtm-studio/installations/new`.
On 2026-12-07 GitHub's public lookup of the slug answered "not found", which means the App is still private.
It must be made public before any other account can install it.

## Clones outside the Studio folder, decided on 2026-12-07

The Studio folder is the single default place for clones, so nobody has to choose.
A person who wants another place picks it, and the clone goes there.
The client checks that the parent folder exists, can be written to, and does not already hold the name.

## Browsing folders on a client, decided on 2026-12-08

A folder picker browses the filesystem of the machine that runs the selected client.
Personal uses its one computer without a machine choice.
A server installation offers the machines that the person may use, including their own computer.
A chosen machine stays selected when it disconnects, so the picker can explain the disconnect.
An offline machine is visible but cannot be chosen for a new browse.

The Folders tab's “Add folder” opens the picker at the machine's workspace or home folder.
The picker uses `ProjectService.ListFolders` to list only the folder that the person opened.
Its breadcrumbs and “Up” action navigate on that machine.
Each child folder can be opened, and Git repositories have a visible marker from `ChildFolder.is_repository`.
Hidden folders are off by default and have a toggle.
A cut list explains the limit of 1,000 child folders and keeps the typed-path shortcut available.
A typed path navigates after “Go” or Enter.
“Add this folder” chooses the opened folder after its listing succeeds.
An edited path disables that action until the path has been opened successfully.
An unreadable folder, an unusable path, and a disconnected machine have plain explanations.
A missing path says that nothing exists there.
A file still says that it is not a folder.

The Folders tab scans the chosen folder only after “Add this folder”.
The scan selects no repositories, so the person still chooses each repository to add.
The clone destination and the add-repository dialogs reuse the same picker.
The Git link tab retains the editable clone name and its existing name-collision check.
Its separate destination tree is replaced by the shared picker.
On a phone, the picker becomes a full-screen sheet with the shared dialog's focus handling.

The missing-path distinction adds `FOLDER_REFUSAL_NOT_FOUND` to the client link and `FOLDER_SCAN_REFUSAL_NOT_FOUND` to the website contract.
Both additions use new enum numbers and preserve the existing values.
The link stays at revision 4 under the existing amendment convention.
Issue 2112 records the implementation and its tests.

## Deployment modes, added on 2026-12-08

The owner defined [four deployment modes](../modes.md) on 2026-12-08.
These notes apply that distinction to the first run without replacing the earlier decisions.

| Mode | First-run behavior |
|---|---|
| Single node local mode (SNLM) | Personal promises the server and its only client on the person's computer. Agents, scans and clones refer to that computer. There is no machine choice. The desktop app's local startup remains future work under “What comes later” in [its README](../../src/client/electron/README.md). |
| Multi node local mode (MNLM) | Studio server connects to a server on the local network. Agents and repository operations identify the chosen client machine. A join token must name an address that the joining machine can reach. |
| Single node remote mode (SNRM) | Studio server connects to the hosted server. Agents, scans and clone destinations belong to the person's one client machine. The hosted server's folders are not the person's folders. |
| Multi node remote mode (MNRM) | Studio server connects to the hosted server. Machine selection identifies where harnesses run and where scans and clones take place. A path on one client is not a path on every client. |

The owner's first-run test used MNLM while Personal promised SNLM.
Choosing Personal currently continues against the server behind the website rather than creating a local deployment.
That choice cannot establish that a reported machine, login or folder belongs to the computer displaying the page.
The machine that hosts a server and the computer displaying its website may differ.
The existing host-approval rule therefore does not prove the Personal promise.
The folder picker follows the selected client, as issue 2112 requires.
