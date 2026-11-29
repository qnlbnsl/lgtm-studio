# Scouting for the plan web-one-thread

Scanned on 2026-11-29 at commit `0482bbd8`.

- `src/frontend/src/screens/mission.tsx`: `Activity` (line 52) folds sample tool calls; `Conversation` (256) draws the sample lead column with its own scrolling, a threshold of 80 pixels and the fold of consecutive `tools` items; `placeLeadNotes` (413); `LeadText` (440) formats fences only; `LeadRows` (465) draws a real lead with flat tool rows and a threshold of 1 pixel; `RealLeadColumn` (517) holds the menu "Agent actions".
- `src/frontend/src/ui.tsx`: `Rich` (98); `ToolDetail` (773); `ToolGroup` (806); `LargeItem` (814); `Thread` (850) draws the Chat screen and the side panel, with a threshold of 60 pixels and the button "Latest"; `useRealLeadActions` (1230).
- Call sites: `src/frontend/src/app.tsx` line 433 and `src/frontend/src/screens/chat.tsx` line 116 use `Thread`; `mission.tsx` lines 534 and 757 use `LeadRows` and `Conversation`.
- `src/frontend/src/server/agent-thread.ts`: `LeadThreadView` has `items`, `revision`, `hasOlderItems`, `eligibleAgent`, `ready`.
- The contract's `ThreadTool` carries a title and a status only.
- Screen texts stand in `src/frontend/src/texts/en.json` and are read through `t()`; `mission.state_word.failed` and `browser.state_word.failed` hold "Failed".
- Existing specs on threads: `src/frontend/e2e/agent-transcript.spec.ts`, `agent-thread.test.ts`, `agent-actions.test.ts`, `agent-views.spec.ts`, `agent-create.spec.ts`, `repository-navigation.spec.ts`.
