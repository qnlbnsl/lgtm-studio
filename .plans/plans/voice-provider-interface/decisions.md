# Decisions for the voice provider interface

The source for the product decisions below is the design conversation of 2026-12-18.
The repository requires a dated record in the writer's own words.

| Number | Question | Decision | Reason | State | Date |
|---|---|---|---|---|---|
| 1 | How broad is this slice? | Use the medium planning tier for the provider contract and its compatibility tests. | The first slice introduces a new contract and a fixture, with no live customer traffic. | closed | 2026-12-18 |
| 2 | What does a provider author build? | The author translates the provider's protocol into a shared Studio interface. | The owner approved the voice design with this amendment so adding a provider does not duplicate Studio behavior. | closed | 2026-12-18 |
| 3 | Which behavior belongs to Studio? | Studio offers tools for scoped context, evidence, work and handoffs. | The owner chose a conversational partner that can explain work, show details and transfer a conversation. | closed | 2026-12-18 |
| 4 | What identifies a lead? | Studio owns a single Studio voice and separate persistent assignments for repositories and projects. | The owner wants an audible change on handoff and stable identities between calls. | closed | 2026-12-18 |
| 5 | Which providers guide the contract? | Test both direct tool calls and a request to delegate based on a transcript. | The owner asked to evaluate Grok Voice and approved the GPT Live design. A live comparison still needs real calls. | closed | 2026-12-18 |
| 6 | How does an outside adapter arrive? | The proposed default is an isolated package in Add-ons. The protocol slice does not grant installation rights. | Outside adapters should be usable without changing the host. The installation choice belongs to the subsequent host plan. | unanswered | 2026-12-18 |
| 7 | How do people get a voice add-on? | This closes and replaces decision 6. The first providers ship with Studio. Later, the existing Add-ons page will accept a public Git link or a catalog entry for one voice add-on. | The owner chose a single installation path. The adapter is the translation code inside the add-on. | closed | 2026-12-18 |
