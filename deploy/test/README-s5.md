# Sprint 5 checks for an installed project lead

## Prepare the deployed candidate

Run the browser checks after the private scripted stack smoke passes for the
candidate. Run `git rev-parse HEAD` from the deployed candidate's checkout to
record its commit. Record the machine platform and the installed adapter package.
Use the interface and an enrolled machine with a Claude Code sign-in for
the account that runs the installed runner service.

If the stack or runner service needs installation, follow the [stack startup
instructions](../README.md#start-everything-and-sign-in) and the [runner
installation instructions](../README.md#installing-the-runner) from the
candidate checkout. The runner installer starts the native service. See the
[Linux service instructions](../README.md#linux-service-and-logs) or the [macOS
launch agent instructions](../README.md#macos-launch-agent-and-logs) for your
machine.

Run the guide check from the repository root.

```bash
bash deploy/test/checks-s5-guide-test.sh --check deploy/test/README-s5.md
```

Export `LGTM_SMOKE_GIT_DIR` before running the Foundation and Sprint 4 smoke
checks. Use an absolute path to a directory containing only the executable
`git` or a link to it. Each directory and the executable must be on a
read-only mount or owned by root and unwritable by the smoke user, group,
and others. For a link, the same rules apply along the path to its target.
The smoke checks verify this path before enrolling a runner.

The private stack checks run Go with `GOTOOLCHAIN=local` and `GOPROXY=off`, so
they download nothing. The `go` program that is first on the path must
already be the version that `go.mod` names. The launcher compares the two
before it starts the stack, and it stops with both versions named when the
installed one is older.

On the private cutover host, export `LGTM_S5_RECEIPT_DIR` to select an evidence
directory outside the disposable fixture. The default is
`${HOME}/.local/state/lgtm-studio/sprint5-receipts`. A run of
`checks-s5.sh --cutover <candidate-commit>` writes
`<candidate-commit>/cutover.json.staged` there before teardown. It renames
that file to `<candidate-commit>/cutover.json` only after the teardown passed.
A failed run removes both files. Keep `cutover.json` with the candidate's
release evidence.

## Adapter preflight

Follow the [adapter preflight procedure](../../.plans/plans/go-s5-client-runner/plan.md#L147)
for the temporary service, directory check, digest control, and teardown on
Linux and macOS. Keep the platform results in the
[adapter preflight record](../../.plans/plans/go-s5-client-runner/preflight.md).

1. **Native service start**. Run the pinned adapter through the temporary
   native service under the installed runner service account. Verify the
   adapter package digest.
   Open a signed-in Claude Code session and send a short prompt. Observe an
   answer from that session.
2. Record the candidate commit, platform, package, adapter version, digest
   verification, service account used, session opening, and observed answer
   for each platform. Mark a platform pending until both the session and answer
   have been observed. Keep this record with the adapter preflight.

## Run the deployed repository check R14

1. Open the interface and sign in to the deployed server. Approve the machine if it is waiting for
   approval. Wait for it to appear online on the Machines page.
2. Open the repository form from the sidebar. Select the enrolled machine and
   enter the path of an existing Git checkout that the service account can
   read. Use a repository with one saved checkout on that machine so you can
   verify its release at the end. Compare the displayed base branch, remote,
   and working tree status with the checkout.
3. Close the form. Open it from that machine's row on the Machines page.
   Confirm the machine is already selected. Enter the same checkout path and
   compare all three fields again.
4. Add the repository and reload the interface. Confirm the repository tree
   shows the saved folder on the chosen machine. Record the observations for
   the two entry points and the saved folder.

## A22. First real lead

1. Open the interface and connect it to the Hypertext Transfer Protocol
   Secure (HTTPS) address printed by the launcher. The default is
   `https://127.0.0.1:8788/`. See the [local
   root certificate instructions](../README.md#trust-the-local-root-certificate-once)
   if a certificate warning appears. Sign in to this server.
   Open the project creation form. Choose the repository added in R14,
   the enrolled machine, and its signed-in Claude Code option. Enter a
   goal that invites a visible answer, such as asking for a read-only summary
   of the checkout with a shell command shown as an example. If the runner
   already has other leads, take the process listing from step 7 before you
   submit the form. Submit the form. Wait for the actual project and its
   lead to open. Keep that project address for the reload.
2. **First answer**. Confirm the project shows the saved goal and the lead's
   thread starts with that goal. Watch the first answer grow in the lead's
   column. Wait for the complete answer and for the lead to become idle.
3. **Second answer**. Send a distinct follow-up from the lead's message box.
   Read the complete second answer. Wait for the lead to become idle again.
4. **Cancel a separate reply**. Ask for a third reply long enough to interrupt.
   Use the reply cancellation control while that reply is active. Confirm the
   thread shows a cancellation note for the third reply.
5. **Idle after cancel**. Wait for the lead to return to idle. Confirm both
   completed answers and the cancellation note are still present.
6. **Reload the project**. Reload the original project address. Wait for the
   thread to reopen. Confirm the saved goal, both complete answers, and the
   cancellation note are still present in the same order. Confirm the lead is
   idle.
7. **Stop the lead**. While the lead is idle, identify its adapter process
   on the runner machine. Follow the parent process identifiers back to the
   installed runner to identify the lead's adapter. If you took a listing
   before creating the lead, compare the two listings. Record the process
   group identifier from the third column before you request the stop. If you
   cannot identify the exact group, mark the stop order pending.

   ```bash
   ps -ax -o pid=,ppid=,pgid=,comm=
   ```

   Keep the runner terminal visible beside the lead's column. Run the following
   in Bash on the runner machine and enter the recorded group identifier when
   prompted. Confirm the group is alive before the stop.

   ```bash
   (
       read -r -p 'Lead process group identifier: ' lead_group || exit 1
       if [[ ! $lead_group =~ ^[1-9][0-9]*$ ]]; then
           printf '%s\n' 'Enter a positive process group identifier.' >&2
           exit 1
       fi
       while :; do
           groups=$(ps -ax -o pgid=) || exit 1
           state=$(awk -v group="$lead_group" '
               $1 == group { found = 1; exit }
               END { print (found ? "alive" : "gone") }
           ' <<<"$groups") || exit 1
           printf 'Group %s is %s.\n' "$lead_group" "$state"
           sleep 0.1 || exit 1
       done
   )
   ```

   Use the menu at the head of the lead's column to stop it. Watch the column
   continuously until it first shows the stopped state. Record the group
   liveness alongside the website state for each observed change. For a pass,
   observe that the group is gone while the stop is still in progress.
   Observe the website first show the stopped state afterward. If a sample
   taken after the website first shows the stopped state still finds a group
   member, record a failure. If the observations cannot establish the order,
   mark the order pending. Press Control-C in the terminal when you have
   finished recording the observations.

   Verify the release by starting a verification lead with the same machine
   and repository. Wait for the verification lead to answer and become idle,
   then stop it.

Record the growing first answer, the complete second answer, the separate
cancellation, the return to idle, and the saved content at the original
address. Keep the paired stop observations and the order they establish.
Record the checkout release. Record that the address stayed the same.
Keep the address, checkout details, and credentials out of the handoff.
Keep the deployed browser evidence with the candidate's release record.
Mark unobserved checks pending.

## Check the other visible changes for a real project

1. Check that a shell command in the answer is displayed as text. Check that
   there is no action to paste the command into a terminal.
2. Open a project view that has no connected data. Confirm that it shows
   an unavailable view.
3. After the stop, check that the stopped composer makes no promise to
   continue the last turn. Try the resume action and confirm that it reports
   that resume is unavailable and leaves the lead stopped.
4. If a failed lead already offers an action to sign in on its machine, try
   it and confirm that it reports that sign-in is unavailable.
