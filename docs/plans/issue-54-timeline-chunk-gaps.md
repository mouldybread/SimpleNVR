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
| B4b and B4c segmenter core and recorder wiring | Done, PR #85 |
| B4e measurement of the real recorder | Branch `fix/timeline-chunk-gaps-b4e-measure`, workflow `issue-54-recorder-measure.yml`; results go to issue #54 |
| B4d crash, kill and restart tests | This branch |
| B3 export consistency | Next |
| B5 docs and cleanup | Last |

The frontend gap-drawing tests planned for B1 moved into B2a (`timeline-segment-join.cjs`) and B2b (`playback-continuation.cjs`) and `playback-failures.cjs`.

## What the code and measurements show

- The timeline, playback and exports read stamped names with one-second resolution. Start is truncated and end rounded up, so names can show an overlap of up to 1 s, a clean join, or a gap of at least 1 s. They cannot show a gap under a second, so a tolerance under 1 s has nothing to act on.
- Before B4, `recordSegment` ran one FFmpeg per 600 s chunk. The stamped start was taken before FFmpeg launched and the end after it exited, so the RTSP connect and first-keyframe wait sat inside the next file's name span with no media in it.
- The event-mode prebuffer (`segmentBuffer`) already ran one long-lived FFmpeg with the segment muxer, `-reset_timestamps 1`, `-strftime 1` and a CSV segment list on `pipe:1`. B4 reuses that pattern.
- `recoverBeforeStartup` calls `recoverStampedCameraTemps` on each camera's root directory. The segmenter writes root-level `<start>_<label>.mp4.tmp` files, so an open file left by a crash is handled by the existing startup recovery. `continuous_recovery_test.go` pins that.
- FFmpeg cannot choose streams for a segment output named `*.mp4.tmp` and exits 234 with "Output file does not contain any stream". The recorder maps `0:v:0` and an optional `0:a:0` explicitly. Found by PR #85's acceptance run; fake FFmpeg in unit tests cannot show it.

### Measurements (synthetic camera, PR #82)
Media gap between consecutive files, min / median / max, seconds, 10 s chunks:

| Keyframe interval | One FFmpeg per chunk | One segment-muxer FFmpeg |
|---|---|---|
| 1 s | 0.24 / 0.62 / 0.96 | 0.000 |
| 2 s | 0.24 / 1.74 / 1.96 | 0.000 |
| 4 s | 0.12 / 1.96 / 3.80 | 0.000 |

- The per-chunk gap equals the launch-to-first-frame wait (0.20 to 3.76 s). The process gap was 0.
- Segment-muxer files cut at the next keyframe, so lengths ranged 7.999 to 12 s at a 4 s keyframe interval against a 10 s target.
- The validate and publish proxy (ffprobe, fsync, rename) took about 0.03 s per file.

## Batches

### B2: Timeline drawing and playback roll-over (done)
- B2a: `joinTimelineSegments` and `TIMELINE_JOIN_GAP_MS = 5000` in `playback-canvas.js`. Chunks that meet, overlap or are at most 5 s apart draw as one block.
- B2b: `attachSingleCameraContinuation` rolls over to the one later chunk of the same camera that starts no more than 5 s after this one ends, resuming at the later of this end and the next start.
- Decision: the 5 s limit stays. Recordings already on disk need it. Inside a session new recordings have no name gap, and the only gap they can still have is a restart, which costs the 5 s retry wait plus the RTSP connect and so is longer than 5 s. Lowering the limit would join nothing new and break old recordings.

### B4: One long-lived recorder per camera (done, on for everyone)
`recordSegment` was replaced outright by `recordContinuousSession`: one segment-muxer FFmpeg per camera, no setting, no old path kept.

- Watchdog: no file closing within the segment time plus 60 s interrupts the process (killed after 8 s) and the retry loop restarts it.
- Health: each published segment clears the camera notice and each failed publication sets one.
- Publication runs on a worker so the CSV pipe never blocks. A full queue leaves the file for recovery.
- Shutdown: FFmpeg gets SIGINT, finalizes its open file, and that file is published as `_partial`. A file left open by a crash is salvaged as partial if it validates, otherwise it stays on disk.
- Names: start from the strftime second in the file name, end from the CSV media duration. Consecutive names overlap by 0 or 1 s and never leave a gap.
- A session always ends with an error unless the app is stopping, so every camera drop or FFmpeg exit goes through the 5 s retry. A real gap remains there.
- A last file closed by FFmpeg itself after a camera drop gets a normal name, not `_partial`. `_partial` is set only when the app is stopping or the watchdog fired.
- A killed FFmpeg leaves an mp4 with no index. Up to one segment of that session is unplayable but kept. Fragmented MP4 would change that and belongs to #53.
- Files keep `movflags=+faststart`. The rewrite at each cut was not measured with the segment muxer; B4e measures it.

Open risks: with `-c copy` the cut waits for a keyframe, so file length varies by up to a GOP; whether to keep the input `-fflags` (`+genpts+igndts+ignidx+discardcorrupt`) needs checking against real cameras.

### B3: Export consistency (next)
Exports return 409 for any name gap or overlap. B4 names overlap by 0 or 1 s at every boundary, so exports across two consecutive files will be refused unless this changes. Required: exports accept an overlap of up to 1 s. Decide whether they also tolerate gaps up to the timeline limit or keep refusing them. Update `export-ui.js` message, README and `docs/LARGE_MEDIA_EXPORTS.md` to match.

### B5: Docs and cleanup
- Update `README.md`, `docs/RECORDING_LAYOUT.md` and `docs/DEVELOPMENT.md`.
- Remove or archive this plan.

## Open decisions
- Export policy for gaps (B3). Overlap of up to 1 s must be accepted.
- Whether B4 reaches `main` through #72 or on its own.
