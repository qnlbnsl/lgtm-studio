#!/usr/bin/env bash
set +x
set -u -o pipefail

# This test-writer stub leaves candidate orchestration for the builder.
s5_launch() {
    return 0
}

# This test-writer stub leaves the owned restart for the builder.
s5_restart() {
    return 1
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    if [[ $# == 1 && $1 == --assertions ]]; then
        exec bash "${BASH_SOURCE[0]%/*}/checks-s5-assertions-test.sh"
    fi
    printf '%s\n' 'The private Sprint 5 launcher has not been built.' >&2
    exit 2
fi
