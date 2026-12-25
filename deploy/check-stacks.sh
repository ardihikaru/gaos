#!/usr/bin/env bash
# Assert the things a running stack will never tell you.
#
# A dev stack pointed at the production database starts cleanly, passes every
# smoke test and is completely invisible at runtime. So is a Traefik that
# publishes on 0.0.0.0 instead of the tunnel address. Both are one missing
# prefix away, and neither shows up in `docker compose ps`.
#
# This script is the mechanical version of reading both files side by side. Run
# it before every deploy and in CI.
#
#   ./deploy/check-stacks.sh
set -u

cd "$(dirname "$0")/.." || exit 1

DEV=deploy/stacks/compose.dev.yaml
PROD=deploy/stacks/compose.prod.yaml
fails=0

ok()   { printf '  \033[32mok\033[0m   %s\n' "$1"; }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; fails=$((fails + 1)); }

has()     { grep -qF "$2" "$1" && ok "$3" || bad "$3"; }
hasnt()   { grep -qF "$2" "$1" && bad "$3" || ok "$3"; }
# Regex variants. Needed because grep -F takes a bracket expression literally,
# which makes an absence check pass for the wrong reason -- the quietest kind of
# broken test there is.
hasre()   { grep -qE "$2" "$1" && ok "$3" || bad "$3"; }
hasntre() { grep -qE "$2" "$1" && bad "$3" || ok "$3"; }
# Block helpers (D-107). svcblock prints the lines of $PROD after "  <name>:" up to,
# not including, the next line indented by at most two spaces (the next service or
# top-level block). The others test that block and return a status; the caller
# combines them in one if and prints one ok or one FAIL.
svcblock() {
  awk -v n="  $1:" 'f && (/^[a-z]/ || /^ [a-z]/ || /^  [a-z]/) {exit} f {print} $0 == n {f = 1}' "$PROD"
}
inblock()      { svcblock "$1" | grep -qF -e "$2"; }
inblockre()    { svcblock "$1" | grep -qE -e "$2"; }
notinblock()   { ! inblock "$1" "$2"; }
notinblockre() { ! inblockre "$1" "$2"; }

echo "== the two tiers never name each other's database =="
# This is the expensive one. Everything else on this list is loud when it breaks.
# Since 2026-11-02 both tiers use ONE ArcadeDB server on clinodb, reached over
# WireGuard (deploy/clinodb/), so the boundary is the database and its user:
# gaos_dev / gaos_dev and gaos / gaos_prod, each user refused on the other's.
has   $DEV  'GAOS_ARCADE_DB: "gaos_dev"'      "dev uses the gaos_dev database"
hasnt $DEV  'GAOS_ARCADE_DB: "gaos"'           "dev does not use the PROD database"
has   $PROD 'GAOS_ARCADE_DB: "${GAOS_ARCADE_DB:-gaos}"' "prod uses the gaos database (overridable per instance)"
hasnt $PROD 'GAOS_ARCADE_DB: "gaos_dev"'       "prod does not use the DEV database"
has   $DEV  '"http://10.10.0.5:2480"'          "dev reaches the database over WireGuard"
has   $PROD '"${GAOS_ARCADE_URL:-http://10.10.0.5:2480}"' "prod reaches the database over WireGuard"

echo
echo "== nothing is published beyond the tunnel =="
# Without the 10.10.0.2 prefix this binds every interface the host has -- the
# LAN and the site-to-site link included -- and nothing says so.
has   $DEV  '"10.10.0.2:19301:80"'           "dev publishes on the tunnel address only"
has   $PROD '"${GAOS_TUNNEL_IP:-10.10.0.2}:18301:80"' "prod publishes on the tunnel address only"
for f in $DEV $PROD; do
  n=$(grep -c '^\s*- "' "$f")
  [ "$n" = 1 ] && ok "$(basename "$f"): exactly one ports: mapping" \
                || bad "$(basename "$f"): $n ports: mappings, want 1"
done

echo
echo "== no service joins a neighbour's network =="
# Least privilege as topology: since the database moved to clinodb nothing here
# needs to resolve a neighbour's MySQL, Qdrant or RabbitMQ by name, so no service
# joins a shared infra network at all -- and one appearing is a regression.
for f in $DEV $PROD; do
  n=$(grep -cE 'master-compose-ai|networks: \[[^]]*infra' "$f")
  [ "$n" = 0 ] && ok "$(basename "$f"): no service on a shared infra network" \
                || bad "$(basename "$f"): $n line(s) join a shared infra network, want none"
done

echo
echo "== project names and subnets are distinct =="
has   $DEV  "name: gaos-dev"                 "dev compose project is gaos-dev"
has   $PROD "name: gaos-prod"                "prod compose project is gaos-prod"
has   $DEV  "172.30.13.0/24"                 "dev subnet is pinned to 172.30.13.0/24"
has   $PROD "172.30.12.0/24"                 "prod subnet is pinned to 172.30.12.0/24"
# 172.30.10/11 belong to the neighbouring product on this host.
hasntre $DEV  "172\\.30\\.1[01]\\.0/24"          "dev does not reuse a neighbour's subnet"
hasntre $PROD "172\\.30\\.1[01]\\.0/24"          "prod does not reuse a neighbour's subnet"

echo
echo "== what must NOT differ between the tiers =="
# The Secure cookie flag is env-driven, never scheme-derived: both tiers sit
# behind real TLS at the edge and see plain HTTP inside the tunnel. Flipping it
# off in dev "because it is dev" breaks the back office there and nowhere else.
has   $DEV  'GAOS_COOKIE_SECURE: "1"'        "dev keeps Secure cookies on"
has   $PROD 'GAOS_COOKIE_SECURE: "1"'        "prod keeps Secure cookies on"
# Both tiers run the graph store. A tier that silently fell back to the
# in-memory fixtures would serve a floor, answer /healthz with ok:true and lose
# every write on restart -- which is precisely the failure BR-01 is about, and
# it is invisible from outside without this check.
has   $DEV  'GAOS_STORE: "arcadedb"'         "dev runs the arcadedb store"
has   $PROD 'GAOS_STORE: "arcadedb"'         "prod runs the arcadedb store"

echo
echo "== the proxy never holds the Docker socket =="
hasnt $DEV  "/var/run/docker.sock"           "dev traefik has no Docker socket"
hasnt $PROD "/var/run/docker.sock"           "prod traefik has no Docker socket"
hasnt deploy/stacks/traefik.yml "docker:"    "the tunnelled proxy uses the file provider"
# D-106 (TC-883): forwarded headers (X-Real-IP, X-Forwarded-For) are trusted from the edge alone,
# so no tunnel peer and no process on a GAOS VM can pick the Basic routes' lock source.
if [ "$(grep -cE '^[[:space:]]*- "[0-9./]+"' deploy/stacks/traefik.yml)" = 1 ] && grep -qF -e '- "10.10.0.1/32"' deploy/stacks/traefik.yml; then
  ok "traefik trusts forwarded headers from the edge (10.10.0.1/32) only"
else
  bad "traefik trusts forwarded headers from the edge (10.10.0.1/32) only"
fi
# D-176 (TC-1527): prod's Traefik takes its one trusted address from the instance.
if [ "$(grep -c "forwardedHeaders.trustedIPs" $PROD)" = 1 ] \
   && grep -qE '^[[:space:]]+- --entryPoints\.web\.forwardedHeaders\.trustedIPs=\$\{GAOS_EDGE_IP:-10\.10\.0\.1\}/32$' $PROD \
   && ! grep -qE 'forwardedHeaders\.insecure|proxyProtocol|\./traefik\.yml:' $PROD; then
  ok "prod's traefik trusts the instance's front server only (GAOS_EDGE_IP, default 10.10.0.1)"
else
  bad "prod's traefik trusts the instance's front server only (GAOS_EDGE_IP, default 10.10.0.1)"
fi
has   $PROD 'GAOS_EDGE_IP: "${GAOS_EDGE_IP:-10.10.0.1}"' "prod's dashboard gets the same front server"
EDGE_GUARD=$(awk '/^# EDGE GUARD/{f=1} f{print} /^# END EDGE GUARD/{exit}' deploy/rebuild-restart.sh)
edge_guard() { # edge_guard <tunnel> <edge> [service]: ok or refused
  if env -i TUNNEL="$1" GAOS_EDGE_IP="$2" SERVICE="${3:-}" ENVIRON=prod ACTION=deploy bash -c "ok() { :; }; bad() { :; }; $EDGE_GUARD" >/dev/null 2>&1; then echo ok; else echo refused; fi
}
got="$(edge_guard 10.10.0.2 '') $(edge_guard 10.9.9.9 10.11.0.1) $(edge_guard 10.9.9.9 '') $(edge_guard 10.10.0.2 0.0.0.0/0) $(edge_guard 10.10.0.2 '10.10.0.1/32,10.0.0.0/8') $(edge_guard 10.10.0.2 10.10.0.999) $(edge_guard 10.9.9.9 '' dashboard) $(edge_guard 10.9.9.9 '' docs)"
if [ -n "$EDGE_GUARD" ] && [ "$got" = "ok ok refused refused refused refused refused ok" ]; then
  ok "a deploy refuses a missing front server and anything but one address"
else
  bad "the front-server guard answered '$got', want 'ok ok refused refused refused refused refused ok'"
fi
hasnt deploy/stacks/traefik.yml '"10.10.0.0/24"' "traefik does not trust the whole tunnel"
hasnt deploy/stacks/traefik.yml '"10.10.0.2/32"' "traefik does not trust the first GAOS VM"
hasnt deploy/stacks/traefik.yml '"10.10.0.9/32"' "traefik does not trust the second GAOS VM"

echo
echo "== the traffic store =="
# D-107 (TC-902): prod's Redis holds the Traffic page's capped streams. It persists
# nothing, publishes nothing, sits on its own internal network with the dashboard
# alone at a pinned address, turns the default user off, and admits the gaos user
# to the traffic keys and three data commands. Prod only: dev is retired.
TRS=deploy/stacks/traffic-redis.sh
if grep -qE '^[[:space:]]+image: redis:[0-9]+\.[0-9]+\.[0-9]+-alpine@sha256:[0-9a-f]{64}$' $PROD; then
  ok "prod pins the Redis image by version and digest"
else
  bad "prod pins the Redis image by version and digest"
fi
if grep -qF -e '--save "" --appendonly no' $TRS \
   && inblock redis 'volumes: ["${GAOS_TRAFFIC_SCRIPT:-./traffic-redis.sh}:/usr/local/bin/traffic-redis.sh:ro", "${GAOS_TRAFFIC_AUTH:-./prod.traffic-redis-auth}:/run/secrets/traffic-redis-auth:ro"]' \
   && inblock redis 'tmpfs: ["/data:uid=${GAOS_UID:-1001},gid=${GAOS_GID:-1001},mode=0700"]'; then
  ok "prod's Redis persists nothing"
else
  bad "prod's Redis persists nothing"
fi
if grep -qF -e '--maxmemory 64mb' $TRS && grep -qF -e '--maxmemory-policy noeviction' $TRS; then
  ok "prod's Redis has a memory limit and refuses writes rather than evicting a stream"
else
  bad "prod's Redis has a memory limit and refuses writes rather than evicting a stream"
fi
if grep -qF 'user default off' $TRS \
   && grep -qF "user gaos on #%s ~gaos:traffic:* resetchannels -@all +ping +xadd +xtrim +xrevrange\n'" $TRS \
   && grep -qF -e '--aclfile /data/users.acl' $TRS \
   && inblock redis 'entrypoint: ["/bin/sh", "/usr/local/bin/traffic-redis.sh"]' \
   && ! grep -qE '(requirepass|REDIS_PASSWORD|nopass)' $PROD; then
  ok "prod's Redis turns the default user off and admits the gaos user to the traffic keys and three commands"
else
  bad "prod's Redis turns the default user off and admits the gaos user to the traffic keys and three commands"
fi
if notinblockre redis '^[[:space:]]*(ports|expose):'; then
  ok "prod's Redis publishes no port"
else
  bad "prod's Redis publishes no port"
fi
on_traffic=0
for svc in $(awk '/^services:/ {f = 1; next} f && /^[a-z]/ {f = 0} f && /^  [a-z][a-z0-9_-]*:$/ {sub(/:$/, ""); sub(/^  /, ""); print}' $PROD); do
  svcblock "$svc" | grep -qF traffic && on_traffic=$((on_traffic + 1))
done
if inblock redis 'traffic: {ipv4_address: 172.30.40.2}' \
   && notinblockre redis '^[[:space:]]+internal' \
   && notinblock redis 'network_mode' \
   && inblock traffic 'name: gaos-prod-traffic' \
   && inblock traffic 'internal: true' \
   && inblock traffic 'subnet: 172.30.40.0/29' \
   && inblock traffic 'ip_range: 172.30.40.4/30' \
   && [ "$on_traffic" = 2 ]; then
  ok "prod's Redis is on the internal traffic network only, at its pinned address outside the dynamic range"
else
  bad "prod's Redis is on the internal traffic network only, at its pinned address outside the dynamic range"
fi
if inblock redis '/usr/local/bin/traffic-redis.sh", "health"]'; then
  ok "prod's Redis has an authenticated healthcheck"
else
  bad "prod's Redis has an authenticated healthcheck"
fi
if inblock dashboard 'networks: [internal, traffic]' \
   && grep -qF 'GAOS_REDIS_ADDR: "172.30.40.2:6379"' $PROD \
   && grep -qF 'GAOS_REDIS_AUTH_FILE: "/run/secrets/traffic-redis-auth"' $PROD \
   && inblock dashboard './prod.traffic-redis-auth:/run/secrets/traffic-redis-auth:ro'; then
  ok "prod's dashboard joins the traffic network and reaches Redis by address, with the shared password file"
else
  bad "prod's dashboard joins the traffic network and reaches Redis by address, with the shared password file"
fi
edge_go="$(grep -oE '^const edgeHopDefault = "[0-9.]+"' dashboard/traffic.go | grep -oE '[0-9.]+')"
edge_traefik="$(sed -nE 's/.*trustedIPs=\$\{GAOS_EDGE_IP:-([0-9.]+)\}(\/32)$/\1\2/p' $PROD)"
if [ -n "$edge_go" ] && [ "$edge_go/32" = "$edge_traefik" ]; then
  ok "the dashboard's edge hop is the one address Traefik trusts"
else
  bad "the dashboard's edge hop is the one address Traefik trusts"
fi
if ! grep -qE '^[[:space:]]*depends_on:' $PROD; then
  ok "nothing in prod has a start-order dependency"
else
  bad "nothing in prod has a start-order dependency"
fi

echo
echo "== no secret is committed =="
for f in deploy/stacks/*.env; do
  [ -e "$f" ] || continue
  case "$f" in *.example) continue;; esac
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
done
for f in deploy/stacks/*.aim-*; do
  # The gateway's two secrets (the ai-stack login, ai-manager's admin key) are
  # host-side files mounted read-only; committing one would publish both.
  [ -e "$f" ] || continue
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
done
for f in deploy/stacks/*.api-*; do
  # The machine API's bearer tokens (D-072): host-side files mounted read-only.
  # prod.api-clients is the clients DIRECTORY (D-099): mode 700, its files 600. In a tag
  # worktree it is a symlink to the checkout's directory, so every test follows the link.
  [ -e "$f" ] || continue
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
  if [ "$(basename "$f")" = prod.api-clients ]; then
    if [ ! -d "$f" ]; then
      bad "$f is not a directory (the API clients file and tokens live in it)"
    elif [ "$(stat -L -c %a "$f")" != 700 ]; then
      bad "$f is mode $(stat -L -c %a "$f"), want 700"
    else
      open_files=$(find -L "$f/" -type f ! -perm 600 2>/dev/null | wc -l | tr -d ' ')
      if [ "$open_files" != 0 ]; then
        bad "$f holds $open_files file(s) that are not mode 600"
      else
        ok "prod.api-clients is a mode-700 directory of mode-600 files"
      fi
    fi
    continue
  fi
  if [ ! -f "$f" ]; then
    bad "$f is not a regular file (a missing bind-mount source is created by Docker as a root-owned directory)"
  fi
done
for f in deploy/stacks/*.bo-*; do
  # The back office's accounts file and session key (D-079): host-side files.
  [ -e "$f" ] || continue
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
  if [ ! -f "$f" ]; then
    bad "$f is not a regular file (a missing bind-mount source is created by Docker as a root-owned directory)"
  fi
done
for f in deploy/stacks/*.bt-*; do
  # The Brain Town receiver's token (D-086): a host-side file, never tracked.
  # prod.bt-state is the reader's writable cursor DIRECTORY (v0.60.1): mode 700.
  [ -e "$f" ] || continue
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
  if [ "$(basename "$f")" = prod.bt-state ]; then
    if [ ! -d "$f" ]; then
      bad "$f is not a directory (the reader's cursor lives in it)"
    elif [ "$(stat -L -c %a "$f")" != 700 ]; then
      bad "$f is mode $(stat -L -c %a "$f"), want 700"
    else
      ok "prod.bt-state is a mode-700 directory"
    fi
    continue
  fi
  if [ ! -f "$f" ]; then
    bad "$f is not a regular file (a missing bind-mount source is created by Docker as a root-owned directory)"
  fi
done
has $PROD 'prod.api-clients:/run/secrets/api-clients:ro' "prod mounts the API clients directory read-only"
has $PROD 'GAOS_API_CLIENTS_FILE: "/run/secrets/api-clients/clients"' "prod reads the API clients file from the clients directory"
has $PROD 'GAOS_API_AUTORUN_PRODUCTS: "${GAOS_API_AUTORUN_PRODUCTS:-}"' "prod passes the unattended-start list from the deploy shell, empty (off) by default"
# ---------------------------------------------------------------- TC-1282
has $PROD 'GAOS_PARALLEL_TURNS: "${GAOS_PARALLEL_TURNS:-}"' "prod passes the parallel-turn limits from the deploy shell, empty (one turn per product) by default"
# ---------------------------------------------------------------- TC-1314
has $PROD 'GAOS_LIGHT_WORKERS: "${GAOS_LIGHT_WORKERS:-}"' "prod passes the light workers from the deploy shell, empty (none) by default"
has $PROD 'GAOS_PR_TEMPLATE_PRODUCTS: "${GAOS_PR_TEMPLATE_PRODUCTS:-}"' "prod passes the PR-template product list from the deploy shell, empty (off) by default"
has $PROD 'prod.bt-token:/run/secrets/bt-token:ro' "prod mounts the Brain Town token file read-only"
has $PROD 'BRAIN_TOWN_ENABLED: "${BRAIN_TOWN_ENABLED:-}"' "prod passes the Brain Town switch from the deploy shell, empty (off) by default"
hasnt $PROD 'BRAIN_TOWN_TOKEN:' "prod passes the Brain Town token only as a file, never as an environment variable"
has $PROD 'prod.bt-consumer-token:/run/secrets/bt-consumer-token:ro' "prod mounts the Brain Town consumer token file read-only"
has $PROD 'prod.bt-state:/var/lib/gaos-bt' "prod mounts the Brain Town reader's cursor directory writable"
hasnt $PROD 'prod.bt-consumer-cursor' "prod no longer mounts the read-only cursor file (#56)"
has $PROD 'BRAIN_TOWN_CONSUMER_ENABLED: "${BRAIN_TOWN_CONSUMER_ENABLED:-}"' "prod passes the Brain Town reader switch from the deploy shell, empty (off) by default"
hasnt $PROD 'BRAIN_TOWN_CONSUMER_TOKEN:' "prod passes the Brain Town reader token only as a file, never as an environment variable"
for f in deploy/stacks/*.pr-*; do
  # The pull-request flow's credentials (D-088): host-side files, never tracked.
  [ -e "$f" ] || continue
  if git ls-files --error-unmatch "$f" >/dev/null 2>&1; then
    bad "$f is tracked by git"
  else
    ok "$(basename "$f") is untracked"
  fi
  if [ "$(basename "$f")" = prod.pr-trackers ]; then
    # D-118 (TC-1020, TC-1021): the task-tracker profiles, a mode-700 folder of mode-600 files.
    if [ ! -d "$f" ]; then
      bad "$f is not a directory (the task-tracker profiles live in it)"
    elif [ "$(stat -L -c %a "$f")" != 700 ]; then
      bad "$f is mode $(stat -L -c %a "$f"), want 700"
    else
      open_files=$(find -L "$f/" -type f ! -perm 600 2>/dev/null | wc -l | tr -d ' ')
      if [ "$open_files" != 0 ]; then
        bad "$f holds $open_files file(s) that are not mode 600"
      else
        ok "prod.pr-trackers is a mode-700 directory of mode-600 files"
      fi
    fi
    continue
  fi
  if [ ! -f "$f" ]; then
    bad "$f is not a regular file (a missing bind-mount source is created by Docker as a root-owned directory)"
  fi
done
for f in deploy/stacks/*.traffic-*; do
  # The traffic store's password (D-107, TC-902): generated by rebuild-restart.sh,
  # host-side, never tracked, mode 600.
  [ -e "$f" ] || continue
  if ! git ls-files --error-unmatch "$f" >/dev/null 2>&1 && [ -f "$f" ] \
     && [ "$(stat -L -c %a "$f")" = 600 ]; then
    ok "the traffic store's password file is untracked, a regular file, mode 600"
  else
    bad "the traffic store's password file is untracked, a regular file, mode 600"
  fi
done
has $PROD 'prod.pr-github-token:/run/secrets/pr-github-token:ro' "prod mounts the GitHub token file read-only"
has $PROD 'prod.pr-github-issue-token:/run/secrets/pr-github-issue-token:ro' "prod mounts the dedicated issue token file read-only"
hasnt $PROD 'GAOS_GITHUB_TOKEN:' "prod passes the GitHub token only as a file, never as an environment variable"
has $PROD 'prod.pr-gitlab-token:/run/secrets/pr-gitlab-token:ro' "prod mounts the GitLab token file read-only"
has $PROD 'prod.pr-gitlab-write-token:/run/secrets/pr-gitlab-write-token:ro' "prod mounts the GitLab write token file read-only"
hasnt $PROD 'GAOS_GITLAB_WRITE_TOKEN:' "prod passes the GitLab write token only as a file, never as an environment variable"
hasnt $PROD 'GAOS_GITLAB_TOKEN:' "prod passes the GitLab token only as a file, never as an environment variable"
has $PROD 'prod.pr-staging-auth:/run/secrets/pr-staging-auth:ro' "prod mounts the staging callback's credential file read-only"
hasnt $PROD 'GAOS_STAGING_BASIC_AUTH:' "prod passes the staging credential only as a file, never as an environment variable"
# D-106 (TC-883): Jenkins' unit-results credential is its own file, never an environment value,
# and the build-link origin comes from the deploy shell.
has $PROD 'prod.pr-unit-results-auth:/run/secrets/pr-unit-results-auth:ro' "prod mounts the unit-results credential file read-only"
hasnt $PROD 'GAOS_UNIT_RESULTS_BASIC_AUTH:' "prod passes the unit-results credential only as a file, never as an environment variable"
has $PROD 'GAOS_JENKINS_ORIGIN: "${GAOS_JENKINS_ORIGIN:-}"' "prod passes the Jenkins origin from the deploy shell, empty (no build links) by default"
has $PROD 'prod.pr-wa-auth:/run/secrets/pr-wa-auth:ro' "prod mounts the WhatsApp login file read-only"
has $PROD 'prod.pr-wa-group:/run/secrets/pr-wa-group:ro' "prod mounts the WhatsApp pinned-group file read-only"
hasnt $PROD 'GAOS_WA_BASIC_AUTH:' "prod passes the WhatsApp login only as a file, never as an environment variable"
has $PROD 'prod.pr-github-write-token:/run/secrets/pr-github-write-token:ro' "prod mounts the auto-fix write token file read-only"
has $PROD 'prod.pr-autofix-admins:/run/secrets/pr-autofix-admins:ro' "prod mounts the auto-fix admin list read-only"
hasnt $PROD 'GAOS_GITHUB_WRITE_TOKEN:' "prod passes the auto-fix write token only as a file, never as an environment variable"
has $PROD 'prod.policy-sync-gitea-token:/run/secrets/policy-sync-gitea-token:ro' "prod mounts the policy-sync Gitea token file read-only"
has $PROD 'GAOS_POLICY_SYNC_GITEA_TOKEN_FILE: "/run/secrets/policy-sync-gitea-token"' "prod points the policy-sync worker at the mounted Gitea token file"
hasnt $PROD 'GAOS_POLICY_SYNC_GITEA_TOKEN:' "prod passes the policy-sync Gitea token only as a file, never as an environment variable"
has $PROD 'GAOS_POLICY_REPOS: "${GAOS_POLICY_REPOS:-}"' "prod passes the policy repositories from the deploy shell, empty by default"
has $PROD 'GAOS_POLICY_SYNC_GITEA_URL: "${GAOS_POLICY_SYNC_GITEA_URL:-}"' "prod passes the policy-sync Gitea URL from the deploy shell, empty (worker off) by default"
has $PROD 'prod.policy-sync-deploy-token:/run/secrets/policy-sync-deploy-token:ro' "prod mounts the policy-sync deploy hook token file read-only"
has $PROD 'GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE: "/run/secrets/policy-sync-deploy-token"' "prod points the policy-sync deploy step at the mounted token file"
hasnt $PROD 'GAOS_POLICY_SYNC_DEPLOY_TOKEN:' "prod passes the policy-sync deploy token only as a file, never as an environment variable"
has $PROD 'GAOS_POLICY_SYNC_DEPLOY_URL: "${GAOS_POLICY_SYNC_DEPLOY_URL:-}"' "prod passes the policy-sync deploy URL from the deploy shell, empty (step off) by default"
has $PROD 'GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE: "${GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE:-}"' "prod passes the policy-sync deploy private-host switch from the deploy shell, empty (refused) by default"
has $PROD 'prod.pr-trackers:/run/secrets/trackers:ro' "prod mounts the task-tracker profiles read-only"
has $PROD 'GAOS_TRACKERS_DIR: "/run/secrets/trackers"' "prod passes GAOS_TRACKERS_DIR"
has $PROD 'GAOS_AUTOFIX_ALLOW_CLASSIC: "${GAOS_AUTOFIX_ALLOW_CLASSIC:-}"' "prod passes the classic-token switch from the deploy shell, empty (refused) by default"
hasnt $PROD 'GAOS_AUTOFIX_ALLOW_CLASSIC: "1"' "prod never hard-codes the classic-token switch"
has $PROD 'GAOS_WA_URL: "${GAOS_WA_URL:-}"' "prod passes the WhatsApp gateway URL from the deploy shell, empty (off) by default, with no default host"
has $PROD 'GAOS_WA_ALLOW_HTTP: "${GAOS_WA_ALLOW_HTTP:-}"' "prod passes the WhatsApp http switch from the deploy shell, empty (https only) by default"
has $PROD 'GAOS_WA_PRODUCTS: "${GAOS_WA_PRODUCTS:-}"' "prod passes the products the WhatsApp notifier serves from the deploy shell, empty (none) by default"
has $PROD 'GAOS_QA_APPROVAL_WAIT_HOURS: "${GAOS_QA_APPROVAL_WAIT_HOURS:-}"' "prod passes the QA approval wait from the deploy shell"
hasnt $PROD 'GAOS_WA_ALLOW_HTTP: "1"' "prod never hard-codes the WhatsApp http switch"
hasnt $PROD 'GAOS_WA_ALLOW_HTTP: "any"' "prod never hard-codes the WhatsApp public-http switch"
has $PROD 'GAOS_WA_ALERT_FINDINGS_OVER_HTTP: "${GAOS_WA_ALERT_FINDINGS_OVER_HTTP:-}"' "prod passes the review-alert findings-over-http switch from the deploy shell, empty (line only) by default"
hasnt $PROD 'GAOS_WA_ALERT_FINDINGS_OVER_HTTP: "1"' "prod never hard-codes the review-alert findings-over-http switch"
has $PROD 'GAOS_WA_CONFIRM_LINK_OVER_HTTP: "${GAOS_WA_CONFIRM_LINK_OVER_HTTP:-}"' "prod passes the merge confirmation link's over-http switch from the deploy shell, empty (line only) by default"
hasnt $PROD 'GAOS_WA_CONFIRM_LINK_OVER_HTTP: "1"' "prod never hard-codes the merge confirmation link's over-http switch"
has $PROD 'GAOS_BO_LABEL' "prod passes the deployment label that binds a session to it"
# D-083: the QA tool's origin is recorded on every answer it sends; prod's
# GAOS_QA_URL is a tunnel IP, so the name has to come from the deploy shell.
has $PROD 'GAOS_QA_ORIGIN: "${GAOS_QA_ORIGIN:-}"' "prod passes the QA tool's origin from the deploy shell"
# D-080: the runner is the permission to spend. It comes from the deploy shell,
# empty (off) by default, and from nowhere else -- a second GAOS_RUNNER line in
# any spelling would be a hard-coded value.
has $PROD 'GAOS_RUNNER: "${GAOS_RUNNER:-}"' "prod passes the runner switch from the deploy shell, empty (off) by default"
[ "$(grep -c 'GAOS_RUNNER:' $PROD)" = 1 ] \
  && ok "prod sets GAOS_RUNNER in exactly one place, the pass-through" \
  || bad "prod sets GAOS_RUNNER in more than one place; the runner must come only from the deploy shell"
hasnt $DEV  'PASSWORD: "'                    "dev bakes no password into compose"
hasnt $PROD 'PASSWORD: "'                    "prod bakes no password into compose"

echo
echo "== every vendored asset ships its licence =="
# Apache-2.0 redistribution means keeping the licence text of what you bundle.
# Dockerfile.pustaka copies docs/ wholesale, so a font added without its OFL text
# ships in every image built afterwards and nothing anywhere says so. This is the
# only place that would notice.
ASSETS=pustaka/docs/assets
# One check per family, not per weight: the licence covers the family, and ten
# woff2 files would otherwise print the same three lines three times over.
SEEN_FAMILIES=""
for f in "$ASSETS"/fonts/*.woff2; do
  [ -e "$f" ] || continue
  fam="$(basename "$f")"; fam="${fam%%-latin-*}"
  case " $SEEN_FAMILIES " in *" $fam "*) continue;; esac
  SEEN_FAMILIES="$SEEN_FAMILIES $fam"
  [ -s "$ASSETS/fonts/LICENSE-$fam.txt" ] && ok "$fam has its licence text" \
                                          || bad "$fam has no LICENSE-$fam.txt"
done
[ -s "$ASSETS/vendor/LICENSE-echarts.txt" ] && ok "echarts has its licence text" \
                                            || bad "echarts has no LICENSE-echarts.txt"
# Apache 2.0 section 4(d): the NOTICE travels with the work, not just the licence.
[ -s "$ASSETS/vendor/NOTICE-echarts.txt" ] && ok "echarts has its NOTICE" \
                                           || bad "echarts has no NOTICE-echarts.txt"
# ECharts embeds d3 and its own LICENSE points at a text it does not contain.
[ -s "$ASSETS/vendor/LICENSE-d3.txt" ] && ok "the d3 subcomponent has its licence text" \
                                       || bad "echarts cites LICENSE-d3 and none is vendored"
# The sisflow board (T-165, D-063) is vendored into the dashboard image, not
# the docs, and ships under the owner's Apache-2.0 grant: the licence and the
# NOTICE recording the grant travel with it, or the board does not ship.
SISFLOW=dashboard/static/vendor/sisflow
if [ -e "$SISFLOW/board/index.js" ]; then
  [ -s "$SISFLOW/LICENSE-sisflow.txt" ] && ok "sisflow has its licence text" \
                                        || bad "sisflow is vendored without LICENSE-sisflow.txt"
  [ -s "$SISFLOW/NOTICE-sisflow.txt" ] && ok "sisflow has its NOTICE" \
                                       || bad "sisflow is vendored without NOTICE-sisflow.txt"
fi

echo
echo "== the trailing-slash redirects exist =="
# Without these the <base href> resolves one level up and every asset 404s,
# while the document itself still answers 200. Silent, browser-side, invisible
# to any status-code check.
has deploy/traefik/dynamic.yml "/app$"       "the /app trailing-slash redirect is present"
has deploy/traefik/dynamic.yml "/docs$"      "the /docs trailing-slash redirect is present"
has deploy/traefik/dynamic.yml "priority: 1" "the landing catch-all has the lowest priority"

echo
echo "== the proxy keeps link tokens out of its access log =="
# /app/ro/<token> is opened without a login; a log line with its path holds the token (D-182).
if awk '/^    app-ro:/{f=1;next} f&&/^    [a-z]/{f=0} f' deploy/traefik/dynamic.yml | grep -q 'PathPrefix(`/app/ro/`)' \
   && awk '/^    app-ro:/{f=1;next} f&&/^    [a-z]/{f=0} f' deploy/traefik/dynamic.yml | grep -q 'accessLogs: false'; then
  ok "the /app/ro/ router writes no access-log line"
else
  bad "the /app/ro/ router writes no access-log line"
fi
# The same router limits one client, whether or not the instance's front server does (D-182).
if awk '/^    app-ro:/{f=1;next} f&&/^    [a-z]/{f=0} f' deploy/traefik/dynamic.yml | grep -q 'middlewares: \[app-ro-limit, app-strip\]' \
   && awk '/^    app-ro-limit:/{f=1;next} f&&/^    [a-z]/{f=0} f' deploy/traefik/dynamic.yml | tr -s ' \n' ' ' | grep -q 'rateLimit: average: 5 period: 1s burst: 30 sourceCriterion: ipStrategy: depth: 1'; then
  ok "the /app/ro/ router limits one client to 5 a second, burst 30"
else
  bad "the /app/ro/ router limits one client to 5 a second, burst 30"
fi

echo
echo "== the landing page's two languages cover the same keys =="
# English is the text in landing-page/index.html; Indonesian is one line per
# key in landing-page/js/i18n.js. A key the page uses and the dictionary lacks
# shows English in the middle of an Indonesian page; a key the dictionary keeps
# and the page dropped is a translation nobody reads. Neither is visible unless
# you read the page in both languages, top to bottom, every release.
LP=landing-page/index.html
LD=landing-page/js/i18n.js
lp_keys=$(grep -oE 'data-i18n(-attr)?="[^"]+"' "$LP" | sed -E 's/.*="([a-z-]+:)?([^"]+)"/\2/' | sort -u)
ld_all=$(grep -oE "^[[:space:]]*'[a-z0-9.-]+':" "$LD" | tr -d " ':" | sort)
ld_keys=$(printf '%s\n' "$ld_all" | sort -u)
listed() { [ -z "$2" ] && ok "$1" || { bad "$1"; printf '%s\n' "$2" | sed 's/^/         /'; }; }
listed "every translatable string on the landing page has an Indonesian entry" \
       "$(comm -23 <(printf '%s\n' "$lp_keys") <(printf '%s\n' "$ld_keys"))"
listed "the landing page's Indonesian dictionary has no unused entry" \
       "$(comm -13 <(printf '%s\n' "$lp_keys") <(printf '%s\n' "$ld_keys"))"
listed "the landing page's Indonesian dictionary declares no key twice" \
       "$(printf '%s\n' "$ld_all" | uniq -d)"
# The guard against all three passing because the extraction matched nothing.
n=$(printf '%s\n' "$lp_keys" | grep -c .)
[ "$n" -ge 100 ] && ok "the landing page declares at least 100 translatable keys" \
                 || bad "the landing page declares $n translatable keys, want at least 100"

echo
echo "== the landing page's figures match the schema and the event catalog =="
# The page once said 71 types and 49 events for months after both had moved:
# the figures were typed in by hand and nothing recounted them. Each figure is
# now the whole text of an element marked data-fig, and is compared with the
# count taken from the code. The line start matters -- a bare grep for
# 'CREATE EDGE TYPE' also counts a comment in 09-indexes.sql.
fig() { grep -oE "data-fig=\"$1\">[0-9]+<" "$LP" | grep -oE '[0-9]+' | head -n 1; }
n_vertex=$(grep -hE '^[[:space:]]*CREATE VERTEX TYPE'   dashboard/schema/*.sql | wc -l | tr -d ' ')
n_edge=$(grep -hE   '^[[:space:]]*CREATE EDGE TYPE'     dashboard/schema/*.sql | wc -l | tr -d ' ')
n_doc=$(grep -hE    '^[[:space:]]*CREATE DOCUMENT TYPE' dashboard/schema/*.sql | wc -l | tr -d ' ')
n_event=$(grep -cE  '^[[:space:]]*[A-Za-z]+[[:space:]]+EventType = "' dashboard/events.go)
figure() { # figure <data-fig name> <what the page calls it> <computed> <where it is declared>
  local said; said=$(fig "$1")
  [ "${said:-none}" = "$3" ] && ok  "the landing page says $3 $2, and $4 $3" \
                             || bad "the landing page says ${said:-nothing for} $2, and $4 $3"
}
figure vertex   "vertex types"   "$n_vertex" "the schema declares"
figure edge     "edge types"     "$n_edge"   "the schema declares"
figure document "document types" "$n_doc"    "the schema declares"
figure types    "graph types"    "$((n_vertex + n_edge + n_doc))" "the schema declares"
figure events   "event types"    "$n_event"  "the catalog declares"

# ---------------------------------------------------------------- TC-1223, TC-1224
# The post-deploy probes run where the stack is. rebuild-restart.sh curls the tier's tunnel port
# through probe(): over `ssh clino` on the original instance, on this machine for an instance on
# its own VM (GAOS_TUNNEL_IP set). The selection block is cut out of the script and run with a
# fake ssh, so what is asserted is the behaviour and not the wording.
echo
echo "== the post-deploy probes run where the stack is =="
PROBE_BLOCK=$(awk '/^# WHERE THE PROBES RUN/{f=1} f{print} f&&/^probe\(\) \{/{p=1} p&&/^\}/{exit}' deploy/rebuild-restart.sh)
probe_run() { # probe_run [VAR=value ...]: what probe 'echo ran-here' does under that environment
  env -i "$@" bash -c "ssh() { echo \"via-ssh \$*\"; }; $PROBE_BLOCK; probe 'echo ran-here'" 2>&1
}
if [ -z "$PROBE_BLOCK" ]; then
  bad "rebuild-restart.sh has no probe selection block (# WHERE THE PROBES RUN ... probe())"
else
  got=$(probe_run GAOS_TUNNEL_IP=10.9.9.9)
  [ "$got" = "ran-here" ] && ok "an instance on its own VM (GAOS_TUNNEL_IP set) probes locally" \
                          || bad "GAOS_TUNNEL_IP set: probe gave '$got', want it to run locally ('ran-here')"
  got=$(probe_run)
  case "$got" in
    "via-ssh -o ConnectTimeout=8 clino echo ran-here") ok "the original instance (no GAOS_TUNNEL_IP) probes over ssh clino" ;;
    *) bad "no GAOS_TUNNEL_IP: probe gave '$got', want 'via-ssh -o ConnectTimeout=8 clino echo ran-here'" ;;
  esac
  got=$(probe_run GAOS_TUNNEL_IP=10.9.9.9 GAOS_PROBE_VIA=clino)
  case "$got" in
    via-ssh*clino*) ok "GAOS_PROBE_VIA=clino overrides the instance default" ;;
    *) bad "GAOS_PROBE_VIA=clino: probe gave '$got', want the ssh path" ;;
  esac
  got=$(probe_run GAOS_PROBE_VIA=bogus); rc=$?
  case "$got" in
    *"GAOS_PROBE_VIA must be 'local' or 'clino', not 'bogus'"*) ok "an unknown GAOS_PROBE_VIA is refused by name" ;;
    *) bad "GAOS_PROBE_VIA=bogus: gave '$got' (rc $rc), want the refusal naming 'local' or 'clino'" ;;
  esac
  named=$(grep -vE '^[[:space:]]*#' deploy/rebuild-restart.sh | grep -cE 'ssh .*clino( |")')
  [ "$named" = "1" ] && ok "rebuild-restart.sh names clino in exactly one command (probe())" \
                     || bad "rebuild-restart.sh names 'ssh ... clino' in $named commands, want exactly 1 (inside probe()): a probe that skips probe() fails on an instance's own VM"
fi

# ---------------------------------------------------------------- TC-1253
# A prod deploy without the instance settings is refused before the stack is touched. The block
# is cut out of the script and run, so the behaviour is asserted and not the wording.
echo
echo "== a prod deploy needs the instance settings =="
LABEL_BLOCK=$(awk '/^# THE INSTANCE SETTINGS MUST BE LOADED/{f=1} f{print} f&&/^fi$/{exit}' deploy/rebuild-restart.sh)
label_run() { # label_run VAR=value ...: "went on" when the block lets the deploy through
  env -i "$@" bash -c "ok() { :; }; bad() { echo \"\$1\"; }; $LABEL_BLOCK
echo went on" 2>&1
}
label_case() { # label_case <what> <want> VAR=value ...
  local what="$1" want="$2" got; shift 2
  got=$(label_run "$@")
  case "$got" in
    *"$want"*) ok "$what" ;;
    *) bad "$what: got '$got', want '$want'" ;;
  esac
}
if [ -z "$LABEL_BLOCK" ]; then
  bad "rebuild-restart.sh has no instance-settings check (# THE INSTANCE SETTINGS MUST BE LOADED)"
else
  no="GAOS_BO_LABEL is empty: the instance settings are not loaded -- refusing to deploy"
  label_case "a prod deploy without GAOS_BO_LABEL is refused" "$no" ENVIRON=prod ACTION=deploy
  label_case "a prod deploy of the dashboard alone is refused too" "$no" ENVIRON=prod ACTION=deploy SERVICE=dashboard
  label_case "a prod deploy with GAOS_BO_LABEL goes on" "went on" ENVIRON=prod ACTION=deploy GAOS_BO_LABEL=x
  label_case "a restart goes on" "went on" ENVIRON=prod ACTION=restart
  label_case "a deploy of docs alone goes on" "went on" ENVIRON=prod ACTION=deploy SERVICE=docs
  label_line=$(grep -n '^# THE INSTANCE SETTINGS MUST BE LOADED' deploy/rebuild-restart.sh | cut -d: -f1)
  tests_line=$(grep -n 'echo "== tests =="' deploy/rebuild-restart.sh | cut -d: -f1)
  [ "$label_line" -lt "$tests_line" ] && ok "the refusal comes before the tests, the build and the stack" \
                                      || bad "the instance-settings check runs after the test gate"
fi

# ---------------------------------------------------------------- TC-1250, TC-1251, TC-1252
# The deploy keeps its Go build caches and still runs every test (D-144). The sharded
# runner is run for real against a stub `go`, so this needs no Go on the host.
echo
echo "== the deploy gate is cached and complete =="
for d in dashboard pustaka; do
  if tr -d '\\\n' < "deploy/Dockerfile.$d" | grep -qE 'RUN --mount=type=cache,target=/root/\.cache/go-build +CGO_ENABLED=0 .*go build'; then
    ok "Dockerfile.$d builds with the Go cache mounted"
  else
    bad "Dockerfile.$d builds without the Go build cache: every deploy compiles the standard library again"
  fi
done
gate=$(grep -vE '^[[:space:]]*#' deploy/rebuild-restart.sh)
miss=""
for w in '-v gaos-go-cache:/go-cache -e GOCACHE=/go-cache' '-e GAOS_TEST_SHARDS="${GAOS_TEST_SHARDS:-}"' \
         'run_mod dashboard sh ../deploy/go-test-sharded.sh ||' 'run_mod pustaka go test -count=1 ./... ||'; do
  printf '%s\n' "$gate" | grep -qF -- "$w" || miss="$miss '$w'"
done
[ -z "$miss" ] && ok "the test gate keeps its cache in a volume and runs the sharded tests" \
               || bad "rebuild-restart.sh's test gate lacks:$miss"

shd=$(mktemp -d)
mkdir "$shd/bin" "$shd/mod"
# The stub: `go list` and `go vet` answer, `go test -c -o F` writes a fake test binary F
# that lists four tests and "runs" the ones -test.run names. FAKE picks what goes wrong.
cat > "$shd/bin/go" <<'STUB'
#!/bin/sh
case "$1 $2" in
  "list ./...") echo gaos/stub ;;
  "vet .") [ "$FAKE" != vet ] ;;
  "test -c")
    cat > "$4" <<'BIN'
#!/bin/sh
if [ "$1" = -test.list ]; then printf 'TestA\nTestB\nTestC\nTestD\nBenchmarkX\n'; exit 0; fi
for t in $(echo "$2" | tr -d '^()$' | tr '|' ' '); do
  [ "$FAKE" = lost ] && [ "$t" = TestC ] && continue
  echo "=== RUN   $t"
  if [ "$FAKE" = fail ] && [ "$t" = TestB ]; then echo "    b_test.go:1: the reason"; echo "--- FAIL: $t (0.00s)"; exit 1; fi
  echo "--- PASS: $t (0.00s)"
done
BIN
    chmod +x "$4" ;;
  *) exit 9 ;;
esac
STUB
chmod +x "$shd/bin/go"
sharded() { # sharded <FAKE>: the runner's output under that stub, exit code in $rc
  out=$(cd "$shd/mod" && env -u GAOS_ARCADE_TEST_URL PATH="$shd/bin:$PATH" FAKE="$1" GAOS_TEST_SHARDS=3 sh "$OLDPWD/deploy/go-test-sharded.sh" 2>&1); rc=$?
}
sharded none
case "$rc $out" in
  "0 "*"4 tests in 3 processes"*) ok "the sharded runner passes when every listed test ran" ;;
  *) bad "the sharded runner on a good package: exit $rc, output '$out', want '4 tests in 3 processes'" ;;
esac
for c in "fail:the reason" "lost:listed but never started: TestC" "vet:go vet failed"; do
  sharded "${c%%:*}"
  case "$out" in
    *"${c#*:}"*) [ "$rc" != 0 ] && ok "the sharded runner fails on '${c%%:*}' and says '${c#*:}'" \
                                || bad "the sharded runner on '${c%%:*}' exited 0" ;;
    *) bad "the sharded runner on '${c%%:*}': exit $rc, output '$out', want '${c#*:}'" ;;
  esac
done
rm -rf "$shd"

# ---------------------------------------------------------------- TC-1254, TC-1255
# A deploy from a new tag keeps the traffic store's container, and with it its history:
# the function that picks its mount paths is run for two tag trees over one checkout.
echo
echo "== a deploy keeps the traffic store's history =="
STM=$(awk '/^stable_traffic_mounts\(\) \{/{f=1} f{print} f&&/^\}/{exit}' deploy/rebuild-restart.sh)
smd=$(mktemp -d)
mkdir -p "$smd/main/deploy/stacks" "$smd/v1/deploy/stacks" "$smd/v2/deploy/stacks" "$smd/v3/deploy/stacks"
echo one > "$smd/v1/deploy/stacks/traffic-redis.sh"
echo one > "$smd/v2/deploy/stacks/traffic-redis.sh"
echo two > "$smd/v3/deploy/stacks/traffic-redis.sh"
mounts() { # mounts <tree>: the two paths a deploy from that tree mounts, or "refused"
  (cd "$smd/$1" && bash -c "$STM"'
    stable_traffic_mounts "$1" && echo "$GAOS_TRAFFIC_SCRIPT $GAOS_TRAFFIC_AUTH $(cat "$GAOS_TRAFFIC_SCRIPT")" || echo refused' _ "$smd/main" 2>&1)
}
got=$(mounts v1)
[ "$got" = refused ] && ok "without a password file the traffic store's mounts are refused" \
                     || bad "without a password file the traffic store's mounts gave '$got', want 'refused'"
: > "$smd/main/deploy/stacks/prod.traffic-redis-auth"
m1=$(mounts v1); m2=$(mounts v2); m3=$(mounts v3)
case "$m1" in
  "$smd/main/deploy/stacks/run/traffic-redis-"*".sh $smd/main/deploy/stacks/prod.traffic-redis-auth one")
    [ "$m1" = "$m2" ] && ok "two tags with the same start script mount the same paths, outside both worktrees" \
                      || bad "two tags with the same start script mount '$m1' and '$m2': the deploy would empty the Traffic page" ;;
  *) bad "the traffic store's mounts are '$m1', want both under the main checkout" ;;
esac
case "$m3" in
  "${m1%% *} "*) bad "a changed start script keeps the old mount path: the running store would never get it" ;;
  *" two") ok "a changed start script gets a new mount path" ;;
  *) bad "a changed start script gave '$m3', want a new path holding it" ;;
esac
awk '/if stable_traffic_mounts /{a=NR} /^  dc up -d \$SERVICE/{b=NR} END{exit !(a && b && a < b)}' deploy/rebuild-restart.sh \
  && ok "rebuild-restart.sh sets the traffic store's mounts before up -d" \
  || bad "rebuild-restart.sh does not set the traffic store's mounts before up -d"
rm -rf "$smd"

echo
echo "== the browser acceptance script is opt-in, names what is missing and keeps the password out of the driver =="
# deploy/acceptance/board-card-menu-browser.sh signs in to a real instance. Nothing
# here needs a browser or the network: the wrapper runs under env -i with a PATH
# that holds symlinks to a few real tools and STUBS of node, npm and curl that only
# leave a marker file, so a stray call to one of them is caught, not run.
BW=deploy/acceptance/board-card-menu-browser.sh
if [ ! -f "$BW" ]; then
  bad "$BW is missing"
else
  bwd=$(mktemp -d)
  mkdir "$bwd/bin"
  for t in bash dirname mktemp rm stat grep head cat id; do
    p=$(command -v "$t") && ln -s "$p" "$bwd/bin/$t"
  done
  for t in node npm curl; do
    printf '#!/bin/sh\n: > "%s/ran-%s"\nexit 1\n' "$bwd" "$t" > "$bwd/bin/$t"
    chmod +x "$bwd/bin/$t"
  done
  printf 'not-a-real-password\n' > "$bwd/pw"; chmod 600 "$bwd/pw"
  bw() { env -i PATH="$bwd/bin" "$@" "$bwd/bin/bash" "$BW" 2>&1; }
  started() { ls "$bwd" | grep '^ran-' | tr '\n' ' '; }
  V=(GAOS_BROWSER_OK=1 GAOS_ACCEPT_URL=https://acc.example/app GAOS_ACCEPT_EMAIL=who@example.test
     GAOS_ACCEPT_PASSWORD_FILE="$bwd/pw" GAOS_ACCEPT_PRODUCT=ref GAOS_CHROME=/nonexistent/chrome)

  out=$(bw); rc=$?
  case "$out" in
    *"dry run"*) [ "$rc" = 0 ] && [ -z "$(started)" ] && ok "the browser script is a dry run without GAOS_BROWSER_OK and starts nothing" \
      || bad "the browser script without GAOS_BROWSER_OK: exit $rc, started: $(started)" ;;
    *) bad "the browser script without GAOS_BROWSER_OK: exit $rc, output '$out', want 'dry run'" ;;
  esac

  missing_ok=1
  for v in GAOS_ACCEPT_URL GAOS_ACCEPT_EMAIL GAOS_ACCEPT_PASSWORD_FILE GAOS_ACCEPT_PRODUCT; do
    args=(); for kv in "${V[@]}"; do [ "${kv%%=*}" = "$v" ] || args+=("$kv"); done
    out=$(bw "${args[@]}"); rc=$?
    case "$out" in
      *"$v"*) [ "$rc" = 1 ] || { missing_ok=0; bad "the browser script with $v unset: exit $rc, want 1"; } ;;
      *) missing_ok=0; bad "the browser script with $v unset: exit $rc, output '$out', want it to name $v" ;;
    esac
  done
  [ "$missing_ok" = 1 ] && ok "the browser script names each missing input"

  chmod 644 "$bwd/pw"
  out=$(bw "${V[@]}"); rc=$?
  case "$out" in
    *GAOS_ACCEPT_PASSWORD_FILE*) [ "$rc" = 1 ] || bad "the browser script with a mode 644 password file: exit $rc, want 1" ;;
    *) bad "the browser script with a mode 644 password file: exit $rc, output '$out', want it refused by name" ;;
  esac
  chmod 600 "$bwd/pw"
  out2=$(bw "${V[@]}"); rc2=$?
  case "$out2" in
    *GAOS_ACCEPT_PASSWORD_FILE*) bad "the browser script with a mode 600 password file: still refused ('$out2')" ;;
    *GAOS_CHROME*) [ "$rc" = 1 ] && [ "$rc2" = 1 ] && [ -z "$(started)" ] && ok "the browser script refuses a password file others can read" \
      || bad "the browser script password-file check: exits $rc/$rc2, started: $(started)" ;;
    *) bad "the browser script with a mode 600 password file: output '$out2', want it to reach the Chrome check" ;;
  esac

  body=$(grep -vE '^[[:space:]]*#' "$BW")
  miss=""
  printf '%s\n' "$body" | grep -qx 'unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG' || miss="$miss 'unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG'"
  printf '%s\n' "$body" | grep -qx 'export TMPDIR="\$TMP"' || miss="$miss 'export TMPDIR=\"\$TMP\"'"
  printf '%s\n' "$body" | grep -qE '(cat|<)[[:space:]]*"?\$(\{?pwfile|\{?GAOS_ACCEPT_PASSWORD_FILE)' && miss="$miss 'a read of the password file content'"
  [ -z "$miss" ] && ok "the browser script scrubs the debug variables and never reads the password" \
                 || bad "the browser script lacks or has:$miss"
  rm -rf "$bwd"
fi

echo
if [ "$fails" -eq 0 ]; then
  printf '\033[32mall checks passed\033[0m\n'
else
  printf '\033[31m%d check(s) failed\033[0m\n' "$fails"
fi
exit $((fails > 0))
