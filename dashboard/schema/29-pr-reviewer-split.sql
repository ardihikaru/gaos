-- The three classified PR reviewer roles (D-135, docs/designs/pr-reviewer-split.md section 3.3).
-- Same pattern as 17-defects.sql: a deployment refuses a task or an agent of a role it does not list
-- at commit, so the list is re-asserted with the new roles.
ALTER PROPERTY Task.role  REGEXP 'planner|architect|backend|frontend|qa|security|devops|pr-reviewer|pr-reviewer-be|pr-reviewer-fe|pr-reviewer-auto|unit-test|triager|fixer|test-planner|automation-planner';
ALTER PROPERTY Agent.role REGEXP 'planner|architect|backend|frontend|qa|security|devops|pr-reviewer|pr-reviewer-be|pr-reviewer-fe|pr-reviewer-auto|unit-test|triager|fixer|test-planner|automation-planner';
