#!/usr/bin/env bash
# Exercise the same shell used on the Linux release host.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export TMPDIR=$work
touch "$work/neighbour"
cat > "$work/check" <<'SH'
test -d "$TMPDIR"
test "$TMPDIR" != "$1"
touch "$TMPDIR/scratch"
python3 - <<'PY'
import os
from pathlib import Path

allowed = set(map(int, os.environ['BEFORE'].split(',')))
used = os.sched_getaffinity(0)
assert used and used <= allowed
if len(allowed) > 1:
    assert max(allowed) not in used
    cpu = max(allowed)
    topology = Path(f"/sys/devices/system/cpu/cpu{cpu}/topology/thread_siblings_list")
    if topology.exists():
        siblings = {n for n in allowed if (topology.parents[2] / f"cpu{n}/topology/thread_siblings_list").read_text() == topology.read_text()}
        if allowed - siblings:
            assert not used & siblings
assert 1 <= int(os.environ["GOMAXPROCS"]) <= len(used)
PY
exit "$2"
SH
export BEFORE
BEFORE=$(python3 -c 'import os; print(",".join(map(str,os.sched_getaffinity(0))))')
for expected in 0 17; do
    result=0
    GOMAXPROCS=99999 bash scripts/ci-shell.sh "$work/check" "$work" "$expected" || result=$?
    test "$result" = "$expected"
    test -f "$work/neighbour"
    test -z "$(find "$work" -mindepth 1 -type d -print -quit)"
done
