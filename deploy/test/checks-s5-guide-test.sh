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

        { sub(/[[:space:]]+$/, "") }
        /^ ? ? ?(```|~~~)/ {
            marker = substr($0, match($0, /```|~~~/), 3)
            if (fence == marker) fence = ""
            else if (fence == "") fence = marker
            next
        }
        fence != "" { next }

        /^##?([[:blank:]]|$)/ {
            section = $0
            next
        }

        /^ ? ? ?[0-9]+\.[[:blank:]]+\*\*/ {
            sub(/^ ? ? ?[0-9]+\.[[:blank:]]+\*\*/, "")
            closing = index($0, "**")
            if (closing == 0) next
            label = substr($0, 1, closing - 1)

            if (section == "## Adapter preflight" && label == "Native service start") native = 1
            if (section == "## A22. First real lead" && label in step) {
                if (step[label] != ++seen) wrong_order = 1
            }
        }

        END {
            if (!native) {
                print "The guide lacks the native service start evidence step."
                exit 1
            }
            if (wrong_order || seen != count) {
                print "The guide lacks the required browser evidence order."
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
    local variant=$1 index=0 step
    local reload='**Reload the project**. The same address showed both saved answers, the goal, and the cancellation note.'
    local -a browser_steps=(
        '**First answer**. The saved goal was visible while the answer grew.'
        '**Second answer**. The lead answered a new message in full.'
        '**Cancel a separate reply**. A third reply was active when it was cancelled. The thread showed a cancellation note.'
    )

    if [[ $variant == reordered-reload ]]; then
        browser_steps+=("$reload")
    fi
    browser_steps+=('**Idle after cancel**. The lead returned to idle.')
    if [[ $variant != missing-reload && $variant != reordered-reload ]]; then
        browser_steps+=("$reload")
    fi
    browser_steps+=('**Stop the lead**. The idle lead stopped after confirmed exit. The checkout was released.')

    printf '%s\n\n' '# Sample Sprint 5 evidence' '## Adapter preflight'
    printf '%s\n\n' 'The [adapter preflight](../../.plans/plans/go-s5-client-runner/preflight.md) records native evidence separately.'
    if [[ $variant != missing-native-start ]]; then
        printf '%s\n\n' '1. **Native service start**. The installed service account opened a session and received an answer.'
    fi

    printf '%s\n\n' '## A22. First real lead'
    for step in "${browser_steps[@]}"; do
        index=$((index + 1))
        printf '%d. %s\n' "$index" "$step"
    done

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

tests=(complete missing-native-start missing-reload reordered-reload)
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
        missing-reload|reordered-reload) diagnostic='The guide lacks the required browser evidence order.' ;;
    esac
    if assert_guide_fixture "$guide_file" "$diagnostic"; then
        printf 'ok %d - %s\n' "$number" "$variant"
    else
        printf 'not ok %d - %s\n' "$number" "$variant"
        result=1
    fi
done
exit "$result"
