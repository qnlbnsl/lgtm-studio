# REVISE

I am a worker of OpenAI. I reviewed commit `03cb311e` for task `rv-stack-fx-r` with nonce `rv-s8k3`.

## rv-stack-fx-r 1 (MAJOR). Cancellation can still miss a launcher during startup.

The launcher ignores termination before it starts `timeout`. After five seconds, the case sends its only termination signal anyway and then waits for the launch job. If the process identifier has yet to be written at that point, the case goes straight to the wait. [Launch registration](../../../../deploy/test/stack-up.sh#L98) · [Launch cancellation](../../../../deploy/test/stack-up.sh#L124)

Confirmed live in two isolated probes. I paused the launch subprocess for seven seconds after it wrote its process identifier and before it started `timeout`. The case received termination during that pause. Both times the launcher went on to complete normally and the case exited after eight seconds. The control run cancelled a launcher that was already running.

A stalled child can start building images or creating stack resources after the operator cancels. Register a supervisor that can retain cancellation throughout startup. Require it to acknowledge that it suppressed the launch or forwarded the signal before the case waits for cleanup.

## rv-stack-fx-r 2 (MAJOR). A network removed during inspection bypasses the subnet limit.

The capacity check lists network identifiers and inspects them in a second call. One missing network makes inspection fail. The caller then silently uses the full configured slot count. [Network snapshot](../../../../deploy/test/test-ports.sh#L40) · [Slot limit](../../../../deploy/test/test-ports.sh#L115)

Confirmed live. Inspecting an existing network together with a missing one printed the existing row and returned status 1. With a stand-in reporting capacity for exactly one stack, the second of two independent gate pools was refused while the first held its slot. The same second claim succeeded when the stand-in simulated a network disappearing between listing and inspection.

One gate run can finish removing a network just as another estimates capacity. The second run can then admit more stacks than the remaining subnet pool supports. Retry the network snapshot within a bound. If capacity remains unknown, report the failure and refuse the live claim. Give stand-ins an explicit capacity response.

## rv-stack-fx-r 3 (MINOR). Abandoned test networks are counted as free subnets.

The capacity calculation excludes a network based on the shape of its Compose project name. It does not establish that any held slot accounts for that network. [Project-name check](../../../../deploy/test/test-ports.sh#L49) · [Network accounting](../../../../deploy/test/test-ports.sh#L62)

Confirmed live with a daemon stand-in. Two abandoned test projects occupied all eight subnets in the configured pool. The helper calculated four free subnets after the reserve and admitted another stack.

After a killed run leaves networks behind and its last process releases the lock, later claims can succeed even when the daemon has no subnet left. Count networks against available capacity unless they can be tied to an active slot.

## rv-stack-fx-r 4 (MINOR). A stalled daemon query delays a directed interrupt.

The shell makes foreground daemon queries before it starts the slot wait deadline. The runner forwards the signal to the case shell, whose trap waits for the foreground query to return. [Case setup](../../../../deploy/test/stack-up.sh#L53) · [Signal forwarding and reaping](../../../../deploy/test/stack-up.sh#L946) · [Daemon query and deadline](../../../../deploy/test/test-ports.sh#L104)

Confirmed live with a six-second daemon query. An interrupt sent to the runner alone returned status 130 only when the query finished, six seconds after the signal.

If daemon discovery hangs, the runner can sit in shutdown until the daemon responds. Put the daemon queries under a deadline that starts before discovery and make their process cancellable by the case.

## Verification of the other repairs

Confirmed live. Injecting termination between case launch and registration allowed the prior revision's case to finish after the runner had exited. The reviewed revision cancelled it. An injection just after fixture creation left a folder in the prior revision and removed it in the reviewed revision. The saved hangup, interrupt, and termination handlers each ran after restoration. The existing case for launch cancellation while waiting for the state lock passed. [Fixture setup](../../../../deploy/test/stack-up.sh#L53) · [Trap handling](../../../../deploy/test/stack-up.sh#L25) · [Case registration](../../../../deploy/test/stack-up.sh#L985)

Confirmed live with a stand-in launcher and real Compose configuration. The file-only launch selected the deployment settings, passed the website output and both port comparisons, and preserved the case's environment. Termination cancelled a held file-only launch and removed the fixture. The full server and website image build was outside this probe. [File-only checks](../../../../deploy/test/stack-up.sh#L334)

Confirmed live. The unchanged signal test passed both cases. Removing the runner's wait failed both while the cases were at the cleanup barrier. Removing forwarding failed the directed interrupt when the launchers did not acknowledge cancellation. The process-group test still passed in that mutation. The unchanged run reported zero containers, networks, volumes, or images left for each project. A permanent lock error with status 65 failed on the first attempt. [Signal assertions](../../../../deploy/test/stack-up-signal-test.sh#L189) · [Lock result handling](../../../../deploy/test/test-ports.sh#L125)

Confirmed live. The Bash syntax check passed for all three changed scripts. The stopped-server observer still marked a successful stop and left no marker for a failed stop or a logs-only call. By reading the commit diff, the authorized signal test and file-only helper changed. The stopped-server assertions and the candidate checkout permissions stayed in place, and no frozen sprint test file changed. I did not rerun the full gate or certificate check G7. [Stopped-server checks](../../../../deploy/test/stack-up.sh#L399) · [Candidate checkout](../../../../deploy/test/sprint4-fixture.sh#L32)

## Grade

7 out of 10.
