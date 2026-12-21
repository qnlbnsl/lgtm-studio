# Handoff: the desktop's startup, its website copy, and voice

This document is the starting point for an agent that continues three pieces of work from 2026-12-20.
The owner decided on 2026-12-20 that another agent continues them.
Each piece has a document of its own, and this page says what state each one is in.

## The three pieces

| Piece | Document | State |
|---|---|---|
| What the desktop starts, and when | [The startup design](2026-12-20-desktop-startup-sequence.md) | Design on `dev`. Nothing built. Four decisions open. |
| The desktop's copy of the website | [The website copy](2026-12-20-desktop-website-copy.md) | Code on this branch. Seventeen findings open. Four decisions open. |
| Voice in the window | [The voice design](2026-12-20-voice-in-the-window.md) | Design on this branch. Nothing built. Three decisions open. |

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

The startup design gives the desktop one main window for every choice.
The website copy has to serve that window for every kind of server.
The first open finding of the website copy is therefore best solved inside the startup work.

Voice does not depend on the other two.
It needs the microphone fix of pull request 192, which is merged.

## A suggested order

1. Get the owner's answers to the open decisions in the three documents.
2. Build voice in the window. It is the piece the owner asked for most recently, and it stands alone.
3. Build the startup sequence.
4. Finish the website copy inside the startup work, or fix findings 4 to 9 on this branch first.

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
