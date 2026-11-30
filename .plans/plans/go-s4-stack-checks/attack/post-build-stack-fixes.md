# REVISE

I am a worker of OpenAI. I reviewed commit `955493d2`.

## rv-stack-fixes 1 (MAJOR). Cancellation can miss a case during startup.

The runner can exit before recording a case it just started. A case can also exit after creating its private folder and before installing its cleanup trap.

Confirmed live in the scratch copy. I injected a terminate signal between the background start and the process identifier assignment. The runner returned 143 before the stand-in case finished, and the case later recorded normal completion. I injected a terminate signal immediately after fixture creation in a separate run. The case failed and left one fixture folder. The launch job has the same ordering between the background start and its identifier assignment. [Runner registration](../../../../deploy/test/stack-up.sh#L915) · [Case setup](../../../../deploy/test/stack-up.sh#L27) · [Launch job registration](../../../../deploy/test/stack-up.sh#L74)

An interrupt during the start of a batch can leave a case creating stack resources after the gate has returned. An interrupt during fixture setup can leave its settings file on disk. Defer cancellation until the runner has registered the new child, and let the case start with a cleanup trap that handles partial setup. Apply the same registration rule to the launch job.

## rv-stack-fixes 2 (MAJOR). The file-only launcher keeps running after cancellation.

The second launch in `up_starts_everything_in_order` runs inside the foreground subshell `file_only_project_and_port`. The subshell owns the launch job identifier. The parent case cannot pass a signal to it and waits for the foreground subshell before handling the signal.

By reading, the full case enters the subshell after it creates a new fixture. Confirmed live with a three-second stand-in launcher using the same subshell structure. After a terminate signal to the runner alone, the launcher recorded normal completion and the runner returned 143 after all three seconds. [File-only subshell](../../../../deploy/test/stack-up.sh#L282) · [Full-case call](../../../../deploy/test/stack-up.sh#L319) · [Launch job and cancellation](../../../../deploy/test/stack-up.sh#L60)

If the operator interrupts during an image build in this launch, the runner can remain in shutdown for the rest of the build and later startup phases. Put the file-only environment and working directory changes inside the tracked launch job, or register the subshell as a cancellable child that terminates and reaps its own launcher.

## rv-stack-fixes 3 (MAJOR). The signal regression passes without forwarding or waiting.

The check looks for case summaries in the runner's output. On cancellation those summaries stay in per-case logs that the runner deletes. The check also pauses 15 seconds before inspecting resources, so cleanup can finish after the runner exits.

Confirmed live with both cases passing on the reviewed commit. Both also passed after I removed the runner's wait from its exit trap. The runner then reported exit after zero to one seconds. Both passed again after I removed signal forwarding. In that run the interrupt sent to the runner alone returned after 23 seconds, with both fixtures gone after their normal execution. [Runner exit trap and log collection](../../../../deploy/test/stack-up.sh#L900) · [Signal regression assertions](../../../../deploy/test/stack-up-signal-test.sh#L119)

A change can restore either shutdown defect and still pass the regression. Hold both launchers at a known point that only cancellation releases. Require both cases to acknowledge cancellation and hold the end of cleanup behind a barrier long enough to assert that the runner is still alive. Release the barrier and verify that the runner exits and both fixtures are gone.

## rv-stack-fixes 4 (MINOR). Independent gate runs can still exhaust the same address pool.

The five-slot limit applies inside one gate run. Each gate creates its own lock files, so the same daemon can admit two batches of five full stacks at once.

Confirmed live at the lock boundary. With one slot configured, a second claimant in the same pool hit its one-second deadline. A claimant in another pool succeeded while the first holder was still running. The first pool admitted a new claimant after its holder exited. By reading, each full stack can create four networks. [Gate pool allocation](../../../../.foundry/go-rewrite/gate.sh#L27) · [Slot lock path](../../../../deploy/test/test-ports.sh#L32) · [Stack networks](../../../../deploy/compose.yaml#L248)

Two default gate runs can request 40 subnets from the same daemon before existing projects are counted. The same problem arises on a daemon with fewer than 20 suitable subnets free when a gate starts. Use a slot pool shared by gate runs targeting the same daemon, or serialize the stack steps for that daemon. Size the limit against its available capacity.

## rv-stack-fixes 5 (MINOR). A permanent lock error enters the contention retry loop.

Every failure from `flock` goes through the same retry path as a busy slot. Confirmed live with a stand-in returning an operating-system error. The helper retried and then reported that no stack slot was free. The default deadline is 1,800 seconds. [Lock result and deadline handling](../../../../deploy/test/test-ports.sh#L38)

If the pool filesystem cannot take the lock, a gate can spend 30 minutes retrying before reporting an apparent capacity problem. Assign a distinct exit status to lock contention and fail immediately with the original error for other statuses.

## Verification of permissions, the stop check and the frozen assertions

Confirmed live with the caller's file creation mask set to `077`. The reviewed checkout gave the mounted OpenBao script and configuration modes `0755` and `0644`. The prior checkout gave them `0700` and `0600`. OpenBao's container user, 10002, could read both repaired file mounts. The enclosing fixture directory stayed at `0700`, and the container user could not traverse it. The caller's mask stayed at `077`. The mount probe covered the cause of check G7. The builder's report supplies the full G7 run. [Candidate checkout](../../../../deploy/test/sprint4-fixture.sh#L32) · [Private fixture directory](../../../../deploy/test/sprint4-fixture.sh#L373) · [OpenBao user and mounts](../../../../deploy/compose.yaml#L52)

Confirmed live with a Docker stand-in at the observer boundary. The reviewed observer recorded a successful `compose stop -t 0 server`. A failed stop and a logs-only call left the marker absent. The prior observer missed the successful fast stop. By reading, the changed case still requires a stopped server container and the absence of a web container. The commit preserves the frozen assertion bodies outside the authorized stop-check change and adds a separate signal test. The Bash syntax check passed for all five changed scripts. The full gate and live failed-server case were outside these independent probes. [Stop observer](../../../../deploy/test/stack-up.sh#L339) · [Failed-server assertions](../../../../deploy/test/stack-up.sh#L392)

## Grade

6 out of 10.
