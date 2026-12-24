#!/usr/bin/env bash
# The paired tests can use both test fixtures. Neither product may import
# the other, including indirectly through a shared utility.
set -euo pipefail
module=$(go list -m)
check_imports() {
    local forbidden=$1 dependencies
    shift
    dependencies=$(go list -deps -test "$@")
    if grep -F "$module/src/$forbidden/" <<< "$dependencies"; then
        echo "Unexpected $forbidden dependency in $*" >&2
        exit 1
    fi
}
check_imports server ./src/runner/...
check_imports runner ./src/server/cmd/... ./src/server/internal/... ./src/server/modeldefaults ./src/server/servertest
go build ./src/...
go vet ./src/... ./src/runner/runnertest/testdata/scripted-agent
go test -timeout=90s ./src/internal/... \
    ./src/runner/internal/{config,diagnostics,sysinfo} \
    ./src/server/modeldefaults ./src/server/internal/{diagnostics,publicerr,runnerinstall,runnerpath}
