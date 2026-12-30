#!/usr/bin/env bash
# Give this machine's Docker the image the Postgres tests start.
#
#   scripts/ci-postgres-image.sh <file>
#
# Loads it from <file>, which CI keeps in its cache. Without one, or when it does not
# load, pulls the image and writes <file> for the cache. Both registries have the same
# official image, and both refuse anonymous pulls now and then: Docker Hub by the number
# of pulls from an address, ECR by the amount of data. So neither is asked alone.
set -uo pipefail

file=${1:?usage: ci-postgres-image.sh <file>}
image=postgres:16-alpine # as in internal/testpgutil; testcontainers reuses a local image

if [ -f "$file" ] && docker load -i "$file" && docker image inspect "$image" >/dev/null; then
  exit 0
fi

for attempt in 1 2 3; do
  for source in "public.ecr.aws/docker/library/$image" "docker.io/library/$image"; do
    if docker pull "$source" && docker tag "$source" "$image"; then
      # Without the file there is nothing to cache, which is no reason to fail.
      docker save -o "$file" "$image" || rm -f "$file"
      exit 0
    fi
  done
  if [ "$attempt" -lt 3 ]; then sleep $((attempt * 10)); fi
done
echo "::error::No registry served $image."
exit 1
