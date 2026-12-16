# Design — Flexible AI Profiles & Single-Gate Routing (`ai-profiles`)

**Status:** Approved (Review 1 triaged & applied)
**Scope:** GAOS dashboard (`/app/integrations`, `dashboard/aiprofiles*.go`, `dashboard/adapter_aimanager.go`, `dashboard/schema/28-ai-profiles.sql`, `dashboard/templates/backoffice.html`, `dashboard/static/app.css`, `dashboard/static/app.js`, `deploy/stacks/ai-profiles.example.json`, `pustaka/docs/product/qa-test-plan.html`)

---

## 1. Problem Statement

Today, GAOS's AI gateway connection is configured once at boot from static environment variables (`GAOS_AIM_URL`, `GAOS_AIM_CHAT_AUTH_FILE`, `GAOS_AIM_ADMIN_KEY_FILE`) in `dashboard/modelconfig.go:56-108` and `dashboard/modelconfig.go:192-216`. The `/app/integrations` page (`dashboard/integrations.go:70-126`, `dashboard/templates/backoffice.html:1063-1091`) exposes only a single on/off switch (`POST /integrations/aimanager`, `dashboard/handlers_aimswitch.go:35-91`).

This creates three operational limitations:
1. **No runtime profile switching:** Changing the AI gateway URL, credentials, or provider/model fallback order requires editing host files and restarting GAOS.
2. **No tiered fallback chains:** When a primary provider or model hits quota exhaustion (`429`) or becomes unavailable (`502`/`503`), GAOS cannot automatically step down through an operator-defined fallback chain (e.g., tier-pair model step-down within a pool, then failover to backup providers or another REST gateway).
3. **Rigid single-gateway wiring:** Operators who want to connect a different AI REST API (with Basic Auth or Bearer Auth) cannot add and manage named AI profiles from `/app/integrations`.

---

## 2. Goals & Invariants

1. **Single Gate ("1 Pintu"):** Every outbound AI call from GAOS — chat turns, result polling, question answering, provider discovery, workspace provisioning/files, and session deletion — resolves through one component (`AIProfileRouter`) backed by the active default `AIProfile` (with an optional per-product profile override hook for future product-level routing). No parallel env-only `AIMClient` bypass path remains.
2. **Multiple Profiles + Atomic Default Selection:** Auto-fix admins can create, edit, test, delete, and set the default `AIProfile` from `/app/integrations` without restarting GAOS. Deleting the active default profile is refused.
3. **Tier-Pair Ordered Fallback Chains:** Each profile holds an ordered `Chain` of `FallbackStep` entries. Each step specifies a `Provider`, a `HeavyModel`, a `StandardModel`, and `FallbackOn` triggers (`quota`, `unavailable`). The profile also holds `DefaultTier` (`heavy` or `standard`). Every step call sends `no_fallback: true` to the gateway so the profile's chain is the single source of truth.
4. **Encrypted Write-Only Secrets in ArcadeDB:** Credentials (`Basic` login/secret, `Bearer` token, optional `AdminKey`) are sealed with stdlib AES-256-GCM (`crypto/aes`, `crypto/cipher`, `crypto/rand`) keyed by a 32-byte key from `GAOS_AI_PROFILES_KEY` or `GAOS_AI_PROFILES_KEY_FILE`. Plaintext secrets are never returned to the browser, never stored in events/notices, and never logged.
5. **Open-Source Hygiene (D-085):** Zero private instance names, personal accounts, or internal domains appear in tracked files. Operator-specific pre-seeded profiles are loaded idempotently at boot from a gitignored JSON file (`GAOS_AI_PROFILES_SEED_FILE`); the repository ships only a generic `deploy/stacks/ai-profiles.example.json`.
6. **Backward Compatibility:** If a deployment upgrades with 0 rows in `AiProfile` and legacy `GAOS_AIM_URL` + `GAOS_AIM_CHAT_AUTH_FILE` set, boot auto-bootstraps one default profile in memory/store so existing instances keep working without downtime.
7. **Mode Independence (BR-33):** Nothing above the `Adapter` seam (`dashboard/adapter.go:141-193`) branches on profile internals; `Attempt` records the actual provider/model that answered.

---

## 3. Data Model & Schema

### 3.1 Schema (`dashboard/schema/28-ai-profiles.sql`)

Follows the exact vertex convention of `dashboard/schema/27-aimanager-switch.sql:6-11`:

```sql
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
```

### 3.2 Go Types (`dashboard/aiprofiles.go`)

```go
type FallbackStep struct {
    Provider      string   `json:"provider"`
    HeavyModel    string   `json:"heavy_model,omitempty"`
    StandardModel string   `json:"standard_model,omitempty"`
    FallbackOn    []string `json:"fallback_on,omitempty"` // "quota", "unavailable"
}

type AIProfile struct {
    ID             string         `json:"id"`
    Name           string         `json:"name"`
    Description    string         `json:"description,omitempty"`
    GatewayType    string         `json:"gateway_type"` // "ai-manager" | "rest"
    BaseURL        string         `json:"base_url"`
    AuthType       string         `json:"auth_type"` // "basic" | "bearer" | "none"
    AuthSealed     string         `json:"-"`         // never serialized to UI
    AdminKeySealed string         `json:"-"`         // never serialized to UI
    HasAuth        bool           `json:"has_auth"`
    HasAdminKey    bool           `json:"has_admin_key"`
    DefaultTier    string         `json:"default_tier"` // "heavy" | "standard"
    Chain          []FallbackStep `json:"chain"`
    Local          bool           `json:"local"`
    IsDefault      bool           `json:"is_default"`
    Rev            int            `json:"rev"`
    ChangedBy      string         `json:"changed_by,omitempty"`
    ChangedAt      int64          `json:"changed_at,omitempty"`
}
```

### 3.3 Secret Sealing (`dashboard/aiprofiles_crypto.go`)

- Key source: `GAOS_AI_PROFILES_KEY_FILE` (preferred in prod) or `GAOS_AI_PROFILES_KEY` (base64-encoded 32 bytes).
- Format: `"v1:" + base64.StdEncoding.EncodeToString(nonce || ciphertext)` using AES-256-GCM with 12-byte `crypto/rand` nonce and AAD = `"gaos:aiprofile:" + tenantID + ":" + profileID + ":" + field`.
- Plaintext payload inside `AuthSealed`: JSON `{"login_id":"...","secret_key":"...","bearer_token":"..."}`.
- When no key is configured:
  - Creating/updating a profile with secrets is refused with a clear operator message explaining how to generate a 32-byte key (`openssl rand -base64 32`).
  - Legacy `GAOS_AIM_URL` + `GAOS_AIM_CHAT_AUTH_FILE` bootstrap runs **strictly in-memory** (never writes unsealed secrets to ArcadeDB), keeping upgrades zero-downtime.
- **Anti-Exfiltration Guard on Edit:** If `BaseURL` (normalized scheme/host/port) or `AuthType` changes on edit, blank credentials are **rejected** (old sealed secrets are never carried over to a new host or auth scheme). Setting `AuthType = "none"` clears `AuthSealed`. Only when `BaseURL` and `AuthType` are unchanged does a blank secret preserve the existing sealed blob.

---

## 4. Security & Validation

1. **Authorization:** All profile mutations and connection tests require an authenticated back-office session with `autoFixAdmin(ss.Email)` (identical to `dashboard/handlers_aimswitch.go:36-44`), plus read-only replay check (`dashboard/handlers_aimswitch.go:46-49`). Non-admin viewers see profile names, gateway hosts (stripped via `urlHost` in `dashboard/integrations.go:39-60`), chains, and default badge — never secrets or raw credentials.
2. **URL & Dial-Time Anti-SSRF Validation:**
   - `BaseURL` must parse as `http` or `https` with no `userinfo`, `path`, `query`, or `fragment`, and pass `urlHost` (`dashboard/integrations.go:39-60`).
   - `AIMClient` installs a custom `DialContext` that resolves DNS, converts IPv4-mapped IPv6 via `To4()`, **always blocks** link-local/metadata (`169.254.0.0/16`, `fe80::/10`), unspecified (`0.0.0.0/8`, `::`), and multicast, and blocks loopback/RFC1918/CGNAT (`100.64.0.0/10`)/ULA (`fc00::/7`) unless `GAOS_AI_ALLOW_PRIVATE_URLS=true`.
   - `CheckRedirect` refuses all HTTP redirects (`http.ErrUseLastResponse`).
   - All mutations and `Test` use `POST` (never `GET`) so `crossOriginOK` (`dashboard/auth.go:647-651`) enforces CSRF; `Rev` optimistic locking returns `409 Conflict` on mismatch.
   - `GatewayType != "ai-manager"` is rejected with `422` in v1; `FallbackOn` is closed to `{"quota", "unavailable"}`.
3. **No Secret Leakage:**
   - `AIMClient.do` (`dashboard/aimanager.go:150-179`) never includes credentials in errors or logs.
   - `/app/integrations` already sets `Cache-Control: no-store` (`dashboard/integrations.go:27-31`).
   - Audit notices (`noticeAIProfile = "ai:profile"`, bell-only like `noticeAISwitch` in `dashboard/contacts.go:118`) record only `actorHandle`, profile `id`/`name`, and action — never URLs with paths or credentials.
4. **Input Bounds:** Request bodies capped via `http.MaxBytesReader(w, r.Body, 32768)`; profile IDs validated with `^[a-z0-9][a-z0-9-]{0,47}$`; max 8 steps per chain; max 20 profiles per deployment.

---

## 5. Single-Gate Routing & Fallback Chain Execution

### 5.1 Single-Gate `AIProfileRouter` (`dashboard/aiprofiles.go`)

- `AIMAdapter` (`dashboard/adapter_aimanager.go:26-41`) holds a `Router *AIProfileRouter` and exposes `activeClient(ctx)` (falling back to `a.Client` only for legacy/unit tests that construct `&AIMAdapter{Client: ...}` directly).
- `Router` attaches `store.AIFlag()` (`Switch`) and `trafficWrap("ai-manager", base, safeTransport)` to every `*AIMClient` it builds. `Test` (`POST /integrations/ai-profiles/{id}/test`) uses `switchedOnFlag()` strictly for read-only `GET /v1/providers` (capped at 256 KiB).
- Every `AIMClient` caller (`adapter_aimanager.go`, `workspace.go`, `aimanager_admin.go`, `vendors.go`, `handlers_aimswitch.go`) routes through `activeClient(ctx)`.
- `AIMAdapter.Target()` reads `Local` from the active default `AIProfile` so `L-6` (`LocalOnly`) reflects runtime profile switches.
- `AIMClient` supports both `Basic` (`req.SetBasicAuth`) and `Bearer` (`Authorization: Bearer <token>`) on chat routes based on `profile.AuthType`; `/admin/*` continues to use `AdminKey` as Bearer.

### 5.2 Chain Execution Semantics

1. Resolve the active `AIProfile` and target tier (`heavy` or `standard`, defaulting to `profile.DefaultTier`).
2. Iterate `k, step` in `profile.Chain`:
   - Derive per-step `X-Request-ID`: step `0` uses `a.RequestIDFor(p.RunID)`; step `k > 0` uses `a.RequestIDFor(p.RunID) + ".s" + strconv.Itoa(k)` so `ai-manager` never deduplicates step `k` against step `k-1`.
   - Select model: `step.ModelForTier(tier)` (or `p.Model` if step leaves both tier models empty).
   - Send `POST /v1/chat` with `Provider: step.Provider`, `Model: model`, `NoFallback: true`.
   - Evaluate failures from **both** `Submit` and `Result` polling:
     - HTTP `429` or `error_code == "quota_exhausted"` → `"quota"` (`ErrQuotaExhausted`).
     - HTTP `502`/`503`/`504` or unreachable → `"unavailable"` (`ErrGatewayTransient`).
   - If the error class matches `step.FallbackOn` and another step exists:
     - If switching to a **different provider** while carrying a `SessionID`, retry the next step with `NewSession: true` (clearing `SessionID`) so the new worker starts cleanly from the frozen `Cleared` packet.
     - Continue to the next step.
   - On success, record `Attempt.Provider` (`step.Provider` / `reply.Provider`) and `Attempt.Model` (`reply.Model`) and persist them in `closeRun`.

### 5.3 Centralized Resolution Flow (Single Source of Truth)

When at least one persisted `AIProfile` exists (created from `/app/integrations` or seeded via `GAOS_AI_PROFILES_SEED_FILE`), the active **Default `AIProfile`** is the single source of truth across every AI-touching subsystem in GAOS — not only `AIMAdapter.turn()`. When 0 persisted profiles exist (legacy env-only deployments), GAOS falls back seamlessly to per-product `m.Vendors` (`VendorPolicy`).

```mermaid
flowchart TD
    Store["Persisted AIProfiles (MemStore.aiProfiles)"] --> Check{"Persisted Default AIProfile?"}
    Check -- "Yes (Centralized)" --> Prof["Default AIProfile<br/>PrimaryProvider · PrimaryModel · Providers() · Local"]
    Check -- "No (Legacy Env-Only)" --> Legacy["Per-product m.Vendors + boot env"]

    Prof --> V["vendorForLocked()<br/>pkt.Vendor + pkt.Model"]
    Prof --> WS["workspaceVendorsLocked()<br/>SyncBlueprint · blueprintGate · prepareReviewWorkspace"]
    Prof --> EG["egressTargetLocked()<br/>Screen() live Provider + Local"]
    Prof --> BD["cardVendorLocked()<br/>Board & BoardPage badges"]
    Prof --> VP["buildVendorsPane()<br/>Product Vendors tab banner + chain status"]
    Prof --> SW["probeAdapter() / Smoke()<br/>Validates active chain providers"]
    Prof --> AD["AIMAdapter.turn()<br/>Walks Chain with no_fallback=true"]

    AD --> CR["closeRun()<br/>Persists att.Provider -> TaskRunRecord.Provider"]
    CR --> DR["checkAfterTurn()<br/>Checks actual provider's workspace digest"]
    CR --> DS["deleteSessions()<br/>Prunes session on actual provider"]
    CR --> SR["sessionForLocked()<br/>Resumes matching provider + model"]
```

#### Example End-to-End Flow: Default AI Profile = Antigravity (`antigravity` → `claude`)

```mermaid
sequenceDiagram
    actor Admin as Auto-Fix Admin
    participant UI as /app/integrations
    participant Store as MemStore + AIProfileRouter
    participant AIM as ai-manager Gateway

    Admin->>UI: Set Default Profile = "Antigravity Primary" (antigravity -> claude)
    UI->>Store: SetDefaultAIProfile + RefreshCache + InvalidateVendorCache
    Admin->>UI: Flip AI Switch ON
    UI->>Store: probeAdapter() -> AIMAdapter.smoke(probe=true)
    Store->>AIM: GET /v1/providers (validates chain has >=1 available provider)
    AIM-->>Store: ["antigravity"] (passes even without "claude")

    Admin->>Store: SyncBlueprint(product)
    Store->>Store: workspaceVendorsLocked() -> ["antigravity", "claude"]
    Store->>AIM: Provision/PutFiles ?provider=antigravity (main + review)
    Store->>AIM: Provision/PutFiles (claude, main + review)

    Note over Store,AIM: Task Dispatch & Execution
    Store->>Store: vendorForLocked() -> ("antigravity", "gemini-2.5-pro")
    Store->>Store: sessionForLocked() -> resume matching antigravity session or open new
    Store->>Store: Screen(egress, egressTargetLocked(), pkt)
    Store->>AIM: POST /v1/chat {provider:"antigravity", model:"gemini-2.5-pro", no_fallback:true}
    alt Antigravity answers
        AIM-->>Store: 200 {provider:"antigravity", model:"gemini-2.5-pro", session_id:"s1"}
        Store->>Store: closeRun() persists TaskRunRecord.Provider = "antigravity"
        Store->>AIM: checkAfterTurn() -> GET /admin/workspaces/{id}/files?provider=antigravity
    else Antigravity 429 quota_exhausted -> Fallback step 1 (claude)
        AIM-->>Store: 429 quota_exhausted
        Store->>AIM: POST /v1/chat {provider:"claude", new_session:true, X-Request-ID:"...s1"}
        AIM-->>Store: 200 {provider:"claude", model:"claude-sonnet-4-6", session_id:"s2"}
        Store->>Store: closeRun() persists TaskRunRecord.Provider = "claude"
        Store->>AIM: checkAfterTurn() -> GET /admin/workspaces/{id}/files (claude)
    end
```

---

## 6. UI/UX & Motion Design (`/app/integrations`)

Follows `.claude/rules/frontend.md`, `.claude/agents/gaos-frontend.md`, `emil-design-eng`, and Laws of UX:

- **Stack:** Server-rendered Go `html/template` (`dashboard/templates/backoffice.html`), HTMX 2.0.4 (`#sink` + `hx-swap-oob`), plain JS (`dashboard/static/app.js`), and `dashboard/static/app.css` custom properties (both dark and light `data-theme`).
- **Layout (Hick's Law & Miller's Law):**
  - Renders **inside the existing `ai-manager` `.block`** on `/app/integrations` (preserving `TestEveryIntegrationInfoButtonOpensItsPopover`'s 7-popover invariant and `TestTheIntegrationsViewColoursEveryHeading`).
  - Top of the card keeps the existing global **AI Switch (On/Off)**.
  - Below it: **AI Profiles** header + `+ Add Profile` button (admin-only).
  - Compact profile cards showing: Name, `Default` badge, gateway host (`urlHost`), auth type pill (`Basic`/`Bearer`/`None`), default tier (`Heavy`/`Standard`), numbered visual fallback chain (`1. provider (heavy/std) → 2. ...`), and actions (`Test`, `Set Default`, `Edit`, `Delete` disabled on default).
- **Add / Edit Modal (Progressive Disclosure, Fitts's Law):**
  - Reuses `.modal-back` + `.modal.modal-anim` (`dashboard/static/app.css:1280-1285`) and registers the modal ID in `app.js` `closeModal`/`returnFocus`.
  - Dynamic chain builder clones a Go-rendered `<template>` in `backoffice.html` using `.value`/`.textContent` only (never `innerHTML`, per `dashboard/static/app.js:5-7`).
- **Motion (`gaos-frontend.md`):**
  - Reuse `--ease-out: cubic-bezier(0.23, 1, 0.32, 1)`.
  - Modal enter `200ms` (`scale(0.96)` + `opacity: 0` → `scale(1)` + `opacity: 1`); exit `150ms`.
  - Button press `:active { transform: scale(0.97) }` (`120ms`).
  - Hover effects gated behind `@media (hover: hover) and (pointer: fine)`.
  - Only `transform` and `opacity` animated; zero `transition: all`; `prefers-reduced-motion` preserved.

---

## 7. Complete Change List (14 files)

| # | File | Change |
|---|---|---|
| 1 | `docs/designs/ai-profiles.md` | New design document |
| 2 | `dashboard/schema/28-ai-profiles.sql` | New `AiProfile` ArcadeDB vertex schema |
| 3 | `dashboard/aiprofiles_crypto.go` | New stdlib AES-256-GCM secret sealer |
| 4 | `dashboard/aiprofiles.go` | New `AIProfile`, `FallbackStep`, store methods, seeder, `AIProfileRouter` |
| 5 | `dashboard/aiprofiles_test.go` | New unit tests (crypto, validation, CRUD, single-gate, fallback chain) |
| 6 | `dashboard/handlers_aiprofiles.go` | New HTMX handlers (save, default, test, delete) |
| 7 | `dashboard/handlers_aiprofiles_test.go` | New handler & RBAC tests |
| 8 | `dashboard/aimanager.go` | Support `AuthType` (`basic`/`bearer`/`none`), `NoFallback`, `ErrQuotaExhausted` (`429`) |
| 9 | `dashboard/adapter_aimanager.go` | Route all calls via `AIProfileRouter` + execute tier-pair fallback chain |
| 10 | `dashboard/store.go`, `dashboard/store_mem.go`, `dashboard/store_arcade.go`, `dashboard/contacts.go`, `dashboard/main.go` | Wire `AIProfile` store methods, boot seeding, bell-only notice, HTTP routes |
| 11 | `dashboard/integrations.go`, `dashboard/view.go` | Populate `IntegrationsPage.AIProfiles` view model (no secrets) |
| 12 | `dashboard/templates/backoffice.html`, `dashboard/static/app.css`, `dashboard/static/app.js` | AI Profiles cards, modal, chain builder, Emil Kowalski motion |
| 13 | `deploy/stacks/ai-profiles.example.json` | Generic open-source seed example |
| 14 | `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js` | Register all new Go unit tests & update counts |

---

## 8. Alternatives Considered

1. **gRPC instead of REST API:** Rejected because third-party AI gateways overwhelmingly speak HTTP/JSON, GAOS is stdlib-only (requiring hand-rolled HTTP/2 protobuf framing like `dashboard/tasktracker.go:8-10`), and async polling (`202` + `X-Request-ID`) is simpler and more resilient over REST.
2. **Host-only secret files (`GAOS_AI_SECRETS_DIR`) with no UI secret entry:** Rejected by operator in favor of AES-256-GCM encrypted DB secrets so admins can add new third-party AI REST APIs directly from `/app/integrations` without SSH.
3. **Server-side fallback inside `ai-manager` only:** Rejected because client-side chain execution works across arbitrary third-party REST gateways and lets each profile control its own exact tier-pair fallback sequence.

---

## 9. Non-Goals

- Does **not** open any of the three closed vocabularies (event catalog `BR-05`, task statuses, or `pustaka` CSS classes).
- Does **not** build an OpenAI-compatible wire translator in this phase (`gateway_type: "ai-manager"` is implemented first; `"rest"` is reserved for future adapters behind the same profile seam).
- Does **not** migrate per-product `VendorPolicy` UI in this phase (per-product profile override hook is prepared on `AIProfileRouter`, while existing vendor policies remain intact).
