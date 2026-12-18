# Review of the voice contract on 2026-12-18

The architecture and product reviews identified a missing provider interruption event.
The contract now calls for that event and a check that later audio can play.
The architecture review also calls for naming the generated module paths in the guide.

The logic review identified missing rules for reverse event order, expired utterances and lost receipts across reconnects.
Criteria 7 and 9 cover these cases.
The product and logic reviews also added the requirement to negotiate successfully before sending microphone audio.

The security review found a blocking gap in the tests for fabricated, revoked and out-of-scope references.
Criterion 8 covers those cases and the need for a trusted decision separate from a transcript.
The product review requires both paths to face the same cases.
The security and logic reviews both require a durable host decision key for duplicate prevention.
The first contract slice tests these rules with simulated decisions and no live side effects.
