# Running OpenCode with a local model

On 2026-12-22, Studio adopted OpenCode for local model assignments.
The runner uses OpenCode 1.19.6 through the Agent Client Protocol.
This release supports Linux on x86-64 with the GNU C Library and a working bubblewrap sandbox.

## Configure a runner and choose a model

1. In Harnesses, open OpenCode on the runner that will do the work.
   Install it, or choose Configure and test for an existing installation.
2. Enter the base address of the OpenAI-compatible service, including the scheme, the port and the path before `/models`.
   Use a literal loopback or private Internet Protocol address.
   The runner accepts `http` and `https`.
   Use a trusted service that performs inference locally.
   Studio cannot verify how the service routes a request after accepting it.
3. Check the reported models on the OpenCode card.
   The test reads the model list.
   It does not measure model quality or test tool support.
4. Open Team models in Models and approve the capabilities of the exact model.
   For a project lead, include coordination.
   Choose OpenCode and that model in New project.
   A local model has no vendor sign-in or effort menu.

The runner keeps one address in `opencode-url` in its private state folder.
For an authenticated service, the runner administrator can create `opencode-key` in that folder with permissions `0600`.
The first line holds the same base address.
The second holds a dedicated bearer token.
The runner refuses a credential for another address.
Keep credentials out of the address and the repository.
The address passes through the Studio server during configuration.
Only the runner reads the credential.

## What happens during an assignment

OpenCode needs a model that supports streaming chat completions and tool calls.
The profile assumes a context window of 32,000 tokens with up to 4,000 output tokens.
OpenCode manages the conversation, tool results, automatic compaction and saved history.
A message sent during a turn waits for the next turn with this release.
Each agent has a separate home and each start has a separate sandbox.
The runner supplies the Studio tools granted for that assignment.
Studio checks each call and handles permission decisions.
The profile disables project configuration, native delegation, updates and session sharing.

OpenCode can reach only the local relay inside its network namespace.
The relay accepts chat completions for the selected model.
It refuses redirects.
Before each start and resume, the runner checks the exact model against the saved address.
An unavailable model stops the start with a reason.
A different address requires a new selection.
To check the inventory again, use Scan harnesses again.

## Which machine makes the connection

In both single node modes, the only runner contacts the local service.
In both multi node modes, configure the address separately on each participating runner.
Loopback always refers to that runner.
In both remote modes, the hosted Studio server receives the assignment records and conversation as usual.
The model connection stays on the runner side in all [four deployment modes](modes.md).
