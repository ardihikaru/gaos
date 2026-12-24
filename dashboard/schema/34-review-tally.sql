-- 34 · What a posted review found (D-163, docs/designs/analytics.md §3).
--
-- One row per posted reviewer card, for the Analytics page. Derived data, kept outside the event stream as
-- PullRequest is. author is the forge login, never a name; noAuthor says that nobody can say any more.
-- findingsJSON is a list of {"c": policy code, "p": file path}, at most 100.
CREATE VERTEX TYPE ReviewTally IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY ReviewTally.productId    IF NOT EXISTS STRING;
CREATE PROPERTY ReviewTally.repo         IF NOT EXISTS STRING;
CREATE PROPERTY ReviewTally.number       IF NOT EXISTS INTEGER;
CREATE PROPERTY ReviewTally.round        IF NOT EXISTS INTEGER;
CREATE PROPERTY ReviewTally.author       IF NOT EXISTS STRING;
CREATE PROPERTY ReviewTally.noAuthor     IF NOT EXISTS BOOLEAN;
CREATE PROPERTY ReviewTally.auto         IF NOT EXISTS BOOLEAN;
CREATE PROPERTY ReviewTally.catalog      IF NOT EXISTS BOOLEAN;
CREATE PROPERTY ReviewTally.unread       IF NOT EXISTS BOOLEAN;
CREATE PROPERTY ReviewTally.reviewedAt   IF NOT EXISTS LONG;
CREATE PROPERTY ReviewTally.findingsJSON IF NOT EXISTS STRING;
CREATE INDEX IF NOT EXISTS ON ReviewTally (tenantId, id) UNIQUE;
