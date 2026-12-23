-- 32 · Policy proposals (D-152, docs/designs/policy-proposals.md §5).
--
-- A high or critical review finding no coding policy covers, kept until a person decides whether it becomes a
-- policy. The proposed texts come from the first occurrence; occurrencesJSON holds the newest 20, each with
-- its own finding. changedAt (not updatedAt) avoids colliding with GaosVertex.updatedAt DATETIME.
CREATE VERTEX TYPE PolicyProposal IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY PolicyProposal.productId       IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.kind            IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.title           IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.rule            IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.scope           IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.example         IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.label           IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.severity        IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.status          IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.policyId        IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.note            IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.occurrencesJSON IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.seen            IF NOT EXISTS INTEGER;
CREATE PROPERTY PolicyProposal.rev             IF NOT EXISTS INTEGER;
CREATE PROPERTY PolicyProposal.changedBy       IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.changedAt       IF NOT EXISTS LONG;
CREATE PROPERTY PolicyProposal.firstAt         IF NOT EXISTS LONG;
-- D-157: the policy number kept for it, and since when (docs/designs/policy-numbers.md §3.5).
CREATE PROPERTY PolicyProposal.draftId         IF NOT EXISTS STRING;
CREATE PROPERTY PolicyProposal.draftAt         IF NOT EXISTS LONG;
ALTER PROPERTY PolicyProposal.severity REGEXP 'high|critical';
ALTER PROPERTY PolicyProposal.status   REGEXP 'open|approved|added|dismissed';
CREATE INDEX IF NOT EXISTS ON PolicyProposal (tenantId, id) UNIQUE;
