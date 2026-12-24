# inbox-item-timeline — consolidated review, round 2

Design: `docs/designs/inbox-item-timeline.md`, revision 2. One lens ran, the one that raised round 1's Blocker: `inbox-item-timeline-critic-2.md` (B=0 M=4 N=6). It got the document path and the rubric paths, and was told not to open `.claude/` or `docs/designs/reviews/`. The isolation probes of round 1 stand; no canary was planted for this round, and the report contains none.

Round 1's Blocker (the hidden-tab poll never started) is closed: the reviewer read the whole loop of section 4.4 item 8 and raised nothing against its starting.

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| The hidden-tab limit defeats the goal it was added for | Major | PROPOSE FIX | Option (a): a hidden tab never stops. 30 seconds for the first 30 minutes, then every 5 minutes, until the journey ends or the link expires (decision 5, 4.4 item 8, risks 2 and 4, alternative 1a) |
| The "whole" poll loop never clears the connection error | Major | PROPOSE FIX | The success branch clears the live region and item 7 sets `data-terminal`; the implementation already did both |
| The page announces the finish but hides the answer, and the footer cue is removed | Major | PROPOSE FIX | A reload line appears when an inbox item ends during a poll (4.4 item 7); only a page with a stepper drops "snapshot" from its footer (4.3) |
| The riskiest new logic has no check | Major | PROPOSE FIX, part DECLINE | Browser steps P6 to P9 are added and were run: error then recovery, the 404 stop, six hide-and-show turns leaving one loop, the hidden wait and the return. Declined: a 410 step (same branch as the 404 with another message) and a browser's own timer throttling, which the driver cannot reproduce; the document says so |
| The first-paint signature will not match as specified | Nit | PROPOSE FIX | `s.detail || ""` is in the specification; the implementation already had it |
| Browsers do not honour a 30-second timer in a hidden tab | Nit | PROPOSE FIX | Decision 5 says the waits are the script's at best |
| A 404 ends the page silently | Nit | PROPOSE FIX | The 404 has a message; the handler answers 503 for a store error that is not "not found", which the script retries (4.3) |
| Decision 4 overstates where the outcome appears | Nit | PROPOSE FIX | Reworded |
| "Never the stored source" is promised but not tested | Nit | PROPOSE FIX | A seventh marker, seeded through `ExternalAsk.Label` |
| Status and review files do not match the procedure | Nit | PROPOSE FIX | The header records the operator's waiver; row 15 names the round 2 files |

Nothing is contested and no Blocker stands, so there is no round 3.
