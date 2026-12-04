-- 25 · The pull-request card cap (D-120; docs/designs/pr-card-cap.md §2.2).
--
-- capSkippedAt is the epoch second GAOS_PR_MAX_OPEN first refused a pull request's cards, 0 when it
-- is not waiting: the row is kept, and the pull request is planned once cards finish.
-- CREATE ... IF NOT EXISTS is idempotent.
CREATE PROPERTY PullRequest.capSkippedAt IF NOT EXISTS LONG;
