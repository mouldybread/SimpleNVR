# Issue #54: hairline gaps at chunk boundaries

Head branch: `fix/timeline-chunk-gaps`. Each batch gets its own branch `fix/timeline-chunk-gaps-bN-<topic>` and is merged back into the head branch. The head branch merges to `main` last. Related: #53 (in-progress recordings).

## Status

| Batch | State |
|---|---|
| B0 measure and read | Done, PR #76. Findings in `issue-54-b0-findings.md` |
| B1 tests pinning current behaviour | Done, PR #77 (Go export plan and stamped-name tests) |
| B2a timeline drawing | Done, PR #78 |
| B2b playback roll-over | Done, PR #80 |
| B4a plan and segmenter measurement | Done, PR #82 |
| B4b segmenter session core | Next, branch `fix/timeline-chunk-gaps-b4b-segmenter` |
| B4c wire into the recorder, watchdog, health | After B4b |
| B4d crash recovery and restart tests | After B4c |
| B3 export consistency | After B4 |
| B5 docs and cleanup | Last |

The frontend gap-drawing tests planned for B1 moved into B2a (`timeline-segment-join.cjs`) and B2b (`playback-continuation.cjs`) and `playback-failures.cjs`.

## What the code and measurements show

- The timeline, playback and exports read stamped names with one-second resolution. Start is truncated and end rounded up, so names can show an overlap of up to 1 s, a clean join, or a gap of at least 1 s. They cannot show a gap under a second, so a tolerance under 1 s has nothing to act on.
- `recordSegment` runs one FFmpeg per 600 s chunk (`runContinuousRecorder` passes 600). The stamped start is taken before FFmpeg launches and the end after it exits, so the RTSP connect and first-keyframe wait sit inside the next file's name span with no media in it.
- Content inside a file is probably shifted later than its name suggests by up to the launch delay. This is inferred from the code and has not been measured.
- The event-mode prebuffer (`segmentBuffer`) already runs one long-lived FFmpeg with the segment muxer, `-reset_timestamps 1`, `-strftime 1` and a CSV segment list on `pipe:1`, with a nonce, `discardUnclosed` and a 5 s restart wait. B4 reuses that pattern.
- `recoverBeforeStartup` calls `recoverStampedCameraTemps` on each camera's root directory. If the segmenter writes root-level `<start>_<label>.mp4.tmp` files like `recordSegment` does, an open file left by a crash is handled by the existing startup recovery.
- Tests already fake FFmpeg and ffprobe with `installRecoveryContractTools`. The segmenter is tested the same way.

### Measurements (synthetic camera, PR #82)
Media gap between consecutive files, min / median / max, seconds, 10 s chunks:

| Keyframe interval | One FFmpeg per chunk | One segment-muxer FFmpeg |
|---|---|---|
| 1 s | 0.24 / 0.62 / 0.96 | 0.000 |
| 2 s | 0.24 / 1.74 / 1.96 | 0.000 |
| 4 s | 0.12 / 1.96 / 3.80 | 0.000 |

- The per-chunk gap equals the launch-to-first-frame wait (0.20 to 3.76 s). The process gap was 0.
- Segment-muxer files cut at the next keyframe, so lengths ranged 7.999 to 12 s at a 4 s keyframe interval against a 10 s target.
- The validate and publish proxy (ffprobe, fsync, rename) took about 0.03 s per file. Real publication also takes the media lease, which was not measured.
- Earlier B0 per-chunk measurements, before publish time: 1 s keyframes 0.16 / 0.76 / 1.04 s, 2 s 0.12 / 0.40 / 2.00 s, 4 s 0.24 / 2.08 / 3.92 s.

## Batches

### B2: Timeline drawing and playback roll-over (short term, done)
- B2a: `joinTimelineSegments` and `TIMELINE_JOIN_GAP_MS = 5000` in `playback-canvas.js`. Chunks that meet, overlap or are at most 5 s apart draw as one block.
- B2b: `attachSingleCameraContinuation` rolls over to the one later chunk of the same camera that starts no more than 5 s after this one ends, resuming at the later of this end and the next start.
- The 5 s limit stays for recordings already on disk. It can be lowered for new recordings after B4.

### B4: Replace the per-chunk recorder (decided: on for everyone)
Decision: `recordSegment` is replaced outright by one long-lived segment-muxer process per camera. There is no setting and no old path kept. Because there is no fallback, the items below are release criteria, not extras.

Release criteria:
- A hang watchdog. Today a per-chunk deadline (`durationSeconds + 5`) kills a hung FFmpeg. The segmenter must kill and restart the process if no file closes within the segment time plus a grace period, and should set RTSP timeouts.
- Health updates per published segment. `runContinuousRecorder` only learns the outcome when the attempt returns, so the segmenter clears or sets the camera notice itself and classifies the exit with `continuousAttemptOutcome`.
- Restart after a crash or exit, with the existing 5 s wait, and a log line that never includes the RTSP URL.
- Publication never blocks the pipe reader: a worker validates and publishes each file with `publishStampedRecordingLeased` while FFmpeg keeps writing.
- Crash and shutdown: a clean stop closes the open file and publishes it. A kill leaves a root-level `.mp4.tmp` that startup recovery handles.
- Names from the muxer: stamped start from the segment's strftime time, end from the CSV media duration.
- Tests with a fake FFmpeg for: normal rotation, a hung process, an exit mid-file, publication failure, storage full, and shutdown during an open file.
- A measurement run showing media gaps stay near 0 s with the real recorder code, not only the script.

Sub-batches:
1. B4b: segmenter session core with no wiring: CSV reader, stamp derivation, publish worker queue. Unit tests with a fake CSV and fake publish.
2. B4c: wire into `recordCamera` and `runContinuousRecorder`, replacing `recordSegment`. Watchdog, health, restart. Update the tests that use the `recordSegment` signature (`recording_stamp_producers_test.go`, `runtime_storage_failure_test.go`, `continuous_recording_health_test.go`).
3. B4d: crash recovery, shutdown and restart tests, then lower the tolerance for new recordings.

Open risks: with `-c copy` the cut waits for a keyframe, so chunk length varies by up to a GOP; the first restart after a camera drop still leaves a real gap; whether to keep the input `-fflags` used today (`+genpts+igndts+ignidx+discardcorrupt`) needs checking against real cameras.

#53 note: one process means there is always an open file. Fragmented MP4 through the segment format options could make an open file playable later. That is out of scope for B4.

### B3: Export consistency (after B4)
Decide with real post-B4 behaviour: exports either tolerate the same limit as the timeline or keep refusing. Update `export-ui.js` message, README and `docs/LARGE_MEDIA_EXPORTS.md` to match. Until then exports return 409 for any name gap or overlap, including the 1 s overlaps that stamped names can produce.

### B5: Docs and cleanup
- Update `README.md`, `docs/RECORDING_LAYOUT.md` and `docs/DEVELOPMENT.md`.
- Remove or archive this plan.

## Open decisions
- Whether B4 lands in #72 or as its own PR after it.
- What the join limit becomes for new recordings after B4.
- Export policy (B3).
