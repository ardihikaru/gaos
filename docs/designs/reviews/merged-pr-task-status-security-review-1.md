# Security review 1: `docs/designs/merged-pr-task-status.md` (revision 1)

`gaos-goldfish-security`, zero context. The author condensed the report. Every title, severity and
remedy below is the reviewer's own. Isolation is recorded in `merged-pr-task-status-review-1.md`.

Counts: Critical=0 High=3 Medium=2 Low=3

| # | Finding | Severity | Triage |
|---|---|---|---|
| SEC-1 | Any merged PR can move any task in scope to "merged", including another product's task (confused deputy through the PR body) | High | PROPOSE FIX. Rev 2 adds three checks: `product_code` in `RecordMergeRequest` (a mismatch answers NOT_FOUND), a fresh `check` before the call, and a tracker rule that the PR author must be an assignee on both calls (§3.1, §3.2 rules 1–2, §4.2.5–4.2.6). A test covers a code from another product. |
| SEC-2 | The contract lets the integration credential act as any person, and the assignee check is optional | High | PROPOSE FIX. The rules are now normative: the person must be active and an assignee; the tracker records the write as "through the GAOS integration on behalf of <person>"; the method can be granted on its own. BR-63 names the delegated power (§3.2 rules 2, 3, 5, 6; §6). |
| SEC-3 | The bearer token is written to edge and proxy access logs, contrary to BR-76 | High | PROPOSE FIX, by redesign. The token moves into the URL fragment (`/m#<token>`), which a browser never sends to a server. The shell page posts the token in a request body to `/m/look` and `/m/act`. No path, query, access log, Traefik log or `Referer` carries it. BR-76 names the WhatsApp message as the one copy GAOS does not control (§5.4, §6, §12). |
| SEC-4 | The rate limit is weaker than stated, and the instance bucket gives a cheap lockout | Medium | PROPOSE FIX. There is no instance bucket. The per-source table is bounded to 10,000 entries and resets each minute. §8 is corrected (§5.7, §8). The edge zone is DECLINED: the token no longer reaches a path, and a 258-bit token cannot be guessed. |
| SEC-5 | The link line contradicts BR-68 as amended by D-128, and `NotifyPRLink`'s record is unspecified | Medium | PROPOSE FIX. BR-68 is amended. `notifyPRCore` records the alias `ext:<username>` only and logs the alias only (§4.5, §6). |
| SEC-6 | The task URL supplied by the tracker may point to any https host | Low | PROPOSE FIX. A new optional profile file, `web`, holds the deployer's web base. A URL outside that base is dropped (§4.7). |
| SEC-7 | Responses answered by the gate do not get the promised headers | Low | PROPOSE FIX, by redesign. The token is never in a path, so a 403 or 405 from the gate carries no token. The handlers set the headers on their own answers (§5.4). |
| SEC-8 | Anyone holding the link can act as the person for a full day, and the page shows who that person is | Low | CONTEST the 24 h validity: the operator chose 24 h (§1 d), so it is not the author's to shorten. PROPOSE FIX for the rest. No display name is stored; it is read at render time. Accept and reject are both logged with the source. The tracker history records the action as made through GAOS (§5.2, §5.6, §3.2 rule 6). |
