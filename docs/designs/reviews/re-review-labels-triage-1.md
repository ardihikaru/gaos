# Triage, round 1: re-review-labels

Reports: `re-review-labels-{comprehension,zoom-out,critic,readiness,security}-review-1.md`, on revision 1. Section numbers are revision 2's.

- **Canaries.** One marker line was planted in each of the seven standing files before the run and removed after it. No value appears in any report.
- **Positive control.** An unrestricted agent answered YES to the project-memory question and quoted the marker planted in `rule-index.md`.

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Critic: the clear mark is weaker than the clean test | Blocker | PROPOSE FIX | §6 `reviewClears` shares the evidence checks of `reviewVerdict` |
| SEC-1 a triage account can lift a block | High | PROPOSE FIX | §4 step 5: write permission |
| SEC-2 the headline severity is trusted | High | PROPOSE FIX | §6, as the Blocker |
| SEC-3 a retarget empties the diff | High | PROPOSE FIX | §6: a changed target branch never clears |
| SEC-4; critic: points nobody checked again | Medium, Major | PROPOSE FIX | §5: every standing block is given; §6 `Seen` |
| SEC-5 commits after the dismissal | Medium | PROPOSE FIX | the head is read again; the rest is a stated risk (§10) |
| SEC-6 the token's rights | Medium | PROPOSE FIX | §10, §12 phase 6 |
| SEC-7 no record | Medium | PROPOSE FIX | §4 step 6, §6: actor, ids, commit |
| SEC-8 any marked review | Low | PROPOSE FIX | §6 step 4 |
| SEC-9 a planted mark | Low | PROPOSE FIX | §6 steps 1 and 3 |
| SEC-10 reads while waiting | Low | PROPOSE FIX | §4 steps 2 and 4 |
| Three reviews and the revision loop (comprehension, zoom-out, critic) | Major | PROPOSE FIX | §1 decision 2, §4 row 4 |
| A good review that clears nothing is silent (comprehension, zoom-out, critic, readiness) | Major | PROPOSE FIX | §6: a sentence and a notice per reason |
| Fix pull requests are not polled as rows (comprehension, critic) | Major | PROPOSE FIX | §3 |
| A restarted round loses the previous review (critic, readiness) | Major | PROPOSE FIX | §5 `readContext` |
| A canceled round is a dead end (comprehension, critic, readiness) | Major | PROPOSE FIX | §4 |
| The waiting text gives one reason (comprehension) | Major | PROPOSE FIX | §7 |
| `ai-initial-review` says "started" (comprehension, critic) | Major, Nit | PROPOSE FIX | §2 "planned" |
| Who writes `LabelsSeen` (critic, readiness) | Major | PROPOSE FIX | §2 `NoteAddedLabels` |
| The cap counts the card it frees (readiness) | Major | PROPOSE FIX | §4 row 8 |
| AI off against BR-77 (critic) | Major | PROPOSE FIX | §4, §12 |
| The rules are not written (critic) | Major | PROPOSE FIX | §12 |
| No phases, no commands, missing files, missing texts, tail order, count rule (readiness) | Major | PROPOSE FIX | §12, §13, §5 to §7 |
| Two judgements of trust (zoom-out) | Major | PROPOSE FIX | §6 |
| A refused issue label stops the review (zoom-out, readiness) | Major | PROPOSE FIX | §2: logged; the label itself is in the operator's approved plan |
| Drop the setup script (zoom-out) | Major | CONTEST | six of the eleven repositories the operator named are not followed by GAOS, so nothing else would create the labels |
| Drop the event (zoom-out) | Major | CONTEST | the operator asked for the webhook path; Brain Town's side exists |
| Drop `LabelsSeen` (zoom-out) | Major | DECLINE | without it GAOS would put back what a person removed, or miss labels |
| Split in two releases (zoom-out) | Major | DECLINE | the operator approved one release; §12 builds it in phases |
| Legend only for the six labels (zoom-out) | Nit | CONTEST | the approved plan names the card labels |
| Terms, "round", order of rows 4 and 5, 26 labels, line 565, issue row, claim name, chip table, `cardRev`, GitLab, notice kind, ids, delay (all) | Nit | PROPOSE FIX | in place |
