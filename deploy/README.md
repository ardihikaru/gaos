# deploy/

Three stacks, one routing table, one set of Dockerfiles.

| | file | published | reached from |
|---|---|---|---|
| local | `compose.yaml` (repo root) | `localhost:8083` | your machine |
| dev | `deploy/stacks/compose.dev.yaml` | `10.10.0.2:19301` | `dev.gaos.mfardiansyah.id` |
| prod | `deploy/stacks/compose.prod.yaml` | `10.10.0.2:18301` | `gaos.mfardiansyah.id` |

**Read `STACKS.md` before touching either deployed tier.** This file covers the
local one only.

## The local stack

No tunnel, no infrastructure, no database. Runs anywhere Docker does.

```bash
docker compose up -d
open http://localhost:8083/
```

| path | service |
|---|---|
| `/` | landing-page (nginx, site root, owns the 404) |
| `/app/` | Mission Control (Go + HTMX) |
| `/docs/` | pustaka |
| `/api/healthz` | the dashboard's health probe |

`GAOS_EDGE_PORT` moves the published port. It defaults to **8083** rather than
8080 because pustaka already holds 8080 on the development box, and a default
that collides is a default nobody uses.

To exercise the ArcadeDB probe against the host-published dev instance:

```bash
GAOS_ARCADE_URL=http://host.docker.internal:9580 docker compose up -d dashboard
curl -sS http://localhost:8083/api/healthz     # {"ok":true,"database":"gaos",...}
```

With it unset the probe answers `{"database":"unconfigured","ok":true}` — that is
the correct answer for this stack, not a degraded one.

## Files

```
deploy/
├── STACKS.md              the tunnelled tiers — topology, secrets, verification
├── check-stacks.sh        asserts what a running stack will never tell you
├── Dockerfile.dashboard   go 1.24 -> distroless; templates and assets EMBEDDED
├── Dockerfile.landing     nginx:alpine + COPY
├── Dockerfile.pustaka     go 1.24 -> distroless; docs COPIED (they are content)
├── nginx/landing.conf     static serving + cache policy, bind-mounted everywhere
├── traefik/
│   ├── traefik.yml        static config, LOCAL stack
│   └── dynamic.yml        the routing table — SHARED BY ALL THREE STACKS
├── stacks/
│   ├── traefik.yml        static config, tunnelled dev tier (prod: flags in compose.prod.yaml)
│   ├── compose.dev.yaml
│   ├── compose.prod.yaml
│   ├── dashboard.env.example
│   └── docs.env.example
└── edge/
    ├── gaos.conf          the nginx server blocks for clino
    └── README.md          the runbook — certificates, order of operations
```

## Before every deploy

```bash
./deploy/check-stacks.sh
cd dashboard && go test ./... && cd ..
cd pustaka   && go test ./... && go run . check ./docs && cd ..
```

`rebuild-restart.sh` runs all four as a gate, so this is the manual form of
what a deploy already does (there the dashboard's tests go through
`go-test-sharded.sh`: the same tests, in up to four processes). **Prod additionally builds from a tag** — pass
`--tag <ref>` and it works in a detached worktree; `STACKS.md` has the details.

`check-stacks.sh` exists because the two failures that matter most here are
invisible at runtime: a dev stack wired to the production database, and a Traefik
published on every interface instead of the tunnel. Both start cleanly. Both pass
a smoke test. Neither shows up in `docker compose ps`.

## External tasks API clients

An outside platform plans GAOS work through `/api/v1/products/{id}/tasks` with a
client token (D-099; the public tutorial is
`pustaka/docs/integrations/external-tasks-api.html`, which deliberately names no
file on this host). Setting a client up is the operator's job:

1. Create the directory once, as the deploy user: `mkdir -m 700 deploy/stacks/prod.api-clients`.
   The deploy refuses it unless it is a directory, owned by the deploy user, mode 700.
2. Mint the client's token, mode 600:

   ```bash
   umask 077; printf 'gaos_%s\n' "$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')" > deploy/stacks/prod.api-clients/<name>.token
   ```

3. Add one line to `deploy/stacks/prod.api-clients/clients` (mode 600; a file
   others can read is refused). The format is
   `name kind origin token-file products [caps]`, the token path is the
   container path, and `caps` is a comma list over `inbox,tasks` (absent = `inbox`):

   ```text
   plat-a platform - /run/secrets/api-clients/plat-a.token p-2 tasks
   ```

   A `tasks`-only client may share a product with the QA token; a client that
   also holds `inbox` there is skipped at boot.
4. Prod mounts the directory read-only at `/run/secrets/api-clients` and sets
   `GAOS_API_CLIENTS_FILE=/run/secrets/api-clients/clients`. Pass the limits on
   the redeploy line when the defaults do not fit:

   | Variable | Default | Meaning |
   |---|---|---|
   | `GAOS_TIME_ZONE` | `Asia/Jakarta` | the zone of every time on a page, an IANA name (D-160); set it in the dashboard's env file |
   | `GAOS_API_MAX_OPEN` | 5 | unfinished cards per client |
   | `GAOS_API_DAILY` | 20 | cards a client may create per UTC day |
   | `GAOS_API_AUTORUN_PRODUCTS` | empty (off) | products whose API and bundle cards start without an operator under `GAOS_RUNNER=manual` |
   | `GAOS_API_AUTORUN_DAILY` | 20 | unattended starts per product per UTC day |
   | `GAOS_PARALLEL_TURNS` | empty (one each) | how many turns a product may run at once, `product=limit` with a limit from 1 to 6 (D-146). Only under `GAOS_RUNNER=manual`; ignored while `GAOS_PR_ALLOW_FORKS=1`. Keep it at or below the primary worker's `WORKERS`. Each start of a test planner or a PR review then leaves a workspace whose id contains `-run-` on every worker of the AI profile: first install a daily job there that deletes those not used for **35 days** (a question can be answered for 30) and empties the worker's `.trash` |
   | `GAOS_LIGHT_WORKERS` | empty (none) | workers that run test planners and PR reviews only, `provider=places` with 1 to 6 places, at most five (D-149). `profile=N` is how many of these cards still run on the AI profile (0 to 6; 1 when absent). It needs a limit above 1 in `GAOS_PARALLEL_TURNS`; not used while the default AI profile is `Local`. See **Light workers** below |

5. Restart and read the boot line: `clients=` counts the client.

**Light workers (D-149).** Before you add a worker to `GAOS_LIGHT_WORKERS`, check that:

- it answered a real job through ai-manager, under the provider name you will list;
- its token is refused by every other worker, and theirs by it;
- its agent configuration folder is its own, without hooks or connected tools;
- its default model is the one the other workers use;
- the daily cleanup of `-run-` workspaces is installed on it;
- the link from ai-manager to it is encrypted (TLS or a tunnel), and no other host can reach its port;
- the places you give it are not more than its `WORKERS`, and no other GAOS instance lists it.

A worker may be switched off at any time: a card that is about to start goes elsewhere, and the
worker is asked again after ten minutes. A card that was running there fails; start it again. The
names belong to one ai-manager: check the list again before a profile on another one becomes the
default. While a worker is listed, a pull request opens no card when the forge does not say who its
author is or which repository it comes from.

**A lost or stolen machine:** remove it from `GAOS_LIGHT_WORKERS` and from ai-manager, restart both,
and revoke the token of the account it used.

**Revoking a client:** remove its line (and its token file), restart, and confirm
the old token now answers `401`. Tokens are digests computed at boot, so the
restart is the revocation.

## Why the proxy holds no Docker socket

Every other stack on the private VM mounts `/var/run/docker.sock` into Traefik
and keeps its routes in container labels, then relies on a provider constraint to
stop one product's proxy adopting another product's containers. A proxy that
never opens that socket cannot make that mistake, needs no constraint, and does
not hold what is effectively root on the host. The routing table is a file you
can read in a diff.

It is also why `traefik:v3.3` still works here. The Docker Engine 29 API break
that forces neighbouring stacks onto v3.6+ is in the **docker provider** — it
negotiates API 1.24 and the daemon refuses — and that code path never runs when
`providers` names only `file`.

## Repository tasks

Set `GAOS_GITHUB_ISSUE_REPOS` in the target instance's dashboard env file to
the comma-separated GitHub repositories enabled for issue creation. GAOS
also requires each destination to be linked to the product. Install
`deploy/stacks/prod.pr-github-issue-token` as a mode-0600 raw fine-grained
token with Issues write access to the selected repositories. The existing
GitHub reader resolves exact source branches. The issue token is separate
from both review credentials and worker checkout credentials.

Set `GAOS_REPOSITORY_TASK_PROVIDER` to the Claude worker that supports
verified Git source provisioning. Its own allowlist and isolated job image
must be configured before testing a move to Working. Creation never starts
an agent. The existing runner and product-readiness gates apply.

To open pull requests from finished repository cards (D-155), set
`GAOS_REPOSITORY_PR_REVIEWER` to the GitHub login that reviews them. It must
have access to the repositories and must not be the issue token's account.
Deploy ai-manager and the Claude workers with the checkout route first, or the
card says that its files cannot be read.

The issue token then also needs Contents write and Pull requests write. A leak
of it could push code, so limit it to the enabled repositories, give it an
expiry date, never give it Workflows or Administration, and protect the source
branches where the GitHub plan allows it. GAOS sends nothing to a repository
that is not private or that has a CI file. It cannot see CI that is configured
outside the repository, such as a Jenkins job without a `Jenkinsfile`: enable
only repositories where that is acceptable.
