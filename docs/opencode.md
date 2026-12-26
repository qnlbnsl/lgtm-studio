# Running OpenCode with a local model

On 2026-12-22, Studio adopted OpenCode for local model assignments.
The runner uses OpenCode 1.19.6 through the Agent Client Protocol.
This release supports Linux on x86-64 with the GNU C Library and a working bubblewrap sandbox.

## Configure a runner and choose a model

1. In Harnesses, open OpenCode on the runner that will do the work.
   Install it, or choose Configure and test for an existing installation.
2. Enter the base address of the OpenAI-compatible service, including the scheme, the port and the path before `/models`.
   Use a loopback address, a private or shared network address, or a home network host name.
   The runner checks every address returned for the host on each new connection.
   Enter the optional bearer key in the same dialog.
   Saving with the key field empty clears the saved key.
   The runner accepts `http` and `https`.
   Use a trusted service that performs inference locally.
   Studio cannot verify how the service routes a request after accepting it.
3. Check the reported models on the OpenCode card.
   The test reads the model list.
   The card distinguishes an unreachable server, a refused key, a missing model list and an empty list.
   It does not measure model quality or test tool support.
4. Open Team models in Models and approve the capabilities of the exact model.
   For a project lead, include coordination.
   Set a context window in tokens if the model server omits it or advertises more than the loaded model can use.
   Choose OpenCode and that model in New project.
   A local model has no vendor sign-in or effort menu.

The runner keeps one address in `opencode-url` in its private state folder.
The Studio server keeps the optional key in its credential vault.
Only the authenticated runner for the configured address can fetch it.
The runner adds it to requests outside the sandbox.
Keep credentials out of the address and the repository.

## How Studio chooses a model

On 2026-12-24, Studio adopted the same model selection rules for OpenCode as for the other harnesses.
Studio uses the owner's model order and the available models for each job.
The next eligible choice can run on a hosted service.
A restart can use a different model when the owner's settings change.
Studio reuses a saved conversation when the model and session still match.
Adding another model to the same server does not change the saved model's identity.

## What happens during an assignment

OpenCode needs a model that supports streaming chat completions and tool calls.
The owner's setting takes precedence over the model list.
The runner reads `context_length`, `context_window` or `max_model_len` from each model.
When both sources omit the window, the runner uses 32,000 tokens.
The output limit is one quarter of the window, up to 4,000 tokens.
A context overflow tells OpenCode to compact the conversation.
OpenCode manages the conversation, tool results, automatic compaction and saved history.
A message sent during a turn waits for the next turn with this release.
Each agent has a separate home and each start has a separate sandbox.
The runner supplies the Studio tools granted for that assignment.
Studio checks each call and handles permission decisions.
Read only allows reads and searches, including reads of the agent's attached files.
A refused change returns a reason to the model, which can continue the turn.
Ask before every change requests approval for edits and commands.
Edit without asking allows edits and requests approval for commands.
Automatic review uses the same fallback because OpenCode has no native automatic reviewer.
Full access runs without permission prompts inside the sandbox.
The runner verifies the archive and executable for the ripgrep search tool.
The Linux package `@vscode/ripgrep-linux-x64` version 1.18.0 contains ripgrep 15.0.0.
The package uses the Massachusetts Institute of Technology licence.
Ripgrep is available under that licence or the Unlicense.
The profile disables project configuration, native delegation, updates and session sharing.

OpenCode can reach only the local relay inside its network namespace.
The relay accepts chat completions for the selected model.
It refuses redirects.
When Studio selects OpenCode, the runner checks the chosen model against the configured address before launch.
The runner reports a failed start if that server no longer offers the model.
Changing the address changes the identifiers of the models on that runner.
To check the inventory again, use Scan harnesses again.

## Which machine makes the connection

In both single node modes, the only runner contacts the local service.
In both multi node modes, configure the address separately on each participating runner.
Loopback always refers to that runner.
In both remote modes, the hosted Studio server receives the assignment records and conversation as usual.
The runner connects to the configured OpenCode model server in all [four deployment modes](modes.md).
