# Review now for every account that may write

Status: asked for and implemented on 2026-12-30 (D-184). The five-lens review of
`docs/rules/gaos-design-review.md` has **not** been run; the operator decides at the pull request.

## Problem

Only an auto-fix admin could start a review by hand (D-143, D-171). Other accounts had to ask one.

## Change

- `mayStartReview` (`dashboard/reviewnow.go`): a signed-in session that is not read-only. It replaces the
  admin check in the desk, in `reviewStarter` and in `offerReviews` (`dashboard/boardreview.go`).
- Covered: the Pull requests page, its form by reference, notices and board cards.
- Not covered: `Review now` on a repository task card. It posts to the route that also opens pull requests,
  which stays admin only (`dashboard/handlers_repository_pr.go`, `repositoryClick`).

## Kept

Sign-in, the read-only refusal, the replay refusal, the cross-origin check, the AI manager and runner
switches, one start per pull request at a time, and 10 starts a minute for the whole instance.

## Accepted risk

Any writing account can spend paid AI runs, and can use up the instance's limit for a minute. It can also
reopen a canceled review card (D-174). There is no limit per account and no limit per day for this route.
