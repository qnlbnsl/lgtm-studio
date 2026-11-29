#!/usr/bin/env bash
set +x
set +a
set -u -o pipefail
umask 077
export LC_ALL=C

# This is the test writer's stub for the item 9 guide check.
check_s5_guide() {
    if [[ ! -f $1 || ! -r $1 ]]; then
        printf '%s\n' 'The guide could not be read.' >&2
        return 1
    fi

    awk '
        BEGIN {
            count = split("First answer|Second answer|Cancel a separate reply|Idle after cancel|Reload the project|Stop the lead", labels, /\|/)
            for (i = 1; i <= count; i++) step[labels[i]] = i
        }

        function outside_comments(line, visible, boundary) {
            while (1) {
                if (in_comment) {
                    boundary = index(line, "-->")
                    if (!boundary) return visible
                    line = substr(line, boundary + 3)
                    in_comment = 0
                }
                boundary = index(line, "<!--")
                if (!boundary) return visible line
                visible = visible substr(line, 1, boundary - 1) " "
                line = substr(line, boundary + 4)
                in_comment = 1
            }
        }

        in_comment { outside_comments($0); next }

        { sub(/[[:space:]]+$/, "") }
        /^ ? ? ?(```+|~~~+)/ {
            match($0, /```+|~~~+/)
            marker = substr($0, RSTART, 1)
            rest = substr($0, RSTART + RLENGTH)
            if (fence == "" && (marker == "~" || rest !~ /`/)) {
                fence = marker
                fence_length = RLENGTH
            } else if (fence == marker && RLENGTH >= fence_length && rest == "") {
                fence = ""
            }
            next
        }
        fence != "" { next }

        /^ ? ? ?<!--/ { outside_comments($0); next }
        { $0 = outside_comments($0); sub(/[[:space:]]+$/, "") }

        /^ ? ? ?#+([[:blank:]]|$)/ {
            sub(/^ +/, "")
            section = $0
            in_stop = 0
            next
        }

        section == "## Adapter preflight" {
            link_text = $0
            gsub(/`+[^`]*`+/, " ", link_text)
            if (link_text ~ /(^|[^!\\])\[[^][]+\]\(\.\.\/\.\.\/\.plans\/plans\/go-s5-client-runner\/plan\.md#L[0-9]+\)/) {
                procedure = 1
            }
            if (link_text ~ /(^|[^!\\])\[[^][]+\]\(\.\.\/\.\.\/\.plans\/plans\/go-s5-client-runner\/preflight\.md\)/) {
                record = 1
            }
        }

        /^ ? ? ?[0-9]+[.)][[:blank:]]+/ {
            in_stop = 0
            if (!sub(/^ ? ? ?[0-9]+[.)][[:blank:]]+\*\*/, "")) next
            closing = index($0, "**")
            if (closing == 0) next
            label = substr($0, 1, closing - 1)

            if (section == "## Adapter preflight" && label == "Native service start") native = 1
            if (section == "## A22. First real lead" && label in step) {
                if (step[label] != ++seen) wrong_order = 1
                if (label == "Stop the lead") {
                    in_stop = 1
                    stop = " " tolower(substr($0, closing + 2))
                }
            }
            next
        }

        in_stop && /^[[:blank:]]/ {
            sub(/^[[:blank:]]+/, "")
            stop = stop " " tolower($0)
            next
        }
        NF { in_stop = 0 }

        END {
            if (!native) {
                print "The guide lacks the native service start evidence step."
                exit 1
            }
            if (wrong_order || seen != count) {
                print "The guide lacks the required browser evidence order."
                exit 1
            }
            if (stop != "" &&
                (stop !~ /process group identifier/ ||
                 stop !~ /group liveness alongside the website state/ ||
                 stop !~ /alive before the stop/ ||
                 stop !~ /gone while the stop (is|was) still in progress/ ||
                 stop !~ /stopped state afterward/ ||
                 stop !~ /order pending/)) {
                print "The guide lacks paired process group and website observations across the stop."
                exit 1
            }
            if (!procedure || !record) {
                print "The guide lacks the required adapter preflight links."
                exit 1
            }
        }
    ' >&2 2>/dev/null <"$1"
}

if [[ $# == 2 && $1 == --check ]]; then
    check_s5_guide "$2"
    exit "$?"
fi
if (($#)); then
    printf '%s\n' 'Usage: bash deploy/test/checks-s5-guide-test.sh [--check <guide>]' >&2
    exit 2
fi

write_guide_fixture() {
    local variant=$1 index=0 step omitted_label=''
    local reload='**Reload the project**. The same address showed both saved answers, the goal, and the cancellation note.'
    local stop='**Stop the lead**. The lead had process group identifier 31415.'
    local -a browser_steps=(
        '**First answer**. The saved goal was visible while the answer grew.'
        '**Second answer**. The lead answered a new message in full.'
        '**Cancel a separate reply**. A third reply was active when it was cancelled. The thread showed a cancellation note.'
    )

    case $variant in
        missing-first-answer) omitted_label='First answer' ;;
        missing-second-answer) omitted_label='Second answer' ;;
        missing-cancel) omitted_label='Cancel a separate reply' ;;
        missing-idle) omitted_label='Idle after cancel' ;;
        missing-stop) omitted_label='Stop the lead' ;;
    esac

    if [[ $variant == unpaired-stop ]]; then
        stop+=' Separate process listings showed the group alive and later confirmed its exit.'
        stop+=' The operator checked the website at other times and saw the stop in progress and later the stopped state.'
    else
        stop+=' The operator recorded the exact group liveness alongside the website state throughout the stop.'
        stop+=' The group was alive before the stop and as it began, then gone while the stop was still in progress.'
        stop+=' The website showed the stopped state afterward.'
    fi
    stop+=' The checkout was released. If the observations cannot establish the order, mark the order pending.'

    if [[ $variant == reordered-reload ]]; then
        browser_steps+=("$reload")
    fi
    browser_steps+=('**Idle after cancel**. The lead returned to idle.')
    if [[ $variant != missing-reload && $variant != reordered-reload ]]; then
        browser_steps+=("$reload")
    fi
    browser_steps+=("$stop")

    printf '%s\n\n' '# Sample Sprint 5 evidence' '## Adapter preflight'
    if [[ $variant != missing-preflight-procedure ]]; then
        printf '%s\n\n' 'The [adapter preflight procedure](../../.plans/plans/go-s5-client-runner/plan.md#L147) describes the native run.'
    else
        printf '%s\n\n' 'The procedure is described in `../../.plans/plans/go-s5-client-runner/plan.md#L147`.'
    fi
    if [[ $variant != missing-preflight-record ]]; then
        printf '%s\n\n' 'The [adapter preflight](../../.plans/plans/go-s5-client-runner/preflight.md) records native evidence separately.'
    else
        printf '%s\n\n' 'The native evidence record is named `../../.plans/plans/go-s5-client-runner/preflight.md`.'
    fi
    if [[ $variant != missing-native-start ]]; then
        printf '%s\n\n' '1. **Native service start**. The installed service account opened a session and received an answer.'
    fi

    printf '%s\n\n' '## A22. First real lead'
    if [[ $variant == commented-browser-steps ]]; then
        printf '%s\n' '<!--'
    fi
    for step in "${browser_steps[@]}"; do
        if [[ -n $omitted_label && $step == "**$omitted_label**."* ]]; then
            continue
        fi
        index=$((index + 1))
        printf '%d. %s\n' "$index" "$step"
    done
    if [[ $variant == commented-browser-steps ]]; then
        printf '%s\n' '-->'
    fi

    # These labels in a different section cannot supply evidence for either check.
    printf '\n%s\n\n' '## Other records'
    printf '%s\n' '1. **Native service start**. A separate record lists this label.' \
        '2. **Reload the project**. A separate record lists this label.'
}

assert_guide_fixture() {
    local guide_file=$1 expected_diagnostic=$2 output status=0
    output=$(bash "${BASH_SOURCE[0]}" --check "$guide_file" 2>&1) || status=$?

    if [[ -z $expected_diagnostic ]]; then
        if ((status != 0)); then
            printf '# %s\n' 'The complete guide must be accepted.'
            return 1
        fi
    elif ((status == 0)) || ! grep -Fxq -- "$expected_diagnostic" <<<"$output"; then
        printf '# The guide must be rejected with this diagnostic. %s\n' "$expected_diagnostic"
        return 1
    fi
}

scratch=$(mktemp -d) || exit 2
trap 'rm -rf -- "$scratch"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

tests=(
    complete missing-native-start missing-reload reordered-reload
    unpaired-stop commented-browser-steps
    missing-first-answer missing-second-answer missing-cancel missing-idle missing-stop
    missing-preflight-procedure missing-preflight-record
)
printf '1..%d\n' "${#tests[@]}"
result=0
number=0
for variant in "${tests[@]}"; do
    number=$((number + 1))
    guide_file=$scratch/$variant.md
    if ! write_guide_fixture "$variant" >"$guide_file"; then
        printf 'Bail out! The test could not write a guide fixture.\n'
        exit 2
    fi

    case $variant in
        complete) diagnostic='' ;;
        missing-native-start) diagnostic='The guide lacks the native service start evidence step.' ;;
        missing-reload|reordered-reload|commented-browser-steps|\
        missing-first-answer|missing-second-answer|missing-cancel|missing-idle|missing-stop)
            diagnostic='The guide lacks the required browser evidence order.'
            ;;
        unpaired-stop) diagnostic='The guide lacks paired process group and website observations across the stop.' ;;
        missing-preflight-procedure|missing-preflight-record) diagnostic='The guide lacks the required adapter preflight links.' ;;
    esac
    if assert_guide_fixture "$guide_file" "$diagnostic"; then
        printf 'ok %d - %s\n' "$number" "$variant"
    else
        printf 'not ok %d - %s\n' "$number" "$variant"
        result=1
    fi
done
exit "$result"
