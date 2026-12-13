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
trap 'exit 130' INT
trap 'exit 143' TERM
bash --noprofile --norc -eo pipefail "$@"
