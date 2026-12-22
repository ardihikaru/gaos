-- 18 · The Pull requests page (D-092; docs/designs/gaos-pr-overview.md §3.2).
--
-- One vertex per review or QA-tool pull request of a product: a cache of GitHub's state, outside
-- the event floor like Defect and FixPR. Fix pull requests stay in FixPR. The vertex id is
-- "<productId>/<owner>/<repo>#<n>", lower-cased. No url is stored: every link is rebuilt from the
-- validated owner/repo and number. openedAt/checkedAt are epoch seconds (createdAt and
-- updatedAt are GaosVertex's own).

CREATE VERTEX TYPE PullRequest IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY PullRequest.productId IF NOT EXISTS STRING  (mandatory true, notnull true);
CREATE PROPERTY PullRequest.repo IF NOT EXISTS      STRING  (mandatory true, notnull true);
CREATE PROPERTY PullRequest.number IF NOT EXISTS    INTEGER (mandatory true, notnull true);
CREATE PROPERTY PullRequest.kind IF NOT EXISTS      STRING  (mandatory true, regexp 'review|qa');
CREATE PROPERTY PullRequest.state IF NOT EXISTS     STRING  (mandatory true, regexp 'open|draft|merged|closed');
CREATE PROPERTY PullRequest.title IF NOT EXISTS     STRING;
CREATE PROPERTY PullRequest.author IF NOT EXISTS    STRING;
CREATE PROPERTY PullRequest.headRef IF NOT EXISTS   STRING;
CREATE PROPERTY PullRequest.baseRef IF NOT EXISTS   STRING;
CREATE PROPERTY PullRequest.taskId IF NOT EXISTS    STRING;
CREATE PROPERTY PullRequest.qaJob IF NOT EXISTS     STRING;
CREATE PROPERTY PullRequest.qaCase IF NOT EXISTS    STRING;
CREATE PROPERTY PullRequest.qaLink IF NOT EXISTS    STRING;
CREATE PROPERTY PullRequest.openedAt IF NOT EXISTS  LONG;
CREATE PROPERTY PullRequest.checkedAt IF NOT EXISTS LONG;
-- D-100: the PR template's facts and the bundle a row belongs to (bundles.go).
CREATE PROPERTY PullRequest.taskCode IF NOT EXISTS     STRING;
CREATE PROPERTY PullRequest.links IF NOT EXISTS        STRING;
CREATE PROPERTY PullRequest.bundleKey IF NOT EXISTS    STRING;
CREATE PROPERTY PullRequest.bundledAt IF NOT EXISTS    LONG;
CREATE PROPERTY PullRequest.alerted IF NOT EXISTS      STRING;
CREATE PROPERTY PullRequest.templateSeen IF NOT EXISTS BOOLEAN;

CREATE INDEX IF NOT EXISTS ON PullRequest (tenantId, id) UNIQUE;
