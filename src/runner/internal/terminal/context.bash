if [[ -r /etc/profile ]]; then
    source /etc/profile
fi
for _lgtm_profile in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
    if [[ -r $_lgtm_profile ]]; then
        source "$_lgtm_profile"
        break
    fi
done
unset _lgtm_profile

_lgtm_context_before_prompt() {
    local previous=$?
    _lgtm_context_armed=
    return "$previous"
}

_lgtm_context_after_prompt() {
    local previous=$?
    _lgtm_context_prompt
    _lgtm_context_armed=1
    return "$previous"
}

_lgtm_context_setup() {
    if (( BASH_VERSINFO[0] > 5 || (BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 1) )); then
        PROMPT_COMMAND=(_lgtm_context_before_prompt "${PROMPT_COMMAND[@]}" _lgtm_context_after_prompt)
    else
        PROMPT_COMMAND="_lgtm_context_before_prompt"$'\n'"${PROMPT_COMMAND-}"$'\n'"_lgtm_context_after_prompt"
    fi
}

# The DEBUG trap must be installed at shell scope. Keep an existing trap if the user set one.
if [[ -z $(trap -p DEBUG) ]]; then
    trap 'if [[ -n ${_lgtm_context_armed-} && $BASH_COMMAND != _lgtm_context_* ]]; then
        _lgtm_context_armed=
        _lgtm_context_start "$BASH_COMMAND"
    fi' DEBUG
fi
