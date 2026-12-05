#!/usr/bin/env bash
# Runs the checks of the real Claude Code terminal program, by hand. No test suite runs it.
#
# The checks start the REAL terminal program of the pinned Claude Code version against a local
# substitute of the model's interface (mockapi.py). No request leaves the machine: each check runs
# in a network namespace that has only the loopback interface, with a throwaway profile, a made-up
# key and no sign-in. No token is used.
#
# Usage: run.sh [<check> ...]     (no check: all of them; `python3 checks.py list` lists them)
#
# Inputs:
#   REAL_CHECK_PROGRAM  the pinned program, required. It is the companion "claude" of the adapter
#                       archive that src/client/internal/runner/adapter_pins.go pins.
#   REAL_CHECK_SHA256   its expected SHA-256 digest. Default: the companion digest of linux-x64 in
#                       adapter_pins.go (adapter 0.113.0). Change both when the pin changes.
#   REAL_CHECK_OUT      the output folder. Default: a new folder from mktemp. It must lie outside
#                       the repository, because the runs hold recordings and logs.
#   REAL_CHECK_JOBS     how many checks run side by side. Default: 4.
#
# Outputs, in the output folder: a copy of these scripts, runs/<check>/ (see drv.py), logs/ and
# SUMMARY.txt. The copy of the program is deleted at the end, and no process stays.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repository=$(cd "$here/../.." && pwd)
expected=${REAL_CHECK_SHA256:-4c00839cf46beb2b38ec310105f2d538f7f9321fe46c636299b74bcab94626b1}
jobs=${REAL_CHECK_JOBS:-4}
program=${REAL_CHECK_PROGRAM:-}
if [[ -z "$program" || ! -f "$program" ]]; then
  echo "run.sh: set REAL_CHECK_PROGRAM to the pinned program" >&2
  exit 2
fi
if [[ "$(sha256sum "$program" | cut -d' ' -f1)" != "$expected" ]]; then
  echo "run.sh: the program's digest differs from REAL_CHECK_SHA256" >&2
  exit 2
fi
out=${REAL_CHECK_OUT:-$(mktemp -d)}
case "$out/" in
  "$repository"/*) echo "run.sh: the output folder lies inside the repository" >&2; exit 2 ;;
esac
mkdir -p "$out"
out=$(cd "$out" && pwd)
if pgrep -f "$out/bin/claude" > /dev/null; then
  echo "run.sh: an earlier check still runs in $out; stop it first" >&2
  exit 2
fi

# A clean state: fresh scripts, no earlier runs, a fresh copy of the program.
rm -rf "$out/runs" "$out/logs" "$out/SUMMARY.txt" "$out/bin"
mkdir -p "$out/bin" "$out/logs"
cp "$here"/checks.py "$here"/drv.py "$here"/mockapi.py "$here"/hook.sh "$here"/mcp_probe.py "$here"/summary.py "$out/"
chmod 0755 "$out/hook.sh"
install -m 0500 "$program" "$out/bin/claude"

# LGTM Studio's own screen reader, built from the repository's copy in a module of its own.
build=$(mktemp -d)
mkdir -p "$build/screen"
cp "$here/screenreplay/main.go" "$build/"
for file in escape.go input.go replay.go rules.go screen.go claude.json; do
  cp "$repository/src/client/internal/screen/$file" "$build/screen/"
done
text=$(awk '$1 == "golang.org/x/text" { print $2; exit }' "$repository/go.mod")
printf 'module realcheck/screenreplay\n\ngo 1.26.0\n\nrequire golang.org/x/text %s\n' "$text" > "$build/go.mod"
grep '^golang.org/x/text ' "$repository/go.sum" > "$build/go.sum"
(cd "$build" && GOFLAGS=-mod=mod GOPROXY=off GOWORK=off go build -trimpath -buildvcs=false -o "$out/bin/screenreplay" main.go) ||
  echo "run.sh: the screen replay was not built; the checks run without it" >&2
rm -rf "$build"

# Wait in steps of a minute while the machine is busy.
while (( $(cut -d. -f1 /proc/loadavg) > 60 )); do
  echo "run.sh: the load average is above 60; waiting a minute"
  sleep 60
done

cd "$out"
if (( $# > 0 )); then
  checks=("$@")
else
  mapfile -t checks < <(python3 -B checks.py list | cut -d: -f1)
fi
echo "run.sh: ${#checks[@]} checks, $jobs side by side, in $out"
printf '%s\n' "${checks[@]}" |
  xargs -P "$jobs" -I{} sh -c 'timeout 600 python3 -B checks.py "$1" > "logs/$1.log" 2>&1 || echo "run.sh: check $1 failed, see logs/$1.log"' sh {}

# What LGTM Studio's own screen reader says about each recording.
if [[ -x bin/screenreplay ]]; then
  for run in runs/*/; do
    bin/screenreplay "$run" > "$run/screen-states.txt" 2>&1 || true
  done
fi

python3 -B summary.py 100000 > SUMMARY.txt

# Clean up: no process, no profile, no copy of the program.
pkill -f "$out/bin/claude" 2> /dev/null || true
find runs -maxdepth 2 -type d \( -name profile -o -name tmp \) -exec rm -rf {} +
rm -f bin/claude
failed=$( (grep -l '"check_failed"' runs/*/result.json 2> /dev/null || true) | wc -l)
echo "run.sh: done; $(ls runs | wc -l) runs, $failed with a failed check; see $out/SUMMARY.txt"
