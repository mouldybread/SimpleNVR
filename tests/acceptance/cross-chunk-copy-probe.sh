#!/usr/bin/env bash
set -euo pipefail
image=${1:?usage: bash tests/acceptance/cross-chunk-copy-probe.sh IMAGE EVIDENCE_DIR [probe args]}
evidence=${2:?evidence directory required}
shift 2
work=$(mktemp -d "${RUNNER_TEMP:-/tmp}/simplenvr-crosschunk.XXXXXX")
state=$work/state
scratch=$work/exports
name=simplenvr-crosschunk-$$
day=$(date -u -d yesterday +%Y%m%d)
mkdir -p "$state" "$scratch" "$evidence"
chmod 755 "$work"
chmod 700 "$scratch"
cleanup() {
  docker logs "$name" > "$evidence/runtime-container.log" 2>&1 || true
  docker rm -f "$name" >/dev/null 2>&1 || true
  sudo rm -rf -- "$work"
}
trap cleanup EXIT
python3 tests/acceptance/cross_chunk_copy_probe.py prepare --image "$image" --state "$state" --day "$day"
SIMPLENVR_PROBE_PASSWORD=$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')
export SIMPLENVR_PROBE_PASSWORD
printf '%s\n' "$SIMPLENVR_PROBE_PASSWORD" | docker run --rm -i \
  --mount "type=bind,src=$state,dst=/recordings" "$image" auth set-password ci-probe
sudo chown -R 0:0 "$state" "$scratch"
sudo chmod 700 "$state" "$scratch"
docker run -d --name "$name" --read-only --cap-drop ALL --cap-add NET_BIND_SERVICE \
  --security-opt no-new-privileges --tmpfs /certs:rw,nosuid,nodev,noexec \
  --tmpfs /tmp:rw,nosuid,nodev,noexec,size=64m -p 127.0.0.1::443 \
  --env NVR_EXPORT_SCRATCH_DIR=/exports \
  --env NVR_EXPORT_MAX_BYTES=134217728 --env NVR_EXPORT_TOTAL_BYTES=268435456 \
  --env NVR_EXPORT_MAX_JOBS=8 --env NVR_EXPORT_PARALLEL=1 \
  --mount "type=bind,src=$scratch,dst=/exports" \
  --mount "type=bind,src=$state,dst=/recordings" "$image" >/dev/null
ready=0
for attempt in $(seq 1 60); do
  if docker exec "$name" wget --no-check-certificate -q -O /dev/null https://127.0.0.1/auth/login; then ready=1; break; fi
  sleep 0.5
done
test "$ready" -eq 1
port=$(docker inspect -f '{{(index (index .NetworkSettings.Ports "443/tcp") 0).HostPort}}' "$name")
python3 tests/acceptance/cross_chunk_copy_probe.py probe \
  --origin "https://127.0.0.1:$port" --user ci-probe --day "$day" --evidence "$evidence" "$@"
