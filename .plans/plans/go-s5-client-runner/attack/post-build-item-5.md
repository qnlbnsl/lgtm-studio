# REVISE

The session binds the adapter to the checkout by its saved name only, and a name check before each prompt is the one thing the plan says is insufficient.

Line numbers below refer to commit `b840d0058692be5129cb338ecb88302b1d31312f`, the end of the named range. Later commits for item 7 moved some lines.

## post-item-5 1 (MAJOR, A1 and plan)

The adapter receives the saved folder name as its working directory, and the only proof of the binding is a name comparison made by the client. By reading, `session/new` sends `directory.Name()` as `cwd`. The client then compares the held descriptor with `os.Lstat` of the same name, once before `session/new` and once before each prompt write. The plan says that a matching path precheck alone is insufficient and asks for proof, before the goal, that the adapter and its tools use the held directory. The builder's result file states that no adapter or companion witness exists and that a scripted resolver double stands in. There is also no field or callback in the session that a later witness could fill, so the pin work cannot attach to this code without changing it. [Directory name sent as working directory](../../../../src/client/internal/runner/acp.go#L145) · [Name-based comparison](../../../../src/client/internal/runner/acp.go#L150) · [Precheck at open](../../../../src/client/internal/runner/acp.go#L93) · [Precheck at prompt](../../../../src/client/internal/runner/acp.go#L343) · [Plan, item 5](../plan.md#L200) · [Builder admission](../../../../.foundry/go-rewrite/results/s5-runner-5-build.md)

Failure scenario: the checkout is replaced after the prompt-time comparison and before the adapter's first tool call, or between the adapter's own resolution of `cwd` and the client's comparison. The comparison passed, the goal was delivered, and the tools act in the substitute. The frozen cases `checkout_replaced_after_launch` and `checkout_replaced_before_goal` only replace the folder before a comparison, so both pass. This is the unproved-binding path that the plan wants to end in FOLDER_CHANGED before goal delivery.

Fix: give `openSession` a place for the binding proof that the adapter recipe supplies, for example a witness that the adapter reports from inside the held directory, and refuse the goal when it is absent. Until the pin exists, say so in the plan's item 5 row instead of reporting the binding as done. Test the replacement after the last comparison.

## post-item-5 2 (MINOR, issue 1744 and plan)

A valid frame can still end the agent before the new control path reads it, so issue 1744 is not closed for every reply or unknown notification. By reading and by a live probe, the header peek runs over the default 4,096-byte buffer. When a top-level key of a frame straddles that boundary, the key read fails and the header returns the fixed invalid-frame error. A failed value read returns softly instead, so the outcome depends on where the boundary falls. The probe used `{"jsonrpc":"2.0", ... many small keys ..., "method":"x/y"}`. Frames of 4,030, 4,075, 4,093 and 4,102 bytes were read, and the header still found the method. Frames of 4,120 and 4,129 bytes whose key straddled the boundary ended the session, and so did a reply of the same shape. A blank line between frames also ended the session. The 3,000,000-byte string parameter, a 500,000-element array, a 200,000-byte stale reply, a stale reply with 100,000 keys and a 100,000-byte unknown request all left the session alive, so the incremental skipping itself holds. [Header peek](../../../../src/client/internal/runner/acp_wire.go#L21) · [Key read that fails hard](../../../../src/client/internal/runner/acp_wire.go#L49) · [Issue 1744](../../../../docs/issues.md#L8499)

Failure scenario: an adapter sends a notification or reply that has more than about 4,000 bytes of small top-level fields before `method` or `result`. The frame is valid JSON-RPC, and the agent ends with the invalid-frame outcome. The frozen tests have no oversized reply and no oversized unknown notification, and the builder's result file says so.

Fix: treat a failed header key read as "method unknown" and let the control reader classify the frame, as the value path already does. Add a case with the discriminating key after 4,096 bytes of small fields, and decide in the plan whether a blank line ends the agent.

## post-item-5 3 (MINOR, plan)

A setup or configuration reply larger than 32,768 bytes ends setup, so the plan's cut path cannot work for a long list of choices. By a live probe through `call`, a `session/new` reply with a 32,000-byte padding field was accepted, and one with 34,000 bytes failed with the fixed setup error. The reply is held in the same decoder record that the output pipeline bounds by 32,768 bytes. The plan says that size omissions set `cut` and keep a usable base. An adapter whose option list is larger than the record limit gets `HARNESS_DESCRIPTION_FAILURE_OTHER` instead, and a start against it fails the same way. [Control reader](../../../../src/client/internal/runner/acp_wire.go#L171) · [Value record](../../../../src/client/internal/runner/acp_wire.go#L339) · [Description rule](../plan.md#L204)

Fix: either raise the reply bound for setup frames above the encoded description cap, with the adapter's labels and descriptions in mind, or state the reply bound in the plan and give a reply over it a distinct outcome. Add a case with a reply just over the bound.

## post-item-5 4 (MINOR, plan and A3)

The reader waits for the writer, so a parked prompt write stops the reading of the adapter's output. By reading and by a live probe, the reader answers unsupported requests and permission requests through the same writer semaphore as the prompt, with a context that ends only when the reader exits. The probe parked a prompt write on a pipe that nobody drained and then sent two frames. The first frame was consumed, and the second was consumed only when the prompt's own three-second context ended. `cancel` uses the same semaphore, so a cancel also waits behind a parked prompt write until its context ends. The plan wants one serialized writer and a reader that delivers in receive order. [Reader reply path](../../../../src/client/internal/runner/acp_wire.go#L144) · [Permission reply path](../../../../src/client/internal/runner/acp_wire.go#L628) · [Writer semaphore](../../../../src/client/internal/runner/acp.go#L411) · [Cancel](../../../../src/client/internal/runner/acp.go#L370)

Failure scenario: a large goal fills the adapter's input pipe while the adapter is itself blocked writing a request to its output. The reader is parked on the semaphore, so the adapter's output is not drained, and the pair waits until the prompt's context ends.

Fix: give the reader replies a bounded queue or a separate short deadline so that the reader never waits on the prompt write. Test it with an undrained input and a pending request.

## post-item-5 5 (MINOR, plan)

The description does not take a prefix of its ordered sequence, and it keeps probing models after the size cut. The plan says to take fitting prefixes in the order of modes, default-model efforts, default model and remaining models. By reading, each group is appended on its own, so a cut of one group does not stop the next. After a model is included with a cut effort list, later models are still tried. After a model is not included at all, the loop still calls `session/set_config_option` for every remaining model and discards the result, so an adapter with many models costs one round trip each until the 120-second limit. [Group loop](../../../../src/client/internal/runner/describe.go#L134) · [Model loop](../../../../src/client/internal/runner/describe.go#L152) · [Plan rule](../plan.md#L204)

Fix: stop probing at the first model that does not fit, and state in the plan whether the prefix is global or per group. Test the order with a cut in the middle group.

## post-item-5 6 (MINOR, A18 hardening)

An unset display filter silently turns off all screening in the describer and in the session. By reading, `describer.filter` and `acpSession.filter` are zero values by default, and `display`, `screenOptions` and `safeKey` skip the secret check when the functions are nil. The builder's handoff relies on item 7 and item 8 to supply the filter. What must hold: every production constructor of a describer or a live session passes the shared filter, and a missing filter refuses to start instead of passing values through. This belongs in the constructors of items 7 and 8, with a test that fails when the filter is absent. [Describer filter field](../../../../src/client/internal/runner/describe.go#L21) · [Display](../../../../src/client/internal/runner/describe.go#L204) · [Session safe key](../../../../src/client/internal/runner/acp.go#L333) · [Builder handoff](../../../../.foundry/go-rewrite/results/s5-runner-5-build.md)

## post-item-5 7 (MINOR, plan)

Three wrong implementations pass every frozen case. A scratch copy shows each of them. First, removing the check that the effort is still the requested one after the final mode re-application leaves all three selectors passing, because no scripted reply resets the effort at that step. Second, setting the describe timeout to one hundred times the startup limit passes, because no case observes the deadline or the command expiry that the plan asks for. Third, no case covers an oversized reply or an unknown notification, which is the reason finding 2 went unseen. [Setup check](../../../../src/client/internal/runner/acp.go#L314) · [Describe deadline](../../../../src/client/internal/runner/describe.go#L48) · [Frozen setup cases](../../../../src/client/internal/runner/acp_test.go#L30)

Fix: add a script where the last mode reply resets the effort, a describe case with a command context that ends early, and the oversized frames of findings 2 and 3.

## Post-build scenarios and verification

The plan marks no place of item 5 as `UNREVIEWED FIX`, and the latest register lists none for it. The post-build row for an unpublished description, a present live choice, a disappeared live choice and a withheld prompt is covered by the frozen cases `unpublished_refusal` and `cancelled_turn_retires_request_and_reuses_session`, and it passed. The server's receipts and the applied lead state remain item 7, item 8 and Stack Checks work.

The two frozen test files match the digests in the manifest. At `b840d005` in a scratch copy on Linux with Go 1.26.0, `go test -race ./src/client/internal/runner -run '^TestSprint5(Description|SessionSetup|PermissionRefusal)$' -count=1 -v` printed `PASS` for all three tests and `ok` for the package. The plan's second selector, with the scripted agent package, printed `ok` for both packages. `go vet ./src/client/...` printed nothing. I did not run the first selector's link and app packages, the whole-tree gate or any real-adapter check. The orchestrator can run `go test -race ./src/client/internal/{runner,link,app} -run '^TestSprint5(GuardJournal|OutputLimits|OutgoingSecrets|CredentialRefresh)$' -count=1 -v` on the host.

Named mutations, applied one at a time in the scratch copy:

| Mutation | Result |
|---|---|
| Select `allow_once` instead of `reject_once` | Three permission cases fail |
| Duplicate a choice | `ordered_screened_choices` fails |
| Charge the wrapper to the inner limit | `exact_inner_budget` fails |
| Omit the cut marker | `exact_inner_budget` fails |
| Set the mode after the model and effort | Two setup cases fail |
| Skip the mode re-application | `unpublished_refusal` fails |
| Skip the directory check at prompt | `checkout_replaced_before_goal` fails |
| Skip the effort re-check | All pass (finding 7) |
| Lengthen the describe deadline | All pass (finding 7) |

Control-frame probes ran against an in-memory session with pipes. Nothing outside the scratch folder was started, and no process remains.

Grade: 7 out of 10.
