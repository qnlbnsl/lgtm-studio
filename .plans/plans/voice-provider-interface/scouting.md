# Where the provider contract fits

The contract scout checked the source at `6410fd43a` on 2026-12-18.
Can a stand-alone contract use the existing generation checks without introducing a website service?

Yes, by reading.

- `src/contracts/proto/lgtm/debug/v1/debug.proto:DebugRecord`
- `src/contracts/proto/lgtm/keeper/v1/keeper.proto:KeeperFrame, ToolCall, ToolAnswer`
- `src/contracts/common_test.go:TestCommonMatchesItsDescription`
- `src/contracts/describe_test.go:matchDescription`
- `src/contracts/envelopes_test.go:TestAnUnknownActionReadsAsNoAction`
- `src/contracts/freeze_test.go:TestLinkIsFrozenAtItsRevision`
- `src/contracts/open_test.go:TestEveryLinkNameIsDescribed`
- `src/contracts/watchshape_test.go:watchMethods`
- `src/contracts/buf.yaml:modules, lint`
- `src/contracts/buf.gen.yaml:clean, plugins`
- `src/contracts/package.json:exports, scripts.generate, scripts.check`
- `.github/workflows/contracts.yml:jobs.contracts.steps` (lines 34–40)

External voice installation under existing rules — no, by reading.

- `src/contracts/proto/lgtm/v1/addons.proto:AddonContributions, ComposerContribution`
- `src/contracts/schemas/addon.schema.json:allOf` (lines 96–126)
- `src/internal/addonpkg/semantics.go:semantics` (lines 16–22)

The new target is `src/contracts/proto/lgtm/voice/v1/voice.proto`.
The existing keeper envelope shows how to isolate a protocol from website services and the frozen client link.
The fixture tests belong in `src/contracts/voice_test.go` beside the envelope tests.
They use new data in `src/contracts/testdata/voice/`.
The adapter author guide belongs beside the protocol description in `src/contracts/README.md`.
