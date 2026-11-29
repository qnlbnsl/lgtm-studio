# Sprint 5 checks for an installed project lead

## Prepare the deployed candidate

Run the browser checks after the private scripted stack smoke passes for the
candidate. Run `git rev-parse HEAD` from the deployed candidate's checkout to
record its commit. Record the machine platform and the installed adapter package.
Use the deployed website and an enrolled machine with a Claude Code sign-in for
the account that runs the installed client service.

If the stack or client service needs installation, follow the [stack startup
instructions](../README.md#start-everything-and-sign-in) and the [client
installation instructions](../README.md#installing-the-client) from the
candidate checkout. The client installer starts the native service. See the
[Linux service instructions](../README.md#linux-service-and-logs) or the [macOS
launch agent instructions](../README.md#macos-launch-agent-and-logs) for your
machine.

Run the guide check from the repository root.

```bash
bash deploy/test/checks-s5-guide-test.sh --check deploy/test/README-s5.md
```

## Adapter preflight

Use the [adapter preflight record](../../.plans/plans/go-s5-client-runner/preflight.md)
for the Linux and macOS package and service details.

1. **Native service start**. Run the pinned adapter through the native service
   under its installed service account. Verify the adapter package digest.
   Open a signed-in Claude Code session and send a short prompt. Observe an
   answer from that session.
2. Record the candidate commit, platform, package, adapter version, digest
   verification, service account used, session opening, and observed answer
   for each platform. Mark a platform pending until both the session and answer
   have been observed. Keep this record with the adapter preflight.

## Run the deployed repository check R14

1. Sign in to the deployed website. Approve the machine if it is waiting for
   approval. Wait for it to appear online on the Machines page.
2. Open the repository form from the sidebar. Select the enrolled machine and
   enter the path of an existing Git checkout that the service account can
   read. Use a repository with one saved checkout on that machine so you can
   verify its release at the end. Compare the displayed base branch, remote,
   and working tree status with the checkout.
3. Close the form. Open it from that machine's row on the Machines page.
   Confirm the machine is already selected. Enter the same checkout path and
   compare all three fields again.
4. Add the repository and reload the website. Confirm the repository tree
   shows the saved folder on the chosen machine. Record the observations for
   the two entry points and the saved folder.

## A22. First real lead

1. Open the project creation form. Choose the repository added in R14,
   the enrolled machine, and its signed-in Claude Code option. Enter a
   goal that invites a visible answer, such as asking for a read-only summary
   of the checkout with a shell command shown as an example. Submit the form.
   Wait for the actual project and its lead to open. Keep that project address
   in the browser for the reload.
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
   group on the client machine with `ps -ax -o pid=,ppid=,pgid=,comm=`. Use the
   menu at the head of the lead's column to stop it. Observe the lead enter a
   stopping state. Repeat the process listing to confirm that no member of the
   group remains. Confirm the website reaches the stopped state after exit.
   Verify the release by starting a verification lead with the same machine
   and repository. Wait for the verification lead to answer and become idle,
   then stop it.

Record the growing first answer, the complete second answer, the separate
cancellation, the return to idle, and the saved content at the original
address. Record the stopping state, the confirmed process group exit, the
stopped state, and the checkout release. Record that the address stayed the
same, and keep the address, checkout details, and credentials out of the
handoff. Keep the deployed browser evidence with the candidate's release
record. Mark unobserved checks pending.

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
