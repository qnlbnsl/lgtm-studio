# Decisions of the plan web-one-thread

| # | Question | Decision | Reason or source | Status |
|---|---|---|---|---|
| 1 | Which tier? | M. | One website work area, several workstreams, visible changes, no contract change. | closed |
| 2 | How many thread components? | One, for a lead, a worker and a repository agent. | Decision of the owner on 2026-11-29, issue 1810 in `docs/issues.md`. | closed |
| 3 | How does a run of tool calls read? | "N tool calls · title of the latest call", with "· n errored"; a single call shows its title; a caret opens the list; the preview of a call follows in sprint 6. | Decisions of the owner on 2026-11-29, issue 1743. | closed |
| 4 | How is a real lead's text shown? | Lists, bold and inline code are formatted, with no link and no action; the line "Earlier messages are outside this view." is shown. | Decision of the owner on 2026-11-29, issue 1797. | closed |
| 5 | Does the lead's menu close on a reconnect? | It stays open. | Decision of the owner on 2026-11-29, issue 1807. | closed |
| 6 | Which screen texts change? | The five lines of workstream 6. | Approved by the owner on 2026-11-29 from the screen texts page. | closed |
| 7 | Does a repository's Command center list its projects? | Yes, a plain list of names as links to End result. | Approved by the owner on 2026-11-29. | closed |
| 8 | Do the Chat screen and the lead's column get one look? | No. One component draws both approved layouts through a `layout` property. | The owner asked for one component with the same behaviour; the two layouts are approved screens, and merging their look is a visible change nobody asked for. Interpretation of the orchestrator. | closed |
| 9 | Is the client's limit of eight tool calls lifted here? | No. It is a client item on issue 1743. | This plan changes no server or client code. | closed |
