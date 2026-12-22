# What an agent must be able to finish

This record collects decisions and checks on 2026-12-22.
It describes desired behavior and regression cases.
A check below still needs evidence from the version being evaluated.

## Choose an agent and keep its setup

On 2026-12-08, the owner chose support for both registry entries and custom commands through the Agent Client Protocol (ACP).
A profile adapts an agent to Studio.
An agent without a profile should still be able to work, including leading a project when it has the required tools.

- Show the selected machine, agent and sign-in before starting work. Show an unsupported platform as unavailable.
- Record the version the user approved. A changed custom executable needs fresh approval. A change to one installation must leave unrelated agents usable.
- Keep a single shared setup for instructions, memory and hooks. A profile maps those parts into the agent's own format. Keep local conversation history and caches separate.
- Keep a new sign-in on its original machine until the files needed to resume it are known. Verify that starting on another machine never substitutes a different account.
- Changes that an agent proposes to setup or memory in an untrusted repository wait for approval. Check the repository and the user's current activity before applying any trust exception.

These decisions apply in [every deployment mode](../modes.md).
On one machine, repeat the start after a restart.
With multiple machines, also switch machines and check which settings follow the person.
With a remote server, disconnect during installation and verify that the user can tell what finished and which machine needs attention.

## Separate a request from a proposed addition

On 2026-12-02, the owner chose to distinguish requested work from additions proposed during planning.
Show the proposed additions before a full planning run.
Record the reason for a necessary protection and mark it as an addition.
An optional addition waits for approval.
If the person drops it, keep its wording as an exclusion so that a later revision cannot silently restore it.

For a workflow using the December plan review rules, run one full review.
Repeat the review only for a blocker.
Attach each finding to the statement it affects.
Escalate a repeated blocker as soon as it requires a decision.
Show the statement, the outstanding choice and the effect of each option.
Other projects can choose different review rules.

## Check the entire assignment

The 2026-12-19 tool audit found differences between instructions, available tools and permitted calls.
Use these cases to test a real assignment in every mode.
Run the allowed case and its nearest forbidden case with the same role.

| Situation | Evidence to collect |
|---|---|
| A lead assigns a preview inspection. | Compare the final instructions with the tools the worker actually receives. Inspect an authorized preview and verify that the worker cannot inspect a personal tab. |
| A worker requests a theme or density. | Send a populated style request through the real client filter and server. Verify the value at the browser. Distinguish a local refusal from a server denial. |
| A browser is busy, unavailable or absent from an installation. | Show why inspection cannot start. For a transient failure, restore the service and observe one resumption. For a missing capability, identify the missing service and avoid an indefinite wait. |
| An import starts directly from setup. | Let its lead become idle while waiting for approval. Deliver the decision once and verify that work resumes without a parent agent. Repeat with a retried delivery. |
| A team waits for review. | Advance the idle timer. Verify that the reviewer can still inspect the intended revision or receives an explicit reason to recreate the preview. |
| A builder leaves a change in an isolated checkout. | Identify the actor allowed to commit it. Verify that actor can finish the assignment and that another agent cannot write to that checkout. |
| An agent changes machines or resumes a session. | Recheck permissions and required tools before the next action. Confirm that the saved assignment still identifies the intended repository and revision. |

## Separate visual evidence from the decision

On 2026-12-20, the team recorded the idea of comparing the same image with several methods.
Keep the region, original crop, rendered crop and each method's result.
Group repeated instances of the same discrepancy.
A reviewer can then explain a disagreement once.
Check text, structure and interaction separately from the pixels.

Run `node --test tools/ui-capture/compare-local.test.mjs` from the repository root.
The controls use the saved sign-in and settings images.
They cover missing controls, moved elements, small rendering differences, dimensions and transparency.
Passing them verifies the local comparator only.
A product review still needs evidence from the current preview and a decision about the assigned requirement.
