# Change Studio through Studio

This page describes one small change to Studio that Studio itself carries from the issue to the base branch.
The change is issue 2537 in [docs/issues.md](issues.md): the workflow diagram cuts off a long phase name.
The coordinating Studio plans, builds, tests and reviews the change.
A [separate candidate](candidate.md) that is built from the change shows whether a person gets the promised result.
The course is the same in every deployment mode.

## What is proven, and what is not

As of 2026-12-30, scripted agents have completed the whole course, and no real agent has.
The test `TestStudioChangeRunsFromIssueToRelease` in `src/server/integration/link/studio_change_test.go` plays it with the real server, the real runner and a real Git repository.
It reads the workflow and the profile of the verifier from the files of this repository, and the owner of the test approves them.
The test proves these points:

- Studio accepts the workflow, starts each place, and gives the verifier its own prompt.
- Studio refuses to finish the first build, and later the repair, without a passing test run of the same files.
- Studio refuses the move to Verify before the review of the build has passed.
- The verifier starts from the merged commit, and its refusal keeps the sprint out of Release.
- One repair passes its own test run, its own review and a second verification.
- The lead cannot release the change, and the approval of the owner releases it.

The test does not prove these points:

- No scripted agent decides anything, so nothing is known about how real agents follow the instructions.
- No candidate was built by a verifier, and no verifier looked at a screen.
- It is not known whether the sandbox of a real verifier lets it install packages, build a candidate and start a browser.
- The merge of the project into the base branch is not part of the test.
- Issue 2537 is still open on purpose. It is meant to be the first real change that goes through this workflow.

## The workflow and its agents

The workflow is `.lgtm/workflows/studio-change.json`.
It uses the shipped profiles `lead`, `builder` and `reviewer`, and the profile `.lgtm/agents/verifier` of this repository.
Studio offers it after the owner approved the commit that contains it.

| Phase | Who acts | What must hold before the next phase |
| --- | --- | --- |
| Agree | The lead writes the end result. | The owner agreed to it. |
| Build | The builder changes the code and its tests, and the reviewer reads the commit. | Studio has a passing test run for the exact files of the commit, and the reviewer passed it. |
| Verify | The verifier builds a candidate from the commit and checks each statement on its screen. | The newest review round passed, and the work did not change after it. |
| Release | The lead reports to the owner. | The owner approved the release. |

A refused verification moves the sprint back to Build.
The repair then needs its own test run, its own review and its own verification.

## What a real run needs

- An installed Studio must coordinate the work, because a candidate runs only scripted agents.
- One machine must run agents, with four free places.
- One machine must run tests, with Node.js and pnpm in a folder that a test can see. It can be the same machine.
- Two vendors must be signed in. With one vendor, the owner must allow each review.
- The lead and the builder must run on the same vendor. Studio counts both as authors of the sprint, so with two vendors no verifier is left when they differ. The workflow asks for the work area `mobile_ui` for this reason, and the Models settings decide which vendor that is.
- The lead must run on a model that the Models settings know. A lead on the default of a harness, or on another model of the account, cannot open the verification. This is issue 2855.
- The verifier needs a network, because it installs packages and downloads a browser.

## Run it

1. Open the repository's workflows, read the definitions of the base branch, and approve **Studio change**. The approval also covers the profile of the verifier.
2. Approve the repository's test definition. Studio shows it at the first test run of an agent. Without a preset for the repository, Studio refuses test runs until you approved it.
3. Start a project with the workflow **Studio change** and this goal: "Repair issue 2537 of docs/issues.md: a long phase name is cut off in the workflow diagram."
4. Read the end result and agree to it. Each statement must say what a person sees.
5. Wait, and answer a question only when Studio shows one to you.
6. Read the message of the lead in the phase Release. Compare the commit in it with the commit of the last verification, and approve the release.
7. Ask the repository's agent to merge the project, and approve the merge.

Start the clock when you start the project.
Write down every other thing that you had to do, and every failed attempt.

## What is checked at each step

| Step | Check |
| --- | --- |
| The builder finishes. | Studio refuses the finish without a passing test run of the same files. |
| The reviewer finishes. | The review names the builder's commit and has a line of evidence for each check. |
| The candidate starts. | The commit in its first line is the commit of the task, `dirty` is false, and `/.candidate/build` returns the same build and digests. |
| The verifier finishes. | The evidence names the build, the window size and the measured sizes, for names that the builder's test does not use. |
| The verifier refused. | Studio refuses the move to Release. |
| The repair is committed. | Studio refuses the finish with the test run of the first build. |
| The repair is back in Verify. | Studio refuses the move to Release until a second verification passed. |
| The merge is done. | The files of the merge commit are the files of the verified commit. |

## What counts as passed

- The diagram of the merged commit shows the whole name, at 1440 and at 1000 pixels of window width.
- One verification refused a build, and exactly one repair followed.
- Studio refused old evidence at least once, and the record of the project shows the refusal.
- Every claim of an agent that the work is complete has a test run or a verification of that commit.
- The owner did only the steps of the list above. No person passed on a message, moved a task or restarted an agent.
- No task was given to two agents.

When the first build already passes the verification, the change is good, but the run does not show a repair.
Record it as that, and repeat the demonstration with another issue.
A planted defect is no proof.
