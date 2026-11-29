# Post-build review 6r4c of item 6 of the plan go-s5-client-runner

Task identifier: postbuild-go-s5-client-runner-item-6r4c. Nonce: 99d6a8. Reviewer: claude-sonnet-5-5, high.
Range: `5450f8a9..d5f86bf3` on `sprint-0`, files `output.go`, `acp_decode.go` and `output_test.go` only.

## Verdict

REVISE.

## Top finding

Cutting a title to its display length before screening lets a registered secret that straddles the cut reach the website as a partial value, which the earlier code did not do (post-item-6r4c 1).

## What the repair closes

Finding 1 of `post-build-item-6r3c.md` is closed. Tool titles and permission titles of 9,000 and 40,000 bytes, in either key order, with duplicates, at reader sizes of 4,096 and 8,192 bytes, now give a bounded row and keep the agent running. The credit peaks at 57,344 bytes, below the budget of 65,536, and returns to zero.

The diagnostic of finding 3 is closed. A table whose eight slots are all live now says "The agent's tool table is full." and the unknown-status and late-update paths keep their own text.

Ordinary traffic is unharmed in the cases that I tried: 200 mixed frames, a title before `sessionUpdate`, an update with no title, a title on `agent_message_chunk` and `session_info_update`, invalid UTF-8, an escaped NUL, a truncated frame, and titles of exactly 511, 512 and 513 bytes.

## What I ran

- `go vet ./src/client/internal/runner ./src/client/internal/link` printed nothing.
- `go test -race -count=1 ./src/client/internal/runner`, skipping `TestSprint5SessionSetup`, `TestSprint5PermissionRefusal` and `TestSprint5Description` (red for item 5): `ok`.
- `go test -race -count=3` of `LongVisibleTitles`, `FullToolTableDiagnostic`, `ToolSlotPressure`, `IdenticalScreenedOutputStopsGroup`, `LargeVisibleRecords` and `StopDrainsBufferedPipeBytes`: `ok`.
- `go test -race -count=1 ./src/client/internal/link -run 'TestSprint5(OutgoingSecrets|StaleScreeningRetriesAtFinalAppend|ReplacementCollision)'`: all four `PASS`.
- `sha256sum -c .foundry/go-rewrite/frozen-s5-runner-6.sha256` on the reviewed commit: the three listed files print `OK`.
- Not run: the paired suite, PostgreSQL, the whole-tree gate, and the native macOS and Linux runs. The orchestrator runs them on the host.

## Mutations in a scratch copy

| Mutation | Result |
| --- | --- |
| Permission ellipsis threshold lowered to the subject limit (1,024) | `TestSprint5OutputLimits` fails. |
| Cut the title at a byte instead of a character boundary | `TestSprint5OutputLimits` fails. |
| Never release the title credit in `readACPFrame` | **All tests pass.** See finding 2. |
| Drop the title term from the request size in `output.go` | **All tests pass.** See finding 2. |
| Tool ellipsis threshold raised to 8,192 | The run did not finish in 120 seconds and I stopped it. I draw no conclusion. |

## Findings

### post-item-6r4c 1: a title is cut before screening, so a secret across the cut leaks in part

- Severity: MINOR (a security hardening point; the regression from the baseline is real).
- Tie: seam of the outgoing filter, plan item 6 ("Cap titles at 512 bytes with an ellipsis, and note subjects at 1,024 bytes"), check A16.
- Statement: `visibleTitle` keeps only the first 512 or 1,024 bytes of a title, and the filter then sees a title that ends in the middle of a registered secret. The filter in `src/client/internal/link/filter.go` masks only complete registered values, so the remaining prefix of the secret is shown. At the baseline `5450f8a9` the whole title was screened first and the same input leaked nothing.
- Evidence: `acp_decode.go:428` to `acp_decode.go:470` cuts before screening. In a scratch probe in the link package, a tool title with a registered secret starting at byte 480, 495 or 500 showed 25, 10 or 5 characters of it. At byte 505 nothing showed, because the ellipsis cut removed all of it. A permission title with the secret at byte 1,000 or 1,010 showed a prefix, and a 9,000-byte permission title with the secret at byte 490 showed a prefix. The baseline showed none of these.
- Failure scenario: an agent prints a long command line that contains a configured secret near the 512th byte of a tool title. The website shows the first characters of the secret.
- What must hold and where: screening of a title must see the whole title, or the cut must stay clear of any registered value, before the text becomes a visible row. The place is the route from `visibleTitle` through `recordWithTitles` to `OutputFilter.Display`. A test must plant a registered secret across the cut for both a tool title and a permission subject.

### post-item-6r4c 2: two mutations of the credit and size accounting pass every test

- Severity: MAJOR.
- Tie: plan item 6, "Done when" row for long titles; check A16.
- Statement: no test fails when the title credit is never released, and no test fails when the title bytes are left out of the request size.
- Evidence: the release is at `acp_decode.go:49` to `acp_decode.go:51`, and the size term is `output.go:370`. With the release removed, a probe of 300 tool frames with 600-byte titles each (a long shell command is ordinary) ends the agent with "The agent returned an invalid protocol frame." after 71 rows, and the credit stays at 59,408 and above. Without the mutation the same probe gives 301 rows, no error, and credit back at zero. All frozen tests pass with the mutation.
- Failure scenario: a later edit drops or moves the deferred release, and a session of a few dozen long tool titles ends with a protocol error that no test warns about.
- Fix: add a test that sends many frames with titles over the cap and requires every row, no error, and a final credit of zero. Add a test that holds the sender and sends titles near the budget, so that the size term matters.

### post-item-6r4c 3: the permission subject changes length at 8,192 bytes

- Severity: MINOR.
- Tie: plan item 6; check A16.
- Statement: a permission title of 1,025 to 8,192 bytes gives a subject of 1,024 bytes with no ellipsis. A title of 8,193 bytes or more gives a subject of 512 bytes with an ellipsis. The frozen tests leave this range open, and the builder explains the threshold as a choice in `s5-runner-6r4-build.md`.
- Evidence: `acp_decode.go:417` passes `outputRecordRoom` (8,192) as the ellipsis threshold, and `acp_decode.go:460` compares against it. A probe with permission titles from 1,000 to 9,000 bytes shows the jump, for example a note of 1,022 characters at one size and 512 at the next.
- Failure scenario: the subject of one permission note is twice as long as that of a slightly longer one, and the first one shows no sign that text was cut.
- Fix: use one threshold, the subject limit, for the ellipsis, and add a test at 1,024, 1,025, 8,192 and 8,193 bytes.

### post-item-6r4c 4: a title that is not a string still ends the agent

- Severity: MINOR.
- Tie: plan item 6; check A16.
- Statement: a `title` whose value is an object of about 20 KB does not go through `visibleTitle` as a bounded string, and the frame is refused as invalid.
- Evidence: the probe `TestZZ` with an object title of 20 KB gave the protocol-frame error.
- Failure scenario: an agent that sends a structured title ends its own run. I rate this unlikely in ordinary traffic, so it is a note and not a blocker.
- Fix: skip a non-string title as the other ignored fields are skipped, and show the row without a title.

## Design checks

A16 (bounded visible text) holds for ordinary lengths and fails the secret case in finding 1. H checks on history are not touched by these three files.

## Grade

7 out of 10. The repair does what it set out to do and opens no ordinary-traffic fault, but it takes back a screening property that the baseline had, and two of its accounting parts have no test.
