-- 26 · The merge write-back (D-132; docs/designs/merged-pr-task-status.md §4-§5).
--
-- mergeNote is the row's state in the write-back (pending, grouped, recorded, confirm, …: a closed
-- vocabulary kept in dashboard/mergestore.go); mergeCode is the task code frozen at the merge. The
-- confirm* properties belong to the one carrier row holding a confirmation link: the SHA-256 of the
-- token (never the token), the tracker person it acts for (cleared once the link is finished), its
-- expiry and use (epoch seconds), its outcome, and a JSON snapshot of the task. Properties only.
-- CREATE ... IF NOT EXISTS is idempotent.
CREATE PROPERTY PullRequest.mergeNote      IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.mergeCode      IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmHash    IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmPerson  IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmExpires IF NOT EXISTS LONG;
CREATE PROPERTY PullRequest.confirmUsedAt  IF NOT EXISTS LONG;
CREATE PROPERTY PullRequest.confirmOutcome IF NOT EXISTS STRING;
CREATE PROPERTY PullRequest.confirmTask    IF NOT EXISTS STRING;
