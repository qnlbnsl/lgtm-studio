# Handoff: the desktop's startup, its website copy, and voice

This document is the starting point for an agent that continues three pieces of work from 2026-12-20.
The owner decided on 2026-12-20 that another agent continues them.
Each piece has a document of its own, and this page says what state each one is in.

## The three pieces

| Piece | Document | State |
|---|---|---|
| What the desktop starts, and when | [The startup design](2026-12-20-desktop-startup-sequence.md) | Connect works before machine approval. Switching offers a clean exit. |
| The desktop's website | [The website design](2026-12-20-desktop-website-copy.md) | The release bundles the website in Electron. The earlier download code has seventeen review findings to account for. |
| Voice in the window | [The voice design](2026-12-20-voice-in-the-window.md) | GPT-Live comes first. Grok Voice follows later. Studio validates sign-in and tool calls. |

On 2026-12-20, the owner answered the eleven design questions.
Keep pull request 198 open for repairs and carry all three pieces of work there.
The answers describe the target behavior. Implementation and verification remain separate work.
Names for loopback previews and simultaneous server connections are deferred.

One rule of the owner joins them.
No add-on runs on the server.
[Issue 2517](../issues.md) records that rule and the two built-in add-ons that break it.

## What is already merged

Pull request 192 is on `dev`.
It lets a desktop connected to a plain Hypertext Transfer Protocol (HTTP) server ask for the microphone.
The owner confirmed on 2026-12-20 that it works on a Mac.
[Issue 2513](../issues.md) records it.

## What this branch holds

The branch is `feat/desktop-website-bundle`, which is pull request 198.
It holds the code of the website copy and every document named above.
It has `dev` at `6581dded7` merged in.

Two document-only pull requests are merged into this branch as well.
Pull request 200 added the add-on issue.
Pull request 202 added the voice design.
Merging this branch closes both.
Either can still be merged alone.

## How the pieces depend on each other

The desktop serves its own interface in one main window for Personal and Connect.
The server supplies services regardless of how the desktop reaches it.
Voice can move to the window independently using the microphone fix in pull request 192.

## A suggested order for the builder

1. Start with GPT-Live and verify the boundary between the add-on and Studio.
2. Combine the startup changes with the packaged website and account for each earlier website finding.
3. Verify machine approval, clean exit, contract matching and the update prompt across the supported deployments.
4. Leave Grok Voice for later. Do not offer a provider that is unavailable.

## Things an agent should know before it starts

- The owner asked for a design first and a separate builder. Ask before choosing between two designs.
- Every change needs a review by another model before the owner sees it. The first version of pull request 192 and of pull request 198 both went out without one, and both had defects.
- Check each claim in a pull request description against a run. Say which paths were not run.
- Material about a hosted offer is not tracked in this repository.
- The desktop's tests that start Electron need the Electron package installed under `src/desktop`.
- On a host where containers start and stop, run the browser suite inside a network namespace that holds only loopback: `unshare -rn sh -c 'ip link set lo up && pnpm exec playwright test --config src/frontend/playwright.config.ts'`. Chromium otherwise drops its connections when a network interface changes.

## How this behaves in each deployment mode

This page describes documents and not a behavior.
Each of the three documents has its own section on [the deployment modes](../modes.md).
