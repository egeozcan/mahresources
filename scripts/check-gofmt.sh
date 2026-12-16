#!/usr/bin/env bash
# Fail if any tracked Go file is not gofmt-clean. Used by `make lint` and CI.
#
# NUL-separated, so a tracked path with spaces survives. The gofmt run is
# captured on its own, so a gofmt failure (a syntax error prints nothing on
# stdout) fails the script instead of reading as "nothing to report".
set -euo pipefail

unformatted=$(git ls-files -z '*.go' | xargs -0 gofmt -l)
if [[ -n $unformatted ]]; then
	echo "These files are not gofmt-clean; run gofmt -w on them:"
	echo "$unformatted"
	exit 1
fi
