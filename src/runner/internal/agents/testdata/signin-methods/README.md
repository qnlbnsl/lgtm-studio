# Sign-in methods of the pinned harnesses

The method catalogue is in [methods.json](../../../../../server/internal/signins/testdata/methods.json). Its `harnesses` array uses the Protocol Buffers JavaScript Object Notation (JSON) field and enumeration names. Its `evidence` object describes the sources and the limits of the observations.

Claude Code 2.1.331 runs through the Agent Client Protocol (ACP) adapter 0.113.0. A subscription uses a token from `claude setup-token` as `CLAUDE_CODE_OAUTH_TOKEN`, or uses a login folder. The key method uses `ANTHROPIC_API_KEY`. The clean-home live turn and the authentication reported by the adapter are unconfirmed until the orchestrator writes `claude-key.jsonl`. [Claude Code authentication](https://code.claude.com/docs/en/authentication) and [the pinned adapter authentication status](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.113.0/docs/air-extensions.md#auth-source-display).

| Claude Code platform | Client-owned settings | Fields a sign-in supplies |
|---|---|---|
| Amazon Bedrock | `CLAUDE_CODE_USE_BEDROCK=1` | `AWS_REGION` and `AWS_DEFAULT_REGION` are public settings. The client masks `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` and `AWS_BEARER_TOKEN_BEDROCK`. [Bedrock setup](https://code.claude.com/docs/en/amazon-bedrock) |
| Google Vertex AI | `CLAUDE_CODE_USE_VERTEX=1`. The client sets `GOOGLE_APPLICATION_CREDENTIALS` to the path of an uploaded credential document when supplied. | `CLOUD_ML_REGION` and `ANTHROPIC_VERTEX_PROJECT_ID` are public settings. The credential document and its private key are secret. [Vertex AI setup](https://code.claude.com/docs/en/google-vertex-ai) |
| Microsoft Foundry | `CLAUDE_CODE_USE_FOUNDRY=1` | `ANTHROPIC_FOUNDRY_RESOURCE` is a public setting. The client masks `ANTHROPIC_FOUNDRY_API_KEY` and `ANTHROPIC_FOUNDRY_AUTH_TOKEN`. [Foundry setup](https://code.claude.com/docs/en/microsoft-foundry) |

Anthropic documents these variables. Acceptance of each cloud method through the pinned adapter is unconfirmed. The fixed list follows the client’s shared sign-in allowlist. The vendor also documents local profiles, local credential chains, custom gateways and model overrides.

Codex 0.172.0 runs through ACP adapter 2.12.1. A subscription uses `chatgptDeviceCode` or a login folder. A key reaches the adapter as `OPENAI_API_KEY` and selects its `api-key` method. The adapter calls the app-server’s `account/login/start` with type `apiKey`. A live key turn is unconfirmed in this preflight. The pinned adapter's sign-in list has no cloud platform kind. The app-server itself includes experimental Bedrock authentication, which the current design does not expose. [Pinned adapter methods](https://github.com/agentclientprotocol/codex-acp/blob/v2.12.1/src/CodexAuthMethod.ts), [pinned app-server account protocol](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/account.rs) and [OpenAI app-server authentication](https://developers.openai.com/codex/app-server).

The Claude Code fixture records requests, replies and notifications in wire order as JSON Lines (JSONL). The script replaces the session identifier, scratch paths and credential material before it writes the file. Each line remains a JSON Remote Procedure Call (JSON-RPC) frame. The script runs separately from the repository’s tests.
