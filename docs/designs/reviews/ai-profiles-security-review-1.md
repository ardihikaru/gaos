# Security Review 1 — `docs/designs/ai-profiles.md` (`gaos-goldfish-security`)

**Counts:** Critical=1, High=3, Medium=2, Low=1

## Findings & Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| Write-only secret exfiltration via `BaseURL` / `AuthType` edit with blank credentials | Critical | PROPOSE FIX | §3.3 & §4.1: changing normalized `BaseURL` or `AuthType` rejects blank credentials (never carries over old secret); `AuthType="none"` clears `AuthSealed` |
| Anti-SSRF bypasses (dial-time DNS, 3xx redirects, IPv4-mapped IPv6, metadata `169.254.0.0/16`) | High | PROPOSE FIX | §4.2: custom `DialContext` validating resolved IPs (`To4()`), always blocking link-local/metadata/unspecified/multicast, blocking private/loopback unless `GAOS_AI_ALLOW_PRIVATE_URLS=true`, and `CheckRedirect` refusing all redirects |
| L-6 `LocalOnly` bypass on runtime profile switch | High | PROPOSE FIX | §3.2 & §5.1: `AIProfile.Local` flag (default `false`) wired into `AIMAdapter.Target()` |
| Workspace ownership (D-122) & Blueprint drift gate (BR-39) across gateway switches | High | PROPOSE FIX | §5.1: `AIProfileRouter` exposes active gateway host; switching default warns operator to sync Blueprint on new gateway |
| Key file rule, `tenantID` in AAD, in-memory legacy bootstrap | Medium | PROPOSE FIX | §3.3: `GAOS_AI_PROFILES_KEY_FILE` preferred, `tenantID` included in AAD, legacy bootstrap strictly in-memory when key unset |
| `POST`-only `Test`, `Rev` optimistic locking, closed `FallbackOn`, reject non-`ai-manager` | Medium | PROPOSE FIX | §4.1 & §4.4: all mutations & `Test` use `POST`, `Rev` checked (409 on stale), `FallbackOn` closed to `quota`/`unavailable`, `gateway_type != "ai-manager"` rejected |
| Bounded error reads & DOM XSS prevention in `app.js` | Low | PROPOSE FIX | §4.3 & §6: `Test` response capped at 256 KiB; chain builder uses `<template>` cloning + `.value`/`.textContent` (never `innerHTML`) |
