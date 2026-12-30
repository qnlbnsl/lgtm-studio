# Change Studio through Studio

This page describes one small change to Studio that Studio itself carries from the issue to the base branch.
The change is issue 2537 in [docs/issues.md](issues.md): the workflow diagram cuts off a long phase name.
The coordinating Studio plans, builds, tests and reviews the change.
A [separate candidate](candidate.md) that is built from the change shows whether a person gets the promised result.
The course is the same in every deployment mode.

## What is proven, and what is not

As of 2026-12-30, scripted agents have completed the workflow from the end result to the release, without a candidate and without the merge into the base branch.
No real agent has done so.
The tests in `src/server/integration/link/studio_change_test.go` play it with the real server, the real runner and a real Git repository.
They read the workflow and the profile of the verifier from the files of this repository, and the owner of the test approves them.
They prove these points:

- Studio accepts the workflow, starts each place, and gives the verifier its own prompt and the level Automatic review.
- Studio refuses to finish the first build, and later the repair, without a passing test run of the same files.
- Studio refuses the move to Verify before the review of the build has passed.
- The verifier starts from the merged commit, and its refusal keeps the sprint out of Release.
- One repair passes its own test run, its own review and a second verification.
- When no independent vendor is left, the verifier starts only with a permission of the owner, and each verification needs its own.
- When the lead has no assigned model, the place `sprint-lead` leads the sprint from Verify to Release. It hands the verified commit over in a post, and the project lead reads that post before the commit is merged into its branch. The owner must wake the project lead for that.
- The place `sprint-lead` can start the verifier at Automatic review when the owner gives ordinary workers a lower level.
- The lead cannot release the change, and the approval of the owner releases it.

They do not prove these points:

- No scripted agent decides anything, so nothing is known about how real agents follow the instructions.
- No candidate was built by a verifier, and no verifier looked at a screen.
- It is not known whether the sandbox of a real verifier lets it install packages, build a candidate and start a browser.
- The tests do not merge the project into the base branch. They only close it afterwards, and Studio allows that without a merge.
- The tests record the state of a lead without an assigned model in the database. They do not start such a lead through the website.
- Issue 2537 is still open on purpose. It is meant to be the first real change that goes through this workflow.

Studio does not enforce every step of the workflow.
Issues 2858 to 2860 name the ways around it: a sprint without a build, a verification by the ordinary reviewer, and a commit after the verification.
Until they are repaired, the owner compares the commits and reads who verified before a release.

## The workflow and its agents

The workflow is `.lgtm/workflows/studio-change.json`.
It uses the shipped profiles `lead`, `team-lead`, `builder` and `reviewer`, and the profile `.lgtm/agents/verifier` of this repository.
Studio offers it after the owner approved the commit that contains it.

| Phase | Who acts | What must hold before the next phase |
| --- | --- | --- |
| Agree | The lead writes the end result. | The owner agreed to it. |
| Build | The builder changes the code and its tests, and the reviewer reads the commit. | Studio has a passing test run for the exact files of the commit, and the reviewer passed it. |
| Verify | The verifier builds a candidate from the commit and checks each statement on its screen. | The newest review round passed, and no task or statement of the sprint changed after it. |
| Release | The project lead reports to the owner. When the place `sprint-lead` led the sprint, the project lead first merges the commit that it hands over. | The owner approved the release. |

After a refused verification, the lead moves the sprint back to Build.
The repair then needs its own test run, its own review and its own verification.

## What a real run needs

- An installed Studio must coordinate the work, because a candidate runs only scripted agents.
- One machine must run agents, with five free places.
- One machine must run tests, with Node.js and pnpm in a folder that a test can see. It can be the same machine.
- Two signed-in vendors are recommended, so that another vendor can review the build. With one vendor the workflow also runs, but the owner must allow each review and each verification.
- With two vendors, the owner must still allow each verification when the lead of the sprint and the builder run on different vendors. Studio counts both as authors of the sprint, so of two vendors none is left. The lead asks the owner for that permission.
- The lead must run at the level Automatic review or higher, because a lead cannot give the verifier a higher level than its own.
- The review by agents must be switched on in the settings of the project before the lead plans the sprint. Without it, Studio asks for no verification. This is issue 2862.
- The lead should have an assigned model. A lead on the default of its harness, or on a model that the Models settings do not know, needs the place `sprint-lead` and one message of the owner in Release, because Studio does not wake it for a post. This is issue 2864.
- The verifier needs a network, because it installs packages and downloads a browser.

## Run it

1. Open the repository's workflows, read the definitions of the base branch, and approve **Studio change**. The approval also covers the profile of the verifier.
2. Start a project with the workflow **Studio change** and this goal: "Repair issue 2537 of docs/issues.md: a long phase name is cut off in the workflow diagram."
3. Read the end result and agree to it. Each statement must say what a person sees.
4. Approve the repository's test definition when Studio shows it. Studio shows it only after the first test run of an agent. It refuses that run when it has no preset for the repository.
5. Wait, and answer a question only when Studio shows one to you. One such question can ask for a verifier of the author's vendor.
6. When the place `sprint-lead` led the sprint, read its message in Release and write to the project lead that the handoff waits.
7. Read the message of the project lead in the phase Release. Compare the commit in it with the commit of the last verification and with the head of the project's branch, and approve the release.
8. Ask the repository's agent to merge the project, and approve the merge.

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
