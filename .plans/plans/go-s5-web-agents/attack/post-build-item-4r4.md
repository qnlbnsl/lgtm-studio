# Review of built code: item 4, fourth repair (post-build-item-4r4)

- Task identifier: postbuild-go-s5-web-agents-item-4r4
- Nonce: a8cc8d
- Reviewer: claude-sonnet-5-5, high. I did not build this code and did not write its tests.
- Code reviewed: `src/frontend/src/dialogs.tsx` at commit cf8e0b45 (`CreationForm`, `CreationDraft`, `RealNewProject`), with the hand-back code in `src/frontend/src/screens/service.tsx`.

## Verdict

SHIP. Fix the one MINOR finding about the machine returned by Add to, and add the three cases that the register lacks.

## Top finding

I found no path on which a carried request is replayed when it must not be, or dropped when the plan says it replays. The one fault found is a different one: the Add to round trip now ignores the machine and repository that the Add dialog hands back, so choosing another machine inside it leaves Run on unchanged (post-item-4r4 1).

## Scope of the review

The task asked for one thing: a path on which a carried request is replayed when it must not be (another session, another repository or machine chosen after Back, an expired window, a second CreateProject after a success), or dropped when the plan says it replays. I read the diff and the code around it, then ran experiments in one scratch copy of commit cf8e0b45 made with `mktemp -d`. The copy held the experiments in an added spec, `exp.spec.ts`, built from the helpers of `agent-create.spec.ts`. Nothing in the checkout was changed.

## What I confirmed live, by path

All runs were in Chromium through the repository's Playwright, on the desktop project.

| Path | What happened | Verdict |
|---|---|---|
| Lost project reply, Add to, Back, click Create | The click replays under the original key. Exactly one extra call reaches the server, with the same key. Create project is also enabled while the repository is absent from the machine, as the plan says for a retained request (plan line 179). | Correct |
| Lost reply, Add to, Back, edit the goal, click | `edit` clears both stages. The click sends a different key. | Correct |
| Project reply received and the receipt waiting for its records, Add to, Back, records arrive | The button shows Creating… after Back. One navigation happens when the records arrive, and `CreateProject` was called once. At commit 0f1836ae the same scenario showed Create project and never navigated, which was the fault. | Correct |
| Request in flight at Add to, the server commits while the Add dialog is open, Back | The button shows Create project and is enabled. The click replays under the original key. The reply that arrived during the Add dialog is discarded by `current()`, so it cannot navigate. | Correct |
| Window ends while the Add dialog is open (clock moved forward 23 hours and 5 seconds), Back | The form returns with its selections. Create project is enabled and the click sends a fresh key. The expired request is not replayed. | Correct, as plan line 179 gives a fresh request after the window |
| Session change while the Add dialog is open | I did not run this live. `expireSession` calls `clearRepositorySession`, which sets `dialog: null` (`src/frontend/src/server/sync.ts`, `clearRepositorySession`). The Add dialog and its `back` cannot outlive a session. So `carried.scope === scope` is a correct guard that no path can reach today. | Correct by reading |
| Another machine chosen inside the Add dialog | Run on stays on the old machine and Create project is disabled. At commit 0f1836ae the form followed the Add dialog's machine and the button was enabled. | Finding 1 |

A carried request that goes through `edit` is dropped by the existing rule: a repository or machine edit clears the repository stage and the project stage, unless the dialog waits on a receipt. The waiting case keeps the stage on purpose. It existed before this repair.

## Findings

### post-item-4r4 1. MINOR. Back from Add to ignores the machine and repository that the Add dialog hands back

- Statement: after a successful attachment, `WatchedAddRepository.reconcile` opens the back dialog with `{ ...d.back, machine: machine.id, repo: repo.id }` (`src/frontend/src/screens/service.tsx`, in `reconcile`). The Add dialog has its own Machine selector, so `machine.id` can differ from the form's machine. `RealNewProject` now takes `carried.form` as it is (`initial`, `src/frontend/src/dialogs.tsx`), and so it never reads `d.machine` or `d.repo` when a draft is present. At commit 0f1836ae the form read both.
- Evidence: experiment E2. A repository known on no machine; New project; Add to Build machine; in the Add dialog choose Second machine, give its folder, add. After the toast, Run on shows Build machine, and Create project is disabled. At commit 0f1836ae the same steps showed Second machine and an enabled button. The build result lists three visible differences and this is not among them.
- Failure scenario: the person adds the repository to a second machine, sees the toast "Added … on Second machine", and returns to a form that still says the repository is not on Build machine. They must pick the second machine by hand. No wrong request is sent, so this is a visible regression of the round trip, not a replay fault.
- Fix: when the draft's form was not submitted, or when the returned `machine` or `repo` differs from the form's, apply the returned pair to the carried form as an explicit hand-back, which drops the retained stages as an edit does. When the form was submitted, a returned machine that differs is the case to decide: either follow it as an explicit choice (stages dropped, the replay rule of plan line 179 does not apply to a changed machine) or keep the form and say so. Add a case for it in `agent-create.spec.ts`; experiment E2 is a ready start.
- Ties to: plan line 181, "Continue the existing same-tab Add to round trip", and "A cancelled handoff preserves the form". The first sentence is the one that is broken.

### post-item-4r4 2. MINOR. No frozen case holds the carry of retained requests or of the receipt

- Statement: the build result says that carrying the retained requests goes beyond the frozen cases. I checked that claim with mutations in the scratch copy. Each ran `agent-create.spec.ts` and `add-repository.spec.ts` on the desktop project, 97 passed and 1 skipped every time, except where noted.
  - M2: the draft carries `repository: null, project: null`. All 97 passed.
  - M3: the draft carries the project without its receipt. The targeted run of the Add to cases and the "joins the exact receipt" cases passed (5 passed), and the whole spec passed (97 passed).
  - M5: `resumed = carried`, with no session check. All 97 passed. This mutation is equivalent today, because a session change closes the dialog (see the table above).
- Evidence: the three runs above, plus experiments E1, E5 and E7, which fail under M2 or M3 in the sense that their assertions describe the behaviour that M2 and M3 remove. I ran E1, E5 and E7 on the unmutated code and all pass.
- Failure scenario: a later edit that stops carrying the requests or the receipt turns the three experiments' behaviours back into the third visible difference of the build result (a second `CreateProject` after a success) and no test goes red.
- Fix: add three cases from experiments E1 (lost reply, Add to, Back, one replay under the original key), E5 (receipt waiting, Add to, Back, one navigation and one `CreateProject`) and E7 (in flight at Add to, Back, replay under the original key). They need a new frozen digest after they are added.

## Observations that are not findings

- The unmutated creation spec passes on both projects in my copy: `agent-create.spec.ts`, 110 passed and 2 skipped (the two skips are the second-tab case parked on issue 1766). This matches the build result.
- `replayCheckInterval` effect: the effect has no dependency array, so every render replaces the interval. A store that renders more often than once a second can delay the interval, but each render also recomputes `canCreate` through `withinReplayWindow`, so the button is correct whenever a render happens, and the interval covers the quiet case. No fault.
- A resumed receipt waits in the joining phase with Cancel as the only exit if its records never arrive. The same holds inside one mount, so it is not new.
- The `submitted` flag moved into `CreationForm`. `create` replaces the form with a new object before capturing the submission, so the chain check `form.current === submission` still compares against the right object, and a later edit still breaks the chain. I found no fault there.

## Commands I could not run

None were out of reach. I did not run the whole browser suite or the typecheck on the host, because the task's scope is the creation spec and this review adds no files to the checkout. The orchestrator can run `pnpm --filter @lgtm/frontend typecheck` and the whole suite on the host as the build result lists them.

## Files and folders

I made one scratch folder with `mktemp -d`, and I removed it by its exact path after writing this report. The unfinished `src/frontend/e2e/agent-transcript.spec.ts` was not touched and not run.

## Grade

8 out of 10. The repair does what its plan lines say on every path I could reach, and the one regression is small and visible. The tests do not hold the new carry at all.
