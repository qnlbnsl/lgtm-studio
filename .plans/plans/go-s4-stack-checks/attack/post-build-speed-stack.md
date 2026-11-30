# Review of the stack check speed-up (commit e956fb92)

I am a worker of Anthropic (Claude). A worker of OpenAI (Codex) wrote this change; I did not. Task `rv-speed-stack`, nonce `rv-s9d2`.

## Verdict: REVISE

The two shortened cases still prove what they proved, and the parallel runner reports failures and keeps the order. Two problems remain that the worker did not list: an interrupt can leave fixtures behind, and four parallel cases plus the other steps can exhaust Docker's default network address pool. Neither is a reason to drop the change, but both should be fixed or accepted by the owner before the gate runs these steps side by side.

## What I ran

I extracted `HEAD` with `git archive` into a scratch folder and added one line to the copy of `stack-up.sh`, so that one case could be selected. The unmodified `up_waits_for_a_slow_server` passed in 37 seconds on a host with a load average of about 45. I then changed the copy of `deploy/up.sh` five times, one change per run:

| Mutation of the launcher | Case run | Result |
| --- | --- | --- |
| `--wait-timeout 540` became `--wait-timeout 60` | `up_waits_for_a_slow_server` | FAIL, as wanted (the old 150-second case fails it too, because Compose gives up after 60 seconds) |
| `--wait --wait-timeout 540` removed | `up_waits_for_a_slow_server` | FAIL, as wanted |
| `compose stop server` removed | `up_stops_on_a_failed_server` | FAIL, as wanted (the old case fails it by seeing the restart after 20 seconds) |
| `compose stop -t 0 server` (a valid stop) | `up_stops_on_a_failed_server` | FAIL, a false alarm (finding 3) |
| `compose kill server` | `up_stops_on_a_failed_server` | FAIL; whether the old case accepts a kill I did not run |

Docker was available. The scratch folder was removed by its exact path, and no container of mine remains.

## Findings

### rv-speed-stack 1 (MAJOR): an interrupt leaves in-flight fixtures behind, or waits for them for minutes

**Statement.** The runner starts each case with `&` inside the subshell `run_parallel`. A case sets its cleanup as an `EXIT` trap in `setup`. That trap does not run when the case receives a terminate signal, and a background case ignores the interrupt signal.

**Evidence.** `deploy/test/stack-up.sh:798-829` (`run_parallel`) and `:20-26` (`setup`). I modelled the same structure in a scratch script (the real script needs Docker, so I did not interrupt it). Three cases sleeping six seconds, each with an `EXIT` trap that writes a marker, gave these results.

| Signal | Parallel runner | Sequential loop |
| --- | --- | --- |
| Terminate signal to the whole process group | no case cleaned up | the case in flight cleaned up |
| Interrupt signal to the whole group | all cases ran to the end, then cleaned up | the case in flight cleaned up |
| Signal to the script only | cases ran to the end, then cleaned up | not compared (my runs of this row were contaminated) |

**Failure scenario.** A gate timeout or a harness kill of the process group sends a terminate signal. Up to four fixtures die with their Compose project, networks, volumes, the images `lgtm-web:lgtm-s2w-*`, and the temporary folder all left on the shared host. A person pressing Ctrl-C waits up to a whole case (the old slow case alone was 180 seconds), and a second Ctrl-C does nothing.

**Fix.** In each case, trap `TERM` and `INT` to call `exit`, so the `EXIT` trap runs. In `run_parallel`, on a signal send `TERM` to the case pids and wait for them. Add a check that starts two cases, signals the group, and counts leftover `lgtm-s2w-` containers.

### rv-speed-stack 2 (MAJOR): the proposed side-by-side gate can run out of Docker network addresses

**Statement.** The daemon on this host has no `default-address-pools` setting. Every Compose project of this stack creates four networks (`edge`, `app`, `data`, `vault`), and each takes one subnet from the default pools. Those pools hold about 31 subnets in all: fifteen /16 blocks from 172.17 to 172.31 and sixteen /20 blocks from 192.168.

**Evidence.** `deploy/compose.yaml:263-272` (the four networks). `docker network inspect` on this host shows the subnets 172.17 through 172.23, 172.31 and 192.168.x/20 already in use by other projects. The worker's table lists the proposed gate block, which starts four launcher cases (16 networks), the deployed, cutover and compose steps (4 each), the fixture steps and `stackweb` at once. That adds up to roughly 30 to 40 networks, on a host that other agents also use.

**Failure scenario.** Compose answers `all predefined address pools have been fully subnetted`, and a case fails at its start. It fails differently on each run, and the cause is the load of other users.

**Fix.** Either lower the cap on cases at the same time, or give the daemon a larger pool (for example blocks of 256 addresses inside a private range of 65,536) and say so in `deploy/test/README.md`. I did not reproduce the exhaustion, because forcing it would break other people's fixtures; the numbers above are computed, not observed. The worker's run passed, but its report says the sandbox stopped the deployed and cutover steps at enrollment, so it did not carry their networks.

### rv-speed-stack 3 (MINOR): the stop check matches the text `stop server` only

**Statement.** `observe_server_compose` records a stop only for a call that ends in ` stop server `.

**Evidence.** `deploy/test/stack-up.sh:306-326`. The launcher with `compose stop -t 0 server` failed the case with "The launcher did not stop the failed server", although it stops the server correctly. The old case accepted any stop that left the container stable.

**Failure scenario.** A later edit of `up.sh` to a different but equal stop (a timeout flag, `rm -sf`, `kill`) fails this case with a message that blames the launcher.

**Fix.** Match any Compose call that names `server` and one of `stop`, `kill`, `rm` or `down`, and record it only when Docker exits with zero. Keep the final state check, which is the real proof.

### rv-speed-stack 4 (MINOR): the slow-server case no longer observes a long wait

**Statement.** The 150-second case showed that a server that fails its probe for 150 seconds during `start_period` is not marked unhealthy, and that Compose waits that long. The 5-second case shows neither: the launcher's wait budget is read from the arguments, and `start_period` is read from the rendered model.

**Evidence.** `deploy/test/stack-up.sh:146-170` pins `start_period:"8m0s", start_interval:"2s", interval:"10s", retries:3` in the merged model, and `:336-343` checks the two flags. With no `start_period`, a server needs about 30 seconds (three failed probes ten seconds apart) to become unhealthy, so a 5-second server could not catch its removal. The pinned model values do catch it.

**Failure scenario.** A change that keeps the arguments and the model but wraps the launcher's Compose call in its own shorter `timeout` is not caught.

**Fix.** Accept this and say it in the case comment, or keep one 40-second variant in a slow, rarely run list. The 5-second wait also lies on the edge of a slow host: a launcher that never waits is caught by the argument check, so the lower elapsed bound of 5 seconds is only a second guard and may be raised to 6.

### rv-speed-stack 5 (MINOR): the runner uses fixed batches of four, not a sliding window

**Statement.** Each batch of four waits for its slowest case before the next batch starts, and a case's output appears only after the cases before it in the batch finish.

**Evidence.** `deploy/test/stack-up.sh:808-824`. Correctness is fine: a failed case makes `run_parallel` exit non-zero through `web_finish`, the results print in case order, and the `RANDOM` values differ between subshells on bash 5.2 (checked). The port claims in `LGTM_TEST_PORT_POOL` stay unique, but only when the variable is set. A run of `stack-up.sh` without `--parallel` or without the pool claims nothing.

**Failure scenario.** The 14 cases take longer than the slowest-case bound, and a hung case shows no output until the end.

**Fix.** Use `wait -n` with a counter for a sliding window, or leave it. Say in `README.md` that port claims need the pool.

## Checked without a finding

- **C12 through the pool.** `go test -c` runs the vet checks, which I confirmed with a deliberate format-string error, so vet is not lost. The repository has no `Example` or `Fuzz` functions that the `^Test` list would skip.
- **Names, folders and tags.** The project name and the image tags use 8 random hexadecimal digits from `/dev/urandom`, the state folder and `BUILDX_CONFIG` are per fixture, and `mktemp -d` makes each fixture folder.
- **Ports.** The allocators choose from 10000 to 32767 here, outside the kernel's outgoing range and away from 8787, 8788, 8797 and 8798. A port that is claimed but not yet listening is covered by the pool only when it is set.

## Grade: 7 out of 10

The two shortened cases are sound and the mutation runs prove it. The grade is held back by the interrupt behavior and the network address pool, which can make the gate flaky or leave fixtures behind.
