#!/bin/sh
# Run every test of ONE Go package in several processes at once (D-144).
#
#   cd dashboard && sh ../deploy/go-test-sharded.sh
#
# The dashboard's tests are over a thousand functions in one package, and `go test`
# runs a package in one process, almost all of it sequentially. This compiles the
# test binary once and deals the tests to N processes. Nothing is left out: the
# run fails when a process fails OR when a listed test never started.
#
# GAOS_TEST_SHARDS sets N (default: the CPUs, at most 4). With GAOS_ARCADE_TEST_URL
# set N is 1: those tests share one database.
#
# POSIX sh: the deploy host has no Go, so this runs inside golang:*-alpine.
set -u

die() { echo "go-test-sharded: $*" >&2; exit 1; }

pkgs=$(go list ./... | wc -l | tr -d ' ')
[ "$pkgs" = 1 ] || die "this module has $pkgs packages and this script tests exactly one"

n=${GAOS_TEST_SHARDS:-}
if [ -z "$n" ]; then
  n=$(nproc 2>/dev/null || echo 1)
  [ "$n" -gt 4 ] && n=4
fi
[ -n "${GAOS_ARCADE_TEST_URL:-}" ] && n=1
case "$n" in ''|0|*[!0-9]*) die "GAOS_TEST_SHARDS must be a number from 1 up, not '$n'" ;; esac

# `go test` vets before it runs; `go test -c` does not.
go vet . || die "go vet failed"

tmp=$(mktemp -d) || die "no temporary directory"
trap 'rm -rf "$tmp"' EXIT
go test -c -o "$tmp/t" . || die "the tests do not compile"
"$tmp/t" -test.list '.*' > "$tmp/listed" || die "the test binary could not list its tests"
grep -E '^(Test|Example|Fuzz)' "$tmp/listed" | sort -u > "$tmp/want"
total=$(wc -l < "$tmp/want" | tr -d ' ')
[ "$total" -gt 0 ] || die "no tests found"
[ "$n" -gt "$total" ] && n=$total

i=0
while [ "$i" -lt "$n" ]; do
  names=$(awk -v n="$n" -v i="$i" 'NR % n == i' "$tmp/want" | paste -s -d '|' -)
  (
    "$tmp/t" -test.run "^($names)\$" -test.v -test.paniconexit0 -test.timeout 10m > "$tmp/out.$i" 2>&1
    echo $? > "$tmp/rc.$i"
  ) &
  i=$((i + 1))
done
wait

failed=0
i=0
while [ "$i" -lt "$n" ]; do
  rc=$(cat "$tmp/rc.$i" 2>/dev/null || echo "none")
  if [ "$rc" != 0 ]; then
    failed=1
    echo "---- shard $i exited $rc ----"
    grep -vE '^ *(=== (RUN|PAUSE|CONT|NAME) |--- (PASS|SKIP): )' "$tmp/out.$i" | tail -n 300
  fi
  i=$((i + 1))
done
[ "$failed" = 0 ] || die "a shard failed"

# Not anchored at the line start: a test that prints without a newline shares its line.
cat "$tmp"/out.* | grep -oE '=== RUN +[^/ ]+$' | awk '{print $3}' | sort -u > "$tmp/ran"
missing=$(awk 'NR==FNR {ran[$0]=1; next} !($0 in ran)' "$tmp/ran" "$tmp/want")
[ -z "$missing" ] || die "listed but never started: $(echo $missing)"

skipped=$(cat "$tmp"/out.* | grep -cE '^--- SKIP: ')
echo "ok  	$total tests in $n processes, $skipped skipped"
