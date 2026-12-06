# The stack launchers share the publishing setting and the addresses they print for it.

set_web_address() {
    local file=$1 address=$2 source temp
    if [[ -L $file ]]; then
        file=$(readlink -f -- "$file") || return 1
    fi
    source=$file
    [[ -e $file ]] || source=/dev/null
    # Keep the setting next to its comment and replace every previous assignment.
    temp=$(mktemp -- "$file.XXXXXX") || return 1
    if ! awk -v address="$address" '
        /^[[:blank:]]*(export[[:blank:]]+)?LGTM_WEB_ADDRESS[[:blank:]]*=/ {
            if (!found++) print "LGTM_WEB_ADDRESS=" address
            next
        }
        { print }
        END { if (!found) print "LGTM_WEB_ADDRESS=" address }
    ' "$source" >"$temp" || ! mv -T -- "$temp" "$file"; then
        rm -f -- "$temp"
        return 1
    fi
}

web_network_addresses() {
    local ids bridges=''
    local -a networks
    ids=$(docker network ls --filter driver=bridge --quiet) || return 1
    if [[ -n $ids ]]; then
        mapfile -t networks <<<"$ids"
        bridges=$(docker network inspect "${networks[@]}" | jq -r '
            .[] | (.Options["com.docker.network.bridge.name"] | select(. != "")) //
            (if .Name == "bridge" then "docker0" else "br-" + .Id[:12] end)
        ') || return 1
    fi
    if command -v ip >/dev/null 2>&1; then
        ip -o -4 address show | awk -v bridges="$bridges" '
            BEGIN {
                count = split(bridges, names, "\n")
                for (i = 1; i <= count; i++) docker_bridge[names[i]] = 1
            }
            $3 == "inet" {
                sub(/@.*/, "", $2)
                if ($2 in docker_bridge) next
                sub(/\/.*/, "", $4)
                print $4
            }
        '
    elif [[ -z $bridges ]]; then
        hostname -I | tr ' ' '\n'
    else
        printf '%s\n' 'The ip command is needed to tell the network interfaces apart from Docker bridges.' >&2
    fi
}

print_web_addresses() {
    local plain=$1 https=$2 state_dir=$3 host
    if [[ $plain == 0.0.0.0:* && $https == 0.0.0.0:* ]]; then
        printf 'the website is at http://127.0.0.1:%s/ and https://127.0.0.1:%s/\n' "${plain##*:}" "${https##*:}"
        # The gateway serves the detected network addresses over plain HTTP.
        while IFS= read -r host; do
            printf 'the website is at http://%s:%s/\n' "$host" "${plain##*:}"
        done < <(web_network_addresses | awk '/^[0-9.]+$/ && !/^127\./ && !seen[$0]++')
        printf 'the website root certificate is at %s/web-root.crt\n' "$state_dir"
    else
        printf 'the website over HTTPS is at https://%s/\n' "$https"
        printf 'the website root certificate is at %s/web-root.crt\n' "$state_dir"
        printf 'the website is at http://%s/\n' "$plain"
    fi
}
