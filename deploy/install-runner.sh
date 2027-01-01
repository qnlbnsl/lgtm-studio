#!/usr/bin/env bash
set +x
set +a
set -u
umask 077
export LC_ALL=C

# The server fills this line in when it hands the installer out: the SHA-256 of each file that the
# installer then downloads from the same server. A copy in a checkout keeps it empty and builds the
# runner from the checkout (issue 1661).
served_sha256=''

fail() {
    printf '%s\n' "$1" >&2
    exit 1
}

# Compose runs in the folder that the installer was started from, so it can find stacks that were
# started directly through Compose with a relative COMPOSE_FILE or a local .env file.
compose() {
    if [[ -n ${COMPOSE_FILE:-} ]]; then
        (cd -- "$caller_dir" && docker compose "$@") 2>/dev/null
    else
        (cd -- "$caller_dir" && docker compose -f "$repo/deploy/compose.yaml" "$@") 2>/dev/null
    fi
}

get_server() {
    local response body
    response=$(curl --disable --silent --noproxy '*' --max-time 5 \
        --header 'Content-Type: application/json' --header 'Connect-Protocol-Version: 1' \
        --data-binary @- --write-out $'\n%{http_code}' \
        "$address/lgtm.v1.SessionService/GetServer" <<< '{}') || return 1
    [[ ${response##*$'\n'} == 200 ]] || return 1
    body=${response%$'\n'*}
    jq -e -s 'length == 1 and (.[0] | .product == "lgtm-studio"
        and (.contract | type == "number" and . > 0))' \
        <<< "$body" >/dev/null 2>&1
}

safe_absolute_path() {
    [[ $1 == /* && $1 =~ ^[a-zA-Z0-9._/+@-]+$ ]]
}

check_install_folder() {
    local folder='' remaining=${1#/} part info owner mode
    case $1/ in
        */../*|*/./*) fail "Use an absolute folder without dot components: $1." ;;
    esac
    while [[ -n $remaining ]]; do
        part=${remaining%%/*}
        if [[ $remaining == */* ]]; then remaining=${remaining#*/}; else remaining=''; fi
        [[ -n $part ]] || continue
        folder+=/$part
        [[ ! -L $folder ]] || fail "The installation folder $folder must not be a symbolic link."
        [[ -e $folder ]] || return 0
        [[ -d $folder ]] || fail "The installation path $folder must be a directory."
        if [[ $os == Darwin ]]; then
            info=$(stat -f '%u %OLp' "$folder") || fail "Could not check $folder."
        else
            info=$(stat -c '%u %a' -- "$folder") || fail "Could not check $folder."
        fi
        read -r owner mode <<< "$info"
        [[ $owner == 0 || $owner == "$EUID" ]] && [[ $mode =~ ^[0-7]{3,4}$ ]] ||
            fail "The installation folder $folder must belong to this user or root."
        # A root-owned sticky ancestor protects each checked child from other users.
        if (( (8#$mode & 0022) != 0 )) &&
            { [[ $owner != 0 || -z ${remaining//\//} ]] || (( (8#$mode & 01000) == 0 )); }; then
            fail "The installation folder $folder must not be writable by its group or other users."
        fi
    done
}

# The service's search path keeps the absolute entries that a service file can carry. An empty or
# relative entry would name a folder relative to the service's working folder.
service_path() {
    local entry result='' separator='' remaining=${PATH:-}: node node_folder
    while [[ -n $remaining ]]; do
        entry=${remaining%%:*}
        remaining=${remaining#*:}
        if safe_absolute_path "$entry"; then
            result+=$separator$entry
            separator=:
        fi
    done
    # Resolve a relative node entry against the installing shell's folder. A version manager
    # can also name its selected bin folder even when that folder is absent from PATH.
    node=$(CDPATH= cd -- "$caller_dir" && type -P node) || node=''
    if [[ -z $node ]] && safe_absolute_path "${NVM_BIN:-}" && [[ -f $NVM_BIN/node && -x $NVM_BIN/node ]]; then
        node=$NVM_BIN/node
    fi
    if [[ -n $node ]]; then
        [[ $node == /* ]] || node=$caller_dir/$node
        node_folder=${node%/*}
        if safe_absolute_path "$node_folder" && [[ :$result: != *:"$node_folder":* ]]; then
            result+=$separator$node_folder
        fi
    fi
    printf '%s' "$result"
}

# Keep capture dependencies separate from any repository or global npm install.
install_capture() {
    local runtime=${bin%/*}/lgtm-ui
    local PATH="$PATH"
    PATH=$(service_path)
    if ! type -P node >/dev/null || ! type -P npm >/dev/null; then
        printf '%s\n' 'Skipping interface capture. Install Node.js and npm and rerun the installer to enable it.' >&2
        return 0
    fi
    # Other trusted installations may also be available to the runner.
    if ! node --permission --disallow-code-generation-from-strings -e '
        const z = require("node:zlib");
        if (!z.createZstdCompress || !z.zstdCompressSync || !z.zstdDecompressSync) process.exit(1)
    ' >/dev/null 2>&1; then
        printf '%s\n' 'Drawing imports need Node.js with Zstandard support. Provide Node.js 24 or later on the runner.' >&2
    fi
    check_install_folder "$runtime"
    (
        mkdir -p -- "$runtime" && cd -- "$runtime" || exit 1
        export PATH PLAYWRIGHT_BROWSERS_PATH="$runtime/browsers"
        local cli="$runtime/node_modules/playwright/cli.js"
        npm install --prefix "$runtime" --ignore-scripts --no-audit --no-fund --save-exact @playwright/test@1.64.1 &&
            node "$cli" install chromium || exit 1
        if [[ $os == Linux ]]; then
            install_capture_linux "$cli" || exit 1
        fi
    ) || printf '%s\n' 'Interface capture is unavailable. Check the installation log and rerun the installer to enable it.' >&2
}

install_capture_linux() {
    local cli=$1 browser
    browser=$(node -p "require('@playwright/test').chromium.executablePath()") || return 1
    # Avoid a system package transaction on machines that already have the libraries.
    if [[ -x $browser ]] && command -v ldd >/dev/null && ldd "$browser" 2>&1 | grep -q 'not found'; then
        if type -P apt-get >/dev/null; then
            node "$cli" install-deps chromium || return 1
        else
            printf 'Install the missing browser libraries listed by ldd %q.\n' "$browser" >&2
            return 1
        fi
    fi
    # Ubuntu restricts user namespaces for unprofiled executables. Use the
    # distribution browser with its own profile and keep Chromium sandboxed.
    if [[ -x $browser && -r /proc/sys/kernel/apparmor_restrict_unprivileged_userns &&
          $(</proc/sys/kernel/apparmor_restrict_unprivileged_userns) == 1 &&
          ! -x /usr/bin/chromium-browser && ! -x /usr/bin/chromium && ! -x /snap/bin/chromium &&
          ! -x /opt/google/chrome/chrome ]]; then
        if [[ -f /etc/os-release ]] && grep -q '^ID=ubuntu$' /etc/os-release && type -P sudo >/dev/null; then
            sudo apt-get install -y chromium-browser || return 1
        else
            printf '%s\n' 'Install a system Chromium package with a working browser sandbox for interface capture.' >&2
            return 1
        fi
    fi
}

cleanup() {
    if [[ -n $tmp_bin ]]; then rm -f -- "$tmp_bin"; fi
    if [[ -n $tmp_unit ]]; then rm -f -- "$tmp_unit"; fi
    if [[ -n $tmp_settings ]]; then rm -f -- "$tmp_settings"; fi
    if [[ -n $tmp_act_archive ]]; then rm -f -- "$tmp_act_archive"; fi
    if [[ -n $tmp_act_bin ]]; then rm -f -- "$tmp_act_bin"; fi
    if [[ -n $tmp_template ]]; then rm -f -- "$tmp_template"; fi
    if [[ -n $install_lock ]]; then rmdir -- "$install_lock"; fi
}

replace_file() {
    if [[ $os == Darwin ]]; then
        [[ ! -d $2 ]] && mv -f -- "$1" "$2"
    else
        mv -fT -- "$1" "$2"
    fi
}

sha256_of() {
    local sum
    if [[ $os == Darwin ]]; then
        sum=$(shasum -a 256 <"$1") || return 1
    else
        sum=$(sha256sum <"$1") || return 1
    fi
    printf '%s' "${sum%% *}"
}

# A served installer downloads a file from the server that served it, and keeps it only when it
# matches the checksum that the installer carries.
download() {
    local name=$1 output=$2 pair want='' sum
    for pair in $served_sha256; do
        if [[ ${pair%%=*} == "$name" ]]; then want=${pair#*=}; fi
    done
    [[ $want =~ ^[0-9a-f]{64}$ ]] || fail "This installer carries no checksum for $name."
    curl --disable --silent --show-error --fail --globoff "${download_options[@]}" --max-time 300 \
        --output "$output" "$server/install/$name" || fail "$name could not be downloaded from $server."
    sum=$(sha256_of "$output") || fail "$name could not be checked."
    [[ $sum == "$want" ]] || fail "$name from $server did not match the checksum that this installer carries."
}

# The server hands out the runner for these systems and processors.
runner_platform() {
    local arch
    arch=$(uname -m 2>/dev/null) || return 1
    case "$os/$arch" in
        Linux/x86_64 | Linux/amd64) printf '%s' linux-amd64 ;;
        Linux/aarch64 | Linux/arm64) printf '%s' linux-arm64 ;;
        Darwin/arm64) printf '%s' darwin-arm64 ;;
        *) return 1 ;;
    esac
}

# A served installer takes the pinned runner from the server that served it, never from GitHub. The
# server's image fetched it with the pins of deploy/act.sha256, and the installer checks it against
# the checksum it carries.
install_served_act() {
    local sum
    if [[ -f $act_bin && -x $act_bin ]] && sum=$(sha256_of "$act_bin") &&
        [[ " $served_sha256 " == *" lgtm-act-$platform=$sum "* ]]; then
        return 0
    fi
    tmp_act_bin=$(mktemp -- "${act_bin}.XXXXXX") ||
        fail 'A temporary file for the Actions runner could not be created.'
    download "lgtm-act-$platform" "$tmp_act_bin"
    chmod 0755 "$tmp_act_bin" &&
        replace_file "$tmp_act_bin" "$act_bin" || fail 'The Actions runner could not be installed.'
    tmp_act_bin=''
}

# The installed runner finds its pinned runner beside its own program. deploy/act.sha256 pins the
# release archive of each platform in the layout of sha256sum, and the server's image reads the same
# file (deploy/server.Dockerfile).
install_act() {
    local arch digest='' path='' sum name checksum archive version
    arch=$(uname -m) || fail 'The processor for the Actions runner could not be identified.'
    case $arch in
        amd64) arch=x86_64 ;;
        aarch64) arch=arm64 ;;
    esac
    archive=act_${os}_${arch}.tar.gz
    while read -r sum name; do
        if [[ $name == v*/"$archive" && $sum =~ ^[0-9a-f]{64}$ ]]; then digest=$sum path=$name; fi
    done <"$repo/deploy/act.sha256" || fail 'The pins of the Actions runner could not be read.'
    [[ -n $digest ]] || fail 'The Actions runner is unavailable for this processor.'
    version=${path%%/*}
    version=${version#v}
    if [[ -x $act_bin && $(ACT_DISABLE_VERSION_CHECK=1 "$act_bin" --version 2>/dev/null) == "act version $version" ]]; then
        return 0
    fi
    tmp_act_archive=$(mktemp -- "${act_bin}.archive.XXXXXX") ||
        fail 'A temporary file for the Actions runner archive could not be created.'
    tmp_act_bin=$(mktemp -- "${act_bin}.XXXXXX") ||
        fail 'A temporary file for the Actions runner could not be created.'
    curl --disable --silent --show-error --fail --location --max-time 120 \
        --output "$tmp_act_archive" "https://github.com/nektos/act/releases/download/$path" ||
        fail 'The pinned Actions runner could not be downloaded.'
    if [[ $os == Darwin ]]; then
        checksum=$(shasum -a 256 <"$tmp_act_archive") || fail 'The Actions runner archive could not be checked.'
    else
        checksum=$(sha256sum <"$tmp_act_archive") || fail 'The Actions runner archive could not be checked.'
    fi
    [[ ${checksum%% *} == "$digest" ]] || fail 'The Actions runner archive did not match its pinned checksum.'
    tar -xOzf "$tmp_act_archive" act >"$tmp_act_bin" &&
        chmod 0755 "$tmp_act_bin" &&
        replace_file "$tmp_act_bin" "$act_bin" || fail 'The Actions runner could not be installed.'
    tmp_act_bin=''
}

usage() {
    printf '%s\n' 'Usage: deploy/install-runner.sh [--remove | [--server ADDRESS [--enroll [--platform PLATFORM] [--cacert FILE --pinnedpubkey sha256//PIN]]] [--repositories-folder PATH] [--agent-env NAME]... [--agent-limit N]]' >&2
    exit 2
}

# The runner refuses these names in agent_environment, and so does the installer: the search
# path, the home folder, and LGTM Studio's, the harnesses' and the model providers' own variables.
check_agent_env_name() {
    local name=$1
    [[ $name =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] ||
        fail "--agent-env $name: a name is a letter or an underscore, then letters, digits or underscores."
    case $name in
        PATH | HOME | LGTM_* | CLAUDE_* | CODEX_* | ANTHROPIC_* | OPENAI_*)
            fail "--agent-env $name: the runner keeps this variable away from its agents." ;;
    esac
    # The installer sees only exported variables, and jq reads them without the installer's own.
    jq -n -e --arg name "$name" '$ENV | has($name)' >/dev/null 2>&1 ||
        fail "--agent-env $name: this shell has no exported variable $name."
    jq -n -e --arg name "$name" '$ENV[$name] | utf8bytelength <= 4096' >/dev/null 2>&1 ||
        fail "--agent-env $name: the value is longer than 4096 bytes."
}

# The settings keep what an option does not change, so that an update keeps the folder of the
# repositories, the agent limit and the agents' variables.
save_settings() {
    local settings=$state_dir/settings.json base env_names='[]'
    tmp_settings=$(mktemp -- "${settings}.XXXXXX" 2>/dev/null) ||
        fail 'A temporary runner settings file could not be created.'
    if [[ -e $settings || -L $settings ]]; then
        base=$(jq -e -s 'select(length == 1) | .[0] | select(type == "object" and .version == 1)' \
            "$settings" 2>/dev/null) || fail 'The runner settings could not be updated.'
    else
        base='{"version": 1}'
    fi
    # The values come from the environment, so that no value appears in a command line.
    if (( ${#agent_env_names[@]} > 0 )); then
        env_names=$(printf '%s\n' "${agent_env_names[@]}" | jq -R . | jq -s -c .) ||
            fail 'The runner settings could not be prepared.'
    fi
    jq -e --arg folder "$repositories_folder" --arg limit "$agent_limit" --argjson names "$env_names" '
        (if $folder != "" then .repositories_folder = $folder else . end)
        | (if $limit != "" then .agent_limit = ($limit | tonumber) else . end)
        | (if ($names | length) > 0 then
            .agent_environment = ((.agent_environment // {}) +
                ($names | map({key: ., value: $ENV[.]}) | from_entries))
          else . end)
        | select((.agent_environment // {}) | type == "object")
    ' <<< "$base" >"$tmp_settings" 2>/dev/null || fail 'The runner settings could not be updated.'
    jq -e '(.agent_environment // {}) | length <= 32' "$tmp_settings" >/dev/null 2>&1 ||
        fail '--agent-env: agent_environment may hold at most 32 names.'
    replace_file "$tmp_settings" "$settings" 2>/dev/null || fail 'The runner settings could not be saved.'
    tmp_settings=''
}

manage_unit() {
    systemctl --user "$@" >/dev/null 2>&1 ||
        fail "systemctl --user $1 lgtm-runner.service failed."
}

# A stop of the runner leaves its agents running in their keepers. The removal therefore stops the
# runner, so that it starts no agent, and then ends every agent of the machine with the installed
# program. When an agent could not be ended, the program and the service file stay, so that a
# second removal can end it.
end_agents() {
    local dir
    [[ -x $bin ]] || return 0
    if [[ -e $unit_file ]]; then
        if [[ $os == Darwin ]]; then
            dir=$(launch_agent_state_dir 2>/dev/null) || dir=''
        else
            dir=$(sed -n 's/^Environment=LGTM_RUNNER_STATE_DIR=//p' "$unit_file" 2>/dev/null | tail -n 1) ||
                dir=''
        fi
    else
        dir=${LGTM_RUNNER_STATE_DIR:-$HOME/.local/state/lgtm-runner}
    fi
    safe_absolute_path "$dir" || fail 'The state folder of the installed runner could not be read.'
    LGTM_RUNNER_STATE_DIR=$dir "$bin" end-agents ||
        fail 'Some agents of this machine could not be ended. The runner is stopped, and its program and service stay; run install-runner.sh --remove again.'
}

remove_runner() {
    if ! systemctl --user disable --now lgtm-runner.service >/dev/null 2>&1 &&
        [[ -e $unit_file ]]; then
        fail 'systemctl --user disable lgtm-runner.service failed.'
    fi
    end_agents
    rm -rf -- "${bin%/*}/lgtm-ui" || fail 'The capture runtime could not be removed.'
    rm -f -- "$unit_file" "$bin" "$act_bin" 2>/dev/null ||
        fail 'The installed program or user service could not be removed.'
    manage_unit daemon-reload
    printf '%s\n' 'Removed the lgtm-runner user service and program and kept its state.'
}

bootout_launch_agent() {
    if ! launchctl bootout "$launch_target" >/dev/null 2>&1 &&
        launchctl print "$launch_target" >/dev/null 2>&1; then
        fail 'launchctl bootout dev.lgtmstudio.runner failed.'
    fi
}

remove_launch_agent() {
    bootout_launch_agent
    end_agents
    rm -rf -- "${bin%/*}/lgtm-ui" || fail 'The capture runtime could not be removed.'
    rm -f -- "$unit_file" "$bin" "$act_bin" 2>/dev/null ||
        fail 'The installed program or launch agent could not be removed.'
    printf '%s\n' 'Removed the lgtm-runner launch agent and program and kept its state.'
}

launch_agent_state_dir() {
    # plutil reads every layout of an agent file, binary included. Without it, read the XML layout
    # that this installer writes.
    local value
    if value=$(plutil -extract EnvironmentVariables.LGTM_RUNNER_STATE_DIR raw -o - "$unit_file" 2>/dev/null) &&
        [[ -n $value ]]; then
        printf '%s\n' "$value"
        return 0
    fi
    awk '
        /<key>EnvironmentVariables<\/key>/, /<\/dict>/ {
            if ($0 ~ /^[[:blank:]]*<key>LGTM_RUNNER_STATE_DIR<\/key>[[:blank:]]*$/ && getline > 0) {
                if ($0 ~ /^[[:blank:]]*<string>[^<]*<\/string>[[:blank:]]*$/) {
                    sub(/^[[:blank:]]*<string>/, "")
                    sub(/<\/string>[[:blank:]]*$/, "")
                    print
                }
                exit
            }
        }
    ' "$unit_file"
}

build_version() {
    local commit changes version=0.0.0-dev
    if commit=$(git rev-parse HEAD 2>/dev/null) && [[ $commit =~ ^[0-9a-f]{12,}$ ]]; then
        version=0.0.0-${commit:0:12}
        if changes=$(git --no-optional-locks status --porcelain 2>/dev/null) &&
            [[ -n $changes ]]; then
            version+=-dirty
        fi
    fi
    printf '%s' "$version"
}

join_stack() {
    local token join_output
    export -n token join_output

    # The final dot lets Bash preserve newlines while capturing the command's output.
    token=$(compose exec -T server lgtm-server join-token --hosts-server && printf '.') ||
        fail "The server's join-token command returned no token."
    token=${token%.}
    token=${token%$'\n'}
    [[ $token =~ ^lgtm1_[a-zA-Z0-9_-]+$ ]] ||
        fail "The server's join-token command returned no token."
    unset BASH_REMATCH

    local join_failed=0
    # Bash can put a here-string in a temporary file.
    # Probe with dummy data and keep the line within the minimum atomic pipe write size.
    if (( ${#token} < 512 )) && [[ -p /dev/fd/0 ]] 2>/dev/null <<< "${token//?/x}"; then
        if ! join_output=$(LGTM_RUNNER_STATE_DIR="$state_dir" "$tmp_bin" join "$address" - <<< "$token" 2>&1); then
            join_failed=1
        fi
    elif ! join_output=$(builtin printf '%s\n' "$token" |
        LGTM_RUNNER_STATE_DIR="$state_dir" "$tmp_bin" join "$address" - 2>&1); then
        join_failed=1
    fi

    if (( join_failed )); then
        join_output=${join_output//"$token"/[redacted]}
        unset token
        if [[ -n $join_output ]]; then printf '%s\n' "$join_output" >&2; fi
        fail 'lgtm-runner could not join the server.'
    fi
    unset token
}

# The installed service waits for join to publish its identity. The runner locks
# its state and checks again before saving, even if another join races this one.
join_invitation() {
    local invitation
    export -n invitation
    IFS= read -r -s -p 'Paste the invitation from Machines and press Enter (input hidden): ' invitation </dev/tty ||
        fail 'Could not read an invitation from the terminal.'
    printf '\n' >&2
    [[ $invitation == lgtm1_?* && $invitation != *[!a-zA-Z0-9_-]* && ${#invitation} -le 4096 ]] ||
        fail 'The invitation is invalid. Copy it from Machines and try again.'
    # Keep the invitation in a pipe. A here-string can use a temporary file on older Bash versions.
    if ! builtin printf '%s\n' "$invitation" |
        LGTM_RUNNER_STATE_DIR="$state_dir" "$bin" join "$server" - >/dev/null 2>&1; then
        fail 'The runner could not join. Check the server address and invitation on Machines before retrying.'
    fi
    unset invitation
    printf '%s\n' 'Approve this runner on the Machines page.'
}

install_systemd_unit() {
    mkdir -p -- "${unit_file%/*}" 2>/dev/null ||
        fail 'The systemd user service folder could not be created.'
    tmp_unit=$(mktemp -- "${unit_file}.XXXXXX" 2>/dev/null) ||
        fail 'A temporary systemd user service file could not be created.'
    sed -e "s|^Environment=LGTM_MANAGED_RUNNER=@LGTM_RUNNER_BIN@\$|Environment=LGTM_MANAGED_RUNNER=$bin|" \
        -e "s|^ExecStart=@LGTM_RUNNER_BIN@ run --wait-for-join\$|ExecStart=$bin run --wait-for-join|" \
        -e "s|^Environment=LGTM_RUNNER_STATE_DIR=@LGTM_RUNNER_STATE_DIR@\$|Environment=LGTM_RUNNER_STATE_DIR=$state_dir|" \
        -e "s|^Environment=PATH=@LGTM_RUNNER_PATH@\$|Environment=PATH=$(service_path)|" \
        "$template" >"$tmp_unit" 2>/dev/null &&
        replace_file "$tmp_unit" "$unit_file" 2>/dev/null ||
        fail 'The systemd user service could not be installed.'
    tmp_unit=''

    manage_unit daemon-reload
    manage_unit enable lgtm-runner.service
    manage_unit restart lgtm-runner.service
}

install_launch_agent() {
    local log_file=$HOME/Library/Logs/lgtm-runner.log
    mkdir -p -- "${unit_file%/*}" "${log_file%/*}" 2>/dev/null ||
        fail 'The launch agent or log folder could not be created.'
    tmp_unit=$(mktemp -- "${unit_file}.XXXXXX" 2>/dev/null) ||
        fail 'A temporary launch agent file could not be created.'
    sed -e "s|<string>@LGTM_RUNNER_BIN@</string>|<string>$bin</string>|" \
        -e "s|<string>@LGTM_RUNNER_STATE_DIR@</string>|<string>$state_dir</string>|" \
        -e "s|<string>@LGTM_RUNNER_PATH@</string>|<string>$(service_path)</string>|" \
        -e "s|<string>@LGTM_RUNNER_LOG@</string>|<string>$log_file</string>|" \
        "$template" >"$tmp_unit" 2>/dev/null &&
        replace_file "$tmp_unit" "$unit_file" 2>/dev/null ||
        fail 'The launch agent could not be installed.'
    tmp_unit=''

    bootout_launch_agent
    launchctl bootstrap "$launch_domain" "$unit_file" >/dev/null 2>&1 ||
        fail 'launchctl bootstrap dev.lgtmstudio.runner failed.'
    launchctl enable "$launch_target" >/dev/null 2>&1 ||
        fail 'launchctl enable dev.lgtmstudio.runner failed.'
}

enable_linger() {
    local user
    user=$(id -un 2>/dev/null) || fail 'The current user name could not be read.'
    if [[ $(loginctl show-user "$user" --property=Linger --value 2>/dev/null) == yes ]]; then
        return 0
    fi
    if [[ -n $served_sha256 ]]; then
        printf 'To keep user services running after logout, you can run loginctl enable-linger %q.\n' "$user" >&2
        return 0
    fi
    if loginctl enable-linger "$user" >/dev/null 2>&1; then
        return 0
    fi
    # Only the existing checkout installer offers this interactive prompt.
    if command -v sudo >/dev/null 2>&1 && ( : </dev/tty ) 2>/dev/null && sudo loginctl enable-linger "$user"; then
        return 0
    fi
    printf 'The runner stops at logout until you run the following command.\n  sudo loginctl enable-linger %q\n' "$user" >&2
}

wait_for_service() {
    local deadline=$((SECONDS + 10))
    until [[ $(systemctl --user is-active lgtm-runner.service 2>/dev/null) == active ]]; do
        (( SECONDS < deadline )) ||
            fail 'lgtm-runner.service did not start; read journalctl --user -u lgtm-runner.service.'
        sleep 1
    done
}

wait_for_launch_agent() {
    local deadline=$((SECONDS + 10)) agent_status
    until agent_status=$(launchctl print "$launch_target" 2>/dev/null) &&
        grep -Eq '^[[:blank:]]*state = running[[:blank:]]*$' <<< "$agent_status"; do
        (( SECONDS < deadline )) ||
            fail 'dev.lgtmstudio.runner did not start; read Library/Logs/lgtm-runner.log in your home folder.'
        sleep 1
    done
}

main() {
    local repositories_folder='' agent_limit='' remove=0 name server='' enroll=0 requested_platform=''
    local ca_file='' public_key_pin=''
    local -a download_options=(--proto '=https,http')
    local -a agent_env_names=()
    while (( $# > 0 )); do
        case $1 in
            --server)
                (( $# >= 2 )) && [[ -z $server ]] || usage
                server=${2%/}
                shift 2 ;;
            --enroll)
                (( enroll == 0 )) || usage
                enroll=1
                shift ;;
            --platform)
                (( $# >= 2 )) && [[ -z $requested_platform && -n $2 ]] || usage
                requested_platform=$2
                shift 2 ;;
            --cacert)
                (( $# >= 2 )) && [[ -z $ca_file && -n $2 ]] || usage
                ca_file=$2
                shift 2 ;;
            --pinnedpubkey)
                (( $# >= 2 )) && [[ -z $public_key_pin && -n $2 ]] || usage
                public_key_pin=$2
                shift 2 ;;
            --remove)
                (( remove == 0 )) || usage
                remove=1
                shift ;;
            --repositories-folder)
                (( $# >= 2 )) && [[ -z $repositories_folder && ( $2 == /* || $2 == '~/'* ) ]] || usage
                repositories_folder=$2
                shift 2 ;;
            --agent-env)
                (( $# >= 2 )) || usage
                agent_env_names+=("$2")
                shift 2 ;;
            --agent-limit)
                (( $# >= 2 )) && [[ -z $agent_limit ]] || usage
                [[ $2 =~ ^[1-9][0-9]{0,3}$ ]] && (( $2 <= 8192 )) ||
                    fail "--agent-limit $2: the limit is a number from 1 to 8192."
                agent_limit=$2
                shift 2 ;;
            *) usage ;;
        esac
    done
    if (( enroll )); then
        [[ -n $server ]] || usage
    elif [[ -n $requested_platform ]]; then
        usage
    fi
    if [[ -n $ca_file || -n $public_key_pin ]]; then
        # Use both checks on every artifact, including the service template. Never downgrade
        # a command with incomplete trust information to the dedicated server defaults.
        (( enroll )) && [[ $server == https://?* && -f $ca_file && -r $ca_file && -s $ca_file &&
            $public_key_pin =~ ^sha256//[a-zA-Z0-9+/]{42}[AEIMQUYcgkosw048]=$ ]] ||
            fail 'Use the HTTPS address, certificate and public key pin from Machines together.'
        download_options=(--proto '=https' --cacert "$ca_file" --pinnedpubkey "$public_key_pin")
    fi
    if (( remove )) && [[ -n $server || -n $repositories_folder || -n $agent_limit || ${#agent_env_names[@]} -gt 0 ]]; then
        usage
    fi
    # The installer that the server hands out downloads the runner from that server; a copy in a
    # checkout builds it. The address is the server's address as the website shows it.
    if [[ -n $served_sha256 ]]; then
        (( remove )) || [[ -n $server ]] || usage
    elif [[ -n $server ]]; then
        fail 'This copy of install-runner.sh carries no checksums; use the installer that the server hands out.'
    fi
    if [[ -n $repositories_folder || -n $agent_limit || ${#agent_env_names[@]} -gt 0 ]]; then
        command -v jq >/dev/null 2>&1 || fail 'install-runner.sh needs jq on PATH for its settings.'
    fi
    # Bash 3.2 of macOS treats an empty array as unset, so the loop runs over a guarded list.
    for name in ${agent_env_names[@]+"${agent_env_names[@]}"}; do
        check_agent_env_name "$name"
    done

    local repo uid os bin act_bin unit_file state_dir address tmp_bin='' tmp_unit='' tmp_settings=''
    local tmp_act_archive='' tmp_act_bin='' install_lock='' tmp_template='' template platform=''
    local launch_domain launch_target caller_dir
    caller_dir=$(pwd -P) || fail 'The current folder could not be read.'
    if [[ -z $served_sha256 ]]; then
        repo=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P) ||
            fail 'The repository folder could not be found.'
        cd -- "$repo" || fail 'The repository folder could not be opened.'
    fi

    uid=$(id -u 2>/dev/null) || fail 'The current user identifier could not be read.'
    [[ $uid != 0 ]] || fail 'install-runner.sh must run as the user who runs the harnesses, not as root.'
    os=$(uname -s 2>/dev/null) || fail 'The operating system could not be identified.'
    case $os in
        Linux)
            systemctl --user show-environment >/dev/null 2>&1 ||
                fail 'This Linux system has no systemd user manager for this user.'
            ;;
        Darwin)
            launch_domain=gui/$uid
            launch_target=$launch_domain/dev.lgtmstudio.runner
            launchctl print "$launch_domain" >/dev/null 2>&1 ||
                fail 'macOS starts lgtm-runner at login; run install-runner.sh from a logged-in session.'
            ;;
        *) fail 'install-runner.sh supports Linux and macOS only.' ;;
    esac
    if [[ -n $server ]]; then
        platform=$(runner_platform) || fail "$server hands out no lgtm-runner for this system and processor."
        [[ -z $requested_platform || $requested_platform == "$platform" ]] ||
            fail "This machine requires the $platform installer. Select it on Machines."
    fi
    safe_absolute_path "${HOME:-}" ||
        fail 'The home folder path holds a character that a service file cannot carry.'
    check_install_folder "$HOME"
    [[ -d $HOME && -O $HOME ]] || fail 'The home folder must belong to the installing user.'

    trap cleanup EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
    local lock_path=${HOME%/}/.lgtm-runner-install.lock
    if ! mkdir -m 0700 -- "$lock_path" 2>/dev/null; then
        if [[ -d $lock_path && ! -L $lock_path ]]; then
            fail 'The runner installer is already running or left a lock after an interruption.'
        fi
        fail 'Could not create the runner installer lock.'
    fi
    install_lock=$lock_path

    bin=$HOME/.local/bin/lgtm-runner
    act_bin=$HOME/.local/bin/lgtm-act
    if [[ $os == Darwin ]]; then
        unit_file=$HOME/Library/LaunchAgents/dev.lgtmstudio.runner.plist
    else
        # A relative XDG_CONFIG_HOME is invalid by the XDG Base Directory Specification, so it is ignored.
        if safe_absolute_path "${XDG_CONFIG_HOME:-}"; then
            unit_file=$XDG_CONFIG_HOME/systemd/user/lgtm-runner.service
        elif [[ -n ${XDG_CONFIG_HOME:-} && ${XDG_CONFIG_HOME:-} == /* ]]; then
            fail 'XDG_CONFIG_HOME holds a character that a service file cannot carry.'
        else
            unit_file=$HOME/.config/systemd/user/lgtm-runner.service
        fi
    fi
    check_install_folder "${bin%/*}"
    check_install_folder "${unit_file%/*}"
    if (( remove )); then
        if [[ $os == Darwin ]]; then
            remove_launch_agent
        else
            remove_runner
        fi
        exit 0
    fi
    if [[ $os == Darwin ]]; then
        check_install_folder "$HOME/Library/Logs"
    fi

    local requested_state=${LGTM_RUNNER_STATE_DIR:-}
    if [[ -e $unit_file ]]; then
        if [[ $os == Darwin ]]; then
            state_dir=$(launch_agent_state_dir 2>/dev/null) ||
                fail 'The installed service could not be read.'
        else
            state_dir=$(sed -n 's/^Environment=LGTM_RUNNER_STATE_DIR=//p' "$unit_file" 2>/dev/null) ||
                fail 'The installed service could not be read.'
        fi
        safe_absolute_path "$state_dir" ||
            fail "The installed service names no absolute state folder; run install-runner.sh --remove first."
        if [[ -n $requested_state && $requested_state != "$state_dir" ]]; then
            fail "LGTM_RUNNER_STATE_DIR names another folder than the installed service, which uses $state_dir; run install-runner.sh --remove first."
        fi
    else
        state_dir=${requested_state:-$HOME/.local/state/lgtm-runner}
        safe_absolute_path "$state_dir" ||
            fail 'LGTM_RUNNER_STATE_DIR must be an absolute path of letters, digits and the characters . _ / + @ -.'
    fi
    check_install_folder "$state_dir"
    if (( enroll )); then
        [[ ! -e $state_dir/identity.json && ! -L $state_dir/identity.json ]] ||
            fail 'This runner already has an enrollment. Its identity and installation were left unchanged.'
        ( test -t 0 </dev/tty ) 2>/dev/null ||
            fail 'Run this command in a terminal to enter the invitation privately.'
    fi

    local tool tools=(go docker curl jq)
    if [[ -n $server ]]; then tools=(curl); fi
    for tool in "${tools[@]}"; do
        command -v "$tool" >/dev/null 2>&1 || fail "install-runner.sh needs $tool on PATH."
    done

    local published port
    if [[ -z $server ]]; then
        published=$(compose port web 8080 && printf '.') ||
            fail 'docker compose could not read the stack; check that this user may run docker.'
        published=${published%.}
        published=${published%$'\n'}
        # A port published on every address (LGTM_WEB_ADDRESS=0.0.0.0) answers on 127.0.0.1 too.
        published=${published/#0.0.0.0:/127.0.0.1:}
        port=${published#127.0.0.1:}
        if [[ $published != 127.0.0.1:* || ! $port =~ ^[0-9]{1,5}$ ]] ||
            (( 10#$port < 1 || 10#$port > 65535 )); then
            fail "The stack's web service publishes no loopback port. Start it with deploy/up.sh."
        fi
        address=http://$published
        get_server || fail "The stack does not answer at $address. Start it with deploy/up.sh."
    fi

    local joined=0
    if [[ -f $state_dir/identity.json ]]; then
        joined=1
    elif [[ -n $server ]]; then
        # Step 2 of "Add machine" joins the machine with lgtm-runner join.
        :
    elif [[ -e $unit_file ]]; then
        fail "The installed service's folder $state_dir holds no identity; restore it, or run install-runner.sh --remove and install again."
    elif [[ -e $state_dir/machine.key ]]; then
        fail "A join into $state_dir did not finish. Remove its waiting machine on the Machines page if one is shown, move $state_dir aside, and run install-runner.sh again."
    fi

    mkdir -p -- "${bin%/*}" 2>/dev/null || fail 'The program folder could not be created.'
    tmp_bin=$(mktemp -- "${bin}.XXXXXX" 2>/dev/null) ||
        fail 'A temporary file for the program could not be created.'
    local version
    if [[ $os == Darwin ]]; then template=dev.lgtmstudio.runner.plist; else template=lgtm-runner.service; fi
    if [[ -n $server ]]; then
        download "lgtm-runner-$platform" "$tmp_bin"
        chmod 0700 "$tmp_bin" && version=$("$tmp_bin" version 2>/dev/null) ||
            fail 'The downloaded lgtm-runner does not run on this machine.'
        tmp_template=$(mktemp -- "${bin}.template.XXXXXX" 2>/dev/null) ||
            fail 'A temporary file for the service template could not be created.'
        download "$template" "$tmp_template"
        template=$tmp_template
    else
        template=$repo/deploy/$template
        version=$(build_version)
        bash deploy/build-runner.sh -trimpath -ldflags "-X main.version=$version" \
            -o "$tmp_bin" >/dev/null 2>&1 &&
            version=$("$tmp_bin" version 2>/dev/null) || fail 'go build of lgtm-runner failed.'
    fi
    if [[ -n $server ]]; then install_served_act; else install_act; fi
    install_capture

    if (( joined )); then
        printf '%s\n' 'lgtm-runner is already joined.'
    elif [[ -z $server ]]; then
        join_stack
    fi

    if [[ -n $repositories_folder || -n $agent_limit || ${#agent_env_names[@]} -gt 0 ]]; then
        save_settings
    fi

    chmod 0755 "$tmp_bin" 2>/dev/null &&
        replace_file "$tmp_bin" "$bin" 2>/dev/null || fail 'The program could not be installed.'
    tmp_bin=''
    if [[ -n $server ]]; then
        printf 'installed lgtm-runner %s\n' "$version"
        if [[ :${PATH:-}: != *:"${bin%/*}":* ]]; then
            printf '%s is not on the search path of this shell.\n' "${bin%/*}"
        fi
    else
        printf 'built lgtm-runner %s\n' "$version"
    fi

    # A machine that is not joined yet starts its service now; the service connects once
    # lgtm-runner join has joined the machine.
    if [[ $os == Darwin ]]; then
        install_launch_agent
        if (( enroll )); then
            join_invitation
        elif (( ! joined )) && [[ -n $server ]]; then
            printf '%s\n' 'lgtm-runner is installed as the launch agent dev.lgtmstudio.runner and waits for lgtm-runner join.'
            exit 0
        fi
        wait_for_launch_agent
        printf '%s\n' 'lgtm-runner runs as the launch agent dev.lgtmstudio.runner; the Machines page shows whether it connects.'
        exit 0
    fi

    install_systemd_unit
    enable_linger
    if (( enroll )); then
        join_invitation
    elif (( ! joined )) && [[ -n $server ]]; then
        printf '%s\n' 'lgtm-runner is installed as the user service lgtm-runner.service and waits for lgtm-runner join.'
        exit 0
    fi
    wait_for_service
    printf '%s\n' 'lgtm-runner runs as the user service lgtm-runner.service; the Machines page shows whether it connects.'
    exit 0
}

main "$@"
