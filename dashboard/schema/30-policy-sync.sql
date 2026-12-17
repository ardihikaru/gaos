-- The governance delta a policy-event card carries (docs/designs/policy-sync-worker.md section 3.2):
-- the validated violation severity and verifiers as one JSON document, read by the policy-sync
-- worker. A property of its own, because Task.story drives the board lane and must stay empty.
CREATE PROPERTY Task.policyDelta IF NOT EXISTS STRING;
