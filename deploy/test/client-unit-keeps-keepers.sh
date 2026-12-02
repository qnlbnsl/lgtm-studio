#!/usr/bin/env bash
set +x
set +a
# A check of item s1-surv-X1 on the user's own systemd manager: the kill mode of the client's unit
# keeps an agent's keeper when the service restarts or stops.
#
# The check starts a transient user service of its own name with the kill mode of the unit file,
# deploy/lgtm-client.service unless another file is named. The service's main process stands in
# for the client. It starts a stand-in keeper in a session of its own, as the client does, and
# waits. The check restarts the service, then stops it, and the keeper must live through both.
# It never touches lgtm-client.service. It ends the keeper and its own service at the end.
#
# Usage: deploy/test/client-unit-keeps-keepers.sh [unit file]
# The exit status is 0 when the keeper lived, 1 when it was killed, and 2 when the check could
# not run.

set -u
set -o pipefail
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
unit_file=${1:-$root/deploy/lgtm-client.service}

skip() {
    printf 'SKIP %s\n' "$1"
    exit 2
}

[[ $(uname -s) == Linux ]] || skip 'the check needs Linux'
command -v systemd-run >/dev/null 2>&1 || skip 'systemd-run is missing'
systemctl --user show-environment >/dev/null 2>&1 || skip 'this user has no systemd user manager'
[[ -r $unit_file ]] || skip "the unit file $unit_file cannot be read"

# The unit's kill mode, or the manager's default when the unit names none.
kill_mode=$(sed -n 's/^KillMode=//p' "$unit_file" | tail -n 1)
properties=(--property=Type=exec --property=TimeoutStopSec=10)
[[ -z $kill_mode ]] || properties+=(--property="KillMode=$kill_mode")

work=$(mktemp -d) || skip 'a scratch folder could not be made'
name=lgtm-keeper-check-$$-$RANDOM.service
keeper_pid=''

cleanup() {
    if [[ -n $keeper_pid ]] && kill -0 "$keeper_pid" 2>/dev/null; then
        kill "$keeper_pid" 2>/dev/null
    fi
    # Every process left in the check's own service, which a kill mode of process leaves behind.
    systemctl --user kill --kill-whom=all "$name" >/dev/null 2>&1
    systemctl --user stop "$name" >/dev/null 2>&1
    systemctl --user reset-failed "$name" >/dev/null 2>&1
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# The stand-in client starts one keeper, in a session of its own, only on its first start. It is a
# file, because systemd expands the dollar signs of a command line.
cat >"$work/client.sh" <<'CLIENT' || skip 'the stand-in client could not be written'
work=$1
if [[ ! -e $work/keeper.pid ]]; then
    setsid bash -c 'printf "%s\n" "$$" >"$1.tmp" && mv -- "$1.tmp" "$1" && exec sleep 600' _ "$work/keeper.pid" &
fi
printf '%s\n' "$$" >>"$work/client.pids"
exec sleep 600
CLIENT

wait_for() { # <seconds> <command...>
    local deadline=$((SECONDS + $1))
    shift
    until "$@"; do
        ((SECONDS < deadline)) || return 1
        sleep 0.2
    done
}
alive() { [[ -n $keeper_pid ]] && kill -0 "$keeper_pid" 2>/dev/null; }
clients_started() { [[ $(wc -l <"$work/client.pids" 2>/dev/null) -ge $1 ]]; }

systemd-run --user --quiet --unit="$name" "${properties[@]}" \
    "$(command -v bash)" "$work/client.sh" "$work" >/dev/null 2>&1 || skip 'the transient user service could not start'
wait_for 10 test -s "$work/keeper.pid" || skip 'the stand-in keeper did not start'
keeper_pid=$(<"$work/keeper.pid")
wait_for 10 clients_started 1 || skip 'the stand-in client did not start'

status=0
systemctl --user restart "$name" >/dev/null 2>&1 || skip 'the transient user service could not restart'
wait_for 10 clients_started 2 || skip 'the stand-in client did not start again'
if alive; then
    printf 'PASS a restart of the service keeps the keeper (KillMode=%s)\n' "${kill_mode:-default}"
else
    printf 'FAIL a restart of the service killed the keeper (KillMode=%s)\n' "${kill_mode:-default}"
    status=1
fi

systemctl --user stop "$name" >/dev/null 2>&1
sleep 1
if alive; then
    printf 'PASS a stop of the service keeps the keeper (KillMode=%s)\n' "${kill_mode:-default}"
else
    printf 'FAIL a stop of the service killed the keeper (KillMode=%s)\n' "${kill_mode:-default}"
    status=1
fi
exit "$status"
