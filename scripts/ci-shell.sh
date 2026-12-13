#!/usr/bin/env bash
# Limit the current Linux CI shell and the processes it starts. Respect any
# narrower affinity inherited from the runner, including non-contiguous sets.
set -euo pipefail

ci_cpus=$(python3 - <<'PY'
import os
from pathlib import Path

allowed = sorted(os.sched_getaffinity(0))
last = allowed[-1]
siblings = {last}
try:
    topology = Path(f"/sys/devices/system/cpu/cpu{last}/topology/thread_siblings_list")
    for group in topology.read_text().strip().split(","):
        ends = group.split("-")
        siblings.update(range(int(ends[0]), int(ends[-1]) + 1))
except FileNotFoundError:
    pass  # Some containers expose only the logical processor numbers.
# A single physical core may still have two logical processors.
workers = [cpu for cpu in allowed if cpu not in siblings] or allowed[:-1] or allowed
print(",".join(map(str, workers)))
PY
)
taskset -pc "$ci_cpus" "$BASHPID" >/dev/null
ci_limit=$(nproc)
if [[ ! ${GOMAXPROCS:-} =~ ^[1-9][0-9]*$ ]] || (( GOMAXPROCS > ci_limit )); then
    export GOMAXPROCS=$ci_limit
fi

# Each step owns one scratch tree. Outputs shared with later steps live in
# RUNNER_TEMP outside this tree. Leave other jobs and shared caches alone.
export TMPDIR
TMPDIR=$(mktemp -d "${TMPDIR:-/tmp}/lgtm-ci.XXXXXXXX")
trap 'rm -rf -- "$TMPDIR"' EXIT
# The runner signals this shell first. Waiting for an asynchronous job lets
# Bash handle cancellation immediately, even inside a long build. A shell
# background job may ignore INT, so forward TERM to the entire step group.
cancelled=0
trap 'cancelled=130' INT
trap 'cancelled=143' TERM
setsid env --default-signal=INT --default-signal=QUIT bash --noprofile --norc -eo pipefail "$@" <&0 &
child=$!
result=0
if (( ! cancelled )); then
    wait "$child" || result=$?
fi
if (( cancelled )); then
    trap '' INT TERM
    # A cancellation can arrive before setsid has created the group.
    kill -TERM -- "-$child" 2>/dev/null || kill -TERM "$child" 2>/dev/null || true
    wait "$child" 2>/dev/null || true
    exit "$cancelled"
fi
exit "$result"
