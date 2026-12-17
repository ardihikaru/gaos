-- 13-vendors.sql — M16, a vendor policy for each product (D-067, BR-45).
--
-- A product's tasks run on Claude CLI, on the Antigravity pool, or on both by
-- role. The policy itself rides on the Product vertex as a document, beside
-- the Blueprint draft (D-009: schema-less where humans write), so it needs no
-- DDL. What a machine reads is the vendor each attempt went to: a retry whose
-- vendor changed opens a new session (SessionOpened reason 'vendor'), and an
-- auditor asks which vendor ran which attempt. A run recorded before M16 has
-- no provider and went to Claude, the only vendor there was.

-- The provider is the name of a step of the AI profile chain (claude, antigravity, and any
-- ai-manager provider such as claude-personal), so it is a name, not one of two words. A value the
-- property refuses fails the write of the whole run, and every write queued behind it. The ALTER is
-- for a database made when the property allowed only 'claude|antigravity'; it runs on every boot.
CREATE PROPERTY TaskRun.provider IF NOT EXISTS STRING (regexp '[A-Za-z0-9][A-Za-z0-9._-]{0,63}');
ALTER PROPERTY TaskRun.provider REGEXP '[A-Za-z0-9][A-Za-z0-9._-]{0,63}';
