-- Bounded, immutable repository task submissions and per-target issue receipts.
CREATE DOCUMENT TYPE RepositoryTaskBatch IF NOT EXISTS;
CREATE PROPERTY RepositoryTaskBatch.id IF NOT EXISTS STRING;
CREATE PROPERTY RepositoryTaskBatch.tenantId IF NOT EXISTS STRING;
CREATE PROPERTY RepositoryTaskBatch.actor IF NOT EXISTS STRING;
CREATE PROPERTY RepositoryTaskBatch.created IF NOT EXISTS LONG;
CREATE PROPERTY RepositoryTaskBatch.receipt IF NOT EXISTS STRING;
CREATE INDEX IF NOT EXISTS ON RepositoryTaskBatch (tenantId, id) UNIQUE;
CREATE INDEX IF NOT EXISTS ON RepositoryTaskBatch (tenantId, created) NOTUNIQUE;
