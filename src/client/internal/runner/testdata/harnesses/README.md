# Cursor and Gemini harness fixtures

These fixtures come from one orchestrator run for each build. The repository’s tests use the saved evidence. The preflight scripts run separately.

<!-- cursor-preflight:start -->

## Cursor preflight

- The source was the pinned archive. The version was `2026.12.02-5c6ebdc`. The entry was `dist-package/cursor-agent`.
- The package members and their digests are in [observations.jsonl](cursor/observations.jsonl).
- The exchange is in [exchange.jsonl](cursor/exchange.jsonl). The default model was `default[]`.
- The run copied these possible sign-in files: `auth.json`. The credential file from a fresh browser sign-in is unconfirmed.
- A change to a copied sign-in file was unconfirmed. A renewal that did not happen during the turn remains unconfirmed.
- An in-session read of the replacement approval setting is reported as `no read observed`. The effect on approvals is unconfirmed.
- Model Context Protocol variable expansion is reported as `expanded`.
- The local host-switch or replacement result is `detected`. The network host is unconfirmed by the wire capture.
- The usage statistics opt-out setting is unconfirmed for this build.

<!-- cursor-preflight:end -->

## Gemini preflight

The Gemini run waits for a Google account. Its package inventory, Agent Client Protocol (ACP) frames and build observations belong here and in `gemini/*.jsonl`.
