#!/usr/bin/env bash
set +x
set +a
# Tests of the installer that the server hands out to a machine without a checkout (issue 1661).
#
# A local web server stands in for the LGTM Studio server: it serves a copy of
# deploy/install-client.sh with its checksum line filled in, a stand-in client program and the
# service template, as the server's /install/ routes do. Each run fetches the installer with the
# real curl and runs it through bash, as step 1 of "Add machine" shows. Stand-ins cover the service
# managers and the processor name. The home folder and every file sit inside one folder made by
# mktemp -d; nothing here touches the real home folder, a real service manager or Docker.
#
# One PASS or FAIL line is printed for each check, then a count. The exit status is nonzero when a
# check fails.

set -u
set -o pipefail
umask 077
export LC_ALL=C

root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
WORK=$(mktemp -d) || exit 1
WORK=$(cd -- "$WORK" && pwd -P) || exit 1
server_pid=''
cleanup() {
    if [[ -n $server_pid ]]; then kill "$server_pid" 2>/dev/null; wait "$server_pid" 2>/dev/null; fi
    rm -rf -- "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

PASSED=0
FAILED=0
check() {
    local description=$1
    shift
    if "$@" >/dev/null 2>&1; then
        PASSED=$((PASSED + 1))
        printf 'PASS %s\n' "$description"
    else
        FAILED=$((FAILED + 1))
        printf 'FAIL %s\n' "$description"
    fi
}

real_bash=$(command -v bash)
real_python=$(command -v python3)
real_curl=$(command -v curl)
for need in "$real_python" "$real_curl" "$(command -v sha256sum)"; do
    [[ -n $need ]] || { printf 'FAIL a tool the tests need is missing\n'; exit 1; }
done

# The files that the server hands out. The stand-in client answers its version and its run.
served=$WORK/served
mkdir -p "$served/install" || exit 1
cat >"$served/install/lgtm-client-linux-amd64" <<PROGRAM
#!$real_bash
case \${1:-} in
    version) printf '%s\n' 0.0.0-served ;;
    run) exit 0 ;;
    *) exit 2 ;;
esac
PROGRAM
printf 'not the program for this machine\n' >"$served/install/lgtm-client-linux-arm64"
cat >"$served/install/lgtm-act-linux-amd64" <<PROGRAM
#!$real_bash
printf '%s\n' 'act version 0.2.82'
PROGRAM
printf 'not the runner for this machine\n' >"$served/install/lgtm-act-linux-arm64"
printf 'not the runner for this machine\n' >"$served/install/lgtm-act-darwin-arm64"
printf 'not the program for this machine\n' >"$served/install/lgtm-client-darwin-arm64"
cp -- "$root/deploy/lgtm-client.service" "$root/deploy/dev.lgtmstudio.client.plist" "$served/install/" || exit 1

sum() { local s; s=$(sha256sum <"$1") || return 1; printf '%s' "${s%% *}"; }

# serve_installer [program-sum] writes the installer with its checksum line, in the layout that
# the server's clientinstall part writes: name=sum pairs sorted by name. A given sum replaces the
# sum of the program for this machine.
serve_installer() {
    local pairs='' name value
    for name in dev.lgtmstudio.client.plist lgtm-act-darwin-arm64 lgtm-act-linux-amd64 lgtm-act-linux-arm64 \
        lgtm-client-darwin-arm64 lgtm-client-linux-amd64 lgtm-client-linux-arm64 lgtm-client.service; do
        value=$(sum "$served/install/$name") || return 1
        if [[ $name == lgtm-client-linux-amd64 && -n ${1:-} ]]; then value=$1; fi
        pairs+=${pairs:+ }$name=$value
    done
    [[ $(grep -c "^served_sha256=''\$" "$root/deploy/install-client.sh") == 1 ]] || return 1
    sed "s/^served_sha256=''\$/served_sha256='$pairs'/" "$root/deploy/install-client.sh" \
        >"$served/install/lgtm-client.sh"
}

"$real_python" -I -c '
import functools, http.server, sys
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])
handler.func.log_message = lambda *args: None
server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
with open(sys.argv[2], "w") as port:
    port.write(str(server.server_address[1]))
server.serve_forever()
' "$served" "$WORK/port" &
server_pid=$!
for _ in $(seq 50); do [[ -s $WORK/port ]] && break; sleep 0.1; done
[[ -s $WORK/port ]] || { printf 'FAIL the local server did not start\n'; exit 1; }
ADDRESS=http://127.0.0.1:$(<"$WORK/port")

# The stand-ins of the service managers and the processor name.
shims=$WORK/shims
mkdir -p "$shims" || exit 1
cat >"$shims/shim" <<SHIM
#!$real_bash
name=\${0##*/}
printf '%s %s\n' "\$name" "\$*" >>"\$CALLS_LOG"
case \$name in
    uname)
        case \${1:-} in
            -s) printf '%s\n' Linux ;;
            -m) printf '%s\n' "\${SHIM_MACHINE:-x86_64}" ;;
            *) exit 1 ;;
        esac ;;
    systemctl)
        [[ \$* != '--user is-active '* ]] || printf '%s\n' active ;;
    loginctl)
        [[ \${1:-} != show-user ]] || printf '%s\n' yes ;;
esac
exit 0
SHIM
chmod 755 "$shims/shim" || exit 1
for name in uname systemctl loginctl; do ln -s shim "$shims/$name" || exit 1; done
# The local server is the only origin that answers: curl refuses every other address. The address
# of another computer of the network, NETWORK, stands for the local server: its downloads are
# recorded and passed to it. Each call's arguments are recorded, one line for each call.
LOCALHOST=http://localhost:${ADDRESS##*:}
NETWORK=http://studio.example.net:8080
cat >"$shims/curl" <<SHIM
#!$real_bash
printf '%s\n' "\$*" >>"\$CALLS_LOG.curl"
arguments=()
for argument in "\$@"; do
    case \$argument in
        "$NETWORK"/*)
            printf '%s\n' "\$argument" >>"\$CALLS_LOG.network"
            argument=$ADDRESS\${argument#"$NETWORK"} ;;
        *://*)
            if [[ \$argument != "$ADDRESS"/* && \$argument != "$LOCALHOST"/* ]]; then
                printf 'curl %s\n' "\$argument" >>"\$CALLS_LOG.other-origins"
                exit 7
            fi ;;
    esac
    arguments+=("\$argument")
done
exec "$real_curl" "\${arguments[@]}"
SHIM
chmod 755 "$shims/curl" || exit 1

T='' H='' OUT='' RC=0
# run [NAME=value ...] -- [argument ...] fetches the served installer with curl and runs it through
# bash in a fresh home folder, as the command of step 1 does.
run() {
    local -a settings=()
    while (($#)) && [[ $1 != -- ]]; do settings+=("$1"); shift; done
    shift
    T=$(mktemp -d "$WORK/t.XXXXXX") || return 1
    H=$T/home
    # A first install: no program, no runner and no service are present.
    mkdir -p "$H" || return 1
    OUT=$T/out
    RC=0
    (
        cd -- "$T" &&
            "$real_curl" -fsSL "$ADDRESS/install/lgtm-client.sh" |
            env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" ${settings[@]+"${settings[@]}"} \
                "$real_bash" -s -- "$@"
    ) >"$OUT" 2>&1 || RC=$?
}

serve_installer || { printf 'FAIL the served installer could not be written\n'; exit 1; }

run -- --server "$ADDRESS"
check 'the served installer finishes on a machine without a checkout' test "$RC" -eq 0
check 'it installs the program that the server hands out' cmp -s "$H/.local/bin/lgtm-client" "$served/install/lgtm-client-linux-amd64"
check 'it installs the Actions runner that the server hands out' cmp -s "$H/.local/bin/lgtm-act" "$served/install/lgtm-act-linux-amd64"
check 'it asks no origin but the server' test ! -e "$T/calls.log.other-origins"
check 'it names the version of the downloaded program' grep -qx 'installed lgtm-client 0.0.0-served' "$OUT"
check 'it installs the user service for the downloaded program' \
    grep -qx "ExecStart=$H/.local/bin/lgtm-client run --wait-for-join" "$H/.config/systemd/user/lgtm-client.service"
check 'the service names the state folder that lgtm-client join uses' \
    grep -qx "Environment=LGTM_CLIENT_STATE_DIR=$H/.local/state/lgtm-client" "$H/.config/systemd/user/lgtm-client.service"
check 'it enables and starts the service' grep -q '^systemctl --user restart lgtm-client.service$' "$T/calls.log"
check 'it leaves the join to step 2' grep -q 'waits for lgtm-client join' "$OUT"
check 'it leaves no temporary file beside the program' test "$(find "$H/.local/bin" -name 'lgtm-client.*' | wc -l)" -eq 0

serve_installer 0000000000000000000000000000000000000000000000000000000000000000 ||
    { printf 'FAIL the served installer could not be written\n'; exit 1; }
run -- --server "$ADDRESS"
check 'a program that does not match its checksum is refused' test "$RC" -ne 0
check 'the refusal names the checksum' grep -q 'lgtm-client-linux-amd64 from .* did not match the checksum that this installer carries' "$OUT"
check 'the refused program is not installed' test ! -e "$H/.local/bin/lgtm-client"
check 'no service is installed for a refused program' test ! -e "$H/.config/systemd/user/lgtm-client.service"
check 'no temporary file of the refused program stays' test "$(find "$H/.local/bin" -name 'lgtm-client.*' | wc -l)" -eq 0
serve_installer || exit 1

# A proxy that no one answers stands in the environment. Every download from a loopback server
# goes past it, and a download from localhost connects to 127.0.0.1 with the name kept.
dead_proxy=(http_proxy=http://127.0.0.1:9 HTTP_PROXY=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9
    HTTPS_PROXY=http://127.0.0.1:9 ALL_PROXY=http://127.0.0.1:9 all_proxy=http://127.0.0.1:9)
run "${dead_proxy[@]}" -- --server "$ADDRESS"
check 'a numeric loopback server is reached past the proxy variables' test "$RC" -eq 0
check 'every download from it ignores the proxy variables' \
    test "$(grep -c -- "--noproxy \\* " "$T/calls.log.curl")" -eq "$(wc -l <"$T/calls.log.curl")"
run "${dead_proxy[@]}" -- --server "$LOCALHOST"
check 'a localhost server is reached past the proxy variables' test "$RC" -eq 0
check 'it installs the program from localhost' cmp -s "$H/.local/bin/lgtm-client" "$served/install/lgtm-client-linux-amd64"
check 'every download from localhost connects to 127.0.0.1 and ignores the proxy variables' \
    test "$(grep -c -- "--noproxy \\* --resolve localhost:${ADDRESS##*:}:127.0.0.1 " "$T/calls.log.curl")" -eq 3

run SHIM_MACHINE=riscv64 -- --server "$ADDRESS"
check 'a processor that the server hands out no program for is refused' test "$RC" -ne 0
check 'the refusal names the system and processor' grep -q 'hands out no lgtm-client for this system and processor' "$OUT"

run -- --server ftp://studio.example.net:8080
check 'an address of another scheme is refused' test "$RC" -ne 0
check 'the refusal names the address' grep -q 'the address is an http or https address' "$OUT"

# Plain HTTP on the local network is a normal way to host, decided on 2026-12-06.
run -- --server "$NETWORK"
check 'an http address of another computer installs the client' test "$RC" -eq 0
check 'it installs the program from that address' cmp -s "$H/.local/bin/lgtm-client" "$served/install/lgtm-client-linux-amd64"
check 'the program comes from that address' grep -qx "$NETWORK/install/lgtm-client-linux-amd64" "$T/calls.log.network"
check 'no download from that address skips the proxy variables' sh -c '! grep -q -- "--noproxy" "$1"' - "$T/calls.log.curl"

run --
check 'the served installer without an address is refused' test "$RC" -eq 2

T=$(mktemp -d "$WORK/t.XXXXXX") && H=$T/home && mkdir -p "$H" && RC=0
env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" \
    "$real_bash" "$root/deploy/install-client.sh" --server "$ADDRESS" >"$T/out" 2>&1 || RC=$?
check 'a copy in a checkout refuses an address' test "$RC" -ne 0
check 'the refusal names the missing checksums' grep -q 'carries no checksums' "$T/out"
check 'the copy in a checkout downloads nothing' test ! -e "$H/.local/bin/lgtm-client"

printf '%s passed, %s failed\n' "$PASSED" "$FAILED"
((FAILED == 0))
