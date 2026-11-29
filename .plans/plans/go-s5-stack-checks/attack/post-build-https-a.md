SHIP

The startup test still passes if the server validates the listed Hypertext Transfer Protocol Secure (HTTPS) origins and then discards their policy before serving requests.

## Findings

### post-https-a 1 · MINOR · Decision 30 of 2026-11-29

The startup test observes readiness and health. The router answers the health request before applying the origin policy. In a scratch control, the test passed after startup was changed to validate the additional origins and give the router the public-origin-only policy. The built code gives the router the full policy. [Decision](../decisions.md#L34) · [Startup test](../../../../src/server/internal/app/start_test.go#L292) · [Health dispatch](../../../../src/server/internal/api/server.go#L247) · [Policy construction](../../../../src/server/internal/app/start.go#L211) · [Router wiring](../../../../src/server/internal/app/start.go#L301)

With that regression, the deployed server could report healthy while refusing session calls from both configured HTTPS origins. Extend the startup test to send a session discovery call with each configured origin and require a successful response from the running handler.

### post-https-a 2 · MINOR · Decision 30 of 2026-11-29

The design admits explicitly listed Internet Protocol version 6 (IPv6) loopback. The frozen origin test exercises it only as an unlisted refusal. Removing the IPv6 address from the new branch's supported host set left the full authentication command and both focused session and startup tests green. An independent policy probe passed on the built code and failed at construction with that change. [Decision](../decisions.md#L34) · [Required host set](../../../../.foundry/go-rewrite/tasks/https-design.md#L131) · [Frozen cases](../../../../src/server/internal/auth/origin_test.go#L74) · [Host check](../../../../src/server/internal/auth/origin.go#L179)

With that regression, a server configured with an explicitly listed IPv6 HTTPS loopback origin fails to start. Add a separate positive case that lists the IPv6 origin and requires the Secure cookie with `SameSite=Strict`. Keep the existing unlisted refusal in its own case.

## Post-build checks and implementation

The plan and its round-one findings register have no unreviewed-fix entry for item 10a. Decision 30 arrived after that register and defines the item in the decision table and the HTTPS design. The plan's existing post-build scenarios concern the link cutover, process and transaction boundaries, private smoke, and the owner's first real lead. The Sprint 5 and history checks and the seam rulings add no server-origin scenario. [Register](round-1-findings.md#L53) · [Post-build checks](../plan.md#L494) · [Test-writer scope](../../../../.foundry/go-rewrite/results/s5-https-a-tests.md#L93) · [Sprint 5 checks](../../../../docs/specs/2026-11-27-running-an-agent-design.md#L758) · [History checks](../../../../docs/specs/2026-11-28-server-authority-on-history-design.md#L152) · [Seam rulings](../../../../.foundry/go-rewrite/tasks/s5-seam-check.md#L31)

By reading, the parser requires a loopback host for a plaintext public origin. The new branch assigns the Secure, Strict mode to the three supported HTTPS loopback names only as it reads the allowlist. Request handling still requires an exact normalized origin match, including its port. The two cookie modes use distinct host-only cookie names, and the reader selects the configured name. The session test confirmed that the opposite cookie alone fails in either mode and that HTTPS sign-out revokes only its own session. The policy map is populated before publication and read during requests. The new branch opens no resources and adds no logging. [Plaintext validation](../../../../src/server/internal/auth/origin.go#L135) · [Allowlist construction](../../../../src/server/internal/auth/origin.go#L62) · [Request lookup](../../../../src/server/internal/auth/origin.go#L109) · [Cookie reader](../../../../src/server/internal/auth/cookie.go#L11) · [Session assertions](../../../../src/server/internal/api/session_test.go#L408)

The deployment must keep direct plaintext access confined to loopback and keep the backend unpublished, as the design requires for mode selection by the Origin header. The live proxy and browser checks belong to items 10b and 10c. [Security boundaries](../../../../.foundry/go-rewrite/tasks/https-design.md#L287) · [Item split](../decisions.md#L34)

## Test output on the built commit

The tests ran from an archive of `fa719038`. All three frozen file digests matched. The two PostgreSQL runs executed one after the other.

| Command | Output |
| --- | --- |
| `go test -count=1 ./src/server/internal/auth` | `ok github.com/qnlbnsl/lgtm-studio/src/server/internal/auth 1.755s` (exit 0). |
| `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/internal/api` | `ok github.com/qnlbnsl/lgtm-studio/src/server/internal/api 30.451s` (exit 0). |
| `deploy/test/with-postgres.sh -- go test -count=1 ./src/server/internal/app` | `ok github.com/qnlbnsl/lgtm-studio/src/server/internal/app 184.275s` (exit 0). |

## Mutation results

Each planned mutation ran the frozen `TestPlainLoopbackPublicAdmitsListedHTTPSLoopbackOrigins` independently in the same scratch copy. Selecting the plaintext cookie mode failed the assertions for both listed origins at line 68 (exit 1). Ignoring the allowlist for HTTPS loopback failed the unlisted port and unlisted IPv6 assertions at line 57 (exit 1). The unmodified control passed in 0.008 seconds. [Named mutations](../../../../.foundry/go-rewrite/tasks/https-design.md#L238) · [Assertions](../../../../src/server/internal/auth/origin_test.go#L52)

The additional startup control printed `PASS` in 1.503 seconds despite discarding the validated policy. With listed IPv6 support removed, the authentication package printed `ok` in 1.747 seconds, and the focused startup and session packages printed `ok` in 1.252 and 4.465 seconds. The separate IPv6 probe exited 1 with the cross-site configuration diagnostic under that mutation and selected the Secure, Strict mode on the unmodified candidate.

**Grade 9/10.**
