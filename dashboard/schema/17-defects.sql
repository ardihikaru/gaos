-- 17 · Defect triage and auto-fix (D-091; docs/designs/gaos-defect-autofix.md §5.1, §9.1).
--
-- A defect the QA tool reported, one vertex per key, and the draft pull request
-- an easy one produced. Neither is part of the floor and neither is rebuilt from
-- the event stream: both are written in the transaction of the change and read
-- once at boot. `excerpt` is the untrusted failure text; a retention job empties
-- it 30 days after `lastSeen`. `context` is the packet's source slice (at most
-- 96 KiB); it is never in an event.
--
-- The vertex id of a Defect is its key, "<productId>/<defectId or caseId>".

CREATE VERTEX TYPE Defect IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY Defect.productId IF NOT EXISTS       STRING  (mandatory true, notnull true);
CREATE PROPERTY Defect.defectId IF NOT EXISTS        STRING;
CREATE PROPERTY Defect.caseId IF NOT EXISTS          STRING  (mandatory true, notnull true);
CREATE PROPERTY Defect.kind IF NOT EXISTS            STRING  (mandatory true, regexp 'xfail|fail|xpass');
CREATE PROPERTY Defect.level IF NOT EXISTS           STRING;
CREATE PROPERTY Defect.automationType IF NOT EXISTS  STRING  (mandatory true, regexp 'be|e2e');
CREATE PROPERTY Defect.backend IF NOT EXISTS         STRING;
CREATE PROPERTY Defect.targetRepos IF NOT EXISTS     STRING;   -- a JSON array, the owned ones only
CREATE PROPERTY Defect.operations IF NOT EXISTS      STRING;   -- a JSON array, search terms only
CREATE PROPERTY Defect.spec IF NOT EXISTS            STRING;
CREATE PROPERTY Defect.title IF NOT EXISTS           STRING;
CREATE PROPERTY Defect.excerpt IF NOT EXISTS         STRING;
CREATE PROPERTY Defect.excerptWithheld IF NOT EXISTS BOOLEAN (default false);
CREATE PROPERTY Defect.firstSeen IF NOT EXISTS       LONG    (mandatory true);
CREATE PROPERTY Defect.lastSeen IF NOT EXISTS        LONG    (mandatory true);
CREATE PROPERTY Defect.runRef IF NOT EXISTS          STRING;
CREATE PROPERTY Defect.gen IF NOT EXISTS             INTEGER (mandatory true, min 1);
CREATE PROPERTY Defect.regression IF NOT EXISTS      BOOLEAN (default false);
CREATE PROPERTY Defect.difficulty IF NOT EXISTS      STRING  (regexp 'easy|medium|complex');
CREATE PROPERTY Defect.triageClass IF NOT EXISTS      STRING;   -- the verdict class (not named `class`: a reserved word in the SQL dialect)
CREATE PROPERTY Defect.repo IF NOT EXISTS            STRING;   -- the verdict's repository
CREATE PROPERTY Defect.files IF NOT EXISTS           STRING;   -- a JSON array, the verdict's files
CREATE PROPERTY Defect.reason IF NOT EXISTS          STRING;
CREATE PROPERTY Defect.state IF NOT EXISTS           STRING  (mandatory true, regexp 'open|triaged|fixing|fixed|closed');
CREATE PROPERTY Defect.supersededBy IF NOT EXISTS    STRING;
CREATE PROPERTY Defect.triageTask IF NOT EXISTS      STRING;
CREATE PROPERTY Defect.fixTask IF NOT EXISTS         STRING;
CREATE PROPERTY Defect.fixPR IF NOT EXISTS           STRING;
CREATE PROPERTY Defect.context IF NOT EXISTS         STRING;   -- the packet's source slice, at most 96 KiB

CREATE VERTEX TYPE FixPR IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY FixPR.productId IF NOT EXISTS  STRING  (mandatory true, notnull true);
CREATE PROPERTY FixPR.defectKey IF NOT EXISTS  STRING  (mandatory true, notnull true);
CREATE PROPERTY FixPR.repo IF NOT EXISTS       STRING  (mandatory true, notnull true);
CREATE PROPERTY FixPR.number IF NOT EXISTS     INTEGER;
CREATE PROPERTY FixPR.url IF NOT EXISTS        STRING;
CREATE PROPERTY FixPR.state IF NOT EXISTS      STRING  (mandatory true, regexp 'preparing|draft|ready|merged|closed');
-- openedAt and changedAt are epoch seconds. They are not createdAt/updatedAt: those
-- are GaosVertex's own DATETIME properties and ArcadeDB refuses to redeclare them.
CREATE PROPERTY FixPR.openedAt IF NOT EXISTS   LONG    (mandatory true);
CREATE PROPERTY FixPR.changedAt IF NOT EXISTS  LONG    (mandatory true);
CREATE PROPERTY FixPR.taskId IF NOT EXISTS     STRING;
CREATE PROPERTY FixPR.difficulty IF NOT EXISTS STRING;
CREATE PROPERTY FixPR.beforeText IF NOT EXISTS     STRING;
CREATE PROPERTY FixPR.afterText IF NOT EXISTS      STRING;
CREATE PROPERTY FixPR.branch IF NOT EXISTS     STRING;
CREATE PROPERTY FixPR.baseSHA IF NOT EXISTS    STRING;
CREATE PROPERTY FixPR.commitSHA IF NOT EXISTS  STRING;
CREATE PROPERTY FixPR.waSent IF NOT EXISTS     BOOLEAN (default false);
CREATE PROPERTY FixPR.reply IF NOT EXISTS      STRING;   -- the stored parsed reply, so a restart pays for no second turn

-- D-092 (docs/designs/gaos-pr-overview.md §3.2). baseName is the branch the pull request targets
-- ("base" is an SQL keyword); retargetedFrom/To link a pull request to the one it replaced or was
-- replaced by; baseOverride is the base a retarget set for the defect's next fix (cleared again).
CREATE PROPERTY FixPR.baseName IF NOT EXISTS       STRING;
CREATE PROPERTY FixPR.retargetedFrom IF NOT EXISTS STRING;
CREATE PROPERTY FixPR.retargetedTo IF NOT EXISTS   STRING;
CREATE PROPERTY Defect.baseOverride IF NOT EXISTS  STRING;

CREATE INDEX IF NOT EXISTS ON Defect (tenantId, id) UNIQUE;
CREATE INDEX IF NOT EXISTS ON FixPR (tenantId, id) UNIQUE;

-- The role vocabulary on a database that already exists. CREATE PROPERTY above
-- (04-execution.sql, 05-capacity.sql) keeps the regexp it first declared, so a
-- deployment older than v0.48.0 would refuse a task or an agent of a newer role
-- at commit. ALTER is idempotent and applies to every deployment.
ALTER PROPERTY Task.role  REGEXP 'planner|architect|backend|frontend|qa|security|devops|pr-reviewer|unit-test|triager|fixer|test-planner|automation-planner';
ALTER PROPERTY Agent.role REGEXP 'planner|architect|backend|frontend|qa|security|devops|pr-reviewer|unit-test|triager|fixer|test-planner|automation-planner';
