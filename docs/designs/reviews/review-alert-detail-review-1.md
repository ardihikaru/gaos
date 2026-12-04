<!-- Round 1, 2026-12-04. Consolidated triage by the author. Target: docs/designs/review-alert-detail.md rev 1 → rev 2. -->

# Round 1: triage

- **The lenses.** Five ran: comprehension, zoom-out, critic, readiness and security. Their reports are in this folder
  with the suffix `-1`.
- **Canaries.** One `EGM-MARKER-…` line was planted in each of the seven standing files and removed after the run. No
  canary value appears in any report.
- **Positive control.** An unrestricted agent answered YES to a sentence of `.claude/CLAUDE.md`. A goldfish answered NO,
  and still NO after reading under `docs/`.
- **Operator decisions taken between rounds (2026-12-04).** With no default recipient, the group gets the headline only.
  The findings text is defanged and labelled.

| Finding | Lens | Severity | Disposition | Note |
|---|---|---|---|---|
| D-130 drops D-109's link allowlist; the injection path is unmitigated | critic | Blocker | PROPOSE FIX | §3.3 `alertSafeText` (defang, Cf strip, `@` break, quote prefix, caveat line); D-130 names D-109 (1)(2) and BR-68; §7 integrity risk |
| SEC-1 untrusted text with live links | security | High | PROPOSE FIX | same as above |
| SEC-2 detail to the whole group | security | Medium | PROPOSE FIX | operator: group gets the headline only (§3.4 step 4) |
| SEC-3 existing / all-products `*` contacts widen silently | security | Medium | PROPOSE FIX (part) / DECLINE (part) | help text on the default-recipient box (§3.8); an all-products `*` keeps D-110's meaning, see §6 last alternative |
| SEC-4 "never contains a credential"; generic entry point unscreened | security | Medium | PROPOSE FIX | wording fixed; re-screen after composing (§3.4 step 5); review-specific `NotifyReviewAlert` |
| SEC-5 detail over a public-HTTP gateway | security | Medium | PROPOSE FIX | headline only when `publicHTTP` (§3.4 step 4) |
| SEC-6 fallback sends more than stated | security | Low | PROPOSE FIX | Success line states the whole-body fallback |
| SEC-7 no rate cap | security | Low | DECLINE | one alert per review card; accepted and stated in §7, a cap is a follow-up |
| SEC-8 security negatives missing; tracker row unbuildable | security | Low | PROPOSE FIX | TC-1074, TC-1078 (a)–(d); tracker case removed |
| Parser rests on a contract clause that does not exist | zoom-out | Major | PROPOSE FIX | §3.1 adds the tag to the contract; non-goal narrowed |
| Tagged-but-none-high sends no findings | zoom-out, critic, readiness | Major | PROPOSE FIX | one fallback: whole body (§3.2 step 5) |
| A fourth copy of the send sequence | zoom-out | Major | PROPOSE FIX | `sendCard` helper (§3.6) |
| "Always reach" vs the gates | comprehension, critic | Major | PROPOSE FIX | Success line and §7 state the limits |
| Last `(sev)` tag can drop a critical | comprehension, critic | Major | PROPOSE FIX | first tag before `Reason:`, lowercased (§3.2 step 3) |
| D-128 visibility claim unchecked | comprehension | Major | PROPOSE FIX | anchored to the conversation sheet; D-130 names D-128 (5) |
| Published pages not in the change list | comprehension, readiness, critic | Major | PROPOSE FIX | `pr-agents.html`, `overview.html` in §3.9 |
| `review:medium` text wrong; `review:high` inert | comprehension, critic, readiness, zoom-out | Major | PROPOSE FIX | §3.8: new medium text, high retired and inert |
| Fixture reads 1024 bytes | critic | Major | PROPOSE FIX | `notifyFixtureFull` (§4) |
| No file list / version files | readiness, critic | Major | PROPOSE FIX | §3.9 names every file |
| No phases or exit checks | readiness | Major | PROPOSE FIX | §5 |
| Edited test does not check a notification | readiness, zoom-out, comprehension | Major | PROPOSE FIX | moved to "unchanged"; real edits listed |
| Budget rule undecided ("more" line, clipped first item, `k`) | readiness, critic | Major | PROPOSE FIX | `fitAlert` reserves 43 runes; `k` defined (§3.4) |
| Untagged high dropped when others are tagged | readiness | Major | PROPOSE FIX (part) | fallback when none kept; the remaining case is a stated residual (§7) |
| Unreachable tracker case / `destFor` detour | all | Nit | PROPOSE FIX | removed; `defaultRecipientOf` helper shared with `route` |
| `clipEllipsis`, altitude | zoom-out | Nit | PROPOSE FIX | named in `fitAlert` |
| Generic name | zoom-out | Nit | PROPOSE FIX | `NotifyReviewAlert` |
| Anchors `:516`, `:272` | comprehension, readiness, zoom-out | Nit | PROPOSE FIX | `:512`; the text no longer cites `:272` |
| Size arithmetic; bytes vs chars | zoom-out | Nit | PROPOSE FIX | §3.4 arithmetic |
| `\n` in the budget | comprehension | Nit | PROPOSE FIX | the budget counts every rune including `\n` |
| §3.2 never says when findings are extracted | readiness | Nit | PROPOSE FIX | §3.4 step 5 composes explicitly |
| Lowercase before rank | readiness, critic | Nit | PROPOSE FIX | §3.2 step 3; TC-1073 row |
| QA rows and trace underspecified | readiness | Nit | PROPOSE FIX | TC column; D-130 trace |
| All-products `*` not stated | readiness | Nit | PROPOSE FIX | glossary and §6 |
| Test placement and coverage | readiness, critic | Nit | PROPOSE FIX | parser test in `prreview_test.go`; gate cases in TC-1078 |
| BR-68 visibility anchor | readiness | Nit | PROPOSE FIX | §3.9 |
| Routing description in §1 | comprehension | Nit | PROPOSE FIX | §1 lists the order |
| Terms undefined | comprehension | Nit | PROPOSE FIX | glossary |
| "The page's totals each go up by 7" | critic | Nit | PROPOSE FIX | counts recomputed by kind (§4) |
| Unanchored instance claim | critic | Nit | PROPOSE FIX | removed |
| Indentation lost | critic | Nit | PROPOSE FIX | stated as accepted (§3.4) |
| Success line vs truncation | critic | Nit | PROPOSE FIX | Success line rewritten |
