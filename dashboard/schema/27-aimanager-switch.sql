-- 27 · The ai-manager switch (D-133, BR-77; docs/designs/aimanager-switch.md).
--
-- One row per tenant: whether agents may work. No row means off. changedBy is the account's
-- handle, never its email.
-- CREATE ... IF NOT EXISTS is idempotent.
CREATE VERTEX TYPE AiSwitch IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY AiSwitch.enabled   IF NOT EXISTS BOOLEAN;
CREATE PROPERTY AiSwitch.rev       IF NOT EXISTS INTEGER;
CREATE PROPERTY AiSwitch.changedBy IF NOT EXISTS STRING;
CREATE PROPERTY AiSwitch.changedAt IF NOT EXISTS LONG;
CREATE INDEX IF NOT EXISTS ON AiSwitch (tenantId, id) UNIQUE;
