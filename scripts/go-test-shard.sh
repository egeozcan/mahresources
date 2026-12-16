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
#
# GO_TEST_BASE_TAGS, when set (an empty value counts: the base is then the
# untagged build), narrows the shard to the tests GO_TEST_TAGS adds: a test that
# `go test -list` also finds under the base tags is left out. The
# Postgres job runs GO_TEST_TAGS='json1 fts5 postgres' over a base of 'json1 fts5',
# so it runs every postgres-tagged test and none of the SQLite tests the other
# job already ran, and still compiles every package under the postgres tag.
#
# GO_TEST_TIMEOUT is each test binary's -timeout (default: 30m), also passed to
# the `go test -list` runs. go test's own default is 10 minutes, which a slow
# package on a loaded machine can pass with no code defect behind it, and then
# fails with a panic that reads like a hang.
set -euo pipefail

usage="usage: $0 <index> <total>"
index=${1:?$usage}
total=${2:?$usage}
if ! [[ $index =~ ^[1-9][0-9]*$ && $total =~ ^[1-9][0-9]*$ ]] || (( index > total )); then
	echo "$usage (1 <= index <= total)" >&2
	exit 2
fi

# This script picks the tests itself. An inherited -list or -skip would make a
# nonempty shard pass without running anything, so refuse the selectors outright.
if [[ ${GOFLAGS:-} =~ (^|[[:space:]])--?(test\.)?(list|skip|run|bench)([=[:space:]]|$) ]]; then
	echo "GOFLAGS selects tests ($GOFLAGS); this script chooses the tests itself, unset it or drop -list/-skip/-run/-bench" >&2
	exit 2
fi

export GO_TEST_TAGS=${GO_TEST_TAGS:-json1 fts5}
export GO_TEST_TIMEOUT=${GO_TEST_TIMEOUT:-30m}
jobs=${GO_TEST_JOBS:-$(getconf _NPROCESSORS_ONLN)}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# -json=false: a GOFLAGS=-json in the environment would turn both listings into
# JSON events, which the awk below reads as no tests at all.
if ! go test -json=false -tags "$GO_TEST_TAGS" -timeout "$GO_TEST_TIMEOUT" -list . ./... > "$work/list"; then
	cat "$work/list"
	exit 1
fi
# An empty shard is valid, an empty listing never: it means the output was not
# what the parser below expects, and the shard would pass having run nothing.
if ! grep -Eq '^(Test|Example|Fuzz)' "$work/list" || ! grep -Eq '^ok[[:space:]]' "$work/list"; then
	cat "$work/list"
	echo "shard $index/$total: go test -list printed no tests or no ok package lines" >&2
	exit 1
fi
: > "$work/base"
if [[ -n ${GO_TEST_BASE_TAGS+x} ]] && ! go test -json=false -tags "$GO_TEST_BASE_TAGS" -timeout "$GO_TEST_TIMEOUT" -list . ./... > "$work/base"; then
	cat "$work/base"
	exit 1
fi

# One line per package this shard has tests in: "<count>\t<package>\t<regex>".
# The base listing (empty without GO_TEST_BASE_TAGS) is read first, and each of
# its tests is skipped in the main listing. FILENAME is compared with ARGV[1]
# rather than a -v assignment, which awk would unescape (a backslash in TMPDIR);
# the selected-count path goes through ENVIRON for the same reason.
SELECTED_FILE="$work/selected" awk -v shard="$index" -v total="$total" '
	/^(Test|Example|Fuzz)/ { names[n++] = $1; next }
	/^ok[ \t]/ {
		if (FILENAME == ARGV[1]) {
			for (i = 0; i < n; i++) { known[$2 "\t" names[i]] = 1 }
			n = 0
			next
		}
		re = ""; count = 0
		for (i = 0; i < n; i++) {
			if (($2 "\t" names[i]) in known) { continue }
			if (deal++ % total == shard - 1) { re = re (count++ ? "|" : "") names[i] }
		}
		if (count) printf "%d\t%s\t^(%s)$\n", count, $2, re
		n = 0
	}
	END { print deal + 0 > ENVIRON["SELECTED_FILE"] }
' "$work/base" "$work/list" | sort -t "$(printf '\t')" -k1,1nr > "$work/plan"

# Every shard sees the same total, so all fail together. An empty selection means
# a mistyped tag (or a base that covers everything), which would pass 0 tests.
if [[ $(cat "$work/selected") -eq 0 ]]; then
	echo "shard $index/$total: no tests selected across all shards; check GO_TEST_TAGS='$GO_TEST_TAGS' and GO_TEST_BASE_TAGS='${GO_TEST_BASE_TAGS-<unset>}'" >&2
	exit 1
fi

echo "shard $index/$total: $(awk -F '\t' '{ s += $1 } END { print s + 0 }' "$work/plan") tests in $(wc -l < "$work/plan" | tr -d ' ') packages, $jobs at a time"

# A shard can be empty (every test left out by the base tags, or more shards
# than tests); there is nothing to dispatch.
if [[ ! -s $work/plan ]]; then
	exit 0
fi

# Each package's line goes in its own file, so a regex never passes through xargs.
split -l 1 -a 4 "$work/plan" "$work/pkg."

# shellcheck disable=SC2016 # expanded by the inner sh, not here
if ! printf '%s\0' "$work"/pkg.* | xargs -0 -P "$jobs" -n 1 sh -c '
	IFS="$(printf "\t")" read -r _ pkg re < "$1"
	go test -json=false -tags "$GO_TEST_TAGS" -count=1 -timeout "$GO_TEST_TIMEOUT" -run "$re" "$pkg" > "$1.out" 2>&1
	status=$?
	cat "$1.out"
	exit "$status"
' sh; then
	echo "shard $index/$total: FAILED" >&2
	exit 1
fi
