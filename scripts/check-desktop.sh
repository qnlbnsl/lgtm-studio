#!/usr/bin/env bash
# The Electron launch suite needs a display and the packaged runtime.
# The unit tests only need the declarations from the desktop lockfile.
set -euo pipefail
pnpm exec tsc -p src/client/electron
tests=()
for test in src/client/electron/*.test.mjs; do
    [[ ${test##*/} == launch.test.mjs ]] || tests+=("$test")
done
node --test --test-concurrency=3 "${tests[@]}"
