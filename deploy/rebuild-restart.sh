#!/usr/bin/env bash
# Rebuild/restart/status one gaos tier (dev or prod), the whole stack or one
# named service. The deterministic half of the gaos-deploy tooling -- the
# subagent calls this instead of free-handing docker commands, so behaviour
# doesn't drift between runs. See deploy/STACKS.md for the topology this
# encodes and .claude/agents/gaos-deploy.md for who calls it.
#
#   deploy/rebuild-restart.sh <dev|prod> <deploy|restart|status> [service] \
#       [--tag <ref> | --from-tree] [--allow-dirty] [--full-verify]
#
#   deploy   build [service] then up -d [service] -- rebuild + restart
#   restart  restart [service], no build at all -- restart-only
#   status   docker compose ps + one healthz probe, no mutation
#
# service, if given, is one of: traefik landing dashboard docs redis
#
# PROD BUILDS FROM A TAG. --tag <ref> checks that ref out into a detached
# worktree and re-runs this script inside it, so every downstream step -- the
# invariant check, the test gate, docker compose build -- reads the tagged tree
# and not whatever happens to be edited right now. prod refuses without it;
# --from-tree is the deliberate escape hatch. dev is unchanged by default.
set -u

cd "$(dirname "$0")/.." || exit 1

SERVICES="traefik landing dashboard docs redis"
ALLOW_DIRTY=0
FULL_VERIFY=0
ENVIRON=""
ACTION=""
SERVICE=""
TAG=""
FROM_TREE=0
WANT_TAG=0
# The arguments to hand the inner invocation, which is everything EXCEPT the
# provenance flags. It must not be told --tag: the tree it runs in is already
# the tagged one, and the script it runs is that tag's copy of this file, which
# may predate these flags entirely. Dropping them is what lets --tag build a ref
# older than the feature itself.
FORWARD=()
# Set by the outer invocation before it re-execs. Its presence means "you are
# already inside the worktree" and is what stops this recursing forever.
INSIDE="${GAOS_DEPLOY_FROM_WORKTREE:-}"

ok()   { printf '  \033[32mok\033[0m   %s\n' "$1"; }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; }
info() { printf '  %s\n' "$1"; }

usage() {
  echo "usage: deploy/rebuild-restart.sh <dev|prod> <deploy|restart|status> [service] [--tag <ref> | --from-tree] [--allow-dirty] [--full-verify]"
  echo "  service, if given, is one of: $SERVICES"
  echo "  --tag <ref>   build from a detached worktree at <ref> -- required for prod"
  echo "  --from-tree   build from the working tree instead (prod: deliberate, and says so)"
  exit 2
}

for arg in "$@"; do
  if [ "$WANT_TAG" -eq 1 ]; then TAG="$arg"; WANT_TAG=0; continue; fi
  case "$arg" in
    --tag) WANT_TAG=1 ;;
    --tag=*) TAG="${arg#--tag=}" ;;
    --from-tree) FROM_TREE=1 ;;
    --allow-dirty) ALLOW_DIRTY=1; FORWARD+=("$arg") ;;
    --full-verify) FULL_VERIFY=1; FORWARD+=("$arg") ;;
    dev|prod)
      [ -n "$ENVIRON" ] && { echo "environment given twice"; usage; }
      ENVIRON="$arg"; FORWARD+=("$arg") ;;
    deploy|restart|status)
      [ -n "$ACTION" ] && { echo "action given twice"; usage; }
      ACTION="$arg"; FORWARD+=("$arg") ;;
    *)
      [ -n "$SERVICE" ] && { echo "unexpected extra argument: $arg"; usage; }
      SERVICE="$arg"; FORWARD+=("$arg") ;;
  esac
done

[ "$WANT_TAG" -eq 1 ] && { echo "--tag needs a ref"; usage; }
[ -n "$TAG" ] && [ "$FROM_TREE" -eq 1 ] && { echo "--tag and --from-tree contradict each other"; usage; }
[ -n "$ENVIRON" ] && [ -n "$ACTION" ] || usage

if [ -n "$SERVICE" ]; then
  case " $SERVICES " in
    *" $SERVICE "*) ;;
    *) echo "unknown service '$SERVICE' -- valid: $SERVICES"; exit 2 ;;
  esac
fi

if [ "$ENVIRON" = dev ]; then
  COMPOSE=deploy/stacks/compose.dev.yaml
  PORT=19301
  HOST=dev.gaos.mfardiansyah.id
else
  COMPOSE=deploy/stacks/compose.prod.yaml
  PORT=18301
  # A second prod instance on another VM (D-085) overrides twelve variables. Pass ALL of them or
  # the stack comes up broken (a missing one is a failed port bind or an ArcadeDB crash loop):
  #   GAOS_TUNNEL_IP     its bind address
  #   GAOS_EDGE_IP       the address its front server connects from; Traefik trusts that one alone (D-176)
  #   GAOS_HOST          the host the route check expects
  #   GAOS_ARCADE_URL    its ArcadeDB
  #   GAOS_ARCADE_DB     its database (the user in prod.dashboard.env owns only that one)
  #   GAOS_UID GAOS_GID  the owner of the secret files
  #   GAOS_QA_URL GAOS_API_QA_PRODUCTS   the QA tool's address and scope
  #   GAOS_QA_ORIGIN     the QA tool's host name, recorded on its answers (D-083)
  #   GAOS_BO_LABEL      the back office's label; empty = nobody signs in, so a deploy refuses it
  #   GAOS_RUNNER        the permission to spend: unset=off, manual=one board-chosen turn (D-080)
  # Optional per instance (empty = off): GAOS_GITLAB_HOST, the one GitLab host (D-114).
  # The values live in deploy/local/instances/<label>.env (git-ignored). Run:
  #   set -a; . deploy/local/instances/<label>.env; set +a
  #   ./deploy/rebuild-restart.sh prod deploy --tag vX.Y.Z
  # The post-deploy probes run on that VM itself (GAOS_TUNNEL_IP set means no clino; see PROBE_VIA below).
  HOST="${GAOS_HOST:-gaos.mfardiansyah.id}"
fi
TUNNEL="${GAOS_TUNNEL_IP:-10.10.0.2}"

# WHERE THE PROBES RUN. The post-deploy probes (status, healthz, routes, base href) curl the
# tier's tunnel port. On the original instance that port is reached from the edge host, clino,
# over ssh. An instance on its own VM (D-085, GAOS_TUNNEL_IP set) has no clino: its stack is on
# this very machine and its tunnel IP is bound here, so the probes run here. Without this, every
# probe came back empty and a healthy deploy reported seven failures (2026-12-17, v0.100.0).
# GAOS_PROBE_VIA=local|clino overrides the choice.
if [ -n "${GAOS_PROBE_VIA:-}" ]; then PROBE_VIA="$GAOS_PROBE_VIA"
elif [ -n "${GAOS_TUNNEL_IP:-}" ]; then PROBE_VIA=local
else PROBE_VIA=clino
fi
case "$PROBE_VIA" in
  local|clino) ;;
  *) echo "GAOS_PROBE_VIA must be 'local' or 'clino', not '$PROBE_VIA'"; exit 2 ;;
esac
# probe "<shell command>": run it where the tunnel port is reachable, stderr merged into stdout.
# This function is the ONLY place this script names clino (check-stacks.sh holds it to that).
probe() {
  if [ "$PROBE_VIA" = local ]; then bash -c "$1" 2>&1; else ssh -o ConnectTimeout=8 clino "$1" 2>&1; fi
}

dc() { docker compose -f "$COMPOSE" "$@"; }

# ---- status: read-only, no pre-flight ----
if [ "$ACTION" = status ]; then
  echo "== $ENVIRON ($COMPOSE) =="
  dc ps --format '{{.Service}}\t{{.Status}}\t{{.Ports}}'
  echo
  echo "== healthz through the tunnel =="
  probe "curl -sS -H 'Host: $HOST' http://$TUNNEL:$PORT/api/healthz"
  echo
  exit 0
fi

# ---- provenance: decide WHICH TREE the rest of this script reads ----
#
# Everything below -- check-stacks.sh, the test gate, docker compose build -- is
# relative to $PWD, and both compose files address their build contexts
# relatively (context: ../../dashboard). So checking a ref out into a worktree
# and re-running this script from inside it is the whole mechanism: no path
# rewriting, no second code path, and the tier that gets built is the tier that
# was verified.
#
# Runs only on the outer invocation. `status` never reaches here -- it returned
# above, because reading a running stack has nothing to do with which source
# built it.
if [ -z "$INSIDE" ]; then
  echo "== provenance =="
  if [ -n "$TAG" ]; then
    # Resolve BEFORE creating anything. A typo should cost nothing, and
    # `worktree add` on a bad ref leaves a half-made directory behind.
    SHA="$(git rev-parse --verify --quiet "$TAG^{commit}")" || SHA=""
    if [ -z "$SHA" ]; then
      bad "no such ref: $TAG"
      info "nothing was created. \`git tag\` lists what is available."
      exit 1
    fi
    WT=".worktrees/$(printf '%s' "$TAG" | tr '/ ' '--')"
    if [ -d "$WT" ] && [ "$(git -C "$WT" rev-parse HEAD 2>/dev/null)" = "$SHA" ]; then
      ok "worktree already at $TAG ($(git rev-parse --short "$SHA"))"
    else
      [ -e "$WT" ] && git worktree remove --force "$WT" >/dev/null 2>&1
      git worktree prune
      git worktree add --detach "$WT" "$SHA" >/dev/null 2>&1 || {
        bad "could not create a worktree at $TAG"
        exit 1
      }
      ok "worktree at $TAG ($(git rev-parse --short "$SHA")) -> $WT"
    fi

    # The tier's env files are secrets: chmod 600, created by hand, never
    # committed -- so they are absent from a fresh worktree and compose would
    # stop at "env file not found". Symlinked rather than copied, so a secret
    # exists once on this disk and a rotation cannot leave a stale duplicate
    # behind in a worktree nobody removed.
    # The gateway's two secret files (deploy/stacks/<tier>.aim-*) are the same
    # kind of thing and are linked the same way.
    # D-072: a tag whose compose mounts the machine API's token files needs them
    # on this disk BEFORE `up`. A missing bind-mount source is created by Docker
    # as a root-owned directory the deploy user cannot then replace. An EMPTY
    # file is fine (it leaves that token unset and the API closed).
    if [ "$ENVIRON" = prod ] && grep -q 'prod.api-admin' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      for f in prod.api-admin prod.api-qa prod.api-qa-out; do
        if [ ! -f "deploy/stacks/$f" ]; then
          bad "deploy/stacks/$f is missing (or is not a regular file)"
          info "create it, mode 600 (empty is fine) -- see compose.prod.yaml -- then re-run."
          exit 1
        fi
      done
      ok "the machine API's token files exist"
    fi
    # D-079: the same holds for the back office's two files; without them sign-in
    # fails closed and a missing mount source becomes a root-owned directory.
    if [ "$ENVIRON" = prod ] && grep -q 'prod.bo-users' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      for f in prod.bo-users prod.bo-session-key; do
        if [ ! -f "deploy/stacks/$f" ]; then
          bad "deploy/stacks/$f is missing (or is not a regular file)"
          info "create it, mode 600 -- see docs/designs/bo-login.md section 6 -- then re-run."
          exit 1
        fi
      done
      ok "the back office's accounts and session-key files exist"
    fi
    # D-086: the Brain Town token file, mounted the same way; empty is fine (feed off).
    if [ "$ENVIRON" = prod ] && grep -q 'prod.bt-token' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      if [ ! -f "deploy/stacks/prod.bt-token" ]; then
        bad "deploy/stacks/prod.bt-token is missing (or is not a regular file)"
        info "create it, mode 600 (empty is fine: the feed stays off) -- see compose.prod.yaml -- then re-run."
        exit 1
      fi
      ok "the Brain Town token file exists"
    fi
    # D-099: the API clients DIRECTORY, mounted read-only, must exist before `up`
    # (an empty one is fine: no clients), owned by the deploy user and mode 700.
    if [ "$ENVIRON" = prod ] && grep -q 'prod.api-clients' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      d="deploy/stacks/prod.api-clients"
      if [ ! -d "$d" ] || [ "$(stat -L -c %u "$d")" != "$(id -u)" ] || [ "$(stat -L -c %a "$d")" != 700 ]; then
        bad "$d is missing, not owned by $(id -un), or not mode 700"
        info "create it: mkdir -m 700 $d && install -m 600 /dev/null $d/clients -- then re-run."
        exit 1
      fi
      ok "the API clients directory exists"
    fi
    # v0.60.1 (#56): the Brain Town reader's cursor DIRECTORY must exist, owned by the
    # deploy user and mode 700, BEFORE `up`: Docker would create a missing one as root,
    # and the container (running as the deploy user) could then never save its cursor.
    if [ "$ENVIRON" = prod ] && grep -q 'prod.bt-state' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      d="deploy/stacks/prod.bt-state"
      if [ ! -d "$d" ] || [ "$(stat -L -c %u "$d")" != "$(id -u)" ] || [ "$(stat -L -c %a "$d")" != 700 ]; then
        bad "$d is missing, not owned by $(id -un), or not mode 700"
        info "create it: mkdir -m 700 $d -- then re-run."
        exit 1
      fi
      ok "the Brain Town reader's cursor directory exists"
    fi
    # D-088, D-091, D-106: the pull-request flow's credential files (the auto-fix's write token
    # and admin list, Jenkins' unit-results credential),
    # mounted the same way;
    # each may be empty (that part stays off), but a missing one would be created
    # by Docker as a root-owned directory.
    # D-114, D-115: the GitLab review token, CA bundle and write token are optional; an absent one
    # is created empty (mode 600, that part off) so an instance with no GitLab deploys unchanged.
    # The inner pass repeats this for a checkout whose own script predates a file (see below).
    if [ "$ENVIRON" = prod ]; then
      for f in prod.pr-github-issue-token prod.pr-gitlab-token prod.pr-gitlab-ca.pem prod.pr-gitlab-write-token prod.aim-profiles-key prod.aim-profiles.seed.json; do
        grep -q "$f" "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null || continue
        if [ ! -e "deploy/stacks/$f" ]; then
          (umask 077; : > "deploy/stacks/$f") && ok "created deploy/stacks/$f empty (mode 600): that part stays off until it is filled"
        fi
      done
    fi
    if [ "$ENVIRON" = prod ] && grep -q 'prod.pr-github-token' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      for f in prod.pr-github-token prod.pr-github-issue-token prod.pr-gitlab-token prod.pr-gitlab-ca.pem prod.pr-gitlab-write-token prod.pr-staging-auth prod.pr-unit-results-auth prod.pr-wa-auth prod.pr-wa-group prod.pr-github-write-token prod.pr-autofix-admins prod.policy-sync-gitea-token prod.policy-sync-deploy-token; do
        grep -q "$f" "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null || continue
        if [ ! -f "deploy/stacks/$f" ]; then
          bad "deploy/stacks/$f is missing (or is not a regular file)"
          info "create it, mode 600 (empty is fine: that part stays off) -- see compose.prod.yaml -- then re-run."
          exit 1
        fi
      done
      ok "the pull-request flow's credential files exist"
    fi
    # D-118: the task-tracker profiles folder; created empty (no tracker) when absent.
    if [ "$ENVIRON" = prod ] && grep -q 'prod.pr-trackers' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      "$PWD/deploy/ensure-trackers-dir.sh" deploy/stacks/prod.pr-trackers || exit 1
    fi
    # D-107: the traffic store's password, shared by the redis and dashboard
    # containers. Generated here when absent -- never printed -- and left alone
    # when present, so a redeploy keeps the password the running store holds.
    if [ "$ENVIRON" = prod ] && grep -q 'prod.traffic-redis-auth' "$WT/deploy/stacks/compose.prod.yaml" 2>/dev/null; then
      if [ ! -e deploy/stacks/prod.traffic-redis-auth ]; then
        if (umask 077; openssl rand -hex 32 > deploy/stacks/prod.traffic-redis-auth); then
          ok "created deploy/stacks/prod.traffic-redis-auth (mode 600)"
        else
          rm -f deploy/stacks/prod.traffic-redis-auth
          bad "could not create deploy/stacks/prod.traffic-redis-auth (is openssl installed?)"
          exit 1
        fi
      fi
    fi
    for e in deploy/stacks/*.env deploy/stacks/*.aim-* deploy/stacks/*.api-* deploy/stacks/*.bo-* deploy/stacks/*.bt-* deploy/stacks/*.pr-* deploy/stacks/*.policy-* deploy/stacks/*.traffic-*; do
      [ -e "$e" ] || continue
      case "$e" in *.example) continue;; esac
      # A directory in the worktree where a file belongs is what Docker leaves for a mount
      # source that was missing at an earlier `up`; ln -sfn would link INSIDE it, so stop.
      if [ -d "$WT/$e" ] && [ ! -L "$WT/$e" ] && [ ! -d "$e" ]; then
        bad "$WT/$e is a directory (Docker created it for a missing mount source)"
        info "remove it (it is empty and root-owned: sudo rmdir $PWD/$WT/$e), then re-run."
        exit 1
      fi
      ln -sfn "$PWD/$e" "$WT/$e"
    done
    ok "env files linked from the working tree (they are not in any commit)"

    ok "re-running inside the worktree"
    echo
    GAOS_DEPLOY_FROM_WORKTREE="$TAG" exec "$PWD/$WT/deploy/rebuild-restart.sh" "${FORWARD[@]}"
  elif [ "$ENVIRON" = prod ] && [ "$FROM_TREE" -eq 0 ]; then
    bad "prod builds from a tag -- refusing to $ACTION from the working tree"
    echo
    echo "  Pass --tag <ref> so what runs in production is a ref you can name"
    echo "  later, or --from-tree if building the checkout is deliberate."
    echo "  Available: $(git tag | tr '\n' ' ')"
    exit 1
  else
    ok "building from the working tree ($(git rev-parse --short HEAD))"
  fi
  echo
else
  echo "== provenance =="
  ok "inside the worktree at $INSIDE ($(git rev-parse --short HEAD))"
  # The outer pass ran the CHECKOUT's own copy of this script, which may predate a secret file
  # this tag mounts (v0.77.0 met exactly that: the GitLab files were never created, Docker made
  # them root-owned directories here, and the next deploy failed). This pass is the tag's own
  # script, so it knows every optional file: create a missing one empty in the checkout and link
  # it, and stop on a directory left in its place.
  if [ "$ENVIRON" = prod ]; then
    ORIGIN="$(cd "$(git rev-parse --git-common-dir)/.." && pwd)"
    for f in prod.pr-github-issue-token prod.pr-gitlab-token prod.pr-gitlab-ca.pem prod.pr-gitlab-write-token prod.aim-profiles-key prod.aim-profiles.seed.json; do
      grep -q "$f" deploy/stacks/compose.prod.yaml 2>/dev/null || continue
      if [ -d "deploy/stacks/$f" ] && [ ! -L "deploy/stacks/$f" ]; then
        bad "deploy/stacks/$f in the worktree is a directory (Docker created it for a missing mount source)"
        info "remove it (it is empty and root-owned: sudo rmdir $PWD/deploy/stacks/$f), then re-run."
        exit 1
      fi
      if [ ! -e "deploy/stacks/$f" ]; then
        if [ ! -e "$ORIGIN/deploy/stacks/$f" ]; then
          (umask 077; : > "$ORIGIN/deploy/stacks/$f") || { bad "could not create $ORIGIN/deploy/stacks/$f"; exit 1; }
          ok "created $ORIGIN/deploy/stacks/$f empty (mode 600): that part stays off until it is filled"
        fi
        ln -sfn "$ORIGIN/deploy/stacks/$f" "deploy/stacks/$f"
        ok "linked deploy/stacks/$f from the checkout"
      fi
    done
  fi
  echo
fi

# ---- pre-flight, deploy and restart alike ----
echo "== pre-flight =="
./deploy/check-stacks.sh
CHECK_RC=$?
if [ "$CHECK_RC" -ne 0 ]; then
  bad "check-stacks.sh failed -- refusing to $ACTION"
  exit 1
fi
ok "check-stacks.sh passed"

# D-122: every GAOS instance on a shared ai-manager names its own namespace. The dashboard
# refuses to boot without an explicit GAOS_AIM_TENANT; this check refuses BEFORE the running
# stack is touched, so a missing setting can never take prod down. The value is never printed
# beyond its name, and the file is read, never sourced.
# Only on deploy: `restart` keeps the containers' current environment (compose restart does not
# re-read env_file), so it can neither pick the setting up nor lose it.
if [ "$ENVIRON" = prod ] && [ "$ACTION" = deploy ]; then
  AIM_ENV="deploy/stacks/prod.dashboard.env"
  # Only the plain form Docker's env_file reads the same way in every compose version: no
  # quotes, no `export`, no trailing comment. Anything else is refused rather than guessed, so
  # the value checked here is exactly the value the dashboard boots with.
  AIM_TENANT_VAL="$(grep -E '^GAOS_AIM_TENANT=' "$AIM_ENV" 2>/dev/null | tail -1 | cut -d= -f2- | tr -d '\r')"
  if [ -z "$AIM_TENANT_VAL" ]; then
    bad "GAOS_AIM_TENANT is not set in $AIM_ENV -- refusing to $ACTION (D-122)"
    echo "  Every GAOS instance on a shared ai-manager needs its own namespace. Add the name this"
    echo "  instance already uses (its workspaces are gaos-<name>-<product> on the ai-manager host),"
    echo "  for example: echo 'GAOS_AIM_TENANT=loop-eng' >> $AIM_ENV"
    echo "  See pustaka/docs/infra/instances.html."
    exit 1
  fi
  if ! printf '%s' "$AIM_TENANT_VAL" | grep -Eq '^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$'; then
    bad "GAOS_AIM_TENANT in $AIM_ENV is not usable (lower-case letters, digits and dashes, at most 32; the plain form GAOS_AIM_TENANT=name, no quotes or comment) -- refusing to $ACTION (D-122)"
    exit 1
  fi
  ok "GAOS_AIM_TENANT is set ($AIM_TENANT_VAL)"
fi

# THE INSTANCE SETTINGS MUST BE LOADED. The per-instance values reach compose from the deploy
# shell, and compose turns a missing one into an empty string: v0.103.0 was deployed without them
# and came up healthy with nobody able to sign in and every integration off. Every instance
# has a GAOS_BO_LABEL (D-079), so an empty one means the file was not loaded. Refused here, before
# the running stack is touched. A deploy of another service alone leaves the dashboard as it is.
if [ "$ENVIRON" = prod ] && [ "$ACTION" = deploy ]; then
  case "${SERVICE:-dashboard}" in
    dashboard)
      if [ -z "${GAOS_BO_LABEL:-}" ]; then
        bad "GAOS_BO_LABEL is empty: the instance settings are not loaded -- refusing to $ACTION"
        echo "  Without them nobody can sign in and the integrations are off. In the checkout, run:"
        echo "    set -a; . deploy/local/instances/<label>.env; set +a"
        echo "  and then this command again, in the same shell."
        exit 1
      fi
      ok "the instance settings are loaded (GAOS_BO_LABEL is set)" ;;
  esac
fi

# EDGE GUARD (D-176): check-stacks.sh cuts this block out and runs it.
# Traefik and the dashboard both read the setting; a deploy of another service leaves them alone.
case "$ENVIRON/$ACTION/${SERVICE:-all}" in prod/deploy/all|prod/deploy/traefik|prod/deploy/dashboard)
  if [ "$TUNNEL" != 10.10.0.2 ] && [ -z "${GAOS_EDGE_IP:-}" ]; then
    bad "GAOS_EDGE_IP is empty and this instance is not behind the default front server -- refusing to $ACTION"
    echo "  Every visitor would be logged as that server. Set it to the address the front server"
    echo "  connects from: the first field of the traefik log for a request through the public name."
    exit 1
  fi
  EDGE_OCTET='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
  if ! printf '%s' "${GAOS_EDGE_IP:-10.10.0.1}" | grep -Eqx "$EDGE_OCTET(\.$EDGE_OCTET){3}"; then
    bad "GAOS_EDGE_IP is not one IPv4 address -- refusing to $ACTION"
    exit 1
  fi
  ok "Traefik trusts one front server (${GAOS_EDGE_IP:-10.10.0.1})"
  ;;
esac
# END EDGE GUARD

# Only on the working-tree path. A detached worktree at a ref is clean by
# construction, so this check has nothing left to say once --tag was used.
if [ "$ENVIRON" = prod ] && [ -z "$INSIDE" ]; then
  DIRTY="$(git status --porcelain)"
  if [ -n "$DIRTY" ]; then
    if [ "$ALLOW_DIRTY" -eq 1 ]; then
      info "working tree is dirty -- proceeding, --allow-dirty was passed"
      printf '%s\n' "$DIRTY" | sed 's/^/    /'
    else
      bad "working tree is dirty -- refusing to touch prod"
      printf '%s\n' "$DIRTY" | sed 's/^/    /'
      echo
      echo "  --from-tree builds this checkout as it stands. Commit or stash"
      echo "  first, pass --tag <ref> to build a named ref instead, or pass"
      echo "  --allow-dirty if this is intentional."
      exit 1
    fi
  else
    ok "working tree is clean"
  fi
fi

# run_mod runs a command in a module directory, with or without a local Go.
#
# The VM these stacks live on has Docker and no Go toolchain, anywhere -- not on
# PATH, not under a login shell, not in /usr/local/go. That made the test gate
# below unpassable there and it has no bypass flag, so the documented deploy path
# could not complete on the machine it deploys to, and the workaround was to run
# docker compose by hand -- exactly the thing .claude/agents/gaos-deploy.md tells
# the subagent never to do. A gap in the tooling that forces the rule to be
# broken is a gap in the tooling.
#
# So: native go when there is one, the pinned golang image when there is not.
# GOCACHE is a named volume (D-144): /src is a bind mount of the repo and a build
# cache does not belong in it, and a cache inside the container is thrown away
# with it, which made every deploy compile the standard library again. Go keys
# the cache by content and trims it by itself; `docker volume rm gaos-go-cache`
# costs one slow deploy. GOFLAGS and GAOS_TEST_SHARDS carry through, so a caller
# can pass them without knowing which arm ran.
#
# If neither exists this fails loudly and the deploy stops. A gate that skips
# itself when it cannot run is worse than one that cannot run, because the output
# still says the tests were part of the deploy.
GO_IMAGE="${GAOS_GO_IMAGE:-golang:1.24-alpine}"

if command -v go >/dev/null 2>&1; then
  GO_MODE="local $(go env GOVERSION 2>/dev/null || echo go)"
  run_mod() { ( cd "$1" && shift && "$@" ); }
elif command -v docker >/dev/null 2>&1; then
  GO_MODE="docker $GO_IMAGE"
  run_mod() {
    local mod="$1"; shift
    docker run --rm \
      -v "$PWD":/src -w "/src/$mod" \
      -v gaos-go-cache:/go-cache -e GOCACHE=/go-cache \
      -e GOFLAGS="${GOFLAGS:-}" -e GAOS_TEST_SHARDS="${GAOS_TEST_SHARDS:-}" \
      "$GO_IMAGE" "$@"
  }
else
  GO_MODE=""
  run_mod() { return 127; }
fi

# took <stage>: the seconds since the last call, so a slow stage is visible in the output.
STAGE_FROM=$SECONDS
took() { info "took $((SECONDS - STAGE_FROM))s: $1"; STAGE_FROM=$SECONDS; }

if [ "$ACTION" = deploy ]; then
  echo
  echo "== tests =="
  if [ -z "$GO_MODE" ]; then
    bad "no go toolchain and no docker -- the test gate cannot run"
    info "install Go, or install Docker so the gate can run in $GO_IMAGE"
    exit 1
  fi
  ok "go toolchain: $GO_MODE"
  run_mod dashboard sh ../deploy/go-test-sharded.sh || { bad "dashboard tests failed"; exit 1; }
  ok "dashboard tests passed"
  # -count=1: with a cache that outlives the run, go would answer from the last one.
  run_mod pustaka go test -count=1 ./... || { bad "pustaka tests failed"; exit 1; }
  ok "pustaka tests passed"
  run_mod pustaka go run . check ./docs || { bad "pustaka docs check failed"; exit 1; }
  ok "pustaka docs check passed"
  took tests
fi

# THE TRAFFIC STORE'S MOUNTS (D-107). Compose recreates a container whose mount path
# changed, and a tag's worktree is a new path every time: every deploy replaced Redis,
# whose streams live in memory, and emptied the Traffic page. So its two files are mounted
# from the main checkout: the password where it lives, and the start script as a copy named
# after its content -- an unchanged script keeps the container, a changed one replaces it.
# stable_traffic_mounts <main checkout>: make the copy, export the two paths.
stable_traffic_mounts() {
  local dir="$1/deploy/stacks" src=deploy/stacks/traffic-redis.sh sum
  [ -f "$dir/prod.traffic-redis-auth" ] || return 1
  sum="$(sha256sum "$src" | cut -c1-16)" && [ -n "$sum" ] || return 1
  GAOS_TRAFFIC_SCRIPT="$dir/run/traffic-redis-$sum.sh"
  if ! cmp -s "$src" "$GAOS_TRAFFIC_SCRIPT"; then
    mkdir -p "$dir/run" && cp "$src" "$GAOS_TRAFFIC_SCRIPT.$$" \
      && mv "$GAOS_TRAFFIC_SCRIPT.$$" "$GAOS_TRAFFIC_SCRIPT" || return 1
  fi
  GAOS_TRAFFIC_AUTH="$dir/prod.traffic-redis-auth"
  export GAOS_TRAFFIC_SCRIPT GAOS_TRAFFIC_AUTH
}

# ---- the action itself ----
echo
if [ "$ACTION" = deploy ]; then
  echo "== build =="
  dc build $SERVICE || { bad "build failed"; exit 1; }
  took build
  echo
  echo "== up -d =="
  # D-080: record which permission to spend this deploy carries.
  [ "$ENVIRON" = prod ] && echo "   GAOS_RUNNER=${GAOS_RUNNER:-} (empty = off)"
  [ "$ENVIRON" = prod ] && echo "   GAOS_GITLAB_HOST=${GAOS_GITLAB_HOST:-} (empty = GitLab off)"
  if [ "$ENVIRON" = prod ]; then
    if stable_traffic_mounts "$(cd "$(git rev-parse --git-common-dir)/.." && pwd)"; then
      ok "the traffic store is mounted from the checkout, so an unchanged one keeps its history"
    else
      unset GAOS_TRAFFIC_SCRIPT GAOS_TRAFFIC_AUTH
      info "WARN could not prepare the traffic store's mounts: this deploy empties the Traffic page"
    fi
  fi
  dc up -d $SERVICE || { bad "up -d failed"; exit 1; }
else
  echo "== restart (no rebuild) =="
  dc restart $SERVICE || { bad "restart failed"; exit 1; }
fi
took "$ACTION of the containers"

# ---- verification ----
echo
echo "== containers =="
dc ps --format '{{.Service}}\t{{.Status}}\t{{.Ports}}'
# D-107: the traffic store is off the critical path -- a warning, never a failure.
if [ "$ENVIRON" = prod ] && ! dc ps --format '{{.Service}} {{.Status}}' 2>/dev/null | grep -qE '^redis .*\(healthy\)'; then
  info "WARN redis is not healthy: the Traffic page will say Unavailable"
fi

vfails=0
vok()  { ok "$1"; }
vbad() { bad "$1"; vfails=$((vfails + 1)); }

echo
echo "== bind address =="
BIND="$(ss -ltn | grep -E ":$PORT\b")"
case "$BIND" in
  "$TUNNEL:$PORT"*|*" $TUNNEL:$PORT "*) vok "bound to $TUNNEL:$PORT only" ;;
  *) vbad "unexpected bind: $BIND" ;;
esac

echo
echo "== healthz through the tunnel =="
# POLLED, not probed once. The dashboard applies its schema before it listens,
# and since the database moved to clinodb (2026-11-02) that is 365 statements
# over the tunnel -- seconds, not milliseconds. A single probe straight after
# `up -d` reported a healthy deploy as three failures every time. Up to
# GAOS_HEALTH_WAIT seconds (default 90); a dashboard still down after that is
# a real failure, and says so below.
HEALTH=""
waited=0
while :; do
  HEALTH="$(probe "curl -sS -m 5 -H 'Host: $HOST' http://$TUNNEL:$PORT/api/healthz")"
  case "$HEALTH" in *'"ok":true'*) break ;; esac
  [ "$waited" -ge "${GAOS_HEALTH_WAIT:-90}" ] && break
  sleep 3
  waited=$((waited + 3))
done
echo "    $HEALTH  (after ${waited}s)"
took "start to healthz"
case "$HEALTH" in
  *'"ok":true'*) vok "healthz ok:true" ;;
  *) vbad "healthz did not report ok:true" ;;
esac

echo
echo "== routes =="
for pair in "/:200" "/app:301" "/docs:301" "/app/:200"; do
  path="${pair%:*}"; want="${pair#*:}"
  got="$(probe "curl -sS -o /dev/null -w '%{http_code}' -H 'Host: $HOST' http://$TUNNEL:$PORT$path")"
  if [ "$got" = "$want" ]; then vok "$path -> $got"; else vbad "$path -> $got, want $want"; fi
done

echo
echo "== base href survived the strip =="
BASE="$(probe "curl -sS -H 'Host: $HOST' http://$TUNNEL:$PORT/app/" | grep -o '<base href="[^"]*">')"
if [ "$BASE" = '<base href="/app/">' ]; then vok "$BASE"; else vbad "base href: '$BASE', want '<base href=\"/app/\">'"; fi

# D-094: a page route three levels below the mount. Signed out it is refused
# (401, BR-55) with the sign-in page as its body, and that page must carry the
# same base: a deep URL whose base resolved against its own path would 404
# every asset, and nothing would log it.
echo
echo "== a deep page keeps the base and is refused signed out =="
DEEP="$(probe "curl -sS -w '\n%{http_code}' -H 'Host: $HOST' http://$TUNNEL:$PORT/app/p/x/board")"
DEEP_CODE="${DEEP##*$'\n'}"
DEEP_BASE="$(printf '%s' "$DEEP" | grep -o '<base href="[^"]*">')"
if [ "$DEEP_CODE" = "401" ] && [ "$DEEP_BASE" = '<base href="/app/">' ]; then
  vok "/app/p/x/board -> 401 with $DEEP_BASE"
else
  vbad "/app/p/x/board -> $DEEP_CODE with '$DEEP_BASE', want 401 with '<base href=\"/app/\">'"
fi

if [ "$FULL_VERIFY" -eq 1 ]; then
  echo
  echo "== X-Forwarded-For trust list =="
  # From the front server, the only peer Traefik believes: over ssh where this script can reach
  # it, else through the public name. The mark finds this request among others.
  MARK="xff-$$-$(date +%s)"
  if [ "$PROBE_VIA" = clino ]; then
    probe "curl -sS -H 'Host: $HOST' -H 'X-Forwarded-For: 203.0.113.9' 'http://$TUNNEL:$PORT/api/healthz?probe=$MARK' > /dev/null"
  else
    curl -sS --max-time 15 -H 'X-Forwarded-For: 203.0.113.9' "https://$HOST/api/healthz?probe=$MARK" > /dev/null
  fi
  sleep 1
  # Without --no-log-prefix every line starts with the container's name, never with the address.
  LOGLINE="$(dc logs --no-log-prefix --tail 200 traefik 2>&1 | grep -F "probe=$MARK" | tail -1)"
  case "$LOGLINE" in
    "203.0.113.9"*) vok "ClientHost is 203.0.113.9: $LOGLINE" ;;
    *) vbad "ClientHost not 203.0.113.9: $LOGLINE" ;;
  esac

  echo
  echo "== public HTTPS =="
  PUB="$(curl -sS --max-time 15 "https://$HOST/api/healthz" 2>&1)"
  echo "    $PUB"
  case "$PUB" in
    *'"ok":true'*) vok "public healthz ok:true" ;;
    *) vbad "public healthz did not report ok:true" ;;
  esac
fi

echo
if [ "$vfails" -eq 0 ]; then
  printf '\033[32mverification passed\033[0m\n'
  exit 0
else
  printf '\033[31m%d verification check(s) failed\033[0m\n' "$vfails"
  exit 1
fi
