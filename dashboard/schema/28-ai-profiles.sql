-- 28 · AI Profiles (docs/designs/ai-profiles.md).
--
-- Named AI gateway connections with ordered tier-pair fallback chains.
-- Credentials are AES-256-GCM sealed under GAOS_AI_PROFILES_KEY_FILE / GAOS_AI_PROFILES_KEY
-- with AAD = gaos:aiprofile:<tenantId>:<id>:<field>. changedAt (not updatedAt) avoids colliding
-- with GaosVertex.updatedAt DATETIME.
CREATE VERTEX TYPE AiProfile IF NOT EXISTS EXTENDS GaosVertex;
CREATE PROPERTY AiProfile.name           IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.description    IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.gatewayType    IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.baseURL        IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.authType       IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.authSealed     IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.adminKeySealed IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.defaultTier    IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.chainJSON      IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.local          IF NOT EXISTS BOOLEAN;
CREATE PROPERTY AiProfile.isDefault      IF NOT EXISTS BOOLEAN;
CREATE PROPERTY AiProfile.rev            IF NOT EXISTS INTEGER;
CREATE PROPERTY AiProfile.changedBy      IF NOT EXISTS STRING;
CREATE PROPERTY AiProfile.changedAt      IF NOT EXISTS LONG;
CREATE INDEX IF NOT EXISTS ON AiProfile (tenantId, id) UNIQUE;
