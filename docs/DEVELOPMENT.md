# Development

Notes for people building, testing or changing SimpleNVR. Users do not need this page.

## Run from source

Native builds and tests require Linux. Recording publication uses `renameat2` with no-replace semantics, and media tools reopen pinned descriptors through `/proc/self/fd`. On macOS or Windows, develop inside a Linux container or VM, or use WSL 2 on Windows. Run the commands inside Linux from the repository root so the server can find its templates and static files.

Use Go 1.26, FFmpeg (including `ffmpeg` and `ffprobe` with libx264 and AAC support for the media fixtures) and Node.js (CI uses 22 for frontend tests). Put the tools on `PATH` in the development environment.

```sh
go run ./cmd/simplenvr
go vet ./...
go test -race ./cmd/simplenvr
TZ=UTC node tests/frontend/<name>.cjs
```

`TestFrontend` runs every file in `tests/frontend` in `UTC`, `Asia/Hong_Kong` and `America/Chicago`. A new file needs no entry anywhere; a name ending in `-fixture.cjs` marks a helper that is not run on its own.

Python acceptance helper tests: `python3 -m unittest discover -s tests/acceptance`

Browser acceptance runs are separate from the Node tests. They require Python 3, Playwright and the browser selected by the workflow. For example, safety CI uses `python3 -m pip install 'playwright==1.56.0'` and `python3 -m playwright install --with-deps chrome`. The Firefox workflow uses `firefox` instead. Runtime container checks also require Docker.

## Build an image

Use the `Dockerfile` in the repository root:

```sh
docker build -t simplenvr .
```

The image keeps the web files in `/app/web/templates` and `/app/web/static`, with `WORKDIR /app`. `Dockerfile.dev` uses `air` to rebuild on change (see `.air.toml`).

To test unreleased code, point a development copy of the Compose file at the local `simplenvr` image built above and use separate scratch directories. The example defaults to the registry's stable `latest` image. The [release workflow](../.github/workflows/docker-publish.yml) moves that tag only when the version matches GitHub's Latest release. A tag push alone does not make a pre-release stable.

## Layout

- `cmd/simplenvr/`: server Go code and Go tests
- `internal/esphome/`: ESPHome native API server
- `web/templates/`, `web/static/`: HTML and static files
- `tests/frontend/`: Node tests
- `tests/acceptance/`: Python helpers and shell acceptance scripts
- `tests/firefox/`: Playwright Firefox playback scenarios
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
| `NVR_EXPORT_COPY_MAX_EXTENSION` | Farthest a Copy export may move a cut to reach a safe keyframe, per end. A Go duration from `1s` to `10m`. Default `30s`. Anything else stops startup. |
| `SIMPLENVR_MIN_FREE_BYTES` | Refuse new recording when free space is below this. Off when unset or 0. Cameras refused at startup show the reason in the camera list and are tried again every 30 seconds. |
| `SIMPLENVR_MAX_EVENT_STAGING_BYTES`, `SIMPLENVR_MAX_EVENT_STAGING_DIRS` | Refuse a new event clip for a camera once its kept event working files in `temp/` reach this many bytes or folders. Off when unset or 0. A value that is not a whole number stops event admission with an error. |
| `SIMPLENVR_RECORDING_FORMAT`, `SIMPLENVR_SEGMENT_SECONDS` | Recording file format and length. See the [README](../README.md#recording-settings-optional). |
| `SIMPLENVR_STATS`, `SIMPLENVR_STATS_DIR`, `SIMPLENVR_STATS_INTERVAL` | Resource statistics. See the [README](../README.md#monitoring-resource-use-optional). |
| `SIMPLENVR_ESPHOME_ALLOW_PLAINTEXT`, `SIMPLENVR_ESPHOME_DISABLE_MDNS` | ESPHome test switches. See [ESPHome](ESPHOME.md). |
| `NVR_AUTH_FILE` | Path of the login file. |

## Files SimpleNVR writes

- `/recordings/cameras.json`: cameras and events
- `/recordings/.auth/credentials.json`: login and event token hash
- `/recordings/.auth/settings.json`: session timeouts. If it is damaged or out of range, SimpleNVR refuses to start until you fix or delete it.
- `/recordings/mqtt.json`: MQTT settings (mode 0600, password never shown)
- `/recordings/.auth/esphome.json`: ESPHome encryption key, next to the login file. The on/off setting is kept in `cameras.json`.
- `/certs/cert.pem` and `/certs/key.pem`: TLS certificate, created on first start if missing. At startup a certificate that SimpleNVR made itself is renewed with the same key once it has less than 30 days left (`renewOwnCertificate` in `tls_certificate.go`). If that fails, the old one stays in use and the log says so.

### Event history save costs

SimpleNVR writes compact JSON with a trailing newline to `cameras.json`. Older indented files still load. Saves remain synchronous and serialized: the writer validates both the new document and the existing primary, then backs up the previous primary byte for byte before replacing it. The first backup after an upgrade can therefore still be indented. Format a copy for manual inspection rather than editing the live file.

Run `go test ./cmd/simplenvr -run ^$ -bench BenchmarkEventPersistence -benchmem -benchtime=3x -count=2` from the repository root. Each case seeds a temporary primary with the same synthetic history used for every timed save. The write metric adds the primary and backup payload lengths, not filesystem overhead. These Linux/amd64 results compare indented and compact saves across two runs:

| Events | Written bytes/save, indented | Written bytes/save, compact | Allocated MB/save, indented | Allocated MB/save, compact |
| ---: | ---: | ---: | ---: | ---: |
| 100 | 45,594 | 33,954 | 0.33 to 0.35 | 0.27 to 0.30 |
| 1,000 | 454,194 | 338,154 | 3.38 | 2.80 to 2.98 |
| 10,000 | 4,540,194 | 3,380,154 | 41.90 | 28.70 |

The fixture writes about 26% fewer bytes, but allocation counts barely change (about 80,200 at 10,000 events). Saves still process the entire history. At 10,000 events the observed time fell from 283 to 296 ms per save to 227 to 266 ms; smaller cases had overlapping timings. Storage latency and host load vary, so use bytes and allocations rather than a fixed latency target.

## How recordings are found

Recordings are stored as `/recordings/<camera>/<YYYYMMDD>/<start>_E<end>_<label>.mp4`. The folder and file name use UTC. A recording cut short ends in `_partial.mp4`. A recording that crosses midnight stays in the folder of its start day. See [recording layout](RECORDING_LAYOUT.md).

- The timeline and exports choose recordings by file name, not by opening the file. A recording is included when it starts before the end of the range and ends after its start. A wrongly named file gives a wrong range, not an error.
- Files with invalid names are left out and counted.
- A correctly named file that is empty, not a regular file or missing makes an export or download fail. The timeline leaves it out and shows a gap, with a warning.
- If a folder cannot be read fully within its limits, the request fails with 503 or 504 instead of returning less.
- Recordings left directly in a camera folder (not in a day folder) are not shown or exported. The one exception is the open `.mp4.tmp` file of a continuous recording, which sits there until it is published. A leftover `.mp4.tmp` file that recovery cannot publish expires with the camera's retention or the disk limit (`recording_temp_expiry.go`); see [retention](RETENTION_MAX_AGE.md#unfinished-recordings).

## Continuous recording

`recordContinuousSession` runs one FFmpeg segment muxer per continuous camera. It replaced the old one-process-per-chunk recorder outright. There is no setting and no fallback. See [recording layout](RECORDING_LAYOUT.md#continuous-recording) for the file lifecycle.

- Segments are 600 seconds by default (`SIMPLENVR_SEGMENT_SECONDS`). With `-c copy` a cut waits for the next keyframe, so a file is up to one keyframe interval longer than that.
- FFmpeg is given explicit maps (`0:v:0` and an optional `0:a:0`). It cannot pick streams for an output named `*.mp4.tmp` and exits with code 234 ("Output file does not contain any stream") if it has to. A fake FFmpeg in a unit test cannot show this, only a real one.
- A worker publishes closed files, so the segment list pipe never blocks. If its queue is full the file stays on disk for startup recovery.
- Names are stamped by `anchoredAt` in `continuous_segments.go`, not from the second in the temporary file name. A segment ends when its row arrives from FFmpeg's segment list, which is when the muxer closed the file. It starts where the previous segment of the session ended, or, if there is none or it is more than a second away, one media length before its end. The muxer opens its first file only after FFmpeg has probed the input, so that name second can be several seconds late; that made the first boundary look like a 2 to 4 s overlap. Anchoring to each arrival also stops camera clock drift from adding up. `notAfterOpen` then moves a file back when its row came long after its last frame, which happens when a camera goes silent.
- Both long-running FFmpeg inputs (continuous and event prebuffer) set `-timeout` (`rtspIdleTimeout`, 30 seconds). Without it a camera that loses power leaves FFmpeg reading forever. An interrupt does not end a blocked read, so the watchdog has to kill FFmpeg, and a killed `faststart` file is lost.
- Tests: `continuous_recovery_test.go` covers startup recovery, failed validation and a killed FFmpeg. `continuous_anchor_test.go` covers the stamping. `continuous_measure_test.go` measures the real recorder against a synthetic RTSP camera.
- The `issue-54-recorder-measure.yml` workflow runs that measurement in CI. Its reports give each boundary's name overlap and the wall time minus file length. The synthetic camera is a loopback, so it shows nothing about real camera clocks or packet loss.

## Retention and disk usage details

- Retention cleanup runs every 5 minutes. A recording expires only when its end is before the cutoff. One ending exactly at the cutoff is kept. Day folders newer than the cutoff day are not opened, so a misplaced expired file there is removed later. See [maximum age](RETENTION_MAX_AGE.md) and [retention selection](RETENTION_SELECTION.md).
- Per-camera Disk Usage adds up published recordings, loose `.mp4` files in the camera folder and `.mp4` files in its recording buffers. It ignores symlinks and other file types. "Unavailable" means the folders could not be fully read or a limit was exceeded. See [disk usage](DISK_USAGE.md).
- The disk ceiling check runs 5 minutes after startup and every 5 minutes after that. It pauses after a pass that freed less than 1 MiB, until space rises or as much space has been used again as that pass deleted. Events for a pruned day are removed with it. If usage cannot be measured, nothing is pruned and the failure is logged. Only `.mp4` files in day folders are removed. See [filesystem usage](FILESYSTEM_USAGE.md) and [filesystem pruning](FILESYSTEM_PRUNING.md).
- Removing a camera (`camera_deletion.go`, `camera_folder_removal.go`) deletes recordings, unfinished recordings, and all of `temp/` and `buffer/`. Anything that is already gone counts as deleted. Other entries and links are kept, entries that cannot be deleted are skipped, and both are counted and logged with the folder. The camera leaves the list in every case, and Remove All goes on with the next camera. Only shutdown ends a removal early.
- Long-running requests report to `operations.go`. `GET /api/operations` lists what is running and, for 10 minutes, how it ended. `operations.js` shows it with the other notifications (`notifications.js`) and asks every second only while something is running. These requests do not stop when the browser disconnects.

## Playback

- At the end of a file playback goes on with the next one (`playback-seek-session.js`). With one camera that is the only later file that starts within 5 seconds of the end.
- With several cameras each one moves on alone (`continuePlaybackCells`). They share one clock, the position of the camera that is furthest on, and a camera takes that position when it loads its next file. A camera without a recording there shows the message and joins again at its next recording. Playback stops when no camera has a recording within 5 seconds. A camera whose file is still opening counts as playing.
- Near a growing recording's head, the cameras seek to one absolute time, ten seconds behind the earliest playable snapshot end where shared coverage allows. The target never precedes a participating file's start. Late snapshots catch up to the running clock when ready, without pausing other cameras or continuously correcting playback.
- A file that is still being written is served as a finished MP4 of its complete fragments (`open_recording_snapshot.go`). Its header is given the full length (`mehd`) and an index (`sidx`). Firefox needs the first: without it, it knows only the length of what it has downloaded, and a seek beyond that starts at the beginning of the file.
- Loading a day also asks for the files being written, so a seek made right after it (a click on an event) finds them.
- Multi-camera continuation indexes start-sorted intervals by camera, with prefix maximum ends to preserve overlaps. In-place timeline merges and open snapshot changes invalidate the index. The page shares one bounded split plan between initial loads and refreshes (see [recording layout](RECORDING_LAYOUT.md)).
- Event list validators cover the process epoch, history revision and camera filter. Every change to the event history must advance the revision under the same lock. A matching request returns 304 before copying, sorting or encoding. The event log and marker poll share the accepted full list, not a day-specific subset.
- Tests: `tests/frontend/multi-camera-continuation.cjs`, and the `seek`, `empty` and `multi` scenarios of `tests/firefox/run.py` in a real browser.
- Run the near-head scenario alone with `python3 tests/firefox/warm_sync.py` (Playwright Firefox and FFmpeg with libx264). It generates two fragmented snapshots locally and delays one until the first camera advances. The visible positions must keep advancing within half a second of each other.

## Exports

For Copy exports the server widens the range by up to the Copy extension limit (30 seconds by default) at each end to reach a safe cut. If it cannot, create returns 422. See [export rendering](EXPORT_RENDERING.md) and [large exports](LARGE_MEDIA_EXPORTS.md).

Between recordings the planner (`buildExportPlan` in `export_plan.go`) joins instead of refusing: an overlap of up to 1 second is accepted silently, a longer overlap keeps both recordings whole, a recording inside another is left out, and a gap is skipped. Each repair other than the rounding overlap is logged when the export renders, and a direct download sets `X-Export-Plan-Notes` to the number of them. The first and last instants of the range must be inside recordings, or the create returns 409 with `X-Export-Plan-Status: gap`. The finished output must match the joined footage to within 2.25 seconds, with a tighter 0.1 second check for a single trimmed Copy clip. See [export modes](EXPORT_API_MODES.md#gaps-and-overlaps-between-recordings).

## Events

- Each event that starts a clip records a fixed 30-second lead-in and notes how much was available (`lead_in`: full, partial or none; partial is normal). See [lead-in](EVENT_LEAD_IN.md) and [follow-on clips](EVENT_FOLLOW_ON.md).
- An event's staging files in `temp/` are deleted after its clip is published, if the clip contains every video frame of every input, in order, and enough sound (`checkEventClipComplete` in `event_staging_cleanup.go`). They are kept if the capture or assembly failed, the clip is partial or not published, the recorder stopped first, or the comparison failed. The log then says `Working files are kept` or `Retained event staging`. Kept files expire like recordings: the retention cleanup deletes a staging folder once all its files are older than the camera's retention (`event_staging_expiry.go`). The disk limit deletes them with the day they were last written, also with retention 0 (`deleteLeftoversBefore` in `recording_temp_expiry.go`). A folder with any other file in it is never deleted.
- A capture that fails or is stopped goes to `publishInterruptedEvent` (`event_interrupted.go`), which publishes the footage there is as a partial clip. See [interrupted events](EVENT_LEAD_IN.md#interrupted-events).
- The prebuffer segments in `buffer/` belong to the running recorder. They are deleted when it stops, when FFmpeg ends (the unfinished segment) and at startup (`clearPrebuffer` in `prebuffer_storage.go`). Segments that an event uses are linked into its staging folder first, so the event keeps them.
- Staging folders that already exist at startup are checked once, starting 30 seconds after the start (`cleanEventLeftovers` in `event_staging_leftovers.go`). This covers earlier versions, which kept every event's files, and a stop between publication and deletion. A folder whose event never got a clip is published as a partial clip (`recoverInterruptedEvent` in `event_interrupted.go`), unless a file with the event's ID already exists. A folder is deleted only if its manifest says the clip was published whole and the same comparison passes. If that clip no longer exists, it was removed by its age, the disk limit or the user, whichever came first, and the folder is deleted without a comparison. One log line per camera, starting with `Old event working files for camera`, gives the counts.
- MQTT: see [MQTT events](MQTT_EVENTS.md).
