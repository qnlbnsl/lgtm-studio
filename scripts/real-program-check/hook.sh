#!/bin/sh
# One hook of a check: hook.sh <run folder> <label>
#
# It records the time at which it started and the hook's input in <run folder>/hooks.jsonl.
# Files in <run folder>/ctl/ steer what it does afterwards:
#   <label>.sleep   seconds to sleep before answering
#   <label>.stderr  text for the standard error
#   <label>.out     text for the standard output (the hook's answer); %N% becomes the number of
#                   this call of the label, counted from 1
#   <label>.exit    the exit status
T=$(date +%s.%N)
R=$1
L=$2
IN=$(cat)
[ -n "$IN" ] || IN=null
printf '{"t":%s,"label":"%s","input":%s}\n' "$T" "$L" "$IN" >> "$R/hooks.jsonl"
C="$R/ctl/$L"
[ -f "$C.sleep" ] && sleep "$(cat "$C.sleep")"
[ -f "$C.stderr" ] && cat "$C.stderr" >&2
N=$(( $(cat "$C.n" 2>/dev/null || echo 0) + 1 ))
echo "$N" > "$C.n"
[ -f "$C.out" ] && sed "s/%N%/$N/g" "$C.out"
printf '{"t":%s,"label":"%s","done":true}\n' "$(date +%s.%N)" "$L" >> "$R/hooks.jsonl"
[ -f "$C.exit" ] && exit "$(cat "$C.exit")"
exit 0
