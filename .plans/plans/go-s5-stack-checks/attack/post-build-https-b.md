SHIP

The launcher's retry, empty-file check and failure message for copying the web server's root certificate are not covered by any test, so a wrong launcher that tries once and swallows a failure passes every frozen test.

- Task identifier: postbuild-go-s5-stack-checks-https-b
- Nonce: 3b35f0
- Item: 10b of decision 30 of 2026-11-29. Build commit `5bf4cb35`, test commit `138e3758`.
- Reviewer: Claude (claude-sonnet-5-5, high). I did not build this code and did not write its tests.

## Findings

### post-https-b 1 · MINOR · plan, decision 30 of 2026-11-29

The certificate copy in the launcher has three behaviors that no test observes: the retry loop, the check that the file is not empty, and the failure message with a nonzero exit. [Copy function](../../../../deploy/up.sh#L190) · [Only frozen case that reaches it](../../../../deploy/test/stack-up.sh#L632)

Evidence: the text `Could not copy the website root certificate.` appears in no test file. The stack stand-in used by the frozen case always has the root ready, so the first attempt always succeeds. In a scratch copy of `5bf4cb35` I made three changes together: one attempt instead of five, no `-s` check, and `return 0` in place of the message and `return 1`. The frozen case `up_prints_the_https_address_and_copies_only_the_root` still printed `PASS` and `1 passed, 0 failed`.

Failure scenario: with that wrong launcher, a web server whose root is not yet written on the first attempt leaves the launcher at exit status 0. It prints `the website root certificate is at <state>/web-root.crt` for a file that does not exist, or for a stale copy from an earlier run. The reader then trusts a path that is wrong. The retry exists because the design says "I did not determine whether Caddy has written `root.crt` before the web healthcheck passes", and nothing tests that answer.

Fix: add one case that wraps `compose exec` so that the first two reads fail or return nothing, and require exit status 0 with the file present. Add a second case in which every read fails and require a nonzero exit, the message, and no `web-root.crt`.

### post-https-b 2 · MINOR · plan

An equal or invalid `LGTM_WEB_HTTPS_PORT` is not checked before the stack starts. The launcher's preflight only runs `compose config --quiet`, and it discards the output. [Preflight](../../../../deploy/up.sh#L72) · [Settings table row](../../../../deploy/README.md#L64)

Evidence: in a scratch Compose project (not the stack) I published two ports of one service on the same host port. `compose up` failed after the container was created, with `Bind for 127.0.0.1:19000 failed: port is already allocated`. For the stack, `docker compose config --quiet` with both settings equal printed nothing and passed. With `LGTM_WEB_HTTPS_PORT=abc` it printed `invalid hostPort: abc`, which the launcher hides behind `the settings cannot be read; check the quoting in deploy/.env`. No test sets the two ports equal.

Failure scenario: a person who gives both settings the same number, against the guide's own sentence "Choose a port different from the HTTP port", waits through the database, vault, image build and server phases. They then get Docker's message, which does not say that the two settings collide.

Fix: after `preflight`, refuse equal values with one sentence that names both settings, and add a case beside `up_names_a_taken_port`.

### post-https-b 3 · MINOR · plan

`deploy/example.env` still describes one port, and the test that guards it fixes it to one. [Comment](../../../../deploy/example.env#L4) · [Guard](../../../../deploy/test/stack-web.sh#L184)

Evidence: the file says "The port on the loopback address at which the website opens." and lists only `LGTM_WEB_PORT=8787`. The launcher now prints the HTTPS address first, and the guide lists `LGTM_WEB_HTTPS_PORT` as a setting. The case `example_settings_list_every_setting` passes because it allows exactly two lines. Leaving the HTTPS port out was the design's smaller choice (section (4)), so the missing line is not a defect. The stale comment is.

Failure scenario: a person who copies the example file reads that the website opens at the plain port, opens it, and never learns that the page they should use is the HTTPS one. The test name also promises "every setting", which is no longer true.

Fix: change the comment to say that this is the plain port, and that the HTTPS port has its own setting with the default 8788. Rename the case or add the setting to the file and to the case.

### post-https-b 4 · MINOR · plan

The guides for disposable stacks still say that `LGTM_WEB_PORT` alone isolates a stack. [Isolation row](../../../../deploy/test/README-s4.md#L68) · [Run steps](../../../../deploy/test/README-s4.md#L7) · [Check guide](../../../../deploy/test/README.md#L14)

Evidence: the builder updated the address rows of `deploy/test/README.md` but not these three places. The private fixtures set the second port themselves, which the frozen `web-testlib.sh` shows. A stack started by hand follows the guide.

Failure scenario: a person who starts a second disposable stack by hand, with its own `LGTM_WEB_PORT` as the guide says, publishes 8788 twice. The second stack's web server fails to start with a port message, or collides with a stack that already holds 8788.

Fix: add `LGTM_WEB_HTTPS_PORT` beside `LGTM_WEB_PORT` in the three places.

### post-https-b 5 · MINOR · plan

A first reader on a black-and-white terminal over Secure Shell (SSH) is not led from the first visit to the forward. [Start section](../../../../deploy/README.md#L85) · [Trust section](../../../../deploy/README.md#L98) · [Forward section](../../../../deploy/README.md#L277) · [Linux command](../../../../deploy/README.md#L119)

Evidence, read as the reader:
- "Open the HTTPS address in your browser" comes first, and the forward that makes that possible from another computer is 180 lines below with no link from either of the two sections above it. "Copy that file to it first" has no command either.
- The Linux command uses `certutil`, which is not installed by default. Chromium's own guide, which I fetched, names `libnss3-tools` for Debian and Ubuntu and `nss-tools` for Fedora. The guide here names neither.
- I checked the path claim. Chromium's guide says "Since M146, Chromium defaults to `$HOME/.local/share/pki/nssdb`" and that an existing `$HOME/.pki/nssdb` is still used. The builder's path and its fallback sentence are correct.
- Acronyms are expanded at their first use (HTTP, HTTPS, SSH, NSS). The first `HTTP/2` is not explained, which the writing rules ask for. Every sentence carries one claim.

Failure scenario: the reader runs the printed `certutil` line, gets `command not found`, and has nothing in the guide to look up. On an SSH-only machine they open `https://127.0.0.1:8788/` on the wrong computer and see a refused connection.

Fix: add one sentence to the start section that points to the forward section. Name the package for `certutil`. Add the `scp` line for the certificate to the trust section.

### post-https-b 6 · MINOR · plan, decision 30 of 2026-11-29 (security hardening, not blocking)

The web server's root authority key now exists in the state folder, and a browser that trusts the root trusts every name that it signs. [Folder rule](../../../../deploy/stack-prepare.sh#L75) · [Copy rule](../../../../deploy/up.sh#L194) · [Trust statement](../../../../deploy/README.md#L99)

What must hold, and where:
- `$state/web` stays owned by 10003 with mode 0700. `stack-up.sh` pins this after `prepare`.
- The launcher copies only `root.crt`, never the key. `stack-up.sh` pins this with a PEM-block count and a `PRIVATE KEY` search.
- The guide keeps its sentence that the root signs "for any name". It does.
- The key stays out of image layers, logs and the error texts of the launcher. The launcher sends the standard error of the read to `/dev/null`, and I found no print of the file's contents.

I found nothing that breaks these.

## Post-build checks and implementation

Item 1, the places that no reviewer read before the build: the plan has no `UNREVIEWED FIX` marker, and the newest register has no "Not reviewed before the build" section. The plan's "Post-build checks" list five scenarios, and none belongs to item 10b. Decision 30 arrived after the register. There was no scenario to run. [Plan](../plan.md#L494) · [Register](round-1-findings.md) · [Decision 30](../decisions.md#L34)

Item 2, the code against the design: each part does what design sections (1) and (2) say.
- `deploy/Caddyfile` swaps `auto_https off` for `auto_https disable_redirects`, adds `skip_install_trust` and `default_sni 127.0.0.1`, and adds the two HTTPS sites. [Caddyfile](../../../../deploy/Caddyfile#L4)
- `deploy/compose.yaml` publishes `127.0.0.1:${LGTM_WEB_HTTPS_PORT:-8788}:8443`, lists the two HTTPS origins on the server, keeps `LGTM_PUBLIC_URL` plain, and binds `$state/web` to `/data` with `create_host_path: false` and `XDG_DATA_HOME=/data`. [Compose](../../../../deploy/compose.yaml#L168)
- `deploy/stack-prepare.sh` creates `/state/web` and gives it to 10003:10003. [Prepare](../../../../deploy/stack-prepare.sh#L75)
- `deploy/up.sh`:
  - The vault route fixes the second port too.
  - `find_address` reads both ports.
  - The root is copied through a private temporary file and `mv -T`.
  - The HTTPS line and the certificate path print before the plain line, which stays last. [Launcher](../../../../deploy/up.sh#L235)
- The `mv -T`, `flock` and `realpath -m` calls are GNU-only, but the launcher already needed them, so I do not report this.
- The one difference from the design is the Linux database path of the guide, and the builder's choice is the correct one (finding 5).

Item 3, the tests. The only wrong implementation that every test accepts is the one in finding 1. The builder's five mutations all failed a test, and I did not repeat them. I ran one more of my own, the launcher mutation of finding 1, which passed. The Compose, preparation and Caddy mutations I considered (a wrong owner, a wrong mode, an unpublished port, a missing `read_only`, a name that is not matched) are each pinned by an exact comparison in the frozen cases.

Item 4, defects of the code: I found no race that matters, no leak and no swallowed error other than the untested path of finding 1. The temporary file is created with `umask 077` in the state folder, and the `cleanup` trap removes it. The failed read of the certificate sends its error text to `/dev/null`, and no secret reaches the output.

Item 5, the design: the changes match decision 30 and the design's security findings. Nothing in the running-agent design (A1 to A22) or the history design (H1 to H13) gives a rule that the new listener breaks. A22's first step now names the HTTPS address. [README-s5](../../../../deploy/test/README-s5.md#L79)

The two fixture self-tests `sprint4-fixture-test.sh` and `sprint4-fixture-review-test.sh` were out of scope. I did not run them.

## Test output on the built commit

All were run from the checkout at `5bf4cb35` with the working tree otherwise clean for these files.

| Command | Output |
| --- | --- |
| `bash deploy/test/web-rules.sh` | `PASS [rules_https_leaf_verifies_against_the_root]`, `13 passed, 0 failed`. Exit 0. |
| `bash deploy/test/stack-web.sh` | `PASS [example_settings_list_every_setting]`, `10 passed, 0 failed`. Exit 0. |
| `bash deploy/test/stack-up.sh --stand-ins` | `PASS [up_keeps_changed_settings_password_out_of_its_output]`, `11 passed, 0 failed`. About 6 minutes 30 seconds. |
| `bash deploy/test/checks-s5.sh --assertions` | `assertion certificate-collector pass`, `92 passed, 0 failed`. Exit 0. |
| `bash deploy/test/checks-s5-guide-test.sh` | All 13 cases `ok`. Exit 0. |
| `bash deploy/test/checks-s5-guide-test.sh --check deploy/test/README-s5.md` | No output. Exit 0. |
| `node scripts/check-private.mjs` | No output. Exit 0. |

Commands I did not run, for the orchestrator on the host:
- `bash deploy/test/sprint4-compose.sh <commit>` and `bash deploy/test/checks-s5.sh <commit>`. They need an owned private stack and the paired suite. The second runs `TestSprintFiveDeployed/HTTPS`.
- The two fixture self-tests that are being amended separately.
- The owner's browser observation of a real certificate warning, trust and HTTP/2 in a real browser.

## Mutation result

In a scratch copy of the build commit, `copy_web_root` was changed to one attempt, no emptiness check and `return 0` on failure. The frozen case printed `PASS [up_prints_the_https_address_and_copies_only_the_root]` and `1 passed, 0 failed`. See finding 1. The scratch folder was removed by its exact path, and so was the scratch Compose project of finding 2.

**Grade 8/10.**
