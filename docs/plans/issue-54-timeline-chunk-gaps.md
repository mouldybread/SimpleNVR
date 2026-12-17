# Issue #54: hairline gaps at chunk boundaries

Head branch: `fix/timeline-chunk-gaps`. Each batch gets its own branch `fix/timeline-chunk-gaps-bN-<topic>` and is merged back into the head branch. The head branch merges to `main` last. Related: #53 (in-progress recordings), which must be designed together with the long-term fix.

## Batches

### B0: Measure and read (no behaviour change)
- Read `playback-canvas.js` and `timeline_window.go`: how a gap between two files is decided and drawn.
- Read `export_plan.go`: what gap tolerance, if any, applies to `errExportPlanGap`.
- Measure real gaps on a running system: published names vs `ffprobe` start/duration of adjacent chunks.
- Output: findings added to this file; decision recorded on the options below.

### B1: Tests that pin current behaviour
- Go tests for timeline list and export plan with 0 s, 1 s, 2 s and 5 s boundary gaps and a 1 s overlap.
- Frontend test in `tests/frontend` for gap drawing and playback roll-over.

### B2: Timeline drawing and playback roll-over (short term)
- Treat gaps under a threshold (3 to 5 s, constant, to be confirmed in B0) as continuous when drawing.
- Playback moves straight into the next file.
- Real outages above the threshold stay visible.

### B3: Export consistency
- Decide and implement: exports either tolerate the same threshold or keep refusing.
- Update `export-ui.js` message, README and `docs/LARGE_MEDIA_EXPORTS.md` to match.

### B4: Recorder fix (long term, together with #53)
- Replace per-chunk FFmpeg with one long-running process using the segment muxer, as the prebuffer does.
- Keep stamped names accurate to the media; check one-second name resolution.
- Only start after B0 confirms the gap is in the media and #53 design is agreed. May be split out to its own issue and PR.

### B5: Docs and cleanup
- Update `README.md`, `docs/RECORDING_LAYOUT.md` and `docs/DEVELOPMENT.md`.
- Remove or archive this plan.

## Open decisions
- Threshold value and whether it is configurable.
- Whether exports share the timeline tolerance.
- Whether B4 ships in this PR or in the #53 work.
