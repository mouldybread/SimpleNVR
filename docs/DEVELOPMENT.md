# Development

Notes for people building, testing or changing SimpleNVR. Users do not need this page.

## Run from source

Run from the repository root. Templates and static files are found relative to the working directory.

```sh
go run ./cmd/simplenvr
go vet ./...
go test -race ./cmd/simplenvr
TZ=UTC node tests/frontend/<name>.cjs
```

Frontend tests also run in `America/Chicago` and `Asia/Hong_Kong`.

Python acceptance helper tests: `python3 -m unittest discover -s tests/acceptance`

Go 1.26 is required.

## Build an image

Use the `Dockerfile` in the repository root:

```sh
docker build -t simplenvr .
```

The image keeps the web files in `/app/web/templates` and `/app/web/static`, with `WORKDIR /app`. `Dockerfile.dev` uses `air` to rebuild on change (see `.air.toml`).

## Layout

- `cmd/simplenvr/`: Go code and Go tests
- `web/templates/`, `web/static/`: HTML and static files
- `tests/frontend/`: Node tests
- `tests/acceptance/`: Python helpers and shell acceptance scripts
- `docs/`: documentation. The Compose example is `docs/compose/compose.yaml`
- `.github/`: workflows and scripts

See [repository layout](REPOSITORY_LAYOUT.md) for more.

## Dependencies

Versions are pinned in `go.mod` and `go.sum`. CI and the Docker build use `GOFLAGS=-mod=readonly`, run `go mod verify` and fail if either file changes. To update a dependency, run `go mod tidy` in a checkout, review both files, commit them together and run CI again.

## Environment variables

| Variable | Meaning |
| --- | --- |
| `NVR_EXPORT_SCRATCH_DIR` | Folder for prepared exports. Without it, exports are unavailable. |
| `NVR_EXPORT_MAX_BYTES`, `NVR_EXPORT_TOTAL_BYTES`, `NVR_EXPORT_MAX_JOBS`, `NVR_EXPORT_MAX_QUEUED`, `NVR_EXPORT_PARALLEL`, `NVR_EXPORT_TTL`, `NVR_EXPORT_PREPARE_TIMEOUT` | Export limits. See [large exports](LARGE_MEDIA_EXPORTS.md). |
| `SIMPLENVR_MIN_FREE_BYTES` | Refuse new recording when free space is below this. Off when unset or 0. |
| `NVR_AUTH_FILE` | Path of the login file. |

## Files SimpleNVR writes

- `/recordings/cameras.json`: cameras and events
- `/recordings/.auth/credentials.json`: login and event token hash
- `/recordings/.auth/settings.json`: session timeouts. If it is damaged or out of range, SimpleNVR refuses to start until you fix or delete it.
- `/recordings/mqtt.json`: MQTT settings (mode 0600, password never shown)
- `/certs/cert.pem` and `/certs/key.pem`: TLS certificate, created on first start if missing

## How recordings are found

Recordings are stored as `/recordings/<camera>/<YYYYMMDD>/<start>_E<end>_<label>.mp4`. The folder and file name use UTC. A recording cut short ends in `_partial.mp4`. A recording that crosses midnight stays in the folder of its start day. See [recording layout](RECORDING_LAYOUT.md).

- The timeline and exports choose recordings by file name, not by opening the file. A recording is included when it starts before the end of the range and ends after its start. A wrongly named file gives a wrong range, not an error.
- Files with invalid names are left out and counted.
- A correctly named file that is empty, not a regular file or missing makes an export or download fail. The timeline leaves it out and shows a gap, with a warning.
- If a folder cannot be read fully within its limits, the request fails with 503 or 504 instead of returning less.
- Recordings left directly in a camera folder (not in a day folder) are not shown or exported.

## Retention and disk usage details

- Retention cleanup runs every 5 minutes. A recording expires only when its end is before the cutoff. One ending exactly at the cutoff is kept. Day folders newer than the cutoff day are not opened, so a misplaced expired file there is removed later. See [maximum age](RETENTION_MAX_AGE.md) and [retention selection](RETENTION_SELECTION.md).
- Per-camera Disk Usage adds up published recordings, loose `.mp4` files in the camera folder and `.mp4` files in its recording buffers. It ignores symlinks and other file types. "Unavailable" means the folders could not be fully read or a limit was exceeded. See [disk usage](DISK_USAGE.md).
- The disk ceiling check runs 5 minutes after startup and every 5 minutes after that. It stops a pass when less than 1 MiB is freed. Events for a pruned day are removed with it. If usage cannot be measured, nothing is pruned and the failure is logged. Only `.mp4` files in day folders are removed. See [filesystem usage](FILESYSTEM_USAGE.md) and [filesystem pruning](FILESYSTEM_PRUNING.md).
- Removing a camera is refused if its folder holds anything other than published recordings or empty staging folders.

## Exports

For Copy exports the server widens the range by up to 30 seconds at each end to reach a safe cut. If it cannot, create returns 422. See [export rendering](EXPORT_RENDERING.md) and [large exports](LARGE_MEDIA_EXPORTS.md).

## Events

- Each event that starts a clip records a fixed 30-second lead-in and notes how much was available (`lead_in`: full, partial or none; partial is normal). See [lead-in](EVENT_LEAD_IN.md) and [follow-on clips](EVENT_FOLLOW_ON.md).
- Interrupted events can leave staging files. SimpleNVR does not recover or expire them automatically.
- MQTT: see [MQTT events](MQTT_EVENTS.md).
