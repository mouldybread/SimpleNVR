# Spec: long-term resource instrumentation (stats)

Status: decisions confirmed by the owner on 2026-12-18. This document is the first commit of the integration PR for the work. Each checkpoint below is built on its own branch cut from `feat/stats-instrumentation`, opened as a PR back into it and squash merged. When all checkpoints are merged and the required checks pass, `feat/stats-instrumentation` is merged into `main`. ST1 to ST4 are built. ST5 is open as a pull request and has not run yet; its section describes what it does.

## Goal

An optional sampler inside SimpleNVR that answers three questions over weeks and months:

1. Is the disk being thrashed? Reads and writes, how much, and whether work is stalling on I/O.
2. Are RAM and CPU use acceptable, and are they stable or creeping up?
3. Is anything else drifting that would hurt recording (free space, recorder restarts, publish delays)?

It is turned on by one variable in the compose file, saves to a stats folder inside the recordings folder, and writes a daily summary. When it is off, nothing runs and nothing is read.

## Decisions

Confirmed by the owner:

- At most 120 daily summaries are kept. When a new day is written and there are more than 120, the oldest are deleted. `history.csv` is trimmed to the same last 120 days.
- The day boundary is UTC midnight, the same as the recording day folders.
- The stats folder is inside the recordings folder, so no new mount is needed: `SIMPLENVR_STATS_DIR` defaults to `/recordings/.stats`.
- Thresholds only mark a day ok or warn in the summary. There are no alerts, no notifications and no change to recorder behaviour.
- The sample interval is 60 seconds by default.
- Raw samples are kept only as long as they are needed to build the summary: a day's raw file is deleted once its daily summary and history row are written. Today's file stays. A safety cap of 3 days deletes a raw file even if its summary keeps failing, so a stuck day cannot fill the disk. There is no setting for this.
- The switch is `SIMPLENVR_STATS=1`, off by default.

Set by this spec, not changed by the owner:

- Switch: `SIMPLENVR_STATS=1` turns it on, the same style as the existing `SIMPLENVR_*` variables (a value of `1` means on, anything else means off).
- Interval: `SIMPLENVR_STATS_INTERVAL`, default `60s`, allowed 10s to 10m. A value that is not a duration with a unit, or is outside that range, stops the sampler from starting, logs why, and leaves the application running. `SIMPLENVR_STATS_DIR`, when set, must be an absolute path, with the same result if it is not.
- Counters are stored as per-interval deltas, not running totals, so an app restart does not break a day.
- Failure policy: a stats failure never touches recording. Each failing source or file is logged once, and the sampler carries on. It runs once per interval, so a failure cannot spin. A panic inside a sample is recovered and logged. Nothing in the sampler blocks recording or shutdown.
- Linux only, read from `/proc` and the cgroup files. Where a file is missing the field is left empty, not zero.
- No new dependencies. Parsing uses the standard library.

### The stats folder inside recordings

The folder is `/recordings/.stats`, a hidden folder like the existing `/recordings/.auth`. Orphan cleanup already skips hidden folders. Everything else that walks or serves `/recordings` must also ignore it. Tests pin this:

- orphan cleanup leaves it alone while cleaning a visible orphan folder,
- the `/recordings/` file server returns 404 for `/recordings/.stats/...`,
- the timeline, disk usage, export planning, retention and the filesystem pruner open only registered camera folders and never list the recordings root, so they cannot reach it.

Because the folder is on the recordings dataset, the sampler's own writes share the disk it is measuring. They are tiny (see Files) and ST5 measures them.

## Baselines for this installation

Input from the owner: 4 cameras recording at about 4,097 kbps each (a fifth camera may be added later). Recording is in 10-minute chunks, with stream copy (no transcoding).

One Mbps is 10.8 GB per day and 3.94 TB per year.

| Item | 4 cameras | 5 cameras |
|---|---|---|
| Total camera bitrate | 16.39 Mbps (2.05 MB/s) | 20.49 Mbps (2.56 MB/s) |
| Recorded per day | about 177 GB | about 221 GB |
| Recorded per year | about 64.6 TB | about 80.7 TB |
| Chunk size (10 min per camera) | about 307 MB | about 307 MB |
| Files published per day | 576 | 720 |
| Same, if every finished file is written twice (faststart rewrite) | about 354 GB per day, 129 TB per year | about 442 GB per day, 161 TB per year |

What these mean:

- The load is sequential and small. 576 publishes a day is one every 2.5 minutes. The disk should be nowhere near its IOPS or throughput limit, so any sustained I/O pressure is a sign of a problem, not normal load.
- Surveillance drives are rated at about 180 TB per year (550 TB per year for the Pro and AI lines). Against 180 TB per year, 4 cameras use about 36 percent if each byte is written once, and about 72 percent if the faststart rewrite doubles writes. 5 cameras with the rewrite would use about 90 percent of one drive's rating. Whether that matters depends on the pool layout and drive models, which are not known here.
- The recorder keeps `movflags=+faststart`, which makes FFmpeg rewrite each finished file to move the index to the front. The recorder plan (docs/plans/issue-54-timeline-chunk-gaps.md, B4e) records that this rewrite has not been measured with the segment muxer. This work will measure it on the real system. Removing faststart is a separate decision and is out of scope here.
- Event-mode cameras keep a rolling pre-record buffer on disk, which adds writes and deletes of its own. Cameras that are not in event mode do not.

The figures above for camera bitrate come from the owner. Bitrate-per-day arithmetic is `Mbps x 86,400 / 8`. Published rules of thumb for 1080p H.264 are about 4 Mbps and about 43 GB per day per camera, which this installation matches.

## What is measured

Every interval, one sample is taken. Fields are named as they appear in the raw file.

### Disk I/O

| Field | Source | Notes |
|---|---|---|
| io_wchar, io_rchar | `/proc/self/io` plus live other processes | Bytes passed to write and read calls, including reads served from page cache. Primary numbers on every filesystem. |
| io_syscw, io_syscr | same | Write and read call counts. A rise in calls with flat bytes means many small writes. |
| io_write_bytes, io_read_bytes | same | Bytes sent to or fetched from the storage layer. Accurate for block-backed filesystems only. Best-effort on ZFS, so never the only evidence. |
| io_cancelled_write_bytes | same | Writes dropped before reaching disk. |
| cg_io_rbytes, cg_io_wbytes | cgroup `io.stat`, summed over devices | Left empty if the file is absent or has no device lines. It may be empty or incomplete on ZFS; the first real run shows which. |

`/proc/<pid>/io` for a process includes the I/O of its children that have exited and been waited for. So each sample adds the app process (which already contains every finished FFmpeg and ffprobe) and the other live processes. That avoids counting a child twice. The split between the app and the live processes is recorded, because exited children are folded into the app figure.

### Stall and thrash signals

| Field | Source | Notes |
|---|---|---|
| psi_io_some_avg10, avg60, avg300 and psi_io_full_avg60 | cgroup `io.pressure`, else `/proc/pressure/io` | Share of time work was stalled waiting for I/O. The best direct thrash signal. |
| psi_mem_some_avg60 | `memory.pressure` | Memory stall. |
| psi_cpu_some_avg60 | `cpu.pressure` | CPU stall. |
| cg_mem_file_dirty, cg_mem_file_writeback | cgroup `memory.stat` | Data waiting to be written. A growing backlog means the disk is not keeping up. |
| pub_ms_p50, pub_ms_p95, pub_ms_max | app counter | Time for validate, fsync and rename of one finished file. PR #82 measured about 0.03 s on a CI runner, so a real disk will be higher. |
| pub_count, pub_bytes, pub_failed | app counter | Files and bytes published and failed. |
| pub_queue_refused, pub_queue_max | app counter | Times the publish queue was full, and its highest depth. |

### CPU and memory

| Field | Source | Notes |
|---|---|---|
| cg_cpu_usec | cgroup `cpu.stat` usage_usec | Delta per interval. Average cores = delta divided by interval. |
| cg_cpu_throttled_usec, cg_cpu_nr_throttled | `cpu.stat` | Non-zero only if a CPU limit is set. |
| cg_mem_current | `memory.current` | Includes page cache and tmpfs. Rises by design, so it is not a leak signal. |
| cg_mem_anon | `memory.stat` | Memory the processes actually hold. The number to trend. |
| cg_mem_peak | `memory.peak` | Where the kernel provides it. |
| cg_oom_kill | `memory.events` | Any value above 0 is a failure. |
| go_heap_inuse, go_heap_objects | `runtime.ReadMemStats` | App heap. It stops the world for a very short time, once per interval. |
| go_goroutines | `runtime.NumGoroutine` | Should be steady. Growth means a leak. |
| go_gc_cycles, go_gc_pause_ns | `runtime.ReadMemStats` | Delta per interval. |
| fds_open, fds_limit | `/proc/self/fd`, `/proc/self/limits` | One FFmpeg per camera plus files in flight. The count includes the descriptor used to list the folder, so it is one too high. |

### Network and storage

| Field | Source | Notes |
|---|---|---|
| net_rx_bytes, net_tx_bytes | `/proc/net/dev`, all interfaces except `lo` | Camera ingest through go2rtc plus web traffic. This is the self-calibrating baseline: disk writes should track ingest, whatever the bitrates are. |
| fs_free_bytes, fs_used_pct, fs_inodes_free | statfs of `/recordings` | `fs_used_pct` is the same figure the filesystem pruner and ceiling use. If it cannot be read, the sampler's own df-style figure (used over used plus available) is written instead. |
| pruned_files, pruned_bytes | app counter | What the pruner removed. Age-based retention and manual deletion are not counted. |
| recorder_restarts, watchdog_stalls | app counter | Per interval, with the camera id in the raw file only if non-zero. |
| http_timeline_ms_p95, http_export_ms_p95 | app counter | Timeline requests, and the planning step of export requests. They scan directories, so they show metadata read cost. |

### Derived values in the daily summary

- write_amplification = sum of io_wchar divided by sum of net_rx_bytes. Expected about 1.0 if each byte is written once, about 2.0 with the faststart rewrite.
- ingest_ratio = sum of pub_bytes divided by sum of net_rx_bytes. Expected a little under 1.0. A falling ratio means data arrives and is not being stored.
- avg_cores = sum of cg_cpu_usec divided by seconds in the day, divided by 1,000,000.
- app_starts = the number of gaps of more than 3 intervals between neighbouring samples. A restart or stall shorter than that is not counted.

## Thresholds

These are starting points. They are my estimates, not measurements, and they are replaced by the measured baseline after the first week (see Calibration). Each threshold lives in one table in the code so it can be changed in one place. A threshold only sets a day's status to warn; nothing is sent anywhere.

| Metric | Expected here | Warn when |
|---|---|---|
| net_rx_bytes per day | about 177 GB (4 cameras) | more than 25 percent from the 7-day median (needs 3 earlier days) |
| write_amplification | about 1.0, or about 2.0 with faststart | above 2.5 |
| ingest_ratio | 0.95 to 1.0 | below 0.9 |
| pub_ms_p95 | well under 1 s | above 1 s |
| pub_failed, pub_queue_refused, cg_oom_kill | 0 | any |
| psi_io_some_avg60 (day average of the 5-minute peaks) | near 0 | sustained above 20 percent |
| psi_io_full_avg60 | near 0 | above 2 percent |
| cg_mem_file_dirty | small, bounded | grows through the whole day |
| go_heap_inuse, end of day against start | flat | above 1.5 times for 3 days running |
| go_goroutines | flat | above 1.5 times the 7-day median |
| avg_cores | low (stream copy) | above 2 times the 7-day median |
| recorder_restarts | 0 to a few per camera | above 10 per camera per day |
| fds_open | well under the limit | above 70 percent of the limit |
| fs_used_pct | below the ceiling | at or above the ceiling for 3 days running |

The filesystem rule uses a margin of 0 on purpose. The filesystem pruner starts deleting 2 points below the ceiling and then holds usage near that line, so a 2-point margin would warn every day on a healthy full disk. Three days at or above the ceiling itself means pruning is not holding.

CPU has no sourced per-stream figure. Stream copy skips decoding and encoding, so it is expected to be low, and the first week sets the real number.

## Files

```
/recordings/.stats/
  raw/YYYYMMDD.csv        one line per interval, deleted once its summary is written
  daily/YYYYMMDD.json     one per day, at most 120 kept
  history.csv             one line per day, last 120 days, for plotting
  state.json              last written day and app start time, so a gap is detected
```

- Raw file: a header line, then one line per sample, UTC timestamps, deltas for counters, gauges as they are. About 1,440 lines a day, roughly 0.5 MB. Written with an append and no fsync. A power cut loses at most the last few samples. Only today's file and any earlier day not yet summarised exist, and never more than 3 days.
- Daily summary: JSON with `date`, `samples`, `expected_samples`, `app_starts`, then for each metric min, mean, p95 and max, then the derived values, then a `status` of `ok` or `warn` and a list of the warnings with the metric, value and threshold. Written to a temporary file and renamed, so it is never half written. About 4 KB.
- history.csv: one line per day with the key figures (`date`, `status`, `samples`, `net_rx_bytes`, `io_wchar_bytes`, `write_amplification`, `avg_cores`, `mem_anon_max`, `pub_ms_p95`, `psi_io_some_avg60_max`, `warnings`). A figure that was not available is an empty field. Rewritten through a temporary file when it is trimmed.
- Total size is bounded: up to 3 raw days at about 0.5 MB, plus 120 summaries at about 4 KB, is under 3 MB. Writes are about 1 KB a minute, which is under 0.1 percent of the recording write rate; ST5 measures it.

## Design

- Files in `cmd/simplenvr/`: `stats_collect_*.go` (the readers), `stats_counters.go` and the hook calls (the app counters), `stats_files.go` (raw file and state), `stats_summary.go` (daily summary, thresholds, history), `stats_sampler.go` (the loop and rollover) and `stats_config.go` (the variables). Identifiers carry a `resStat` prefix so they cannot collide with the many existing names in package main.
- Collectors take their root path as an argument (`/proc`, `/sys/fs/cgroup`), so tests run against fixture folders. They return a struct with an empty marker for fields they could not read.
- Counters are atomic and kept in one package-level value that is nil when stats are off. Every hook is a one-line call that returns at once when the value is nil, so the disabled path costs one pointer check.
- One goroutine, started from startup only when the switch is on, stopped on shutdown through the same context the other workers use. Stopping ends the loop and writes nothing more. Today's raw file stays and is continued after a restart.
- Rollover: on the first sample after UTC midnight, build a summary for each earlier day that still has a raw file, write the daily file and the history row, trim to 120, then delete that day's raw file. At start the same pass runs, so a stop across midnight loses nothing.
- Hook points: the publish step (`publishStampedRecordingLeased`), the pruner, the recorder retry loop, the recorder watchdog, the publish queue in `continuous_segments.go`, and the HTTP timeline and export handlers.
- Process list: all processes are the container's own (the compose file uses `init: true`), so `/proc` shows only this app, its init, FFmpeg and ffprobe. Other live processes are read by listing `/proc` and skipping the app.

## Compose and README

No new mount, no new `mkdir` and no new `chown`: the stats folder is created by the app inside the existing recordings mount.

`docs/compose/compose.yaml` gets, commented out by default:

```
      # Optional. Save resource statistics (disk I/O, CPU, memory) to /recordings/.stats. Off by default.
      # SIMPLENVR_STATS: "1"
      # SIMPLENVR_STATS_DIR: /recordings/.stats   # an absolute path; inside /recordings needs no new mount
      # SIMPLENVR_STATS_INTERVAL: 60s             # time between samples, 10s to 10m
```

The README gets a short Monitoring section: what it records, where the files are, how to read `history.csv`, and the thresholds table.

## Checkpoints

Branch names: `feat/stats-instrumentation-st1-collectors`, `-st2-counters`, `-st3c-sampler` (the ST3 work was built in parts; the last one holds the sampler), `-st4-docs`, `-st5-acceptance`. Each is cut from `feat/stats-instrumentation` (ST4 was cut from the ST3 branch while that was still open), opened as a PR back into it and squash merged, in order.

### ST1: collectors (no behaviour change)

- Parsers and readers for `/proc/<pid>/io`, the other live processes, `/proc/net/dev`, `/proc/self/limits`, `/proc/self/fd`, cgroup `cpu.stat`, `memory.current`, `memory.stat`, `memory.peak`, `memory.events`, `io.stat`, the pressure files, and the Go runtime figures. Nothing starts them yet and nothing calls them from the app.
- Tests: fixtures for cgroup v2, a cgroup v1 or missing tree (fields empty), a ZFS-like `/proc/<pid>/io` with `write_bytes: 0` and non-zero `wchar`, a child that disappears between listing and reading, a malformed file, and a very large counter.
- Risks: field names differ between kernels; `memory.peak` is missing on older kernels; permission errors on another user's `/proc/<pid>/io`.

### ST2: app counters and hooks

- `stats_counters.go` and the hook calls in the publish step, the pruner, the recorder loop and the HTTP handlers.
- Tests: every hook is a no-op when stats are off (no allocation, no goroutine); counters are correct under concurrent use; percentiles are right on known inputs.
- Risks: touching the recorder and pruner. Each hook is one line that cannot fail or block, and the diff to those files is reviewed line by line.

### ST3: sampler, raw file, daily summary

- The loop, the raw writer, the summary and history writers, rollover, retention (raw files deleted once summarised with a 3-day cap, 120 summaries), the threshold table, start and stop.
- Tests with a fake clock: midnight rollover, an app restart mid-day, a day left over from before a start, a raw file that cannot be summarised (kept for a retry, then removed by the cap), a missing source, a panic in a sample, a corrupt state file, trimming to 120 summaries and 120 history lines, the summary values on a known raw file.
- Tests that `/recordings/.stats` is ignored by orphan cleanup and not served by the file server.
- Risks: the day boundary, and any scanner that does not skip hidden folders.

### ST4: switch, compose and docs

- Variable parsing and validation (bad values refuse to start the sampler, not the app, and log why), the compose and README changes, and the spec brought in line with what ST3 built.
- Tests: the variable table; the compose file has the stats lines commented out and the existing lines untouched; the README names every variable; the spec describes no setting that does not exist.

### ST5: acceptance and overhead

Both parts run in a separate workflow, `.github/workflows/stats-acceptance.yml`. It runs on pull requests that touch `cmd/simplenvr/stats_*.go`, the script or the workflow, and by hand. It is not one of the required checks.

The overhead test, `cmd/simplenvr/stats_overhead_test.go`, runs only when `SIMPLENVR_STATS_OVERHEAD=1`:

- It runs the real sampler tick 300 times against the machine's own `/proc` and cgroup files, writing to a temporary folder, with the clock set so the run cannot cross midnight.
- It reports CPU per tick, wall time per tick, the size of a raw row and of the state file, and bytes written per minute at the default 60 second interval.
- It fails at 0.5 percent of one core or more, and at 2,048 bytes a minute or more (twice the 1 KB target, so the target is reported but not enforced).
- It does not measure memory. The container run reports the cgroup anon figure when the runner provides it.

The container run, `scripts/ci/stats-acceptance.py`:

- It starts the app image twice against one synthetic RTSP camera (mediamtx and ffmpeg, 1280x720 at 4 Mbit/s) set to continuous recording, once with statistics off and once with `SIMPLENVR_STATS=1` and a 10 second interval. The GUI snapshot cameras are not used: they have recording off and a URL that does not exist.
- Both runs: bytes are written for the camera in a 120 second window, an FFmpeg recorder is running, the container never restarted, and the log has no panic.
- Statistics off: no `.stats` folder appears.
- Statistics on: the raw file gains at least 5 rows in the window, the newest row has `interval_s`, `io_wchar`, `io_rchar`, `io_syscw`, `net_rx_bytes`, `net_tx_bytes`, `go_heap_inuse`, `go_goroutines`, `fds_open`, `fds_limit`, `fs_used_pct` and `fs_free_bytes`, bytes received and written are counted, and `state.json` exists. Pressure and cgroup disk figures are reported when present but not required, because a runner kernel may not provide them.
- Start-up summary: the script writes a raw file for yesterday before the app starts. The check is that start-up turns it into `daily/YYYYMMDD.json` with a status of `ok` or `warn` and a `history.csv` row, and deletes the raw file. No test hook is added to the application. This runs the same code as the midnight rollover, but not the sample that notices the date change; the fake-clock tests in ST3 cover that.
- Overhead against statistics off: the recorded rate with statistics on must be within 30 percent of the rate with them off, and container CPU must be less than 0.05 cores higher. This is a coarse guard, because the recorder dominates and the figure is noisy. The precise limit is the overhead test.
- The recorder starts a new file about every 10 minutes and the run is shorter, so no recording file is finished and `pub_count` stays 0. The publish path is not exercised by this run.

If the sampler is over a limit, the interval default changes.

## Verification for every checkpoint

1. `go test ./...` and `go vet ./...`, plus every `tests/frontend/*.cjs` that exists on the branch, in `TZ=UTC`, `America/Chicago` and `Asia/Hong_Kong`.
2. `safety / Required checks - all must pass` on the PR.
3. Each PR body says what ran, what did not run and what is untested.
4. Because these checkpoints change Go code, every CI job except the Chrome acceptance jobs runs.

## Calibration (after merge)

1. Turn it on for 7 days with the default thresholds.
2. Read the 7 daily summaries and `history.csv`. Compare against the baseline table above: bytes per day, write amplification, average cores, peak anon memory, p95 publish time, peak io pressure.
3. Replace the placeholder thresholds with values from your measured week (a margin above the worst normal day), and write the numbers into this document.
4. Decide with the measured write amplification whether the faststart rewrite is worth keeping. That decision and any recorder change are a separate issue.

## Risks

- The stats folder is on the recordings dataset. A scanner that does not skip hidden folders could treat it as media. The tests pin the two code paths that list or serve the recordings root; the others open only registered camera folders.
- On ZFS, `write_bytes` and cgroup `io.stat` may under-report or be empty. The logical counters (`wchar`, `syscw`) always work, and the summary says which sources were available.
- Thresholds start as estimates. A wrong threshold only mislabels a day; it changes nothing else.
- PSI needs a kernel with it enabled. If it is missing the fields stay empty and the summary says so.
- Counters from a process that exits between two samples are folded into the app figure, so the app against live-process split is approximate.
- The sampler adds writes to the recordings dataset. The overhead is measured in ST5.

## Out of scope

- SMART data, drive temperature and pool health (the host reports these; the container cannot read them).
- Per-camera disk attribution and per-file I/O.
- A metrics endpoint, a dashboard, or alert delivery (email, MQTT, Home Assistant). The files are plain CSV and JSON so a later checkpoint can add one.
- Changing recorder behaviour (faststart, segment length) based on what is measured.
- Windows and macOS.
