#!/bin/sh
# Create the labels that mark AI work (D-158) and size (D-168) in GitHub repositories.
#
#   deploy/setup-ai-labels.sh owner/repo [owner/repo ...] [--apply]
#
# Without --apply it only prints what is missing. With --apply it creates the missing labels. It never
# changes or deletes a label, so it is safe to run again. It uses your own `gh` login.
#
# GAOS creates the same labels by itself at the first label it writes in a repository; this script is for a
# repository GAOS does not follow yet. The list is dashboard/ailabels.go's: a Go test compares the two.
set -eu

LABELS='ai-assisted|ededed|An AI wrote this change
ai-unit-test-worker|0e8a16|An AI unit-test worker opened this pull request
ai-automation-worker|5319e7|An AI automation worker opened this pull request
ai-initial-review|1d76db|GAOS planned the first AI review
#1-re-review|fbca04|Asks for the 2nd AI review, after a fix
#2-re-review|d93f0b|Asks for the 3rd and last AI review, after a fix
big-pull-request|fef2c0|Over 400 changed lines or 15 files: say why in the description
huge-pull-request|b60205|Over 1000 changed lines or 30 files: split it. Not reviewed by AI'

apply=0
repos=''
for a in "$@"; do
  case "$a" in
    --apply) apply=1 ;;
    -*) echo "setup-ai-labels: unknown option $a" >&2; exit 2 ;;
    */*) repos="$repos $a" ;;
    *) echo "setup-ai-labels: '$a' is not owner/repo" >&2; exit 2 ;;
  esac
done
[ -n "$repos" ] || { sed -n '4,8s/^# \{0,1\}//p' "$0" >&2; exit 2; }

failed=0
for repo in $repos; do
  if ! have=$(gh label list --repo "$repo" --limit 1000 --json name --jq '.[].name'); then
    echo "FAIL  $repo: its labels could not be read" >&2
    failed=1
    continue
  fi
  missing=0
  while IFS='|' read -r name color text; do
    if printf '%s\n' "$have" | grep -Fixq -- "$name"; then
      continue
    fi
    missing=$((missing + 1))
    if [ "$apply" = 0 ]; then
      echo "would create  $repo  $name"
    elif gh label create "$name" --repo "$repo" --color "$color" --description "$text" </dev/null >/dev/null; then
      echo "created       $repo  $name"
    else
      echo "FAIL  $repo: $name could not be created" >&2
      failed=1
    fi
  done <<EOF
$LABELS
EOF
  [ "$missing" -gt 0 ] || echo "ok            $repo  has all eight"
done
[ "$apply" = 1 ] || echo "Nothing was changed. Run it again with --apply to create them."
exit "$failed"
