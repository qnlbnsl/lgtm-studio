_lgtm_context_prompt() {
    local LC_ALL=C directory kind= reference=
    directory=$(builtin pwd -L; builtin printf .)
    directory=${directory%$'\n.'}
    case "$directory" in
        *$'\n'*|*$'\t'*) directory= ;;
    esac
    if [[ ${#directory} -gt 1024 ]]; then
        directory=
    fi
    if [[ -n $directory ]]; then
        if reference=$(command git -C "$directory" symbolic-ref --quiet HEAD 2>/dev/null); then
            case "$reference" in
                refs/heads/*) kind=branch; reference=${reference#refs/heads/} ;;
                *) reference= ;;
            esac
        elif reference=$(command git -C "$directory" rev-parse --verify HEAD 2>/dev/null); then
            kind=head
        fi
    fi
    if [[ ${#reference} -gt 256 ]]; then
        kind=
        reference=
    fi
    builtin printf 'p\t%s\t%s\t%s\n' "$directory" "$kind" "$reference" 2>/dev/null >&3
}

_lgtm_context_start() {
    local name=${1%%[[:space:]]*}
    case "$name" in
        ''|*[!a-zA-Z0-9_.+-]*|[!a-zA-Z0-9_]*) return 0 ;;
    esac
    if [[ ${#name} -le 64 ]] && builtin type -- "$name" >/dev/null 2>&1; then
        builtin printf 'r\t%s\n' "$name" 2>/dev/null >&3
    fi
}
