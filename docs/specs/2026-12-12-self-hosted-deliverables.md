# How the self-hosted work fits together

On 2026-12-12, the owner asked for independent leads to reconcile the work before release.
This is a planning document.
The checks below describe evidence to collect, not results.
The [deployment modes](../modes.md) describe where people run the software.
The [desktop and server design](2026-12-12-desktop-and-server.md) proposes how the parts support those modes.

## What the owner should be able to do

Install Studio on a laptop, open a repository and start a chat without setting up infrastructure.
Turn that chat into a project without losing its reasoning or picking up someone else's edits.
Send work and tests to different machines when they are available.
Recover a conversation after a machine disconnects.
Move to a dedicated server when the laptop should be free to go offline.

## Where the leads need to agree

Each row gives one proposed owner, the result they owe and the person who can verify it from another part of Studio.
The rows describe responsibilities.
They do not launch work or prescribe how many people must work at once.

| Lead | Result | Check with the other leads |
| --- | --- | --- |
| Runtime selection and local secrets | Select the storage and secret providers once. Keep the server identity stable. | With the database and desktop leads, start, sign in, restart and run a chat with no external services. Check that no vault connection is attempted, including during health checks. |
| SQLite storage | Preserve transaction ordering, migrations, durable queues and live updates with one server process. | With the runtime and recovery leads, run the same repository and conversation examples on each database. Interrupt a write and reconnect a second client. |
| Desktop application | Package the website, server, editor and local client. Own startup, the role-aware desktop icon, progress, explicit shutdown and the choice of server. | With the release lead, install on clean machines without a checkout or development tools. Close the window during a turn, reopen the running conversation, then verify an upgrade. |
| Dedicated server and enrollment | Supply a separate Compose distribution, publish a reachable address and enroll approved machines. | With the desktop lead, add a second client to the laptop without a database switch. Repeat against a dedicated server and then close the laptop. |
| Harnesses and recovery | Keep account selection, machine eligibility, settings, live transcripts and automatic checkpoints consistent. | With the enrollment lead, run real turns with Claude Code, Codex, Cursor and Antigravity where supported. Change machines and reject a late write from the former client. Show when a session cannot travel. |
| Conversation service | Own the three [chat scopes](2026-12-06-chats-and-projects-design.md), their summaries, titles, idle closure and promotion into a project. | With the website and worktree leads, reopen a renamed chat and promote one chat while another stays open. Preserve the complete goal and the existing history. |
| Conversation screens | Provide the floating chat, history, nested navigation, rename actions and working or waiting states. | With the conversation lead, verify that each entry opens the intended thread. Agree where a tab action sends its prompt before changing the routing. |
| Worktrees and agent activity | Account for edits during promotion and report progress, questions and completion. | With the conversation and testing leads, keep unrelated edits where they were. Verify that a late result belongs to the right turn and that an edit invalidates earlier evidence. |
| Development environments | Resolve the checkout's runtime and package manager for the selected client and test runner. | With the testing lead, alternate between two repositories requiring different Node.js versions. Check the selected versions inside the actual sandbox and preserve the user's defaults. |
| Testing and Actions | Reconcile [existing checks and remaining work](2026-12-11-scoped-tests-and-held-gates-design.md). Select tests from the approved definition and dispatch them to eligible machines. | With the environment lead, run one changed tree on a separate test machine. Reassign an interrupted run and reject its late result. Exercise a manual Actions workflow with inputs, logs and artifacts. |
| Planning and review | Distinguish requested work from proposed additions and keep plan review bounded. | With the testing lead, check the [review proposals](2026-12-12-planning-and-review.md) against a small change and a product defect. Keep product review independent. |
| Releases | Produce the desktop downloads and the server package from the same revision through a manual workflow. | With the platform owners, verify each download on its target system. Keep the previous release available if any required check fails. |

## How to reconcile the work

1. First agree on the server's startup settings, feature availability, machine identity and shutdown behavior. The storage leads can then work independently.
2. Agree on the chat identifier, scope, parent, selected account, state and conversion result before the screens and services diverge. The same identifier must survive a rename. The website, server and client exchange changes through the protocol definitions in `src/contracts/proto/`.
3. Agree on the repository revision, changed paths, environment, test definition and runner identity before distributing tests. A chat edit and a worker edit need the same evidence for the resulting tree.
4. Integrate one complete path early. Install locally, sign in, add a repository, open a chat, make a small change, restart and resume. Repeat with a second machine and a separate test runner.
5. Try the entire flow on two real repositories. Record the revision, machine roles, harness, test result, recovery outcome and any manual intervention. The release lead should identify missing platform checks before preparing downloads.

The owner confirmed the [background service and desktop icon](2026-12-12-desktop-and-server.md#what-keeps-running-after-the-window-closes) on 2026-12-12.
Closing the last window leaves work running in both single-node and multi-node installations.

## What still needs a product decision

- What information and tools may the overall chat use without a selected repository?
- When an action such as Draw Architecture starts work, should it use a dedicated chat, an existing chat chosen by the user or a new one each time?
- Which features, if any, may be unavailable with SQLite? A missing capability needs a visible explanation.
- Should the background service start automatically at login, or only when the user opens Studio?
- Which Linux package and processor architectures should the first release cover?
