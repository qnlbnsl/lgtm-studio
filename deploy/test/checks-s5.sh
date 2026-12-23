#!/usr/bin/env bash

s5_fixture_open() {
    # The mounted files in the candidate checkout must be readable by container users.
    umask 022
    sprint4_fixture_open "$s5_root" "$1" || return 1
    # Keep the allocation trap until selection and ownership checks have passed.
    umask 077
    sprint4_select 4
}

s5_owned() {
    [[ ${s4_commit:-} == "$s5_commit" && ${s4_tree:-} == "${s4_candidate:-}" &&
        ${s4_port:-} =~ ^[0-9]{1,5}$ && $s4_port != 8787 && $s4_port != 8788 &&
        ${s4_https_port:-} =~ ^[0-9]{1,5}$ && $s4_https_port != 8787 && $s4_https_port != 8788 &&
        $s4_https_port != "$s4_port" ]] &&
        ((10#$s4_port >= 1 && 10#$s4_port <= 65535)) &&
        ((10#$s4_https_port >= 1 && 10#$s4_https_port <= 65535)) &&
        [[ -f $s4_dir/objects && -O $s4_dir/objects && ! -L $s4_dir/objects ]] &&
        s4_selected_settings &&
        s4_source_clean >/dev/null 2>&1 &&
        s4_inventory selected "$1" 2>/dev/null
}

s5_restart() {
    s5_owned running && s5_fixture_action restart ||
        s4_fail 'The private Sprint 5 server could not be restarted.'
}

s5_discover() {
    sprint4_fixture_run curl -q --silent --fail --max-time 5 \
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \
        --data-binary '{}' "$1" |
        jq -es 'length == 1 and (.[0] | .product == "lgtm-studio" and .contract == 3
            and .sample != true
            and (.services | type == "array" and index("lgtm.v1.ProjectService") != null))' \
            >/dev/null 2>&1
}

s5_fixture_action() {
    local deadline images image
    case $1 in
        start)
            # The store images must be available locally before the launcher can start them.
            images=$(s4_model | jq -er '
                [.services.postgres.image, .services.openbao.image] |
                select(all(.[]; type == "string" and test("@sha256:[0-9a-f]{64}$"))) | .[]
            ' 2>/dev/null) || return 1
            while IFS= read -r image; do
                "$s4_docker" image inspect "$image" >/dev/null 2>&1 || return 1
            done <<<"$images"

            sprint4_fixture_run bash "$s4_candidate/deploy/up.sh" >/dev/null 2>&1
            ;;
        discover)
            s5_discover "$2"
            ;;
        driver)
            s5_driver "$2" "$3"
            ;;
        restart)
            sprint4_fixture_run docker compose restart server >/dev/null 2>&1 || return 1
            deadline=$((SECONDS + 90))
            while s5_owned running; do
                s5_discover "$LGTM_S5_ORIGIN/lgtm.v1.SessionService/GetServer" && return 0
                ((SECONDS < deadline)) || break
                sleep 1
            done
            return 1
            ;;
        cleanup)
            sprint4_fixture_close
            ;;
        *) return 2 ;;
    esac
}

s5_cutover_receipt() {
    local reason
    reason=$(python3 - "$1" "$s5_commit" "${s4_dir:-}" "${4:-}" \
        3<<<"${2:-}" 4<<<"${3:-}" 2>/dev/null <<'PY'
import json
import os
from pathlib import Path
import re
import secrets
import stat
import sys

STAGED, FINAL = "cutover.json.staged", "cutover.json"


class Refused(Exception):
    pass


def require(condition, reason=None):
    if not condition:
        raise Refused(reason)


def unique_fields(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "secret-field")
        result[key] = value
    return result


def check_fields(record, fields):
    require(isinstance(record, dict))
    require(not (record.keys() - fields.keys()), "secret-field")
    require(not (fields.keys() - record.keys()), "missing-field")
    for name, field in fields.items():
        if isinstance(field, dict):
            check_fields(record[name], field)


def count(value):
    return type(value) is int and 0 <= value < (1 << 63)


def field(record, path):
    for name in path.split("."):
        record = record[name]
    return record


def observed_welcome(phase, revision):
    require(type(phase["join"]["status"]) is int and phase["join"]["status"] == 0)
    opens = set()
    for frame in phase["relay"]:
        if frame["action"] != "forwarded":
            continue
        if frame["frame"] not in ("open", "welcome"):
            continue
        connection, stream = frame["connection_id"], frame["stream_id"]
        require(type(connection) is int and connection > 0 and isinstance(stream, str) and stream)
        identity = (connection, stream, frame.get("machine_id"))
        if type(frame["link_revision"]) is not int or frame["link_revision"] != revision:
            continue
        if frame["direction"] == "up" and frame["frame"] == "open":
            opens.add(identity)
        if frame["direction"] == "down" and frame["frame"] == "welcome" and identity in opens:
            return {"welcome_revision": frame["link_revision"]}
    raise Refused(None)


def validated_record(commit, shape):
    with os.fdopen(3) as evidence:
        records = json.load(evidence)
    require(isinstance(records, list) and len(records) == 1)
    admission = json.loads(records[0], object_pairs_hook=unique_fields)
    check_fields(admission, shape["fields"])
    fixed = shape["fixed"]
    revision = admission["link_revision"]
    welcome = admission["welcome"]
    require(admission["candidate_commit"] == commit, "commit")
    require(count(revision) and revision == fixed["link_revision"], "revision")
    require(admission["refusal"] == fixed["refusal"], "refusal")
    require(count(welcome["link_revision"]) and welcome["link_revision"] == fixed["welcome"]["link_revision"],
            "welcome-revision")
    # The ordering pairs come from the shared shape, whose refusals give each pair one sentence.
    for name, lowers in shape["above"].items():
        value = field(admission, name)
        for lower in lowers:
            bound = field(admission, lower)
            require(count(value) and count(bound) and value > bound, "report-below-mark")

    with os.fdopen(4) as evidence:
        certificate = json.load(evidence, object_pairs_hook=unique_fields)
    require(certificate["candidate_commit"] == commit, "commit")
    rotated = certificate["rotated"]
    status, refusal = rotated["join"]["status"], rotated["join"]["refusal"]
    forwarded = rotated["forwarded_requests"]
    require(type(status) is int and status > 0, "rotated-joined")
    require(refusal == "certificate_key_mismatch", "rotated-refusal")
    require(type(forwarded) is int and forwarded == 0, "forwarded-count")
    require(rotated["relay"] == [], "forwarded-relay")
    admission["certificate"] = {
        "initial": observed_welcome(certificate["initial"], revision),
        "rotated": {"refusal": refusal, "forwarded_requests": forwarded},
        "restored": observed_welcome(certificate["restored"], revision),
    }
    return admission


def open_receipt_directory(path, create, private, parent=None):
    if create:
        try:
            os.mkdir(path, mode=0o700, dir_fd=parent)
        except FileExistsError:
            pass
    directory = os.open(path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=parent)
    try:
        info = os.fstat(directory)
        # Clearing a stale receipt is also safe in a read-only-to-others directory.
        disallowed = 0o077 if private else 0o022
        require(info.st_uid == os.geteuid() and not (info.st_mode & disallowed))
    except (OSError, Refused):
        os.close(directory)
        raise
    return directory


def private_file(fd):
    info = os.fstat(fd)
    require(stat.S_ISREG(info.st_mode) and info.st_uid == os.geteuid() and not info.st_mode & 0o077)


def flush_directory():
    directory = os.open(".", os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(directory)
    finally:
        os.close(directory)


def make_private_parents(path):
    # Each folder created above the base is closed to others whatever the caller's mask.
    missing = []
    while not os.path.lexists(path):
        missing.append(path)
        path = path.parent
    for folder in reversed(missing):
        try:
            os.mkdir(folder, mode=0o700)
        except FileExistsError:
            pass


# The driver keeps the record under a staging name. Only the end of a run whose
# teardown passed renames it to the final name, so a run that never finished
# leaves nothing that reads as a pass.
def save_receipt(record):
    temporary = "cutover-" + secrets.token_hex(16) + ".tmp"
    fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w") as output:
            private_file(output.fileno())
            json.dump(record, output, indent=2)
            output.write("\n")
            output.flush()
            os.fsync(output.fileno())
        os.replace(temporary, STAGED)
        flush_directory()
    finally:
        Path(temporary).unlink(missing_ok=True)


def promote_receipt():
    staged = os.open(STAGED, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        private_file(staged)
        os.fsync(staged)
    finally:
        os.close(staged)
    os.replace(STAGED, FINAL)
    flush_directory()


def update_receipt(action, commit, fixture_dir, record):
    base = Path(os.environ.get("LGTM_S5_RECEIPT_DIR") or
                Path.home() / ".local/state/lgtm-studio/sprint5-receipts")
    create = action == "write"
    try:
        if create:
            destination = (base / commit).resolve()
            require(Path(fixture_dir).resolve() not in (destination, *destination.parents))
            make_private_parents(base.parent)
        base_fd = open_receipt_directory(base, create, action != "clear")
        try:
            commit_fd = open_receipt_directory(commit, create, action != "clear", base_fd)
        finally:
            os.close(base_fd)
        try:
            # Keep subsequent operations anchored to the checked directory.
            os.fchdir(commit_fd)
        finally:
            os.close(commit_fd)
        if create:
            save_receipt(record)
        elif action == "promote":
            promote_receipt()
        else:
            for name in (FINAL, STAGED):
                Path(name).unlink(missing_ok=True)
    except FileNotFoundError:
        if action != "clear":
            raise


action, commit, fixture_dir, shape_path = sys.argv[1:]
refusals = {}
try:
    require(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", commit))
    if action in ("clear", "promote"):
        update_receipt(action, commit, fixture_dir, None)
    else:
        require(action == "write")
        with open(shape_path) as shape_file:
            shape = json.load(shape_file)
        refusals = shape["refusals"]
        update_receipt(action, commit, fixture_dir, validated_record(commit, shape))
except Refused as error:
    if error.args[0] in refusals:
        print(refusals[error.args[0]])
    sys.exit(1)
except (OSError, ValueError, TypeError, KeyError):
    sys.exit(1)
PY
    ) || {
        if [[ -n $reason ]]; then s4_fail "$reason"; fi
        return 1
    }
}

# This runs inside the driver's subshell and ends it.
s5_certificate_refused() {
    printf '%s\n' "$1" >&2
    s4_fail 'The private Sprint 5 certificate proof did not pass.'
    exit 1
}

# The driver runs Go with GOTOOLCHAIN=local, which refuses a module that names a newer Go.
s5_go_current() {
    local required installed part
    local -a need have
    required=$(awk '$1 == "go" && NF == 2 {print $2; exit}' "$s4_candidate/go.mod" 2>/dev/null) &&
        installed=$(cd / && GOTOOLCHAIN=local GOFLAGS='' GOWORK=off go env GOVERSION 2>/dev/null) &&
        [[ $required =~ ^[0-9]+(\.[0-9]+){0,2}$ && $installed =~ ^go([0-9]+(\.[0-9]+){0,2}) ]] ||
        { s4_fail 'The installed Go version could not be compared with the candidate go.mod.'; return 1; }
    installed=${BASH_REMATCH[1]}
    IFS=. read -ra need <<<"$required"
    IFS=. read -ra have <<<"$installed"
    for part in 0 1 2; do
        ((10#${have[part]:-0} == 10#${need[part]:-0})) && continue
        ((10#${have[part]:-0} > 10#${need[part]:-0})) && return 0
        s4_fail "The installed Go $installed is older than Go $required, which the candidate go.mod names."
        return 1
    done
}

s5_driver() (
    local mode=$1 completion=$2 test_name admission_records certificate_observation='' certificate_reason=''
    local cutover_shape=${BASH_SOURCE[0]%/*}/../../src/server/integration/link/testdata/s5-cutover-receipt.json receipt_prefix=''
    local -a required
    export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOWORK=off GOFLAGS=
    unset LGTM_TEST_POSTGRES

    case $mode in
        cutover)
            # Each refused step is named. The error output of the proof stays in the owned
            # fixture folder, and only its fixed step sentences are shown.
            source "$s4_candidate/deploy/test/sprint4-certificate.sh" >/dev/null 2>&1 ||
                s5_certificate_refused 'The certificate proof of the candidate could not be loaded.'
            s5_owned running ||
                s5_certificate_refused 'The private Sprint 5 stack changed before the certificate proof.'
            certificate_observation=$(certificate_live_on_fixture 2>"$s4_dir/certificate-errors") ||
                s5_certificate_refused "$(grep -Ex 'The certificate proof stopped at the step [a-z]+\.' \
                    "$s4_dir/certificate-errors" 2>/dev/null ||
                    printf '%s\n' 'The certificate proof stopped before it named a step.')"
            off_loopback_certificate_pin >/dev/null 2>&1 ||
                s5_certificate_refused "${certificate_reason:-The certificate observation was refused.}"
            jq -e --arg commit "$s5_commit" '.candidate_commit == $commit' \
                <<<"$certificate_observation" >/dev/null 2>&1 ||
                s5_certificate_refused 'The certificate observation names another candidate commit.'
            printf '%s\n' \
                'The initial trusted key received an authenticated revision 7 Welcome.' \
                'The wrong key was refused before any application call was forwarded.' \
                'The restored trusted key received an authenticated revision 7 Welcome.'
            test_name=$(jq -er '.test' "$cutover_shape" 2>/dev/null) &&
                receipt_prefix=$(jq -er '.output_prefix' "$cutover_shape" 2>/dev/null) || exit 1
            required=("$test_name")
            ;;
        candidate)
            test_name=TestSprintFiveDeployed
            required=("$test_name" "$test_name/HTTPS" "$test_name/Lead" "$test_name/AdapterDigest")
            ;;
        *) exit 1 ;;
    esac

    export LGTM_S5_ORIGIN="http://127.0.0.1:$s4_port"
    # The website over HTTPS and the root that the launcher copied out of the web server.
    export LGTM_S5_HTTPS_ORIGIN="https://127.0.0.1:$s4_https_port"
    export LGTM_S5_HTTPS_ROOT="$s4_state/web-root.crt"
    export LGTM_S5_CANDIDATE_COMMIT="$s5_commit" LGTM_S5_OWNERSHIP_RECORD="$s4_dir/objects"
    export LGTM_S5_RESTART="$s4_dir/restart-server"
    export s5_commit s5_launcher s4_commit
    export s5_tool_path=$PATH
    cat >"$LGTM_S5_RESTART" <<'SH' || exit 1
#!/usr/bin/env bash
set +x
set -u -o pipefail
export PATH=$s5_tool_path
source "$s4_library" && source "$s5_launcher" && s5_restart
SH
    chmod 0700 "$LGTM_S5_RESTART" || exit 1

    admission_records=$(
        s5_owned running &&
        sprint4_fixture_run bash -c '
            cd -- "$S4_CANDIDATE_ROOT" &&
                exec go test -mod=readonly -count=1 -timeout 20m -json -run "^$1\$" ./src/server/integration/link
        ' bash "$test_name" 2>/dev/null |
        jq -c --arg test "$test_name" --arg mode "$mode" --arg prefix "$receipt_prefix" '
            select(.Test == $test or (.Test // "" | startswith($test + "/"))) |
            if .Action == "run" or .Action == "pass" or .Action == "skip" or .Action == "fail" then
                {Test, Action}
            elif $mode == "cutover" and .Test == $test and .Action == "output" and
                (.Output | type == "string" and startswith($prefix)) then
                {receipt: (.Output | ltrimstr($prefix))}
            else empty end
        ' 2>/dev/null |
        jq -ces --args '
            . as $events |
            select(all($ARGS.positional[]; . as $name |
                [$events[] | select(.Test == $name) | .Action] == ["run", "pass"]) and
                all($events[]; .Action != "skip" and .Action != "fail")) |
            [$events[] | select(has("receipt")) | .receipt]
        ' "${required[@]}" 2>/dev/null
    ) ||
        { s4_fail 'The private Sprint 5 driver did not execute and pass its required tests.'; exit 1; }

    if [[ $mode == cutover ]]; then
        s5_cutover_receipt write "$admission_records" "$certificate_observation" "$cutover_shape" || exit 1
    fi
    printf 'Executed and passed %s\n' "${required[@]}"
    printf '%s\n' "$s5_commit" >"$completion"
)

s5_finish() {
    local status=$1
    trap - EXIT
    trap '' HUP INT TERM
    # Teardown checks the reserved resources even when the driver changed the source.
    if ! [[ -f $s4_dir/objects && -O $s4_dir/objects && ! -L $s4_dir/objects ]] ||
        ! s4_inventory selected available 2>/dev/null || ! s5_fixture_action cleanup; then
        s4_fail 'The private Sprint 5 stack could not be cleaned up.' || :
        status=1
    fi
    if ((status == 0)) && [[ $mode == cutover ]] && ! s5_cutover_receipt promote; then
        s4_fail 'The private Sprint 5 cutover receipt could not be put in place.' || :
        status=1
    fi
    if ((status != 0)) && [[ $mode == cutover ]] && ! s5_cutover_receipt clear; then
        s4_fail 'The private Sprint 5 cutover receipt could not be removed.' || :
        status=1
    fi
    exit "$status"
}

s5_launch() (
    local s5_commit=$1 mode=$2 completion result trailing
    [[ $mode == cutover || $mode == candidate ]] || return 2
    if [[ $mode == cutover ]]; then
        s5_cutover_receipt clear ||
            { s4_fail 'The private Sprint 5 stack could not be verified.'; return 1; }
    fi
    s5_fixture_open "$s5_commit" && s5_owned available ||
        { s4_fail 'The private Sprint 5 stack could not be verified.'; return 1; }
    trap 's5_finish "$?"' EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM

    s5_go_current || return 1
    s5_fixture_action start ||
        { s4_fail 'The private Sprint 5 stack could not be started.'; return 1; }
    s5_owned running &&
        s5_fixture_action discover "http://127.0.0.1:$s4_port/lgtm.v1.SessionService/GetServer" ||
        { s4_fail 'The private Sprint 5 website could not be discovered.'; return 1; }

    completion=$s4_dir/sprint5-complete
    [[ ! -e $completion && ! -L $completion ]] &&
        s5_owned running && s5_fixture_action driver "$mode" "$completion" ||
        { s4_fail 'The private Sprint 5 driver did not finish.'; return 1; }
    [[ -f $completion && -O $completion && ! -L $completion ]] && {
        IFS= read -r result && [[ $result == "$s5_commit" ]] &&
            ! IFS= read -r trailing && [[ -z $trailing ]]
    } <"$completion" ||
        s4_fail 'The private Sprint 5 driver did not leave a completion result.'
)

s5_git_path_read_only() {
    python3 - "$1" 2>/dev/null <<'PY'
import os
import sys

sys.exit(not (os.statvfs(sys.argv[1]).f_flag & os.ST_RDONLY))
PY
}

s5_trusted_git_entry() {
    local path=$1 metadata owner permissions
    s5_git_path_read_only "$path" && return 0
    [[ $EUID != 0 ]] || return 1
    metadata=$(stat -c '%u %a' -- "$path" 2>/dev/null) ||
        metadata=$(stat -f '%u %Lp' "$path" 2>/dev/null) || return 1
    read -r owner permissions <<<"$metadata"
    [[ $owner == 0 && $permissions =~ ^[0-7]{1,4}$ && ! -w $path ]] &&
        (( (8#$permissions & 022) == 0 ))
}

# Walk each component as the runner's checkout inspection does, including link targets.
s5_trusted_git_executable() {
    local pending=${1#/} path=/ next part target links=0
    s5_trusted_git_entry / || return 1
    while [[ -n $pending ]]; do
        part=${pending%%/*}
        if [[ $pending == */* ]]; then pending=${pending#*/}; else pending=; fi
        case $part in
            ''|.) continue ;;
            ..) path=${path%/*}; path=${path:-/}; continue ;;
        esac
        next=${path%/}/$part
        if [[ -L $next ]]; then
            ((++links <= 40)) || return 1
            target=$(readlink -- "$next" 2>/dev/null && printf '.') || return 1
            target=${target%$'\n.'}
            [[ -n $target && $target != *[$'\r\n']* ]] || return 1
            [[ $target != /* ]] || path=/
            pending=$target/$pending
        else
            [[ -e $next ]] && s5_trusted_git_entry "$next" || return 1
            [[ -z $pending || -d $next ]] || return 1
            path=$next
        fi
    done
    [[ -f $path && -x $path ]]
}

s5_smoke_git_dir() (
    local tool_path=${LGTM_SMOKE_GIT_DIR:-}
    local -a entries
    tool_path=${tool_path%/}
    [[ $tool_path == /* && $tool_path != *[:$'\r\n']* ]] || return 1
    s5_trusted_git_executable "$tool_path/git" || return 1
    unset GLOBIGNORE
    set +f
    shopt -u failglob
    shopt -s dotglob nullglob
    entries=("$tool_path"/*)
    [[ ${#entries[@]} == 1 && ${entries[0]} == "$tool_path/git" ]] || return 1
    printf '%s\n' "$tool_path"
)

# Prepare the environment array used by the smoke scripts for each runner process.
s5_runner_environment() {
    local state=$1 area tool_path
    if ! tool_path=$(s5_smoke_git_dir); then
        printf '%s\n' 'The smoke check requires a trusted Git-only directory.'
        return 1
    fi
    area=$(mktemp -d "$scratch/runner-env.XXXXXXXX" 2>/dev/null) &&
        mkdir -p -- "$area"/{home,config/claude,config/codex,tmp} 2>/dev/null || {
        printf '%s\n' 'The private runner environment could not be prepared.'
        return 1
    }

    fixture_env=(
        "HOME=$area/home" "XDG_CONFIG_HOME=$area/config"
        "CLAUDE_CONFIG_DIR=$area/config/claude" "CODEX_HOME=$area/config/codex"
        "TMPDIR=$area/tmp" "PATH=$tool_path" "LC_ALL=C" "GIT_CONFIG_NOSYSTEM=1"
        "${runner_state_variable:-LGTM_RUNNER_STATE_DIR}=$state"
    )
}

s5_main() {
    local mode=candidate commit test_dir
    local s5_root s5_launcher
    test_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P) || return 2
    if [[ $# == 1 && $1 == --assertions ]]; then
        exec bash "$test_dir/checks-s5-assertions-test.sh"
    fi
    if [[ $# == 2 && $1 == --cutover ]]; then
        mode=cutover
        shift
    fi
    if [[ $# != 1 || -z $1 || $1 == -* ]]; then
        printf '%s\n' 'Usage: checks-s5.sh --assertions | [--cutover] <candidate-commit>' >&2
        return 2
    fi

    s5_root=$(CDPATH='' cd -- "$test_dir/../.." && pwd -P) &&
        s5_launcher=$s5_root/deploy/test/checks-s5.sh &&
        source "$s5_root/deploy/test/sprint4-fixture.sh" &&
        commit=$(s4_git -C "$s5_root" rev-parse --verify --end-of-options "$1^{commit}" 2>/dev/null) ||
        { printf '%s\n' 'The candidate commit could not be resolved.' >&2; return 1; }
    s5_launch "$commit" "$mode"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    set +x
    set -u -o pipefail
    s5_main "$@"
fi
