#!/usr/bin/env bash
# Runs Go tests side by side: every top-level test of every named package in its own process, a fixed number of
# processes at a time across the whole set. Each package is compiled once. A test keeps the isolation it has in
# a plain run, because no two tests share a process.
# The tests of a package start as soon as it is compiled. The longest tests of the last run on this machine start
# first, so that none of them begins when the others are done. GO_TEST_POOL_TIMES names the file with those times.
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
# Linking with the race detector needs about one gigabyte for each package, and tests run beside it.
compilers=$(( pool < 12 ? pool : 12 ))
# A test of ten seconds or more starts whole servers and runners. Too many of them at once starve each other, so
# they take at most three of five places, and short tests fill the others.
export GO_TEST_POOL_LONG=$(( pool * 3 / 5 > 0 ? pool * 3 / 5 : 1 ))
# A shell starts a background command with the interrupt signal ignored, and every program below inherits that.
# A test that interrupts a program in a terminal needs the normal reaction.
export GO_TEST_POOL_SIGNALS=
! env --default-signal=INT,QUIT true 2>/dev/null || GO_TEST_POOL_SIGNALS="env --default-signal=INT,QUIT"
# A program with the race detector waits a second before it exits, so that goroutines that are still running can
# reach a race. A report that has begun is always finished. Here every test, and every program that a test starts,
# is a process of its own and would wait. The goroutines that end just after a test need only a moment.
export GORACE=${GORACE:-atexit_sleep_ms=20}
known=${GO_TEST_POOL_TIMES:-${XDG_CACHE_HOME:-$HOME/.cache}/lgtm-studio/go-test-times}

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -- "$work/bin" "$work/out" "$work/schemas"
# The processes of this run share each empty SQLite database with its tables, see storetest/migrated.
export LGTM_TEST_SQLITE_SCHEMAS=$work/schemas
: > "$work/done"
: > "$work/known"
[[ ! -r $known ]] || cp -- "$known" "$work/known"
started=$SECONDS

# One line for each package that has tests: a number, the folder, the import path.
go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}} {{.ImportPath}}{{end}}' "${patterns[@]}" > "$work/listed"
# A module without tests passes, as go test passes it.
grep . "$work/listed" | nl -w1 -s' ' > "$work/packages" || { echo 'ok	no package has tests'; exit 0; }

# xargs puts the words of a line after the fixed words, so the flags travel in the environment. A flag holds no space.
export GO_TEST_POOL_WORK=$work GO_TEST_POOL_RACE=${race[*]:-} GO_TEST_POOL_FLAGS=$*
# Order the packages by their longest known test. A package without a known time comes first: it can hold anything.
awk 'FILENAME == ARGV[1] { if ($1 + 0 > longest[$2]) longest[$2] = $1 + 0; next }
    { print ($3 in longest ? longest[$3] : 1e9), $0 }' "$work/known" "$work/packages" |
    sort -k1,1gr -k2,2n | cut -d' ' -f2- > "$work/ordered"

# Compile each package once, and add its tests to the queue as "seconds number folder test", the longest first.
: > "$work/queue"
: > "$work/long"
compile() {
    xargs -a "$work/ordered" -P "$compilers" -L 1 bash -c '
        set -eo pipefail
        cd -- "$2"
        go test $GO_TEST_POOL_RACE -c -o "$GO_TEST_POOL_WORK/bin/$1.test" . > "$GO_TEST_POOL_WORK/out/build-$1.log" 2>&1 || {
            printf "FAIL\t%s\t[build failed]\n" "$3" >&2; cat -- "$GO_TEST_POOL_WORK/out/build-$1.log" >&2; exit 1; }
        # Every package here has test files, so a missing program is an error and not an empty package.
        [[ -x $GO_TEST_POOL_WORK/bin/$1.test ]] || { printf "FAIL\t%s\t[no test program]\n" "$3" >&2; exit 1; }
        "$GO_TEST_POOL_WORK/bin/$1.test" -test.list "^Test" > "$GO_TEST_POOL_WORK/out/names-$1" 2>&1 || {
            printf "FAIL\t%s\t[the tests could not be listed]\n" "$3" >&2; cat -- "$GO_TEST_POOL_WORK/out/names-$1" >&2; exit 1; }
        awk -v number="$1" -v folder="$2" -v package="$3" "
            FILENAME == ARGV[1] { if (\$2 == package) seconds[\$3] = \$1; next }
            /^Test/ { print (\$1 in seconds ? seconds[\$1] : 9), number, folder, \$1 }" \
            "$GO_TEST_POOL_WORK/known" "$GO_TEST_POOL_WORK/out/names-$1" |
            sort -k1,1gr > "$GO_TEST_POOL_WORK/out/list-$1"
        exec 9> "$GO_TEST_POOL_WORK/lock"
        flock 9
        sort -m -k1,1gr "$GO_TEST_POOL_WORK/queue" "$GO_TEST_POOL_WORK/out/list-$1" > "$GO_TEST_POOL_WORK/queue.new"
        mv -- "$GO_TEST_POOL_WORK/queue.new" "$GO_TEST_POOL_WORK/queue"
    ' _ || touch "$work/broken"
    echo $((SECONDS - started)) > "$work/compiled"
}

status=0
compile &
# Each worker takes the longest waiting test until the queue is empty and nothing is left to compile.
seq "$pool" | xargs -P "$pool" -L 1 bash -c '
    failed=0
    while :; do
        # Read the mark before the queue: a package that ends in between has already added its tests.
        ended=; [[ ! -e $GO_TEST_POOL_WORK/compiled ]] || ended=yes
        exec 9> "$GO_TEST_POOL_WORK/lock"
        flock 9
        # The file named long has one line for each long test that runs. When the places for long tests are
        # taken, the worker takes the longest short test, or waits.
        most=1e9
        (( $(wc -l < "$GO_TEST_POOL_WORK/long") < GO_TEST_POOL_LONG )) || most=10
        at=$(awk -v most="$most" "\$1 + 0 < most + 0 { print NR; exit }" "$GO_TEST_POOL_WORK/queue")
        line= long=
        if [[ -n $at ]]; then
            line=$(sed -n "${at}p" "$GO_TEST_POOL_WORK/queue")
            sed -i "${at}d" "$GO_TEST_POOL_WORK/queue"
            [[ ${line%%[. ]*} -lt 10 ]] || { long=yes; echo x >> "$GO_TEST_POOL_WORK/long"; }
        elif [[ -s $GO_TEST_POOL_WORK/queue ]]; then
            ended=
        fi
        exec 9>&-
        if [[ -z $line ]]; then
            [[ -z $ended ]] || exit $failed
            sleep 0.2
            continue
        fi
        read -r _ number folder name <<< "$line"
        cd -- "$folder"
        # The temporary folder can be in memory too, so a test waits up to two minutes while less than a quarter is free.
        for ((waited = 0; waited < 120; waited++)); do
            awk "/^MemTotal/ {total = \$2} /^MemAvailable/ {free = \$2} END {exit !(free * 4 < total)}" /proc/meminfo 2>/dev/null || break
            sleep 1
        done
        begin=$(date +%s.%N)
        result=ok
        $GO_TEST_POOL_SIGNALS "$GO_TEST_POOL_WORK/bin/$number.test" -test.run "^$name\$" -test.count=1 $GO_TEST_POOL_FLAGS \
            > "$GO_TEST_POOL_WORK/out/$number-$name.log" 2>&1 < /dev/null || result=FAIL
        printf "%.1f %s %s %s %s\n" "$(echo "$(date +%s.%N) - $begin" | awk "{print \$1 - \$3}")" "$result" "$number" \
            "${folder##*/}" "$name" >> "$GO_TEST_POOL_WORK/done"
        [[ $result == ok ]] || failed=1
        if [[ -n $long ]]; then
            exec 9> "$GO_TEST_POOL_WORK/lock"
            flock 9
            sed -i 1d "$GO_TEST_POOL_WORK/long"
            exec 9>&-
        fi
    done
' _ || status=1
wait
[[ ! -e $work/broken ]] || status=1
cat -- "$work"/out/list-* > "$work/tests" 2>/dev/null || : > "$work/tests"
# Every listed test must have a result, or the run is no proof.
if (( $(wc -l < "$work/done") != $(wc -l < "$work/tests") )); then
    printf 'FAIL\tonly %d of %d tests ran\n' "$(wc -l < "$work/done")" "$(wc -l < "$work/tests")"
    status=1
fi

while read -r _ result number _ name; do
    [[ $result == FAIL ]] || continue
    printf -- '--- FAIL: %s (%s)\n' "$name" "$(awk -v n="$number" '$1 == n {print $3}' "$work/packages")"
    tail -n 40 -- "$work/out/$number-$name.log"
done < "$work/done"
# Remember how long each passed test took. A run of a few packages keeps the times of the others.
if mkdir -p -- "$(dirname -- "$known")" 2>/dev/null; then
    awk '
        FILENAME == ARGV[1] { path[$1] = $3; next }
        FILENAME == ARGV[2] { if ($2 == "ok") { print $1, path[$3], $5; fresh[path[$3] " " $5] = 1 } next }
        !(($2 " " $3) in fresh)' "$work/packages" "$work/done" "$work/known" > "$work/remember"
    { cp -- "$work/remember" "$known.$$" && mv -f -- "$known.$$" "$known"; } 2>/dev/null || true
fi
[[ -z $times ]] || sort -rn -- "$work/done" > "$times"
printf 'slowest tests, in seconds:\n'
sort -rn -- "$work/done" | head -n 10 | awk '{print "  " $1, $4 "/" $5}' || true
printf '%s\t%d packages\t%d tests\t%d failed\tcompile %ds\ttotal %ds\n' "$([[ $status == 0 ]] && echo ok || echo FAIL)" \
    "$(wc -l < "$work/packages")" "$(wc -l < "$work/tests")" "$(grep -c ' FAIL ' "$work/done" || true)" \
    "$(cat "$work/compiled")" "$((SECONDS - started))"
exit "$status"
