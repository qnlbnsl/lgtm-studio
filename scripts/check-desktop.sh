#!/usr/bin/env bash
# Launch tests run separately with the Electron runtime. The browser agent uses Playwright's Chromium.
set -euo pipefail
pnpm exec tsc -p src/client/electron
tests=()
for test in src/client/electron/*.test.mjs; do
    case ${test##*/} in
        launch.test.mjs) continue ;;
        calls.test.mjs|contract.test.mjs)
            # The pull request workflow has already run both files in the contract check.
            if [[ ${1:-} == --contracts-checked ]]; then continue; fi ;;
    esac
    tests+=("$test")
done
node --test --test-concurrency=3 "${tests[@]}"
