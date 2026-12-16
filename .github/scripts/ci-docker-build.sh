#!/usr/bin/env bash
# Build the runtime image through a Docker Hub mirror, with retries.
# Anonymous pulls from shared GitHub runner IPs are intermittently refused by
# Docker Hub (429/401 from auth.docker.io), so pulls are routed through a public
# mirror. The Dockerfile is unchanged and its digest pin still applies; the daemon
# falls back to Docker Hub for anything the mirror cannot serve.
set -euo pipefail
tag=${1:?usage: bash .github/scripts/ci-docker-build.sh IMAGE_TAG}
mirror=${CI_DOCKER_MIRROR:-https://mirror.gcr.io}
conf=/etc/docker/daemon.json
if [ -s "$conf" ]; then base=$(sudo cat "$conf"); else base='{}'; fi
printf '%s' "$base" | jq --arg m "$mirror" '. + {"registry-mirrors": [$m]}' | sudo tee "$conf.new" >/dev/null
sudo mv "$conf.new" "$conf"
sudo systemctl restart docker
docker info 2>/dev/null | grep -A1 'Registry Mirrors' || true
for attempt in 1 2 3; do
  if docker build -t "$tag" .; then exit 0; fi
  test "$attempt" -lt 3 || break
  echo "docker build failed (attempt $attempt of 3); retrying in $((attempt * 30))s" >&2
  sleep $((attempt * 30))
done
exit 1