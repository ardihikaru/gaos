#!/usr/bin/env bash
# Drive a real Chrome through the Board's card menu on a RUNNING instance.
#
# The card menu (v0.100.0, docs/designs/board-card-menu.md) catches DOM events in
# the capture phase, ahead of the vendored sisflow library. Whether it wins that
# race depends on the real library, the real page and a real browser, so this
# script signs in, opens the Board in the light and the dark theme, and checks
# the menu and every interception. Design: docs/designs/board-menu-browser-acceptance.md
#
# Without GAOS_BROWSER_OK=1 it says what it would do and stops.
#
# WHAT IT CHANGES ON THE INSTANCE: nothing. Every request the browser makes that
# is not a GET or HEAD is aborted and fails check N13; no enabled menu item is
# ever activated. It does sign in once, which starts a 12-hour session, and the
# account that does so is a full-write account (the back office has no read-only
# role): use one dedicated to this check.
#
#   GAOS_BROWSER_OK=1 GAOS_ACCEPT_URL=https://<host>/app GAOS_ACCEPT_EMAIL=<account> \
#   GAOS_ACCEPT_PASSWORD_FILE=<file, mode 600> GAOS_ACCEPT_PRODUCT=<ref> \
#     ./deploy/acceptance/board-card-menu-browser.sh
#
# Optional: GAOS_CHROME, GAOS_PLAYWRIGHT_DIR, GAOS_CHROME_NO_SANDBOX=1, and the
# self-test inputs GAOS_ACCEPT_BOARDJS / GAOS_ACCEPT_SELFTEST_OK (see the design).
set -u
cd "$(dirname "$0")/../.."

fails=0
ok()   { printf '  \033[32mok\033[0m   %s\n' "$1"; }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; fails=$((fails + 1)); }
info() { printf '       %s\n' "$1"; }

echo "== the board card menu, in a real browser =="

# The opt-in gate comes before anything is created or started.
if [ "${GAOS_BROWSER_OK:-}" != "1" ]; then
  info "dry run: set GAOS_BROWSER_OK=1 to run it. It would:"
  info "  sign in once to \${GAOS_ACCEPT_URL} with the account in \${GAOS_ACCEPT_EMAIL};"
  info "  open the Board of \${GAOS_ACCEPT_PRODUCT} in the light and the dark theme;"
  info "  open the card menu, press keys and click what the menu must refuse;"
  info "  send no change: every non-GET request is aborted and counted."
  exit 0
fi

# The pinned library: the registry's dist.integrity of playwright-core 1.66.0.
PW_VERSION="1.66.0"
PW_INTEGRITY="sha512-VjAtmvoI0E5oNYeas7l4sVNybr2Q0fW67YLQGdXQgYvG4YV2DivtSDRaKnVuJuRYhqE6lBs/Mbq7B0FELupSjA=="

refuse() { bad "$1 is unset or unusable: $2"; exit 1; }

# Inputs. A message names the variable, never its value.
url="${GAOS_ACCEPT_URL:-}"
if ! printf '%s' "$url" | grep -qE '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._-]+)?$' &&
   ! printf '%s' "$url" | grep -qE '^http://(127\.0\.0\.1|localhost)(:[0-9]{1,5})?$'; then
  refuse GAOS_ACCEPT_URL "want https://host[/prefix], or http://127.0.0.1|localhost[:port]"
fi
email="${GAOS_ACCEPT_EMAIL:-}"
if [ -z "$email" ] || printf '%s' "$email" | grep -q '[[:space:][:cntrl:]]'; then
  refuse GAOS_ACCEPT_EMAIL "want a non-empty address with no whitespace"
fi
pwfile="${GAOS_ACCEPT_PASSWORD_FILE:-}"
if [ -z "$pwfile" ] || [ ! -f "$pwfile" ] || [ ! -r "$pwfile" ]; then
  refuse GAOS_ACCEPT_PASSWORD_FILE "want a readable regular file"
fi
mode="$(stat -c %a "$pwfile" 2>/dev/null || stat -f %Lp "$pwfile" 2>/dev/null)"
case "$mode" in
  ''|*[!0-7]*) refuse GAOS_ACCEPT_PASSWORD_FILE "cannot read its mode" ;;
esac
if [ $(( 8#$mode & 8#077 )) -ne 0 ]; then
  refuse GAOS_ACCEPT_PASSWORD_FILE "its mode lets group or others read it (chmod 600)"
fi
product="${GAOS_ACCEPT_PRODUCT:-}"
if ! printf '%s' "$product" | grep -qE '^[A-Za-z0-9_-]+$'; then
  refuse GAOS_ACCEPT_PRODUCT "want the product's id or slug"
fi

# Tools.
chrome="${GAOS_CHROME:-}"
if [ -z "$chrome" ]; then
  for c in google-chrome google-chrome-stable chromium chromium-browser; do
    if command -v "$c" >/dev/null 2>&1; then chrome="$(command -v "$c")"; break; fi
  done
fi
if [ -z "$chrome" ] || [ ! -x "$chrome" ]; then
  bad "no Chrome or Chromium (set GAOS_CHROME)"; exit 1
fi
if ! command -v node >/dev/null 2>&1 ||
   [ "$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)" -lt 20 ]; then
  bad "node 20 or newer is required"; exit 1
fi

TMP="$(mktemp -d)"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

# Playwright: one pinned package, from a tarball whose integrity is checked
# before anything is installed, into the temporary directory. Nothing is added
# to the repository, to dashboard/, or to the build.
pwdir="${GAOS_PLAYWRIGHT_DIR:-}"
if [ -n "$pwdir" ]; then
  [ -d "$pwdir/node_modules/playwright-core" ] ||
    refuse GAOS_PLAYWRIGHT_DIR "no node_modules/playwright-core in it"
else
  if ! command -v npm >/dev/null 2>&1; then
    bad "npm is required to fetch playwright-core $PW_VERSION (or set GAOS_PLAYWRIGHT_DIR)"; exit 1
  fi
  tgz="$(cd "$TMP" && npm pack "playwright-core@$PW_VERSION" --silent 2>/dev/null | tail -n 1)"
  if [ -z "$tgz" ] || [ ! -f "$TMP/$tgz" ]; then
    bad "npm could not fetch playwright-core $PW_VERSION"; exit 1
  fi
  got="sha512-$(node -e 'const c=require("crypto"),f=require("fs");process.stdout.write(c.createHash("sha512").update(f.readFileSync(process.argv[1])).digest("base64"))' "$TMP/$tgz")"
  if [ "$got" != "$PW_INTEGRITY" ]; then
    bad "playwright-core $PW_VERSION does not match its pinned integrity"; exit 1
  fi
  if ! npm install --prefix "$TMP" --no-audit --no-fund --ignore-scripts "$TMP/$tgz" >/dev/null 2>&1; then
    bad "npm could not fetch playwright-core $PW_VERSION"; exit 1
  fi
  pwdir="$TMP"
fi

# The driver gets the password FILE's path, never its content; a debug variable
# of Playwright can log request parameters and NODE_OPTIONS can preload code, and
# Chrome's profile (which holds the session cookie) goes under the trapped $TMP.
unset DEBUG PWDEBUG NODE_OPTIONS NODE_DEBUG
export TMPDIR="$TMP"
export GAOS_ACCEPT_URL="$url" GAOS_ACCEPT_EMAIL="$email" GAOS_ACCEPT_PASSWORD_FILE="$pwfile"
export GAOS_ACCEPT_PRODUCT="$product" GAOS_CHROME="$chrome" GAOS_PLAYWRIGHT_DIR="$pwdir"
node deploy/acceptance/board-card-menu-browser.mjs
exit $?
