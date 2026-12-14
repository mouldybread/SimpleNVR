#!/usr/bin/env bash
# Runs the standalone ESPHome server and checks it with aioesphomeapi.
# usage: esphome-interop.sh SERVER_BINARY EVIDENCE_DIR [PYTHON]
# The server is encrypted only and makes its own key for the run; the CI key is
# thrown away with the run. Fails unless the client printed ESPHOME_INTEROP_OK (so a
# skipped check cannot pass) and the server stopped cleanly on SIGTERM.
set -euo pipefail

server_bin=${1:?server binary}
evidence=${2:?evidence directory}
python_bin=${3:-python3}

mkdir -p "$evidence"
server_log="$evidence/server.log"
client_log="$evidence/client.log"
: > "$server_log"

"$server_bin" -addr 127.0.0.1:0 > "$server_log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT

line=
count=0
while [ "$count" -lt 50 ]; do
  line=$(grep -m1 '^LISTENING ' "$server_log" || true)
  if [ -n "$line" ]; then break; fi
  if ! kill -0 "$pid" 2>/dev/null; then
    cat "$server_log"
    echo 'server exited before listening' >&2
    exit 1
  fi
  sleep 0.2
  count=$((count + 1))
done
if [ -z "$line" ]; then
  cat "$server_log"
  echo 'server did not report that it is listening' >&2
  exit 1
fi

read -r _ addr name mac key <<< "$line"
host=${addr%:*}
port=${addr##*:}
"$python_bin" tests/acceptance/esphome_interop_client.py "$host" "$port" "$name" "$mac" "$key" 2>&1 | tee "$client_log"
grep -qx 'ESPHOME_INTEROP_OK' "$client_log"

kill -TERM "$pid"
count=0
while kill -0 "$pid" 2>/dev/null; do
  if [ "$count" -ge 50 ]; then
    echo 'server did not stop on SIGTERM' >&2
    exit 1
  fi
  sleep 0.2
  count=$((count + 1))
done
trap - EXIT
wait "$pid"
echo 'interop check passed and the server stopped cleanly'
