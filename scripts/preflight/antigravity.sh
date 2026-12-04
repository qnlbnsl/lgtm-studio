#!/usr/bin/env bash
set -euo pipefail

# The archive and runtime probes are opt-in. Run --help for the available checks.
umask 077
worker=
trap 'if [[ -n "$worker" ]]; then kill -TERM "$worker" 2>/dev/null || true; wait "$worker" || true; fi' EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM
python3 -B "$(dirname -- "${BASH_SOURCE[0]}")/capture.py" antigravity "$@" < /dev/null &
worker=$!
wait "$worker"
worker=
