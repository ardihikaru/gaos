# External Coding Policy Catalog for PR Reviews

Status: **Approved (round 1 reviews: `reviews/pr-coding-policy-review-1.md`, `reviews/pr-coding-policy-security-review-1.md`)**

## 1. The problem

Today, a `pr-reviewer` turn receives only the product's Blueprint (`.claude/rules/*.md`) and the pull request diff (`dashboard/prreview.go:266-277`). The review reply contract (`dashboard/prreview.go:129-156`) is fixed in English, caps the body at `prReviewMaxBody = 6000` characters (`dashboard/prreview.go:24`), and does not require findings to cite an external coding policy or attach a corrected code example.

Operators that maintain a versioned coding-policy catalog in a documentation portal (such as Pustaka) need `pr-reviewer` to:

1. Fetch the active backend coding policies for backend repositories (`RepoKindBE = "be"`, `dashboard/repokinds.go:17`) without copying or hardcoding policies into GAOS; non-backend repositories (`fullstack` or unset) receive no backend coding policy (TBD).
2. Write the PR review in a configured language (`GAOS_PR_REVIEW_LANG`, default `en`, supporting `id` for Bahasa Indonesia) without breaking `reviewAlertFindings` (`dashboard/prreview.go:169-201`).
3. Require **every** finding across `low`, `medium`, `high`, and `critical` to attach coding policy evidence (a `[POLICY-ID]` tag or `[GENERAL]`, a documentation reference URL, and a corrected code block), refusing to post unsubstantiated claims when strict policy enforcement is active.
4. Keep every instance isolated (`D-122`, `.claude/rules/multi-instance.md`): the feature is opt-in via environment configuration (`GAOS_CODING_POLICY_URL` empty = off, zero change to existing instances).

## 2. The change

### 2.1 Generic HTTP coding policy client (`dashboard/codingpolicy.go`)

Configuration read at boot from environment (no private URLs or names in the repository, `D-085`):

- `GAOS_CODING_POLICY_URL`: base catalog endpoint (e.g. `https://docs.example.test/__pustaka/kebijakan-golang/catalog`). Empty disables the integration.
- `GAOS_CODING_POLICY_TOKEN_FILE` (or `GAOS_CODING_POLICY_TOKEN` in `prod.dashboard.env`, never in `compose.prod.yaml`): optional Bearer token. If `GAOS_CODING_POLICY_TOKEN_FILE` is set and unreadable or a directory, the client fails closed (disables outbound calls and logs the error class).
- `GAOS_PR_REVIEW_LANG`: review language (`en` default; `id` enables Bahasa Indonesia).

Behavior:
- `codingPolicyClient.Fetch(ctx, kind, owner, repo)`:
  - Returns `nil` immediately when `URL == ""` or `kind != RepoKindBE`.
  - Caches responses in memory for `5m`, bounded to `64` entries (FIFO eviction like `prContextCache`), keyed by `kind + "|" + strings.ToLower(owner+"/"+repo)`.
  - Builds the request URL via `url.Parse` + `url.Values` (`kind=be`, `repo=<owner>/<repo>`), uses `http.Client{Timeout: 5 * time.Second}` with `CheckRedirect` returning `http.ErrUseLastResponse`, sends `Authorization: Bearer <token>` when configured, and reads at most `1 MiB + 1` bytes (rejecting oversized responses). Logs only HTTP status / error class, never raw tokens.
  - Treats `status == "tbd"` or zero policies as no policy (returns `nil`).
  - On transient HTTP/network error, serves stale cache if present; otherwise logs a warning and returns `nil` so PR reviews are never wedged by a docs outage.
- `renderCodingPolicyPart(cat)`:
  - Renders `.gaos/packet/context/coding-policy.md` (`KindContext`, `dashboard/egress.go:44`), listing each active policy's `id`, `title`, `violation_severity`, `summary`, `expected_fix`, concise `examples` (with triple-backtick fences neutralized to `~~~` and any example triggering `reportFindings` omitted so illustrative snippets never cause `RuleSecret`), and `docs_url`.
  - Caps the rendered Markdown at `36 KiB` (`36864` bytes), stopping cleanly on policy boundaries so it stays safely within `defaultMaxBytes = 256 KiB` (`dashboard/modelconfig.go:76`, `dashboard/egress.go:567`).

### 2.2 Packet assembly & review contract (`dashboard/prreview.go`, `dashboard/prflow.go`, `dashboard/adapter_aimanager.go`, `dashboard/main.go`)

- `prReviewMaxBody` (`dashboard/prreview.go:24`) increases from `6000` to `16000` bytes so Indonesian reviews with policy URLs and code examples across multiple findings fit comfortably.
- `parsePRReview` (`dashboard/prreview.go:46`) tracks nested code-fence depth while scanning lines inside the `gaos-pr-review` block so inner ```` ```go ... ``` ```` blocks inside `body: |` never truncate the review prematurely.
- `prContext` (`dashboard/prreview.go:223`) adds `CodingPolicyMD string`, `PolicyDocsBase string`, and `PolicyRequired bool`. `prFlow.fetchContextKey` (`dashboard/prflow.go`) populates these **outside every store lock** by looking up `repoKindFor(m, owner, repo)` (`dashboard/repokinds.go:25`) and calling `codingPolicyClient.Fetch`. `prPacketParts` (`dashboard/prreview.go:266`) remains a pure, lock-free cache read and appends `.gaos/packet/context/coding-policy.md` (`KindContext`) when `v.CodingPolicyMD != ""`.
- `RenderPrompt` (`dashboard/adapter_aimanager.go:160`) detects whether the cleared packet carries `.gaos/packet/context/coding-policy.md` and passes `prReviewOpts{Lang: prReviewLang(), RequirePolicyEvidence: hasPolicy}` into `prReviewContract`.
- `prReviewContract` (`dashboard/prreview.go:129`):
  - When `Lang == "id"`: instructs the reviewer to write the entire review body in Bahasa Indonesia while keeping severity tags (`none`, `low`, `medium`, `high`, `critical`), Policy IDs (`[GO-XXX]`), file paths, and code identifiers standard.
  - When `RequirePolicyEvidence == true`: mandates that **every** finding (`low`, `medium`, `high`, `critical`) include a Policy ID (`[GO-XXX]` or `[GENERAL]`), a documentation reference URL, an `Alasan:`/`Reason:` clause, and a fenced code block (```` ``` ````) showing the expected fix.
- `reviewAlertFindings` (`dashboard/prreview.go:169`): splits the finding header on the **earliest** case-insensitive occurrence of `Reason:` or `Alasan:` so high/critical alerts extract cleanly in both English and Indonesian.
- Strict evidence gate (`validatePolicyReview` in `dashboard/prreview.go`): in `prReviewer.afterRun` (`dashboard/prreview.go:431`), **after** `screenBody` (`HoldReview` always wins if a secret appears), when `prContext.PolicyRequired` is true and `rv.Severity != "none"`, GAOS validates that:
  1. at least one numbered finding item (`^\d+[.)]\s`) is present,
  2. every numbered finding carries a bracketed policy tag (`[A-Z][A-Z0-9-]*-\d+` or `[GENERAL]`),
  3. every non-`[GENERAL]` finding carries a reference URL (`https?://`) matching `PolicyDocsBase` origin when configured, and
  4. every numbered finding carries a matched fenced code block (opening and closing ```` ``` ````).
  If validation fails, nothing is posted to the forge and the card resolves as `StatusFailed` with reason `review-missing-policy-evidence`.

### 2.3 Deployment & stack configuration

- `deploy/stacks/compose.prod.yaml`: **untouched** (keeps `check-stacks.sh` token-in-env invariants intact and avoids overriding `prod.dashboard.env` with empty defaults).
- `deploy/stacks/dashboard.env.example`: document `GAOS_CODING_POLICY_URL`, `GAOS_CODING_POLICY_TOKEN_FILE` (or `GAOS_CODING_POLICY_TOKEN`), and `GAOS_PR_REVIEW_LANG` without any private values.

### 2.4 Tests & QA register

New Go unit tests in `dashboard/codingpolicy_test.go` and `dashboard/prreview_test.go` (registered as `TC-1126`… in `pustaka/docs/product/qa-test-plan.html` and `pustaka/docs/assets/toc/product.js`):
1. `TestCodingPolicyClientFetchesCachesAndFiltersBE` — positive/negative fetch, Bearer header, 5m cache, non-`be` skip, `tbd` handling.
2. `TestCodingPolicyPartRespectsEgressBudget` — rendered `.gaos/packet/context/coding-policy.md` stays <= 48 KiB and clears `Screen()`.
3. `TestPRReviewContractIndonesianAndPolicyEvidence` — verifies `Lang="id"` and `RequirePolicyEvidence=true` prompt instructions.
4. `TestReviewAlertFindingsSupportsIndonesianAlasan` — verifies `reviewAlertFindings` splits on `Alasan:` as well as `Reason:`.
5. `TestValidatePolicyReviewEnforcesEvidenceAndCodeExample` — positive/negative validation across `low`, `medium`, `high`, `critical`, and `none`.
6. `TestPRReviewerRejectsMissingPolicyEvidenceOnBERepo` — end-to-end `prReviewer.afterRun` refuses to post and resolves `review-missing-policy-evidence` on a `be` repo when evidence/example is missing, while posting normally when complete.

## 3. Alternatives considered

1. **Embedding coding policies inside the Blueprint (`50-coding-policy.md`).** Rejected: Blueprints are static per-product snapshots that require manual re-publish on every policy edit, and they apply identically to all repos of a product (mixing backend Go rules into frontend or automation repos). Fetching from the docs catalog per repo kind keeps policies live (including governance severity overrides) and scoped strictly to `be` repos.
2. **Soft warning instead of strict validation.** Rejected: the operator explicitly requires every `low`, `medium`, `high`, and `critical` claim to attach coding policy evidence and a code example; posting unsubstantiated claims violates that requirement.

## 4. Non-goals

- Frontend and automation coding policies (explicitly TBD; the catalog endpoint returns `status: "tbd"` and GAOS skips injection for non-`be` repos).
- Adding new `RepoKinds` values beyond `be` and `fullstack` (`dashboard/repokinds.go:17-18`).
- Storing or hardcoding any operator-specific URLs, repository names, or tokens in this repository (`D-085`).
- Changing the event catalog (`BR-05`), task-status vocabulary, or docs component vocabulary.
