#!/usr/bin/env bash
set -euo pipefail
[[ $(uname -s) == Linux ]] || exit 0
source "$(dirname -- "$0")/../up.sh"
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
for n in 0 1 2 3; do
    mkdir -p "$root/cpu$n/topology"
    printf '%s,%s\n' "$n" "$((n+4))" > "$root/cpu$n/topology/thread_siblings_list"
done
[[ $(workload_cpus "$root" 0-7) == 1,2,3,5,6,7 ]]
[[ $(workload_cpus "$root" 1-4,6-7) == 1,3,4,7 ]]
[[ -z $(workload_cpus "$root" 0,4) ]]
[[ -z $(workload_cpus "$root" 0-3) ]]
[[ -z $(workload_cpus "$root/missing" 0-7) ]]
