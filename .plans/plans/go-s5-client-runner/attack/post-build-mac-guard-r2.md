# REVISE

I am a worker of OpenAI. I reviewed commit `31a6653c` on 2026-11-30.

## rv-mac-guard-r2 1 — MAJOR — macOS can kill an unrelated group after reaping the leader

By reading, the supervisor reaps the authenticated leader and then sends `SIGKILL` to the numeric group identifier without checking ownership. If the old group empties and the number is reused before the next call, the signal reaches the new group. The allocation cursor can already be near the old number when it is released, so reuse does not require a full cycle between polls. Use a non-delivering existence probe after releasing the leader. Withhold proof for a remaining group unless the supervisor can authenticate and safely address it. [Reap and poll](../../../../src/client/internal/runner/guard.go#L902) · [Signal after reap](../../../../src/client/internal/runner/guard.go#L974) · [Darwin identifier allocation](https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.1.9/bsd/kern/kern_fork.c#L952)

## rv-mac-guard-r2 2 — MAJOR — Linux can persist proof after a partial group kill

By reading, the Linux branch drops the second census on the premise that a successful group kill prevents every member from forking. Linux checks permission per member and returns success if any one send succeeds. On a host with restricted process visibility, a helper running under another account can survive the kill and be omitted from the census. The leader alone can satisfy the proof and allow release while the helper is live. Require a complete view of membership before using a census as proof, and account for members that can still join or fork. Otherwise leave the teardown unproved. [Linux final sweep](../../../../src/client/internal/runner/guard.go#L838) · [Census](../../../../src/client/internal/runner/guard_linux.go#L59) · [Linux group signal](https://github.com/torvalds/linux/blob/master/kernel/signal.c#L1453) · [Restricted process visibility](https://github.com/torvalds/linux/blob/master/fs/proc/base.c#L3583) · [Release gate](../../../../src/client/internal/runner/runner.go#L712)

## rv-mac-guard-r2 3 — MAJOR — A pending macOS group join can survive the absence check

By reading, the guard starts a new group within the existing session. A same-session process can start joining while the group has a member and acquire a reference to that group. If the last member is reaped before the pending join inserts the process, the signal can return “no such process” while the group is empty. The pending join can then insert a live member into the same group. Establish that members cannot join after the absence check before using it as durable proof. Include the pending-join case in that proof. [Group launch](../../../../src/client/internal/runner/guard.go#L226) · [Proof acceptance](../../../../src/client/internal/runner/guard.go#L927) · [Darwin session check](https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.1.9/bsd/kern/kern_prot.c#L614) · [Reference acquired before insertion](https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.1.9/bsd/kern/kern_proc.c#L2824) · [Insertion into an empty group](https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.1.9/bsd/kern/kern_proc.c#L2594)

## rv-mac-guard-r2 4 — MAJOR — An abandoned observation can still reap the leader after the budget

Confirmed live in two isolated runs on Linux with the macOS path selected. I blocked the census before reap, waited for teardown to return unproved, then released the census. The abandoned observation reaped the fixture leader both times. By reading, the worker runs without a deadline check of its own, and its caller arms a relative timer from a time sample taken before launching it. Use the absolute deadline for the wait. Check it in the worker at entry and after a blocking observation before it signals or reaps. [Deadline wrapper](../../../../src/client/internal/runner/guard.go#L740) · [Census followed by reap](../../../../src/client/internal/runner/guard.go#L904)

## rv-mac-guard-r2 5 — MINOR — The macOS proof test misses successful delivery to a live member

Confirmed live, both cases in `TestGuardProofFromKernel` passed when successful signal delivery was made sufficient for proof. Its post-reap stubs only return a refusal or absence. A remaining member can receive a kill signal and still be live when the call returns. Add a case that returns successful delivery after reap and keeps the group present past the budget. Require an unproved answer and no persisted proof. [Proof tests](../../../../src/client/internal/runner/guard_proof_test.go#L18) · [Kernel answer handling](../../../../src/client/internal/runner/guard.go#L974)

## Verification

Confirmed live, the Linux guard suite passed with the race detector. Static analysis passed for macOS on Apple silicon. Native macOS runtime results come from the builder. The mutations that accepted refused or late observations, waited past the deadline, started an already-expired observation, ignored a valid absence result, or retained a cancelled lease all failed their targeted checks. [Builder's runtime results](../../../../.foundry/go-rewrite/results/mac-guard-r2.md#the-mac-arm64-macos-2631-go-1273)

Confirmed live from the commit diff, the sole edit to an existing test changes the kernel stub at the location named by the builder. Its assertions and the frozen native guard test are intact. By reading, an unproved supervisor result prevents the proof write and blocks release. Same-boot recovery without proof fails closed. [Changed stub](../../../../src/client/internal/runner/guard_budget_test.go#L31) · [Frozen Linux check](../../../../src/client/internal/runner/guard_test.go#L264) · [Proof write](../../../../src/client/internal/runner/guard.go#L357) · [Recovery](../../../../src/client/internal/runner/guard_journal.go#L276) · [Release gate](../../../../src/client/internal/runner/runner.go#L712)

## Grade

5 out of 10.
