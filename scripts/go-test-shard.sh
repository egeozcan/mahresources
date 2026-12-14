#!/usr/bin/env bash
# Run one shard of the Go test suite.
#
#   scripts/go-test-shard.sh <index> <total>      e.g. 2 3 runs the second of three
#
# No test in the slow packages calls t.Parallel, so `go test ./...` lasts as long
# as its slowest package (application_context, ~10 min on a CI runner) however
# many machines or cores are available. Sharding by package would not help, since
# that one package is the floor. This splits inside packages instead.
#
# Every package's top-level tests are listed (`go test -list`) and dealt
# round-robin across the shards with one counter that runs on across packages, so
# each package's tests are spread evenly and every test lands in exactly one
# shard. The shard then runs each of its packages as its own `go test -run`,
# GO_TEST_JOBS at a time (default: the CPU count), largest first. One `go test`
# per package, because one -run regex for the whole shard would pass Linux's
# 128 KiB limit on a single argument.
#
# `go test -list` builds and vets every test binary, so a package whose tests all
# landed in other shards, or that has only benchmarks, still fails this shard if
# it does not compile.
#
# GO_TEST_TAGS sets the build tags (default: json1 fts5).
set -euo pipefail

usage="usage: $0 <index> <total>"
index=${1:?$usage}
total=${2:?$usage}
if ! [[ $index =~ ^[1-9][0-9]*$ && $total =~ ^[1-9][0-9]*$ ]] || (( index > total )); then
	echo "$usage (1 <= index <= total)" >&2
	exit 2
fi

export GO_TEST_TAGS=${GO_TEST_TAGS:-json1 fts5}
jobs=${GO_TEST_JOBS:-$(getconf _NPROCESSORS_ONLN)}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if ! go test -tags "$GO_TEST_TAGS" -list . ./... > "$work/list"; then
	cat "$work/list"
	exit 1
fi

# One line per package this shard has tests in: "<count>\t<package>\t<regex>".
awk -v shard="$index" -v total="$total" '
	/^(Test|Example|Fuzz)/ { names[n++] = $1; next }
	/^ok[ \t]/ {
		re = ""; count = 0
		for (i = 0; i < n; i++) {
			if (deal++ % total == shard - 1) { re = re (count++ ? "|" : "") names[i] }
		}
		if (count) printf "%d\t%s\t^(%s)$\n", count, $2, re
		n = 0
	}
' "$work/list" | sort -t "$(printf '\t')" -k1,1nr > "$work/plan"

echo "shard $index/$total: $(awk -F '\t' '{ s += $1 } END { print s + 0 }' "$work/plan") tests in $(wc -l < "$work/plan" | tr -d ' ') packages, $jobs at a time"

# Each package's line goes in its own file, so a regex never passes through xargs.
split -l 1 -a 4 "$work/plan" "$work/pkg."

# shellcheck disable=SC2016 # expanded by the inner sh, not here
if ! ls "$work"/pkg.* | xargs -P "$jobs" -n 1 sh -c '
	IFS="$(printf "\t")" read -r _ pkg re < "$1"
	go test -tags "$GO_TEST_TAGS" -count=1 -run "$re" "$pkg" > "$1.out" 2>&1
	status=$?
	cat "$1.out"
	exit "$status"
' sh; then
	echo "shard $index/$total: FAILED" >&2
	exit 1
fi
