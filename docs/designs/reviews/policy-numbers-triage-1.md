# policy-numbers: triage of round 1

Two zero-context reviews of revision 1. The changes are in revision 3. The operator asked on 2026-12-23 for the whole change without a further approval stop.

| Finding | Severity | Disposition |
|---|---|---|
| Critic 1, Security 2: a backslash defeats the code-span exception | Blocker / Major | PROPOSE FIX: any backslash escapes everything (§3.6) |
| Critic 2, Security 3: Sync leaves a proposal's own published number | Major | PROPOSE FIX: Sync changes nothing; the person chooses (§2, §3.5) |
| Critic 3, Security 4: Approve can save another number than the one shown | Major | PROPOSE FIX: the form sends the series and the shown number, the index is read again, the answer says what was saved (§3.5) |
| Critic 4, Security 5: the review token's access is assumed | Major | PROPOSE FIX: named as unproven, checked at the deploy, said on the page; the write token is not used (§3.2) |
| Critic 5: the recommendation's formula is missing | Major | PROPOSE FIX: written out (§3.4). The measuring script reads private repositories and stays outside this one |
| Critic 6: undecided cases of the draft | Major | PROPOSE FIX: a rule for each (§3.6); the full expected drafts are in test 1 |
| Security 1: a rule can start a heading | Major | PROPOSE FIX (§3.6) |
| Critic 7: files missing in the change list, BR-80 | Minor | PROPOSE FIX (§4) |
| Security 6: lifetime of the shared read | Minor | PROPOSE FIX (§3.2) |
| Security 7: pattern of the setting | Minor | PROPOSE FIX (§3.1) |
| Security 8: brace globs in the scope | Minor | PROPOSE FIX (§3.6) |
| Security 9: *Mark as added* can take another proposal's number | Minor | PROPOSE FIX (§3.5) |
