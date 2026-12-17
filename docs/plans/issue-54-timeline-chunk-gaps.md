# Issue #54: hairline gaps at chunk boundaries

Head branch: `fix/timeline-chunk-gaps`. Each batch gets its own branch `fix/timeline-chunk-gaps-bN-<topic>` and is merged back into the head branch. The head branch merges to `main` last. Related: #53 (in-progress recordings), which must be designed together with the long-term fix.

## Status

| Batch | State |
|---|---|
| B0 measure and read | Done, PR #76. Findings in `issue-54-b0-findings.md` |
| B1 tests pinning current behaviour | Done, PR #77 (Go export plan and stamped-name tests) |
| B2a timeline drawing | Done, PR #78 |
| B2b playback roll-over | PR #80 |
| B4 recorder fix | Next. See below |
| B3 export consistency | After B4 |
| B5 docs and cleanup | Last |

The frontend gap-drawing tests planned for B1 moved into B2a (`timeline-segment-join.cjs`) and B2b (`playback-continuation.cjs`).

## What the code and measurements show

- The timeline, playback and exports read stamped names with one-second resolution. Start is truncated and end rounded up, so names can show an overlap of up to 1 s, a clean join, or a gap of at least 1 s. They cannot show a gap under a second, so a tolerance under 1 s has nothing to act on.
- `recordSegment` runs one FFmpeg per 600 s chunk (`runContinuousRecorder` passes 600). The stamped start is taken before FFmpeg launches and the end after it exits, so the RTSP connect and first-keyframe wait sit inside the next file's name span with no media in it. The name gap between consecutive files is therefore mostly the validate, fsync and rename step plus rounding, while the media gap includes the launch delay.
- B0 media gaps on a synthetic camera, 10 s chunks, 5 boundaries per keyframe interval: 1 s keyframes 0.16 / 0.76 / 1.04 s, 2 s keyframes 0.12 / 0.40 / 2.00 s, 4 s keyframes 0.24 / 2.08 / 3.92 s (min / median / max). Validation and rename time was not included.
- Content inside a file is probably shifted later than its name suggests by up to the launch delay. This is inferred from the code and has not been measured.
- The event-mode prebuffer (`segmentBuffer`) already runs one long-lived FFmpeg with the segment muxer, `-reset_timestamps 1`, `-strftime 1` and a CSV segment list on `pipe:1`, with a nonce, `discardUnclosed` and a 5 s restart wait. B4 should reuse that pattern.

## Batches

### B0: Measure and read (done)
See `issue-54-b0-findings.md`.

### B1: Tests that pin current behaviour (done)
`chunk_boundary_names_test.go`: stamped names against `buildExportPlan` for launch delays of 0 to 4 s, and a sweep showing names never show a sub-second gap.

### B2: Timeline drawing and playback roll-over (short term)
- B2a (done): `joinTimelineSegments` and `TIMELINE_JOIN_GAP_MS = 5000` in `playback-canvas.js`. Chunks that meet, overlap or are at most 5 s apart draw as one block. Data, playback and exports still see real boundaries.
- B2b: `attachSingleCameraContinuation` rolls over to the one later chunk of the same camera that starts no more than 5 s after this one ends, resuming at the later of this end and the next start. No next chunk, two candidates, or the day end still stop playback.
- The 5 s limit stays for recordings already on disk. It can be lowered for new recordings after B4.

### B4: Recorder fix (long term, together with #53)
Replace the per-chunk `recordSegment` loop with one long-lived segment-muxer process per camera, as `segmentBuffer` does.

1. Measure first: extend `scripts/measure_chunk_gaps.py` with a segmenter mode and compare media gaps with the per-chunk mode. Include publish time, which B0 excluded.
2. One process per camera. Keep `runContinuousRecorder` as the retry wrapper. Check whether the input `-fflags` used today (`+genpts+igndts+ignidx+discardcorrupt`) are still wanted.
3. Write each segment to a `.tmp` name. Take the stamped start from the segment's strftime time and the end from the CSV media duration, so the launch delay no longer sits inside names.
4. Hand each CSV row to a worker that validates and publishes under the media lease with `publishStampedRecordingLeased`. Never block the pipe reader on publication, or FFmpeg can stall.
5. Crash recovery: an open `.tmp` left by a killed process must go through the existing recovery and `partialRecordingName` paths. Read that code before implementing.
6. Tests: `recording_stamp_producers_test.go`, `runtime_storage_failure_test.go` and `continuous_recording_health_test.go` use the `recordSegment` signature and will need updating. Use a fake ffmpeg that writes a CSV list.
7. Design with #53: one process means there is always an open file.
8. Ship as its own PR after #72 merges, with B2 as the interim fix, unless the #53 design says otherwise. After it ships, lower the tolerance for new recordings.

Open risks: with `-c copy` the cut waits for a keyframe, so chunk length varies by up to a GOP; the first restart after a camera drop still leaves a real gap.

### B3: Export consistency (after B4)
Decide with real post-B4 behaviour: exports either tolerate the same limit as the timeline or keep refusing. Update `export-ui.js` message, README and `docs/LARGE_MEDIA_EXPORTS.md` to match. Until then exports return 409 for any name gap or overlap, including the 1 s overlaps that stamped names can produce.

### B5: Docs and cleanup
- Update `README.md`, `docs/RECORDING_LAYOUT.md` and `docs/DEVELOPMENT.md`.
- Remove or archive this plan.

## Open decisions
- Whether B4 ships in #72 or with the #53 work.
- Whether the join limit is configurable, and what it becomes for new recordings after B4.
- Export policy (B3).
