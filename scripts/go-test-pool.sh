#!/usr/bin/env bash
# Runs Go tests side by side: every top-level test of every named package in its own process, a fixed number of
# processes at a time across the whole set. Each package is compiled once. A test keeps the isolation it has in
# a plain run, because no two tests share a process.
# Usage: scripts/go-test-pool.sh [-p processes] [-race] [-times file] <package pattern ...> [-- flag of the test binary ...]
set -euo pipefail

capacity=$(nproc)
pool=$capacity
race=()
times=
while [[ $# -gt 0 ]]; do
    case $1 in
        -p) pool=$2; shift 2 ;;
        -race) race=(-race); shift ;;
        -times) times=$2; shift 2 ;;
        *) break ;;
    esac
done
patterns=()
while [[ $# -gt 0 && $1 != -- ]]; do patterns+=("$1"); shift; done
[[ $# -eq 0 ]] || shift
if [[ ${#patterns[@]} -eq 0 || ! $pool =~ ^[1-9][0-9]*$ ]]; then
    printf 'Usage: %s [-p processes] [-race] [-times file] <package pattern ...> [-- flag of the test binary ...]\n' \
        "${0##*/}" >&2
    exit 2
fi

(( pool <= capacity )) || pool=$capacity
compilers=$(( pool < 8 ? pool : 8 ))

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -- "$work/bin" "$work/out"
: > "$work/done"
started=$SECONDS

# One line for each package that has tests: a number, the folder, the import path.
go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}} {{.ImportPath}}{{end}}' "${patterns[@]}" > "$work/listed"
# A module without tests passes, as go test passes it.
grep . "$work/listed" | nl -w1 -s' ' > "$work/packages" || { echo 'ok	no package has tests'; exit 0; }

# xargs puts the words of a line after the fixed words, so the flags travel in the environment. A flag holds no space.
export GO_TEST_POOL_WORK=$work GO_TEST_POOL_RACE=${race[*]:-} GO_TEST_POOL_FLAGS=$*
# Compile each package once, and list its tests as "number folder test".
xargs -a "$work/packages" -P "$compilers" -L 1 bash -c '
    cd -- "$2"
    go test $GO_TEST_POOL_RACE -c -o "$GO_TEST_POOL_WORK/bin/$1.test" . > "$GO_TEST_POOL_WORK/out/build-$1.log" 2>&1 || {
        printf "FAIL\t%s\t[build failed]\n" "$3"; cat -- "$GO_TEST_POOL_WORK/out/build-$1.log"; exit 1; }
    [[ -x $GO_TEST_POOL_WORK/bin/$1.test ]] || exit 0
    "$GO_TEST_POOL_WORK/bin/$1.test" -test.list "^Test" | grep "^Test" |
        while read -r name; do printf "%s %s %s\n" "$1" "$2" "$name"; done > "$GO_TEST_POOL_WORK/out/list-$1"
' _ || { printf 'FAIL\tthe packages did not compile\n'; exit 1; }
cat -- "$work"/out/list-* > "$work/tests" 2>/dev/null || : > "$work/tests"
compiled=$((SECONDS - started))

status=0
xargs -a "$work/tests" -P "$pool" -L 1 bash -c '
    number=$1 folder=$2 name=$3
    cd -- "$folder"
    # The temporary folder can be in memory too, so a test waits up to two minutes while less than a quarter is free.
    for ((waited = 0; waited < 120; waited++)); do
        awk "/^MemTotal/ {total = \$2} /^MemAvailable/ {free = \$2} END {exit !(free * 4 < total)}" /proc/meminfo 2>/dev/null || break
        sleep 1
    done
    begin=$(date +%s.%N)
    result=ok
    "$GO_TEST_POOL_WORK/bin/$number.test" -test.run "^$name\$" -test.count=1 $GO_TEST_POOL_FLAGS \
        > "$GO_TEST_POOL_WORK/out/$number-$name.log" 2>&1 || result=FAIL
    printf "%.1f %s %s %s %s\n" "$(echo "$(date +%s.%N) - $begin" | awk "{print \$1 - \$3}")" "$result" "$number" \
        "${folder##*/}" "$name" >> "$GO_TEST_POOL_WORK/done"
    [[ $result == ok ]]
' _ || status=1

while read -r _ result number _ name; do
    [[ $result == FAIL ]] || continue
    printf -- '--- FAIL: %s (%s)\n' "$name" "$(awk -v n="$number" '$1 == n {print $3}' "$work/packages")"
    tail -n 40 -- "$work/out/$number-$name.log"
done < "$work/done"
[[ -z $times ]] || sort -rn -- "$work/done" > "$times"
printf 'slowest tests, in seconds:\n'
sort -rn -- "$work/done" | head -n 10 | awk '{print "  " $1, $4 "/" $5}' || true
printf '%s\t%d packages\t%d tests\t%d failed\tcompile %ds\ttotal %ds\n' "$([[ $status == 0 ]] && echo ok || echo FAIL)" \
    "$(wc -l < "$work/packages")" "$(wc -l < "$work/tests")" "$(grep -c ' FAIL ' "$work/done" || true)" \
    "$compiled" "$((SECONDS - started))"
exit "$status"
