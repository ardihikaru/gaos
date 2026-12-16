# Review 1 — `docs/designs/ai-profiles.md` (4 Lenses + Triage)

**Lenses:** `gaos-goldfish-comprehension`, `gaos-goldfish-zoom-out`, `gaos-goldfish-critic`, `gaos-goldfish-readiness`
**Counts:** Blocker=5 (deduplicated across lenses), Major=5, Nit=3

## Key Findings (Summary)
1. **Blocker — Async `X-Request-ID` collision & polling error handling**: Step `k>0` must derive a distinct request ID (`<reqID>.s<k>`) so `ai-manager` does not deduplicate step 2 as a no-op of step 1; fallback must inspect both `Submit` and `Result` errors (`429`/`quota_exhausted` and `5xx`/unreachable).
2. **Blocker — `AiProfile.updatedAt LONG` collides with `GaosVertex.updatedAt DATETIME`**: Must rename to `changedAt LONG` (matching `27-aimanager-switch.sql:10`) and bump `wantVertexTypes = 36` in `dashboard/schema_test.go:48`.
3. **Blocker — Single-gate omitted direct `a.Client` callers & `AIFlag()`**: `workspace.go`, `aimanager_admin.go`, `vendors.go`, `handlers_aimswitch.go` (`probeAdapter`), and `modelconfig.go` must resolve via `AIMAdapter.clientFor(ctx)` (propagating `store.AIFlag()` and `trafficWrap`), keeping `a.Client` as test/legacy fallback.
4. **Blocker — `Attempt.Provider` missing & `VendorPolicy` precedence**: Add `Attempt.Provider` (`dashboard/adapter.go`) and define explicit precedence: active `AIProfile.Chain` drives provider/model selection with tier-pair fallback; `VendorPolicy` remains backward-compatible for products without profile override.
5. **Blocker — Change list file count mismatch**: Expand grouped rows to 1 file per row and match header count.
6. **Major — Secret sealing & legacy bootstrap**: Legacy env bootstrap stays strictly in-memory when `GAOS_AI_PROFILES_KEY` is unset; `AuthType` change or `BaseURL` change invalidates carried-over secrets; `tenantID` included in AES-GCM AAD.
7. **Major — Anti-SSRF at dial time & no redirects**: Install custom `DialContext` + `CheckRedirect` refusing redirects.
8. **Major — `/app/integrations` test invariants & `app.js` conventions**: Render AI Profiles inside the existing `ai-manager` `.block` (no extra `info-btn` / `.block`), wire modal ID into `app.js` `closeModal`, use `<template>` cloning (no `innerHTML`).

## Triage Table

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Async `X-Request-ID` per-step derivation & `Result` polling fallback | Blocker | PROPOSE FIX | §5.2 updated: step `k>0` uses `<reqID>.s<k>`, inspects both `Submit` & `Result` errors |
| `AiProfile.updatedAt LONG` vs `GaosVertex.updatedAt DATETIME` & `wantVertexTypes` | Blocker | PROPOSE FIX | §3.1 renamed to `changedAt LONG`; `dashboard/schema_test.go` added to §7 |
| Direct `a.Client` callers (`workspace.go`, `aimanager_admin.go`, `vendors.go`, `handlers_aimswitch.go`) & `AIFlag()` | Blocker | PROPOSE FIX | §5.1 adds `AIMAdapter.activeClient(ctx)` with `AIFlag()` + `trafficWrap`; all callers added to §7 |
| `Attempt.Provider` & `VendorPolicy` precedence | Blocker | PROPOSE FIX | §5.2 adds `Attempt.Provider` and defines explicit profile-first precedence |
| Change list count mismatch | Blocker | PROPOSE FIX | §7 expanded to 1 file per row with exact count |
| Secret sealing edge cases & in-memory legacy bootstrap | Major | PROPOSE FIX | §3.3 updated: `tenantID` in AAD, in-memory legacy bootstrap, reject secret carry-over on URL/AuthType change |
| Dial-time SSRF & redirect blocking | Major | PROPOSE FIX | §4.2 updated with `DialContext` IP validation + `CheckRedirect` refusal |
| `/app/integrations` `.block` / `info-btn` test invariants & `<template>` in `app.js` | Major | PROPOSE FIX | §6 updated: renders inside existing `ai-manager` `.block`, uses `.modal-anim` & `<template>` cloning |
| Speculative `gateway_type: "rest"` rejected on save in v1 | Major | PROPOSE FIX | §4.4 rejects `gateway_type != "ai-manager"` with 422 in v1 |
