# One coding-policy URL per kind

Status: **Approved** by the operator on 2026-12-24 without a goldfish review (the design gate was skipped)

## 1. Problem

GAOS has one catalog URL and one token for every kind (`dashboard/codingpolicy.go:146-171`). The
frontend and automation kinds also need `GAOS_CODING_POLICY_KINDS` (`dashboard/codingpolicy.go:100-103`),
and the one URL must serve them. A portal that serves only the backend catalog leaves frontend reviews
with no policy, while the frontend policy repository already publishes a catalog file
(`policies/index.json`) that GAOS could read directly.

## 2. Change

### 2.1 Configuration

| Kind | URL | Token (file wins over value) |
|---|---|---|
| `be` | `GAOS_CODING_POLICY_URL` | `GAOS_CODING_POLICY_TOKEN_FILE`, `GAOS_CODING_POLICY_TOKEN` |
| `fe` | `GAOS_MINIMAL_CC_POLICY_URL` | `GAOS_MINIMAL_CC_POLICY_TOKEN_FILE`, `GAOS_MINIMAL_CC_POLICY_TOKEN` |
| `auto` | `GAOS_AUTOMATION_POLICY_URL` | `GAOS_AUTOMATION_POLICY_TOKEN_FILE`, `GAOS_AUTOMATION_POLICY_TOKEN` |

- A kind is on when its URL is set and valid. An empty URL turns that kind off.
- `GAOS_CODING_POLICY_KINDS` is removed. `parsePolicyKinds` and the `kinds` field go with it.
- A token is sent only to the URL of its own kind. No kind falls back to another kind's URL or token.
- An invalid URL or an unreadable token file turns off that kind only and logs the error class.
- Kinds are independent: `fe` works with `GAOS_CODING_POLICY_URL` empty.

### 2.2 Client

`codingPolicyClient` holds one endpoint (URL, token) per kind. `kindEnabled(kind)` answers whether
that endpoint exists. `fetchHTTP` takes the URL and token from it. The request is unchanged: `kind`
and `repo` query parameters and `Accept: application/json`. The cache is already keyed by kind
(`dashboard/codingpolicy.go:223`). `kindGuideOf` (`dashboard/repokinds.go:207-212`) reports each kind
from `kindEnabled`.

The repository kind and the reviewer choice are unchanged (`dashboard/prroute.go:140-156`).

### 2.3 Reading a policy repository directly

`GAOS_MINIMAL_CC_POLICY_URL` may point at the raw `policies/index.json` of the policy repository.
The query parameters are ignored there. The file has no `stack` or `status` field, which
`usablePolicyCatalog` accepts (`dashboard/codingpolicy.go:248-260`), and it has the `docs_base_url`
that a non-backend catalog needs. A private repository needs a token with read access to that
repository only.

Checked on 2026-12-24 with `curl` against a private policy repository: a request with `Authorization: Bearer`
and `Accept: application/json` answered `200` within the 1 MiB limit. It was not made with a fine-grained
read-only token, and not through GAOS.

### 2.4 Upgrade (breaking)

An instance that set `GAOS_CODING_POLICY_KINDS=fe` or `auto` loses that kind until it sets the new URL.
To keep the old source, set the new URL to the same value as `GAOS_CODING_POLICY_URL` and copy the
token. At boot, a non-empty `GAOS_CODING_POLICY_KINDS` logs that it is no longer read and names the
two new variables. The changelog states the step.

## 3. Files

- `dashboard/codingpolicy.go`: endpoints per kind, configuration, boot message
- `dashboard/codingpolicy_test.go`, `dashboard/repokinds_test.go`: tests
- `deploy/stacks/dashboard.env.example`: the new variables, without private values
- `pustaka/docs/integrations/pr-agents.html`: the coding-policy paragraph
- `pustaka/docs/product/qa-test-plan.html`, `pustaka/docs/assets/toc/product.js`,
  `deploy/check-workspace.sh`, `README.md`: register rows and counts
- `pustaka/docs/changelog.html`, `pustaka/docs/assets/toc.js`: release note and version
- `pustaka/docs/product/decision-log.html`: the decision entry

## 4. Tests

1. Each kind is requested from its own URL with its own token.
2. A kind with no URL makes no request.
3. `fe` works with the backend URL empty.
4. A bad token file turns off its own kind only.
5. A catalog file with no `stack` and no `status` is accepted for `fe`.

## 5. Alternatives

- **Serve `fe` from the portal under the one URL.** Works without a GAOS change, but needs a portal
  release and a copy of the policy repository kept in step.
- **Keep `GAOS_CODING_POLICY_KINDS`.** Rejected by the operator: a set URL already says the kind is wanted.

## 6. Not included

The repository kind, reviewer routing, staging labels, and a policy status table on
the product page.
