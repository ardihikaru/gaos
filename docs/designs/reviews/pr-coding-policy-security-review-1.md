# Goldfish Security Review Round 1 — `pr-coding-policy.md`

## Findings

1. **[High] Env-var secret in `compose.prod.yaml` & unguarded outbound HTTP (`CheckRedirect`, `url.Parse`, `_TOKEN_FILE` fail-closed)**.
2. **[High] Unvalidated reference URLs & empty-list bypass in `validatePolicyReview`**.
3. **[Medium] Fence breakout in `renderCodingPolicyPart`, egress self-DoS on illustrative examples, and `screenBody` ordering**.
4. **[Medium] Fail-open `Fetch` vs fail-closed `validatePolicyReview` contradiction, ownerless repo cache key, unbounded cache, and `1 MiB + 1` cap**.
5. **[Low] `reviewAlertFindings` split ambiguity & error log redaction**.

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| `compose.prod.yaml` secret & `CheckRedirect` | High | PROPOSE FIX | Remove from `compose.prod.yaml`; fail closed on `_TOKEN_FILE`; disable redirects (`http.ErrUseLastResponse`); use `url.Parse` |
| URL validation & zero-item bypass | High | PROPOSE FIX | Require `len(items) > 0`; pin non-`[GENERAL]` reference URLs to catalog `docs_base_url` origin when present |
| Fence breakout & egress self-DoS | Medium | PROPOSE FIX | Sanitize fences in `renderCodingPolicyPart`; filter secret-triggering examples; run `screenBody` before `validatePolicyReview` |
| Outage contradiction, cache key & bound | Medium | PROPOSE FIX | Gate validation on `prContext.PolicyRequired`; key by `kind + owner/repo`; cap cache at 64 entries; reject `> 1 MiB` |
| Split ambiguity & log redaction | Low | PROPOSE FIX | Earliest `Reason:`/`Alasan:` split; log status/class only, never tokens or URLs with credentials |
