PROBE: NO

# Security review: pr-size-labels (revision 1)

## What this proposes

GAOS measures every opened pull request (PR) by the lines and files changed. Lockfiles, generated code, vendored code and pure renames are left out.
- **Labels:** a big PR gets `big-pull-request` and a huge one gets `huge-pull-request`.
- **Huge PRs:** they get no automatic AI review, whether at open, at merge, by re-review label or from the revision loop. An auto-fix admin can exempt one with Review now.
- **Following changes:** the poller re-measures when the head or base changes, swaps the labels, and plans a skipped review if the PR shrinks.
- **New privilege:** GAOS may remove a label from a PR, limited to these two names.

## How the existing system works, per this document

- An opened event from Brain Town plans a reviewer card and a QA card, after the fork and stranger checks.
- D-165 can switch the review off per repository, and a person's request overrides that.
- A poller reads each open row every 5 minutes, or hourly after 7 days. It adds missing labels and acts on the re-review labels.
- GAOS adds labels with the review token and today never removes one (BR-83).
- The PR row is a cache outside the event floor.

## Trust boundaries touched

| Boundary | Result |
|---|---|
| Operator browser to dashboard | No new route. Review now requires a verified session and the admin list (`dashboard/reviewnow.go:173-195`, `dashboard/auth.go:422-438`). The identity the exemption relies on exists, but the exemption's scope is a problem (SEC-4). |
| Forge to dashboard (untrusted file list) | New reads on every open and push. SEC-1, SEC-3, SEC-5 and SEC-6 apply. |
| Dashboard to forge (review token) | New `DELETE` call. The closed name check before the request (design line 168-170) is the right control. |
| Dashboard to ArcadeDB | New scalar fields only. No issue found. |
| Gateway, tunnel, deploy | Not widened. The egress pass (BR-32) and the closed event catalog (BR-05) are unaffected. |

## Findings

### SEC-1 A file listing over 4 MiB drops the PR and stalls the event stream - Severity: High
- Component: event intake, `prFlow.handle`
- Evidence:
  - The design makes a transient failure of the new read a `flowRetry` (`docs/designs/pr-size-labels.md:108-112`).
  - An answer is silently cut at 4 MiB (`dashboard/github.go:332`, `dashboard/github.go:380-402`), so `get` returns a JSON error (`dashboard/github.go:489-495`).
  - `lookupTransient` treats any error that is not a `ghError` or `forgeRefusal` as transient (`dashboard/prflow.go:606-616`).
  - The consumer waits 5, 10, 20, 40 and 80 seconds, then skips the event for good (`dashboard/braintown_consumer.go:338`, `dashboard/braintown_consumer.go:711-737`).
- Attack path: A repository member opens a PR whose 100-file page carries more than 4 MiB of patches.
  - Every retry fails the same way, and events of all products wait at least 155 seconds.
  - The event is then dropped with no row, no size label, no reviewer card and no QA card. The poller cannot repair it, because it only reads existing rows.
  - Repositories of kind `be` or `fe` do not read the files at open today (`dashboard/prroute.go:182-187`), so this is a new failure there.
  - I did not verify how large a page GitHub will actually return. The truncation and the retry follow from the code.
- Remediation:
  - Detect a cut answer and return a typed, non-transient error.
  - Treat an oversized listing as huge. If `ChangedFiles` alone is not decisive, fetch smaller pages.
  - Never let a measuring failure end in a dropped event: after the retries, plan the row and the QA card with the size marked unknown.
  - Add a test with an oversized page.
- Effort: small

### SEC-2 An author can avoid the AI review by padding, and the evidence can be removed - Severity: High
- Component: skip policy, labels, pages
- Evidence:
  - A huge PR gets no review at open or at merge (`docs/designs/pr-size-labels.md:33`, `:41`).
  - A person may remove the size label and GAOS does not put it back (`:42`).
  - The *huge, not reviewed* chip shows only while the row is open (`:186`).
  - The document says hiding code "cannot avoid a review" (`:84`), which covers only making a PR look smaller.
  - An existing row blocks the review at merge (`dashboard/prflow.go:251-252`, `dashboard/pullrequests.go:408-412`).
- Attack path: A member who wants no AI review adds 31 trivial files.
  - Someone with triage rights removes the label. After the merge, neither GitHub's label list nor the row's chip shows that the review was skipped.
  - In a variant, the author shrinks the PR and merges before the next poll, up to 1 hour later for an old PR. The change is then small and still never reviewed.
  - The AI review is advisory, so this is between Medium and High. I chose High because the bypass needs no privilege beyond opening a PR and can leave no visible trace.
- Remediation:
  - Put `huge-pull-request` back while the measured size is huge and the PR is not exempt. Respect manual removal only for `big-pull-request`.
  - Keep the *not reviewed* state visible on merged rows.
  - Do not let a row with `SizeNote == "skipped"` count in `hasReviewRowLocked`, and notify when a skipped PR merges.
  - Correct line 84 and list padding under Risks.
- Effort: small

### SEC-3 A failed measurement fails open, permanently, for the largest changes - Severity: Medium
- Component: measuring, failure rules
- Evidence:
  - Any non-transient failure leaves the size unmeasured and the review goes on (`docs/designs/pr-size-labels.md:111-112`).
  - A row with an empty `SizeOf` is never measured again (`:94-95`, `:134-135`).
  - GitLab refuses a listing of more than 300 files (`dashboard/gitlab.go:40`, `dashboard/gitlab.go:653-655`). The existing QA classifier describes a too-large list as a refusal, not a retry (`dashboard/monorepo.go:176-177`).
  - GitLab lines are counted from the diff text (`dashboard/gitlab.go:650`), so a file with no diff text counts zero lines.
  - A rate-limit 403 is also non-transient (`dashboard/prflow.go:611-613`), although `ghError.Limited` identifies it (`dashboard/github.go:343-345`).
- Attack path: A GitLab author opens a merge request with 301 or more files. It is certainly huge, yet it is unmeasured, unflagged and planned for a review. A rate-limited read does the same to a GitHub PR.
- Remediation:
  - Map `errTooManyFiles` to huge, and treat `Limited` as transient.
  - Check `ChangedFiles` when the listing is refused.
  - Store "measuring failed" separately from "row from before the release", so the poll retries only the former.
- Effort: small

### SEC-4 An exemption covers the PR forever, not the change the admin saw - Severity: Medium
- Component: authorisation of the exemption
- Evidence:
  - `exempt` lets later re-review labels work (`docs/designs/pr-size-labels.md:38`, `:149-152`).
  - `SetPRSize` writes the four size fields and nothing else (`:101-103`), and the note is cleared only on an opened event (`:124-126`). No event is emitted (`:103`).
- Attack path: An admin exempts a PR of 1,100 lines, then the author pushes 50,000 more.
  - Anyone who can add a label can still start rounds 2 and 3, and the revision loop also continues.
  - If the PR shrinks to normal and later grows huge again, the old exemption still applies. The number of rounds is capped, which limits the cost.
- Remediation:
  - Store the exempted head or size with the note.
  - End the exemption when the PR stops being huge, or grows past a stated margin.
  - Record who granted it and when on the row, using the existing actor alias.
- Effort: small

### SEC-5 Re-measuring has no read budget or back-off - Severity: Medium
- Component: poller, shared review token
- Evidence:
  - Each push seen by the poll may read 30 pages (`docs/designs/pr-size-labels.md:138-139`, `:231`), and a failure is simply retried at the next poll.
  - The poller is one sequential loop (`dashboard/fixprpoll.go:211-259`), with a 20-second client timeout per request (`dashboard/github.go:204`).
  - The existing back-off covers only the `pullState` read (`dashboard/fixprpoll.go:434-453`).
- Attack path: A member keeps several PRs of thousands of files open and pushes to each regularly. Every poll spends up to 30 requests per PR on the token that also posts reviews. This delays merge detection, re-reviews and unit checks for all products.
- Remediation:
  - Stop paging once the counted lines or files already make the PR huge, and show the total as "over".
  - Put a deadline on `resize` and a cap on re-measurements per pass.
  - Back off after a failed file read.
- Effort: small

### SEC-6 Author-controlled names and text can hide the size from people - Severity: Medium
- Component: `countsForSize`
- Evidence: A root `vendor/`, a `generated` directory segment, certain file suffixes, or a marker line anywhere in the patch removes a file from the count (`docs/designs/pr-size-labels.md:69-81`). The drawer shows only the counted totals (`:45`).
- Attack path: An author puts thousands of hand-written lines under a `generated` directory, or adds the marker line to a file. The PR gets no label, so the split and two-reviewer policy is not triggered. The AI review still runs, but a change that large may be only partly visible to it.
- Remediation:
  - Show the excluded files and lines in the drawer, for example "excluded: 12 files, 5,300 lines".
  - Accept the marker only near the top of a file, using the hunk position.
  - Flag a PR whose excluded part alone passes the huge limit.
- Effort: small

### SEC-7 A stale `LabelsSeen` entry suppresses the huge flag - Severity: Medium
- Component: `aiLabeler.size`
- Evidence:
  - The table promises the label returns when the size changes (`docs/designs/pr-size-labels.md:42`).
  - The algorithm drops an entry from `LabelsSeen` only for labels still in `have` (`:176-178`).
  - The poll adds every label it sees to `LabelsSeen` (`dashboard/pullrequests.go:266-268`).
- Attack path: A person removes `huge-pull-request`, and the PR then shrinks and grows huge again. The label was not in `have` at the shrink, so it stays in `LabelsSeen` and is never put back. The people who review the PR on GitHub lose the warning.
- Remediation: On a class change, drop every size label from `LabelsSeen` whether or not it is in `have`. Add this sequence to test 5.
- Effort: quick-win

Counts: Critical=0 High=2 Medium=5 Low=0
