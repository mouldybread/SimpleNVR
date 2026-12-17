# Issue #54, B0 findings

Source-level reading of `main` at 5a9d41b. Nothing here was measured on a running system.

## Timeline drawing (`web/static/js/playback-canvas.js`, `renderTimeline`)
- There is no gap logic. Each segment is drawn as its own `fillRect` from `TimelineGeometry.clip(start, end, viewport)`; a gap exists only where two rectangles do not touch.
- X positions are fractional pixels (`span.left * width`, `(right - left) * width`). Two touching segments can leave an anti-aliased seam of under one pixel, even with zero real gap. This is a drawing artefact, separate from missing footage.
- Blocks are drawn at `blockHeight - 2`, which is a vertical separator between cameras and not a time gap.
- Fix for the artefact: snap edges to whole pixels, or draw the rectangle slightly wider. This needs no threshold.
- For real small gaps (under 3 to 5 s) a threshold merge in the drawing code is needed (B2).

## Timeline data (`cmd/simplenvr/timeline_window.go`)
- The endpoint returns `TimelineSegment{StartTime, EndTime}` taken from stamped names (header `X-Timeline-Duration-Policy: name-end`). It does no merging or gap detection, so any gap shown is derived by the client.
- Unreadable in-window files are left out and counted in `X-Timeline-Unreadable-Count`, which also shows as a gap.

## Export plan (`cmd/simplenvr/export_plan.go`, `buildExportPlan`)
- Strict, with zero tolerance. Parts are sorted by start; a `cursor` starts at the window start. `part.Start.After(cursor)` returns `errExportPlanGap` (409, `X-Export-Plan-Status: gap`). `part.Start.Before(cursor)` returns `errExportPlanOverlap`.
- Consequence: a 1 s difference between stamped names, in either direction, refuses the export. A 1 s overlap is refused as well as a 1 s gap.
- Stamped names have one-second resolution. The recorder stamps the start before FFmpeg connects (`recordSegment` uses `time.Now().UTC()` first), so adjacent chunks can show either a small gap or a small overlap in names. An export across a chunk boundary can therefore fail with `overlap` as well as `gap`.
- B3 must decide on tolerance for both cases.

## Not yet read
- `TimelineGeometry.clip` in the geometry helper.
- Playback roll-over: how the player moves to the next file (search for `ended` in `web/static/js` found nothing; the logic is under a different name, probably `playback.js` or `playback-video-controls.js`).
- The rest of `recorder.go` after the stamp and temp path: FFmpeg arguments, validation, rename.

## Measurements still needed (run on the NVR host)
1. List consecutive files for one camera and compute `next.start - prev.end` from the stamped names.
2. `ffprobe -show_entries format=start_time,duration` on each, and compare real media end with real next start.
3. Record how many boundaries show gap, zero, or overlap in names; this decides the threshold in B2 and the tolerance in B3.
