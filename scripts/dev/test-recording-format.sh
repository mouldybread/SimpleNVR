#!/usr/bin/env bash
# Runs the issue 53 tests inside a throwaway Go container: the recording format tests, the format measurement, or
# the checkpoint 2 timeline refresh tests.
#
#   scripts/dev/test-recording-format.sh            run the recording format tests, print a summary
#   scripts/dev/test-recording-format.sh measure    run the measurement, print the report
#   scripts/dev/test-recording-format.sh timeline   run the timeline ETag, background session and refresh tests
#
# Needs only Docker. The repository is mounted read-only and copied inside the container. Go caches, the copy and
# every test file live on a tmpfs that disappears with the container, so nothing is installed on the host and the
# working tree is not touched. The only things left behind are the log and report in OUT_DIR (default: a new
# temporary directory, printed at the end) and the image; set REMOVE_IMAGE=1 to remove the image as well.
# The container runs as root, so it hands the files in OUT_DIR back to the user who started the script.
#
# The tests use the newest FFmpeg that Alpine packages, which is not necessarily the version pinned in the
# Dockerfile. The first lines of output say which one ran. The timeline mode also installs Node, because the
# frontend regression tests are run through Go.
set -euo pipefail

mode="${1:-test}"
repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
image="${GO_IMAGE:-golang:1.26-alpine}"
out="${OUT_DIR:-$(mktemp -d)}"
mkdir -p "$out"
name="simplenvr-format-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

extra=""
case "$mode" in
  test) pattern='^(TestParse|TestConfigured|TestHybrid|TestKilled|TestContinuousSession|TestStartupRecovery)'; measure=0 ;;
  measure) pattern='^TestMeasureRecordingFormat$'; measure=1 ;;
  timeline) pattern='^(TestTimeline|TestETagMatches|TestBackground|TestSession|TestLongLived|TestFrontendTimelineRefresh)'; measure=0; extra="nodejs" ;;
  *) echo "usage: $0 [test|measure|timeline]" >&2; exit 2 ;;
esac

inner=$(cat <<'EOS'
set -u
apk add --no-cache ffmpeg python3 tar $EXTRA_PACKAGES >/dev/null || { echo "apk add failed"; exit 3; }
mkdir /src
tar -C /repo --exclude=.git -cf - . | tar -C /src -xf -
cd /src
ffmpeg -version | head -n 1
printf 'hybrid_fragmented known to this FFmpeg: '
ffmpeg -hide_banner -h muxer=mp4 2>&1 | grep -c hybrid_fragmented || true
if command -v node >/dev/null 2>&1; then node --version; fi
go version
go test ./cmd/simplenvr -run "$PATTERN" -count=1 -v -timeout 25m > /out/test.log 2>&1
code=$?
grep -E '^[[:space:]]*(--- (PASS|FAIL|SKIP)|PASS$|FAIL|ok[[:space:]]|panic)|^[[:space:]]+[a-z_]+\.go:[0-9]+: ' /out/test.log | head -n 200
chown -R "$HOST_UID:$HOST_GID" /out 2>/dev/null || true
exit $code
EOS
)

set +e
docker run --rm --name "$name" \
  -v "$repo":/repo:ro -v "$out":/out \
  --tmpfs /tmp:exec,size=4g \
  -e CGO_ENABLED=0 -e GOFLAGS='-mod=readonly -buildvcs=false' -e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomod \
  -e SIMPLENVR_REQUIRE_FFMPEG=1 -e SIMPLENVR_REQUIRE_HYBRID=1 \
  -e SIMPLENVR_MEASURE_FORMAT="$measure" -e SIMPLENVR_MEASURE_REPORT=/out/report.md \
  -e SIMPLENVR_MEASURE_FORMAT_SECONDS="${SIMPLENVR_MEASURE_FORMAT_SECONDS:-300}" \
  -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e PATTERN="$pattern" -e EXTRA_PACKAGES="$extra" \
  "$image" sh -c "$inner"
code=$?
set -e

echo
if [ "$measure" = 1 ] && [ -f "$out/report.md" ]; then
  cat "$out/report.md"
fi
echo "exit code $code (0 means every selected test passed)"
echo "full log: $out/test.log"
if [ "${REMOVE_IMAGE:-0}" = 1 ]; then
  docker rmi "$image" >/dev/null 2>&1 || true
fi
exit "$code"
