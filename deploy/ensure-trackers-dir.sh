#!/usr/bin/env bash
# ensure-trackers-dir.sh <path> -- make sure the task-tracker profiles folder exists (D-118).
#
# Absent: create it, mode 700 (empty: no tracker). A directory: leave it. Anything else: refuse,
# because Docker would otherwise bind-mount a file where GAOS reads a folder. rebuild-restart.sh
# runs this before a prod deploy; it never deploys anything itself (TC-1022, TC-1023).
set -u
ok()  { printf '  \033[32mok\033[0m   %s\n' "$1"; }
bad() { printf '  \033[31mFAIL\033[0m %s\n' "$1"; }
if [ $# -ne 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <path>" >&2
  exit 2
fi
p=$1
if [ ! -e "$p" ] && [ ! -L "$p" ]; then
  if (umask 077 && mkdir -m 700 -- "$p"); then
    ok "created $p (mode 700, empty: no tracker)"
    exit 0
  fi
  bad "could not create $p"
  exit 1
fi
if [ -d "$p" ]; then
  ok "$p is a directory"
  exit 0
fi
bad "$p must be a directory"
exit 1
