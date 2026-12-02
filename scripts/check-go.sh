#!/usr/bin/env bash
# Checks Go formatting, module dependencies, vet diagnostics, tests, and frozen link history.
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

unformatted=$(
  git ls-files --cached --others --exclude-standard -z -- '*.go' |
    xargs -0 gofmt -l --
)
if [[ -n "$unformatted" ]]; then
  printf 'Go files need formatting.\n%s\n' "$unformatted" >&2
  exit 1
fi

go mod tidy -diff
go vet ./...
# The pattern ./... skips a folder named testdata. The scripted agent of the client lives in one and has its own test.
go vet ./src/client/clienttest/testdata/scripted-agent
# Every top-level test runs in its own process, many at a time, with the race detector.
bash scripts/go-test-pool.sh -p "${GO_TEST_POOL_PROCESSES:-16}" -race ./... ./src/client/clienttest/testdata/scripted-agent \
  -- -test.timeout=30m

link_record=src/contracts/testdata/link-frozen.json
link_base=${LGTM_LINK_BASE:-}
if [[ -z "$link_base" ]]; then
  # Search every parent of HEAD so a merge cannot hide the freeze on another parent.
  prior_record=$(git rev-list --full-history -1 'HEAD^@' -- "$link_record")
  shallow=$(git rev-parse --is-shallow-repository)
  if [[ -n "$prior_record" || "$shallow" == true ]]; then
    printf 'The link is frozen, so set LGTM_LINK_BASE to the commit of the freeze.\n' >&2
    exit 1
  fi
else
  # Compare each recorded revision at its original line number.
  if ! link_commit=$(git rev-parse --verify --end-of-options "${link_base}^{commit}") ||
    ! git show "$link_commit:$link_record" | awk '
      FILENAME == "-" {
        if (index($0, "\"revision\"")) {
          revision[FNR] = $0
          remaining++
        }
        next
      }
      (FNR in revision) && $0 == revision[FNR] {
        matched++
        remaining--
      }
      END { if (!matched || remaining) exit 1 }
    ' - "$link_record"; then
    printf 'The frozen link record must keep every revision line from LGTM_LINK_BASE in place.\n' >&2
    printf 'A new revision goes on its own line, and that line starts with the comma.\n' >&2
    exit 1
  fi
  # A branch can pass its own tip as the base. The line of revision 1 is also held to the commit
  # that first recorded the freeze, which no base chooses.
  first_record=$(git log --diff-filter=A --format=%H HEAD -- "$link_record" | tail -n 1)
  if [[ -n "$first_record" ]] && ! git show "$first_record:$link_record" | awk '
      FILENAME == "-" {
        if (!at && index($0, "\"revision\"")) {
          at = FNR
          line = $0
        }
        next
      }
      at && FNR == at && $0 == line { kept = 1 }
      END { if (!kept) exit 1 }
    ' - "$link_record"; then
    printf 'The frozen link record must keep the line of revision 1 from the commit that first recorded it.\n' >&2
    exit 1
  fi
fi
