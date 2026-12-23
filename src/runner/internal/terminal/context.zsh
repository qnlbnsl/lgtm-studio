# Each wrapper mirrors one startup file with the user's ZDOTDIR in scope.
if [[ -n ${LGTM_CONTEXT_ZDOTDIR+x} ]]; then
    export ZDOTDIR=$LGTM_CONTEXT_ZDOTDIR
else
    unset ZDOTDIR
fi
if [[ -r ${ZDOTDIR-$HOME}/@STARTUP@ ]]; then
    source "${ZDOTDIR-$HOME}/@STARTUP@"
fi
if [[ '@STARTUP@' == .zlogin ]]; then
    unset LGTM_CONTEXT_ZDOTDIR LGTM_CONTEXT_STARTUP
else
    if [[ -n ${ZDOTDIR+x} ]]; then
        export LGTM_CONTEXT_ZDOTDIR=$ZDOTDIR
    else
        unset LGTM_CONTEXT_ZDOTDIR
    fi
    export ZDOTDIR=$LGTM_CONTEXT_STARTUP
fi
