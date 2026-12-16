# Goldfish Review Round 1 (Critic + Readiness + Zoom-Out) — `pr-coding-policy.md`

## Findings

1. **[Blocker] `parsePRReview` truncates replies containing nested fenced code blocks (`dashboard/prreview.go:55`)** — `strings.Index(rest, "\n"+fence)` closes prematurely on inner ```` ``` ```` blocks.
2. **[Blocker] `prPacketParts` runs under `MemStore.mu.RLock()` / `Lock()` (`dashboard/store_mem.go:1670`)** — calling `Store` or HTTP inside `prPacketParts` deadlocks or blocks the store.
3. **[Blocker] `compose.prod.yaml` `environment:` overrides `prod.dashboard.env` and forbids `*_TOKEN:` env vars (`deploy/stacks/compose.prod.yaml:76,121-122`, `deploy/check-stacks.sh`)**.
4. **[Major] Fail-open `Fetch` vs fail-closed `validatePolicyReview` contradiction + zero-item bypass when `rv.Severity != "none"`**.
5. **[Major] Egress `MaxBytes` (`256 KiB`) and secret detectors on `coding-policy.md` examples (`dashboard/egress.go:537,567`)**.
6. **[Major] Catalog JSON schema, URL building (`url.Parse`), and `_TOKEN_FILE` fail-closed behavior underspecified**.
7. **[Major] `reviewAlertFindings` must split on the earliest occurrence of `Reason:` or `Alasan:`**.
8. **[Nit] `afterRun` check ordering (`screenBody` before `validatePolicyReview`) and exact TC reservation (`TC-1126`…`TC-1131`)**.

## Triage

| Finding | Severity | Disposition | Note |
|---|---|---|---|
| `parsePRReview` nested fences | Blocker | PROPOSE FIX | Track nested fence depth while scanning `gaos-pr-review` lines |
| `prPacketParts` lock / HTTP deadlock | Blocker | PROPOSE FIX | Fetch policy in `prFlow.fetchContextKey` outside locks; store in `prContext` |
| `compose.prod.yaml` env override & token rule | Blocker | PROPOSE FIX | Keep `compose.prod.yaml` untouched; document in `dashboard.env.example` for `prod.dashboard.env` / `_TOKEN_FILE` |
| Fail-open vs fail-closed & zero-item bypass | Major | PROPOSE FIX | Gate `validatePolicyReview` on `prContext.PolicyRequired`; require `len(items) > 0` |
| Egress `MaxBytes` & secret detectors on examples | Major | PROPOSE FIX | Cap policy context at 36 KiB; drop any single example that triggers `reportFindings` |
| JSON schema, `url.Parse`, `_TOKEN_FILE` fail-closed | Major | PROPOSE FIX | Document exact schema, use `url.Parse` + `url.Values`, fail closed if `_TOKEN_FILE` unreadable |
| Earliest `Reason:` / `Alasan:` split | Major | PROPOSE FIX | Match earliest case-insensitive index of `Reason:` or `Alasan:` |
| `screenBody` before `validatePolicyReview` & TC IDs | Nit | PROPOSE FIX | Run `screenBody` first; register `TC-1126`…`TC-1131` |
