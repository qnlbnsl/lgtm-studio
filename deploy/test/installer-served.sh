#!/usr/bin/env bash
set +x
set +a
# Tests of the installer that the server hands out to a machine without a checkout (issue 1661).
#
# A local web server stands in for the LGTM Studio server: it serves a copy of
# deploy/install-runner.sh with its checksum line filled in, a stand-in client program and the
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
cat >"$served/install/lgtm-runner-linux-amd64" <<PROGRAM
#!$real_bash
case \${1:-} in
    version) printf '%s\n' 0.0.0-served ;;
    join)
        printf '%s %s %s\n' "\$0" "\$*" "\$LGTM_RUNNER_STATE_DIR" >>"\$CALLS_LOG.join"
        [[ \${invitation:-} != lgtm1_* && -p /dev/fd/0 ]] || exit 2
        IFS= read -r token || exit 2
        builtin printf '%s' "\$token" | sha256sum >"\$CALLS_LOG.digest"
        # Even a failing join that echoes the input must leave the terminal free of secrets.
        printf '%s\n' "\$token" >&2
        [[ -z \${FAIL_JOIN:-} ]] || exit 1
        mkdir -p "\$LGTM_RUNNER_STATE_DIR" && printf 'joined\n' >"\$LGTM_RUNNER_STATE_DIR/identity.json" ;;
    run) exit 0 ;;
    *) exit 2 ;;
esac
PROGRAM
printf 'not the program for this machine\n' >"$served/install/lgtm-runner-linux-arm64"
cat >"$served/install/lgtm-act-linux-amd64" <<PROGRAM
#!$real_bash
printf '%s\n' 'act version 0.2.82'
PROGRAM
printf 'not the runner for this machine\n' >"$served/install/lgtm-act-linux-arm64"
printf 'not the runner for this machine\n' >"$served/install/lgtm-act-darwin-arm64"
printf 'not the program for this machine\n' >"$served/install/lgtm-runner-darwin-arm64"
cp -- "$root/deploy/lgtm-runner.service" "$root/deploy/dev.lgtmstudio.runner.plist" "$served/install/" || exit 1

sum() { local s; s=$(sha256sum <"$1") || return 1; printf '%s' "${s%% *}"; }

# serve_installer [program-sum] writes the installer with its checksum line, in the layout that
# the server's runnerinstall part writes: name=sum pairs sorted by name. A given sum replaces the
# sum of the program for this machine.
serve_installer() {
    local pairs='' name value
    for name in dev.lgtmstudio.runner.plist lgtm-act-darwin-arm64 lgtm-act-linux-amd64 lgtm-act-linux-arm64 \
        lgtm-runner-darwin-arm64 lgtm-runner-linux-amd64 lgtm-runner-linux-arm64 lgtm-runner.service; do
        value=$(sum "$served/install/$name") || return 1
        if [[ $name == lgtm-runner-linux-amd64 && -n ${1:-} ]]; then value=$1; fi
        pairs+=${pairs:+ }$name=$value
    done
    [[ $(grep -c "^served_sha256=''\$" "$root/deploy/install-runner.sh") == 1 ]] || return 1
    sed "s/^served_sha256=''\$/served_sha256='$pairs'/" "$root/deploy/install-runner.sh" \
        >"$served/install/lgtm-runner.sh"
}

# Keep the temporary private key outside the folder served by the fixture.
cert=$WORK/leaf.crt
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
    -subj '/CN=studio.example.test' -addext 'subjectAltName=IP:127.0.0.1' \
    -addext 'basicConstraints=critical,CA:FALSE' -addext 'extendedKeyUsage=serverAuth' \
    -out "$cert" -keyout "$WORK/leaf.key" >/dev/null 2>&1 || exit 1
pin=sha256//$(openssl x509 -in "$cert" -pubkey -noout | openssl pkey -pubin -outform DER |
    openssl dgst -sha256 -binary | openssl base64 -A) || exit 1
"$real_python" -I -c '
import functools, http.server, ssl, sys, threading
handler = functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])
handler.func.log_message = lambda *args: None
server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
secure = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(sys.argv[3], sys.argv[4])
secure.socket = ctx.wrap_socket(secure.socket, server_side=True)
threading.Thread(target=secure.serve_forever, daemon=True).start()
with open(sys.argv[2], "w") as port:
    print(server.server_address[1], secure.server_address[1], file=port)
server.serve_forever()
' "$served" "$WORK/port" "$cert" "$WORK/leaf.key" &
server_pid=$!
for _ in $(seq 50); do [[ -s $WORK/port ]] && break; sleep 0.1; done
[[ -s $WORK/port ]] || { printf 'FAIL the local server did not start\n'; exit 1; }
read -r http_port https_port <"$WORK/port"
ADDRESS=http://127.0.0.1:$http_port
SECURE=https://127.0.0.1:$https_port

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
            -s) printf '%s\n' "\${SHIM_OS:-Linux}" ;;
            -m) printf '%s\n' "\${SHIM_MACHINE:-x86_64}" ;;
            *) exit 1 ;;
        esac ;;
    systemctl)
        [[ \$* != '--user is-active '* ]] || printf '%s\n' active ;;
    loginctl)
        [[ \${1:-} != show-user ]] || printf '%s\n' "\${SHIM_LINGER:-yes}" ;;
    launchctl)
        printf 'state = running\n' ;;
    stat)
        if [[ \$1 == -f ]]; then exec /usr/bin/stat -c '%u %a' -- "\$3"; fi
        exec /usr/bin/stat "\$@" ;;
esac
exit 0
SHIM
chmod 755 "$shims/shim" || exit 1
for name in node npm uname systemctl loginctl sudo launchctl stat; do ln -s shim "$shims/$name" || exit 1; done
# The local server is the only origin that answers: curl refuses every other address. A name of the
# local network, studio.example.test, stands for the same server over plain HTTP. Each call's
# arguments are recorded, one line for each call.
LAN=http://studio.example.test:${ADDRESS##*:}
cat >"$shims/curl" <<SHIM
#!$real_bash
printf '%s\n' "\$*" >>"\$CALLS_LOG.curl"
for argument in "\$@"; do
    case \$argument in
        *://*)
            if [[ \$argument != "$ADDRESS"/* && \$argument != "$LAN"/* && \$argument != "$SECURE"/* ]]; then
                printf 'curl %s\n' "\$argument" >>"\$CALLS_LOG.other-origins"
                exit 7
            fi ;;
    esac
done
exec "$real_curl" --disable --noproxy '*' --resolve "studio.example.test:${ADDRESS##*:}:127.0.0.1" "\$@"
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
            "$real_curl" --disable --noproxy '*' -fsSL "$ADDRESS/install/lgtm-runner.sh" |
            env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" ${settings[@]+"${settings[@]}"} \
                "$real_bash" -s -- "$@"
    ) >"$OUT" 2>&1 || RC=$?
}

serve_installer || { printf 'FAIL the served installer could not be written\n'; exit 1; }

run SHIM_LINGER=no -- --server "$ADDRESS"
check 'the served installer never requests privilege changes' test -z "$(grep -E '^(sudo |loginctl enable-linger )' "$T/calls.log")"
check 'the served installer finishes on a machine without a checkout' test "$RC" -eq 0
check 'it installs the program that the server hands out' cmp -s "$H/.local/bin/lgtm-runner" "$served/install/lgtm-runner-linux-amd64"
check 'it installs the Actions runner that the server hands out' cmp -s "$H/.local/bin/lgtm-act" "$served/install/lgtm-act-linux-amd64"
check 'it asks no origin but the server' test ! -e "$T/calls.log.other-origins"
check 'it names the version of the downloaded program' grep -qx 'installed lgtm-runner 0.0.0-served' "$OUT"
check 'it installs the user service for the downloaded program' \
    grep -qx "ExecStart=$H/.local/bin/lgtm-runner run --wait-for-join" "$H/.config/systemd/user/lgtm-runner.service"
check 'the service names the state folder that lgtm-runner join uses' \
    grep -qx "Environment=LGTM_RUNNER_STATE_DIR=$H/.local/state/lgtm-runner" "$H/.config/systemd/user/lgtm-runner.service"
check 'it enables and starts the service' grep -q '^systemctl --user restart lgtm-runner.service$' "$T/calls.log"
check 'it leaves the join to step 2' grep -q 'waits for lgtm-runner join' "$OUT"
check 'it leaves no temporary file beside the program' test "$(find "$H/.local/bin" -name 'lgtm-runner.*' | wc -l)" -eq 0

serve_installer 0000000000000000000000000000000000000000000000000000000000000000 ||
    { printf 'FAIL the served installer could not be written\n'; exit 1; }
run -- --server "$ADDRESS"
check 'a program that does not match its checksum is refused' test "$RC" -ne 0
check 'the refusal names the checksum' grep -q 'lgtm-runner-linux-amd64 from .* did not match the checksum that this installer carries' "$OUT"
check 'the refused program is not installed' test ! -e "$H/.local/bin/lgtm-runner"
check 'no service is installed for a refused program' test ! -e "$H/.config/systemd/user/lgtm-runner.service"
check 'no temporary file of the refused program stays' test "$(find "$H/.local/bin" -name 'lgtm-runner.*' | wc -l)" -eq 0
serve_installer || exit 1

# A proxy may serve the site under a prefix with brackets, which curl reads as they are only with
# --globoff (review round 1 of the four decisions, finding 4).
mkdir -p "$served/lab[blue]" && ln -s ../install "$served/lab[blue]/install" || exit 1
run -- --server "$ADDRESS/lab[blue]"
check 'a server under a bracketed prefix is taken as given' test "$RC" -eq 0
check 'it installs the program from under that prefix' cmp -s "$H/.local/bin/lgtm-runner" "$served/install/lgtm-runner-linux-amd64"

run SHIM_MACHINE=riscv64 -- --server "$ADDRESS"
check 'a processor that the server hands out no program for is refused' test "$RC" -ne 0
check 'the refusal names the system and processor' grep -q 'hands out no lgtm-runner for this system and processor' "$OUT"

# The owner decided on 2026-12-06 that a server on the local network over plain HTTP is a normal
# way to host, so the installer takes the address as it is given.
run -- --server "$LAN"
check 'an http address of another computer is taken as given' test "$RC" -eq 0
check 'it installs the program from that address' cmp -s "$H/.local/bin/lgtm-runner" "$served/install/lgtm-runner-linux-amd64"
check 'every download names that address' \
    test "$(grep -c -- " $LAN/install/" "$T/calls.log.curl")" -eq 3

run --
check 'the served installer without an address is refused' test "$RC" -eq 2

run -- --server "$LAN" --enroll --cacert "$cert" --pinnedpubkey "$pin"
check 'a pinned install refuses plain HTTP' grep -q 'HTTPS address' "$OUT"
run -- --server "$SECURE" --enroll --cacert "$cert"
check 'an absent public key pin cannot downgrade an install' grep -q 'HTTPS address' "$OUT"
run -- --server "$SECURE" --enroll --pinnedpubkey "$pin"
check 'an absent certificate cannot downgrade an install' grep -q 'HTTPS address' "$OUT"
run -- --server "$SECURE" --enroll --cacert "$cert" --pinnedpubkey 'sha256//bad'
check 'a malformed public key pin is refused before downloading' grep -q 'HTTPS address' "$OUT"

T=$(mktemp -d "$WORK/t.XXXXXX") && H=$T/home && mkdir -p "$H" && RC=0
env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" \
    "$real_bash" "$root/deploy/install-runner.sh" --server "$ADDRESS" >"$T/out" 2>&1 || RC=$?
check 'a copy in a checkout refuses an address' test "$RC" -ne 0
check 'the refusal names the missing checksums' grep -q 'carries no checksums' "$T/out"
check 'the copy in a checkout downloads nothing' test ! -e "$H/.local/bin/lgtm-runner"

# The command from Machines runs the checked installer as a file. A private pseudo-terminal
# supplies a synthetic invitation after the prompt and records everything the user would see.
enroll() {
    OUT=$T/out
    RC=0
    env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" invitation=unused \
        SHIM_LINGER=no SHIM_OS="$1" SHIM_MACHINE="$2" FAIL_JOIN="${4:-}" \
        "$real_python" -I - "$real_bash" -x "$served/install/lgtm-runner.sh" \
        --server "${5:-$LAN}" --enroll --platform "$3" "${@:6}" >"$OUT" 2>&1 <<'PY' || RC=$?
import errno, os, pty, signal, sys
signal.alarm(15)
pid, tty = pty.fork()
if not pid:
    os.execv(sys.argv[1], sys.argv[1:])
seen = b""
sent = False
while True:
    try:
        data = os.read(tty, 4096)
    except OSError as e:
        if e.errno != errno.EIO:
            raise
        break
    if not data:
        break
    sys.stdout.buffer.write(data)
    seen += data
    if not sent and b"(input hidden): " in seen:
        os.write(tty, b"lgtm1_" + b"z" * 50 + b"\n")
        sent = True
sys.exit(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
PY
}

fresh_home() {
    T=$(mktemp -d "$WORK/t.XXXXXX") || exit 1
    H=$T/home
    mkdir -p "$H" || exit 1
}

for platform in linux-arm64 darwin-arm64; do
    cp "$served/install/lgtm-runner-linux-amd64" "$served/install/lgtm-runner-$platform" || exit 1
    cp "$served/install/lgtm-act-linux-amd64" "$served/install/lgtm-act-$platform" || exit 1
done
serve_installer || exit 1
synthetic=lgtm1_$(printf 'z%.0s' {1..50})
expected=$(printf '%s' "$synthetic" | sha256sum)
for platform in linux-amd64 linux-arm64 darwin-arm64; do
    fresh_home
    case $platform in
        linux-amd64) enroll Linux x86_64 "$platform" ;;
        linux-arm64) enroll Linux aarch64 "$platform" ;;
        darwin-arm64) enroll Darwin arm64 "$platform" ;;
    esac
    check "$platform installs and joins" test "$RC" -eq 0
    check "$platform asks for approval" grep -q 'Approve this client' "$OUT"
    check "$platform checks the selected program" grep -q "/install/lgtm-runner-$platform$" "$T/calls.log.curl"
    check "$platform joins with the installed binary and state folder" grep -Fxq \
        "$H/.local/bin/lgtm-runner join $LAN - $H/.local/state/lgtm-runner" "$T/calls.log.join"
    check "$platform receives the exact invitation from the pipe" grep -Fxq "$expected" "$T/calls.log.digest"
    check "$platform leaves no invitation in downloads, logs, output, arguments or files" \
        test -z "$(grep -rlF "$synthetic" "$T" "$served")"
    check "$platform avoids privilege changes" test -z "$(grep -E '^(sudo |loginctl enable-linger )' "$T/calls.log")"
done

fresh_home
enroll Linux x86_64 linux-amd64 '' "$SECURE" --cacert "$cert" --pinnedpubkey "$pin"
check 'a pinned self-signed HTTPS server installs and joins' test "$RC" -eq 0
check 'all three downloads require the certificate and pin' \
    test "$(grep -Fc -- "--proto =https --cacert $cert --pinnedpubkey $pin " "$T/calls.log.curl")" -eq 3
check 'the installed client joins the HTTPS address' grep -Fq " join $SECURE - " "$T/calls.log.join"
fresh_home
enroll Linux x86_64 linux-amd64 '' "$SECURE" --cacert "$cert" --pinnedpubkey "sha256//$(printf 'A%.0s' {1..43})="
check 'a trusted certificate with a wrong public key pin fails the download' grep -q 'could not be downloaded' "$OUT"
check 'a wrong pin leaves no installed program' test ! -e "$H/.local/bin/lgtm-runner"

fresh_home
enroll Linux x86_64 linux-arm64
check 'a different platform stops before installation' test "$RC" -ne 0
check 'a different platform downloads no programs' test ! -e "$T/calls.log.curl"

fresh_home
RC=0
env -i HOME="$H" PATH="$shims:/usr/bin:/bin" CALLS_LOG="$T/calls.log" \
    "$real_python" -I -c 'import os, sys; os.setsid(); os.execv(sys.argv[1], sys.argv[1:])' \
    "$real_bash" "$served/install/lgtm-runner.sh" --server "$LAN" --enroll </dev/null >"$T/out" 2>&1 || RC=$?
check 'enrollment without a terminal is refused' test "$RC" -ne 0
check 'the refusal explains how to enter the invitation' grep -q 'in a terminal' "$T/out"
check 'the refusal comes before downloading a program' test ! -e "$T/calls.log.curl"

fresh_home
enroll Linux x86_64 linux-amd64 fail
check 'a refused join reports failure' test "$RC" -ne 0
check 'the join failure names the remedy' grep -q 'Check the server address and invitation' "$OUT"
check 'a refused join does not echo the invitation' test -z "$(grep -rlF "$synthetic" "$T")"
enroll Linux x86_64 linux-amd64
check 'a failed join can be retried' test "$RC" -eq 0
printf 'existing identity\n' >"$H/.local/state/lgtm-runner/identity.json" || exit 1
printf 'existing binary\n' >"$H/.local/bin/lgtm-runner" || exit 1
enroll Linux x86_64 linux-amd64
check 'a second enrollment stops before the prompt' grep -q 'already has an enrollment' "$OUT"
check 'the existing enrollment is unchanged' grep -qx 'existing identity' "$H/.local/state/lgtm-runner/identity.json"
check 'the existing client is unchanged' grep -qx 'existing binary' "$H/.local/bin/lgtm-runner"

printf '%s passed, %s failed\n' "$PASSED" "$FAILED"
((FAILED == 0))
