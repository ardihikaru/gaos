# policy-evidence: critic review 1

Of revision 1, 2026-12-23.

**Verdict:** no Blockers. An implementer could not build it without asking. Findings 2, 3 and 5 leave the wording, row data and list rule open.

Paths are under ``; code files are in `dashboard/`.

### 1. A just-published policy can be reported as missing for up to an hour - Severity: Major
- **Affected scope:** `docs/designs/policy-evidence.md:31`, `:42`
- **Finding and rationale:** `index(..., fresh=false)` serves a kept index for one hour (`policynumber.go:31`, `:463`). Approving reads that index (`handlers_proposals.go:456`). If the person then publishes and marks the proposal added within the hour, the page says the repository "does not list GO-607". That is false at the moment evidence matters most. An added proposal has no Sync button to correct it (`handlers_proposals.go:287-290`).
- **Recommendation:** If the id is absent and the kept index is over a minute old, read once with `fresh=true`. Show "Read from … ago" beside a negative answer. Add a test: cached index without the id, then published.

### 2. "English words are chosen by the step's kind" gives false evidence - Severity: Major
- **Affected scope:** `policy-evidence.md:44`, `:50`
- **Finding and rationale:** Kind `pr-merged` covers both a real merge and "already applied", where no pull request exists (`policy_timeline.go:56-57`, `:99-101`). Wording by kind would claim a merge that never happened. `TimelineStep` also has no repository or number field (`:16-23`), only an Indonesian label, and `LiveRow` has no URL (`timing.go:834-836`). `policy_timeline.go` is missing from the change list.
- **Recommendation:** Add `Repo`, `Number` and `Applied` to `TimelineStep`, and a URL to `LiveRow`. Add `policy_timeline.go` to §4. Include a table of the exact English text for every kind, including `failed` codes and `status`.

### 3. Row marks and upcoming steps are undefined - Severity: Major
- **Affected scope:** `policy-evidence.md:36`, `:44`
- **Finding and rationale:** `LiveRow.Mark` must be done, now, next, failed or unknown (`timing.go:833`), and `Say()` announces the "now" row (`:849-859`). `PolicyTimeline` returns only past steps. The read-only page adds the expected ones separately (`readonly_timeline.go:68-96`, `:116-123`). Two implementers would build different sheets.
- **Recommendation:** State whether the sheet shows expected steps. If so, reuse `expectedAhead` by kind and mark the first one "now".

### 4. The sheet will still say an AI worked on the card - Severity: Major
- **Affected scope:** `policy-evidence.md:16`, `:36`
- **Finding and rationale:** Only *AI progress* and *Attempts* change. The worker moves the card through DISPATCHED and RUNNING (`policysync.go:160`), which count as AI time (`timing.go:121-122`). The totals would still show "With the AI (waiting and working)" and "Idle — no AI working on it" (`timing.go:770-771`). The workflow line also reports AI time (`:812`). This contradicts line 9, "No AI runs on it".
- **Recommendation:** For policy cards, label these "Worker" and "Waiting", and omit AI time from the workflow line. Extend test 5 to assert that no "AI" text appears.

### 5. The list shows a card that the detail page rejects as evidence - Severity: Major
- **Affected scope:** `policy-evidence.md:20`, `:32`
- **Finding and rationale:** The block marks a card planned before the proposal was first seen as "no evidence". The list shows the newest card's status with no such check, so `Added · GO-607 · card DONE` can rest on an older card.
- **Recommendation:** In the list, use only cards with `APIAt >= FirstSeenAt`, or mark the older one there too. Add a list test.

### 6. A pull request on the other forge can get a GitHub link - Severity: Minor
- **Affected scope:** `policy-evidence.md:44`
- **Finding and rationale:** Both forges label a repository as plain `owner/repo` (`policysync_git.go:233`, `:388`). If the Gitea repository shares a name with an entry in either setting, its number links to an unrelated GitHub pull request. The worker opens GitHub pull requests only in `GAOS_POLICY_SYNC_GITHUB_REPO` (`policysync.go:90`), so `GAOS_POLICY_REPOS` adds only risk.
- **Recommendation:** Link only to `GAOS_POLICY_SYNC_GITHUB_REPO`, and never when `GAOS_POLICY_SYNC_GITEA_REPO` has the same value.

### 7. No behaviour when the link cannot be signed - Severity: Minor
- **Affected scope:** `policy-evidence.md:46`
- **Finding and rationale:** `policyViewURL` returns `""` without a signing key (`api_policy.go:239-243`), which would render an empty link.
- **Recommendation:** Omit *Read-only page* when the URL is empty, and test it.

Counts: B=0 M=5 N=2 (N = Minor)
